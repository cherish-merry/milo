package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"sync"
	"time"
)

// 没有截止时间的调用最多等这么久，避免连接半死时永远挂起。读工作目录外的敏感位置时客户端要等用户在权限卡片上批准，
// 所以给到 15 分钟；断线由连接关闭及时发现，不靠这个超时。
const (
	defaultCallTimeout = 15 * time.Minute
	runCallMargin      = 30 * time.Second
)

// Remote 把调用转给设备上的 agentd。它只负责传输，真正的执行逻辑在 agentd 的 Local 里。
type Remote struct {
	device  string
	info    Info
	locks   *keyedMutex
	encoder *json.Encoder
	closer  io.Closer

	writeMu sync.Mutex
	mu      sync.Mutex
	nextID  uint64
	pending map[uint64]chan message
	done    chan struct{}
	err     error
}

// NewRemote 在一条双向流上调用对端 Serve 的执行器；断开后所有调用以“设备不在线”失败，不重放。
func NewRemote(device string, r io.Reader, w io.Writer, closer io.Closer) *Remote {
	return newRemote(device, r, w, closer, newKeyedMutex())
}

func newRemote(device string, r io.Reader, w io.Writer, closer io.Closer, locks *keyedMutex) *Remote {
	remote := &Remote{device: device, locks: locks, encoder: json.NewEncoder(w), closer: closer, pending: map[uint64]chan message{}, done: make(chan struct{})}
	go remote.read(r)
	return remote
}

func (r *Remote) read(reader io.Reader) {
	decoder := json.NewDecoder(reader)
	var err error
	for {
		var m message
		if err = decoder.Decode(&m); err != nil {
			break
		}
		r.mu.Lock()
		reply, ok := r.pending[m.ID]
		delete(r.pending, m.ID)
		r.mu.Unlock()
		if ok {
			reply <- m
		}
	}
	r.shutdown(err)
}

func (r *Remote) shutdown(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case <-r.done:
		return
	default:
	}
	r.err = err
	close(r.done)
	_ = r.closer.Close()
}

// Close 断开连接；进行中的调用立即以设备离线失败，不重放。
func (r *Remote) Close() { r.shutdown(io.EOF) }

// Done 在连接断开后关闭。
func (r *Remote) Done() <-chan struct{} { return r.done }

func (r *Remote) offline() error {
	return fmt.Errorf("%w：%s", ErrDeviceOffline, r.device)
}

func (r *Remote) send(m message) error {
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	return r.encoder.Encode(m)
}

func (r *Remote) call(ctx context.Context, method string, params, result any) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultCallTimeout)
		defer cancel()
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	reply := make(chan message, 1)
	r.mu.Lock()
	select {
	case <-r.done:
		r.mu.Unlock()
		return r.offline()
	default:
	}
	r.nextID++
	id := r.nextID
	r.pending[id] = reply
	r.mu.Unlock()
	forget := func() {
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
	}
	if err = r.send(message{ID: id, Method: method, Params: raw}); err != nil {
		forget()
		r.shutdown(err)
		return r.offline()
	}
	select {
	case m := <-reply:
		if m.Error != nil {
			return decodeError(m.Error)
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(m.Result, result)
	case <-ctx.Done():
		forget()
		_ = r.send(message{ID: id, Method: methodCancel})
		return ctx.Err()
	case <-r.done:
		forget()
		return r.offline()
	}
}

func (r *Remote) Info(ctx context.Context) (Info, error) {
	var info Info
	err := r.call(ctx, "info", struct{}{}, &info)
	info.Device = r.device
	return info, err
}

func (r *Remote) Stat(ctx context.Context, path string) (FileInfo, error) {
	var info FileInfo
	return info, r.call(ctx, "stat", pathParams{Path: path}, &info)
}

func (r *Remote) Lstat(ctx context.Context, path string) (FileInfo, error) {
	var info FileInfo
	return info, r.call(ctx, "lstat", pathParams{Path: path}, &info)
}

func (r *Remote) ReadFile(ctx context.Context, path string, limit int64) ([]byte, error) {
	var data []byte
	return data, r.call(ctx, "read_file", pathParams{Path: path, Limit: limit}, &data)
}

func (r *Remote) WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	return r.call(ctx, "write_file", pathParams{Path: path, Data: data, Perm: perm}, nil)
}

func (r *Remote) CreateFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	return r.call(ctx, "create_file", pathParams{Path: path, Data: data, Perm: perm}, nil)
}

func (r *Remote) AppendFile(ctx context.Context, path string, data []byte) error {
	return r.call(ctx, "append_file", pathParams{Path: path, Data: data}, nil)
}

func (r *Remote) MkdirAll(ctx context.Context, path string, perm fs.FileMode) error {
	return r.call(ctx, "mkdir_all", pathParams{Path: path, Perm: perm}, nil)
}

func (r *Remote) Mkdir(ctx context.Context, path string, perm fs.FileMode) error {
	return r.call(ctx, "mkdir", pathParams{Path: path, Perm: perm}, nil)
}

// Lock 在服务端按设备和路径互斥：任务文档只由本服务改写，不需要把锁句柄跨网络传递。
func (r *Remote) Lock(ctx context.Context, path string) (func(), error) {
	return r.locks.lock(ctx, r.device+"\x00"+path)
}

func (r *Remote) CheckDir(ctx context.Context, path string) (string, error) {
	var canonical string
	return canonical, r.call(ctx, "check_dir", pathParams{Path: path}, &canonical)
}

func (r *Remote) ReadConfined(ctx context.Context, req ConfinedRead) (ConfinedFile, error) {
	var file ConfinedFile
	return file, r.call(ctx, "read_confined", req, &file)
}

func (r *Remote) Run(ctx context.Context, c Command) (Result, error) {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout+runCallMargin)
		defer cancel()
	}
	var result Result
	return result, r.call(ctx, "run", c, &result)
}

func (r *Remote) Glob(ctx context.Context, q GlobQuery) (GlobResult, error) {
	var result GlobResult
	return result, r.call(ctx, "glob", q, &result)
}

func (r *Remote) Grep(ctx context.Context, q GrepQuery) (GrepResult, error) {
	var result GrepResult
	return result, r.call(ctx, "grep", q, &result)
}

// keyedMutex 是可取消等待的按键互斥锁。
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

func newKeyedMutex() *keyedMutex { return &keyedMutex{locks: map[string]chan struct{}{}} }

func (k *keyedMutex) lock(ctx context.Context, key string) (func(), error) {
	for {
		k.mu.Lock()
		held, busy := k.locks[key]
		if !busy {
			release := make(chan struct{})
			k.locks[key] = release
			k.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					k.mu.Lock()
					delete(k.locks, key)
					k.mu.Unlock()
					close(release)
				})
			}, nil
		}
		k.mu.Unlock()
		select {
		case <-held:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
