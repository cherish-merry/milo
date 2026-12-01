package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sync"
)

// 线上协议：连接升级后双方各自写入 JSON 消息流。服务端发请求，agentd 回结果；
// $cancel 取消同 id 的进行中调用。调用不重放：连接断开时进行中的调用直接失败。
type message struct {
	ID     uint64          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *wireError      `json:"error,omitempty"`
}

type wireError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Op      string `json:"op,omitempty"`
	Path    string `json:"path,omitempty"`
}

const (
	methodCancel = "$cancel"
	methodPing   = "ping"
)

var wireSentinels = []struct {
	code string
	err  error
}{
	{"not_exist", fs.ErrNotExist},
	{"exist", fs.ErrExist},
	{"permission", fs.ErrPermission},
	{"too_large", ErrTooLarge},
	{"outside_roots", ErrOutsideRoots},
	{"canceled", context.Canceled},
	{"deadline", context.DeadlineExceeded},
}

// encodeError 保留 os.IsNotExist 等判断需要的错误类别，远端错误在本端仍能按类别处理。
func encodeError(err error) *wireError {
	w := &wireError{Code: "error", Message: err.Error()}
	for _, s := range wireSentinels {
		if errors.Is(err, s.err) {
			w.Code = s.code
			break
		}
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) && w.Code != "error" {
		w.Op, w.Path = pathErr.Op, pathErr.Path
	}
	return w
}

func decodeError(w *wireError) error {
	for _, s := range wireSentinels {
		if s.code == w.Code {
			if w.Path != "" {
				return &fs.PathError{Op: w.Op, Path: w.Path, Err: s.err}
			}
			return fmt.Errorf("%w: %s", s.err, w.Message)
		}
	}
	return errors.New(w.Message)
}

type pathParams struct {
	Path  string      `json:"path"`
	Limit int64       `json:"limit,omitempty"`
	Data  []byte      `json:"data,omitempty"`
	Perm  fs.FileMode `json:"perm,omitempty"`
}

// PathPolicy 由 agentd 设置，拒绝允许目录之外的路径。
type PathPolicy func(path string) error

// OutsideAccess 决定一次落在允许目录之外的访问：write 为真表示写入或在那里执行命令。返回 nil 放行，
// 可以阻塞等用户批准。只在 policy 判定越界时调用。
type OutsideAccess func(ctx context.Context, path string, write bool) error

// guard 是一次调用的路径检查：先看允许目录，越界时交给 outside（为 nil 时直接拒绝）。
type guard struct {
	policy  PathPolicy
	outside OutsideAccess
}

// Serve 在 agentd 一侧处理服务端发来的调用，全部交给 exec 执行。policy 为 nil 时不限制路径。
func Serve(ctx context.Context, r io.Reader, w io.Writer, exec Executor, policy PathPolicy) error {
	return ServeGuarded(ctx, r, w, exec, policy, nil)
}

// ServeGuarded 和 Serve 一样，但允许目录之外的访问不直接拒绝，交给 outside 决定（比如按权限模式弹卡片）。
func ServeGuarded(ctx context.Context, r io.Reader, w io.Writer, exec Executor, policy PathPolicy, outside OutsideAccess) error {
	check := guard{policy: policy, outside: outside}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	decoder := json.NewDecoder(r)
	encoder := json.NewEncoder(w)
	var writeMu sync.Mutex
	reply := func(m message) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = encoder.Encode(m)
	}
	var mu sync.Mutex
	running := map[uint64]context.CancelFunc{}
	var workers sync.WaitGroup
	defer workers.Wait()
	for {
		var m message
		if err := decoder.Decode(&m); err != nil {
			cancel()
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if m.Method == methodCancel {
			mu.Lock()
			if stop, ok := running[m.ID]; ok {
				stop()
			}
			mu.Unlock()
			continue
		}
		callCtx, stop := context.WithCancel(ctx)
		mu.Lock()
		running[m.ID] = stop
		mu.Unlock()
		workers.Add(1)
		go func(m message) {
			defer workers.Done()
			result, err := dispatch(callCtx, exec, check, m.Method, m.Params)
			mu.Lock()
			delete(running, m.ID)
			mu.Unlock()
			stop()
			response := message{ID: m.ID}
			if err != nil {
				response.Error = encodeError(err)
			} else if response.Result, err = json.Marshal(result); err != nil {
				response.Error = encodeError(err)
			}
			reply(response)
		}(m)
	}
}

func (g guard) allow(ctx context.Context, write bool, paths ...string) error {
	if g.policy == nil {
		return nil
	}
	for _, path := range paths {
		err := g.policy(path)
		if err != nil && g.outside != nil && errors.Is(err, ErrOutsideRoots) && filepath.IsAbs(path) {
			err = g.outside(ctx, filepath.Clean(path), write)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// writeMethods 是会改动设备上文件的调用；其余路径调用只读。
var writeMethods = map[string]bool{"write_file": true, "create_file": true, "append_file": true, "mkdir_all": true, "mkdir": true}

func dispatch(ctx context.Context, exec Executor, policy guard, method string, raw json.RawMessage) (any, error) {
	decode := func(v any) error {
		if len(raw) == 0 {
			return nil
		}
		return json.Unmarshal(raw, v)
	}
	switch method {
	case methodPing:
		return struct{}{}, nil
	case "info":
		return exec.Info(ctx)
	case "glob":
		var q GlobQuery
		if err := decode(&q); err != nil {
			return nil, err
		}
		root, _ := splitGlobRoot(q.Root, q.Pattern)
		if err := policy.allow(ctx, false, root); err != nil {
			return nil, err
		}
		return exec.Glob(ctx, q)
	case "grep":
		var q GrepQuery
		if err := decode(&q); err != nil {
			return nil, err
		}
		if err := policy.allow(ctx, false, q.Root); err != nil {
			return nil, err
		}
		return exec.Grep(ctx, q)
	case "run":
		var c Command
		if err := decode(&c); err != nil {
			return nil, err
		}
		if c.Dir == "" {
			return nil, errors.New("command directory is required")
		}
		if err := policy.allow(ctx, true, c.Dir); err != nil {
			return nil, err
		}
		return exec.Run(ctx, c)
	case "read_confined":
		var q ConfinedRead
		if err := decode(&q); err != nil {
			return nil, err
		}
		if err := policy.allow(ctx, false, q.Base); err != nil {
			return nil, err
		}
		return exec.ReadConfined(ctx, q)
	}
	var p pathParams
	if err := decode(&p); err != nil {
		return nil, err
	}
	if err := policy.allow(ctx, writeMethods[method], p.Path); err != nil {
		return nil, err
	}
	switch method {
	case "stat":
		return exec.Stat(ctx, p.Path)
	case "lstat":
		return exec.Lstat(ctx, p.Path)
	case "read_file":
		return exec.ReadFile(ctx, p.Path, p.Limit)
	case "write_file":
		return struct{}{}, exec.WriteFile(ctx, p.Path, p.Data, p.Perm)
	case "create_file":
		return struct{}{}, exec.CreateFile(ctx, p.Path, p.Data, p.Perm)
	case "append_file":
		return struct{}{}, exec.AppendFile(ctx, p.Path, p.Data)
	case "mkdir_all":
		return struct{}{}, exec.MkdirAll(ctx, p.Path, p.Perm)
	case "mkdir":
		return struct{}{}, exec.Mkdir(ctx, p.Path, p.Perm)
	case "check_dir":
		canonical, err := exec.CheckDir(ctx, p.Path)
		if err != nil {
			return nil, err
		}
		// 符号链接可能指向允许目录之外，解析后的路径再校验一次。
		if err = policy.allow(ctx, false, canonical); err != nil {
			return nil, err
		}
		return canonical, nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}
