package runner

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
)

// acp_pool.go 让 ACP 运行器（grok、dsh）的进程在两轮之间保留下来复用。
//
// 每轮仍然完整地新建或恢复会话、选模型、发提示词、最后 session/close 让运行器把会话写盘，
// 所以会话的持久性和以前一样；省掉的只是进程启动和 initialize（实测 grok 约 0.1–1s、dsh 约 0.8s）。
// 进程按（可执行文件、参数、工作目录、环境变量）区分，参数或环境（权限模式、API key、系统提示补丁）
// 不同就不会共用。空闲超过 acpIdleTimeout 的进程关闭 stdin 后结束；出错、被取消或协议异常的进程直接结束，不放回。
// MILO_ACP_REUSE=0 关闭复用，恢复每轮新起进程。

const (
	acpDefaultIdleTimeout = 5 * time.Minute
	acpMaxIdleProcesses   = 6
	acpExitGrace          = 2 * time.Second
)

func acpReuseEnabled() bool { return os.Getenv("MILO_ACP_REUSE") != "0" }

func acpIdleTimeout() time.Duration {
	if seconds, err := strconv.Atoi(os.Getenv("MILO_ACP_IDLE_SECONDS")); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	return acpDefaultIdleTimeout
}

type acpReuseKey struct{}

// withACPReuse 标记这次 RunDuplex 是一轮 ACP 对话，可以使用进程池。
func withACPReuse(ctx context.Context) context.Context {
	if !acpReuseEnabled() {
		return ctx
	}
	return context.WithValue(ctx, acpReuseKey{}, true)
}

func acpReuseRequested(ctx context.Context) bool {
	reuse, _ := ctx.Value(acpReuseKey{}).(bool)
	return reuse
}

type acpProcess struct {
	key     string
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex
	lines   chan []byte
	exited  chan struct{}
	waitErr error
	readErr error
	stderr  *acpStderr
	// initialize 是首轮 initialize 的结果；复用时直接回给新一轮，不再发给进程。
	initialize json.RawMessage
	idle       *time.Timer
	turns      int
}

// acpStderr 保留最近的 stderr，按写入总量记位置，每轮只取自己期间写的部分。
type acpStderr struct {
	mu    sync.Mutex
	data  []byte
	total int
}

func (s *acpStderr) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = append(s.data, p...)
	s.total += len(p)
	if len(s.data) > 2*stderrKeepBytes {
		s.data = append(s.data[:0], s.data[len(s.data)-stderrKeepBytes:]...)
	}
	return len(p), nil
}

func (s *acpStderr) mark() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

func (s *acpStderr) since(mark int) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.total - mark
	if n > len(s.data) {
		n = len(s.data)
	}
	if n > stderrKeepBytes {
		n = stderrKeepBytes
	}
	return append([]byte(nil), s.data[len(s.data)-n:]...)
}

func (p *acpProcess) alive() bool {
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

func (p *acpProcess) write(message any) error {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	return json.NewEncoder(p.stdin).Encode(message)
}

// kill 结束进程组；Wait 由读取协程负责。
func (p *acpProcess) kill() {
	if p.alive() {
		_ = platform.KillCommand(p.cmd)
	}
}

// closeGracefully 关闭 stdin 让运行器正常退出，宽限期后仍在就结束进程组。
func (p *acpProcess) closeGracefully() {
	p.writeMu.Lock()
	_ = p.stdin.Close()
	p.writeMu.Unlock()
	select {
	case <-p.exited:
	case <-time.After(acpExitGrace):
		p.kill()
	}
}

// drain 丢掉空闲期间进程写出的迟到消息，免得落进下一轮。
func (p *acpProcess) drain() {
	for {
		select {
		case _, ok := <-p.lines:
			if !ok {
				return
			}
		default:
			return
		}
	}
}

type acpPool struct {
	mu   sync.Mutex
	idle []*acpProcess
}

var sharedACPPool = &acpPool{}

func (pool *acpPool) take(key string) *acpProcess {
	pool.mu.Lock()
	defer pool.mu.Unlock()
	for i := len(pool.idle) - 1; i >= 0; i-- {
		p := pool.idle[i]
		if p.key != key {
			continue
		}
		pool.idle = append(pool.idle[:i], pool.idle[i+1:]...)
		if p.idle != nil {
			p.idle.Stop()
		}
		if !p.alive() {
			continue
		}
		p.drain()
		return p
	}
	return nil
}

func (pool *acpPool) put(p *acpProcess) {
	if !p.alive() {
		return
	}
	p.drain()
	pool.mu.Lock()
	var evicted *acpProcess
	if len(pool.idle) >= acpMaxIdleProcesses {
		evicted, pool.idle = pool.idle[0], pool.idle[1:]
	}
	pool.idle = append(pool.idle, p)
	p.idle = time.AfterFunc(acpIdleTimeout(), func() { pool.expire(p) })
	pool.mu.Unlock()
	if evicted != nil {
		go evicted.closeGracefully()
	}
}

func (pool *acpPool) expire(p *acpProcess) {
	pool.mu.Lock()
	found := false
	for i, candidate := range pool.idle {
		if candidate == p {
			pool.idle = append(pool.idle[:i], pool.idle[i+1:]...)
			found = true
			break
		}
	}
	pool.mu.Unlock()
	if found {
		p.closeGracefully()
	}
}

// IdleACPProcesses 是池中空闲进程数（测试与诊断用）。
func IdleACPProcesses() int {
	sharedACPPool.mu.Lock()
	defer sharedACPPool.mu.Unlock()
	return len(sharedACPPool.idle)
}

// CloseACPPool 结束所有空闲的运行器进程；服务退出时调用。
func CloseACPPool() {
	sharedACPPool.mu.Lock()
	idle := sharedACPPool.idle
	sharedACPPool.idle = nil
	sharedACPPool.mu.Unlock()
	var wg sync.WaitGroup
	for _, p := range idle {
		if p.idle != nil {
			p.idle.Stop()
		}
		wg.Add(1)
		go func(p *acpProcess) {
			defer wg.Done()
			p.closeGracefully()
		}(p)
	}
	wg.Wait()
}

func acpProcessKey(name string, args []string, dir string, env []string) string {
	hash := sha256.New()
	for _, part := range append([]string{name, dir, strings.Join(args, "\x00")}, env...) {
		hash.Write([]byte(part))
		hash.Write([]byte{0})
	}
	if env == nil {
		hash.Write([]byte("inherit"))
	}
	return hex.EncodeToString(hash.Sum(nil))
}

// startACPProcess 启动一个可以跨轮复用的运行器进程。进程不挂在任何一轮的 ctx 上：
// 每轮取消时由 runPooledDuplex 结束它。
func startACPProcess(ctx context.Context, key, name string, args []string, dir string) (*acpProcess, error) {
	cmd := platform.CommandContext(context.Background(), name, args...)
	cmd.Env = modelCommandEnvironment(ctx)
	platform.PrepareCommand(cmd)
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	p := &acpProcess{key: key, cmd: cmd, stdin: stdin, lines: make(chan []byte, 1024), exited: make(chan struct{}), stderr: &acpStderr{}}
	cmd.Stderr = p.stderr
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		reader := bufio.NewReaderSize(stdout, 64*1024)
		p.readErr = readStreamLines(reader, func(line []byte) {
			p.lines <- append([]byte(nil), line...)
		})
		if p.readErr != nil {
			// 不再读取输出时结束进程组，避免它阻塞在写 stdout 上使 Wait 永不返回。
			_ = platform.KillCommand(cmd)
		}
		close(p.lines)
		p.waitErr = cmd.Wait()
		close(p.exited)
	}()
	return p, nil
}

var errACPProcessGone = errors.New("acp process exited")

// runPooledDuplex 用池中的进程（或新起一个）跑一轮。语义与 OSProcessRunner.RunDuplex 一致：
// receive 返回 errClaudeTurnComplete 表示这一轮完整结束，此时进程放回池中；其他错误或 ctx 取消时结束进程。
// 复用的进程在这一轮收到任何回复之前就失效（空闲时退出、写入失败）时，换一个新进程重来一次。
func runPooledDuplex(ctx context.Context, name string, args []string, dir string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	key := acpProcessKey(name, args, dir, modelCommandEnvironment(ctx))
	for attempt := 0; ; attempt++ {
		p := sharedACPPool.take(key)
		reused := p != nil
		if p == nil {
			var err error
			if p, err = startACPProcess(ctx, key, name, args, dir); err != nil {
				return nil, err
			}
		}
		stderr, err, retry := runPooledTurn(ctx, p, reused, receive)
		if retry && attempt == 0 {
			continue
		}
		return stderr, err
	}
}

func runPooledTurn(ctx context.Context, p *acpProcess, reused bool, receive func(context.Context, func(any) error, []byte) error) (stderr []byte, err error, retry bool) {
	mark := p.stderr.mark()
	var mu sync.Mutex
	var synthetic [][]byte
	pendingInit := false
	delivered := false
	wake := make(chan struct{}, 1)
	turnCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	send := func(message any) error {
		if err := turnCtx.Err(); err != nil {
			return err
		}
		if call, ok := message.(map[string]any); ok && call["method"] == "initialize" {
			mu.Lock()
			if p.initialize != nil {
				// 进程已经初始化过：直接把上次的结果回给这一轮。
				line, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": call["id"], "result": p.initialize})
				synthetic = append(synthetic, line)
				mu.Unlock()
				select {
				case wake <- struct{}{}:
				default:
				}
				return nil
			}
			pendingInit = true
			mu.Unlock()
		}
		return p.write(message)
	}
	fail := func(err error) ([]byte, error, bool) {
		p.kill()
		<-p.exited
		return p.stderr.since(mark), err, false
	}
	if err := receive(turnCtx, send, nil); err != nil {
		if reused && !delivered && !p.alive() {
			return nil, nil, true
		}
		return fail(err)
	}
	for {
		mu.Lock()
		var line []byte
		if len(synthetic) > 0 {
			line, synthetic = synthetic[0], synthetic[1:]
		}
		mu.Unlock()
		if line == nil {
			var ok bool
			select {
			case <-ctx.Done():
				return fail(ctx.Err())
			case <-wake:
				continue
			case line, ok = <-p.lines:
				if !ok {
					<-p.exited
					if reused && !delivered {
						// 复用的进程在这一轮开始前就已退出：换新进程重来。
						return nil, nil, true
					}
					return p.stderr.since(mark), errors.Join(errACPProcessGone, p.readErr, p.waitErr), false
				}
			}
			delivered = true
			if pendingInit {
				var reply struct {
					ID     json.RawMessage `json:"id"`
					Result json.RawMessage `json:"result"`
				}
				if json.Unmarshal(line, &reply) == nil && string(reply.ID) == strconv.Itoa(acpInitializeID) && len(reply.Result) > 0 {
					mu.Lock()
					p.initialize, pendingInit = append(json.RawMessage(nil), reply.Result...), false
					mu.Unlock()
				}
			}
		}
		if err := receive(turnCtx, send, line); errors.Is(err, errClaudeTurnComplete) {
			p.turns++
			sharedACPPool.put(p)
			return p.stderr.since(mark), nil, false
		} else if err != nil {
			return fail(err)
		}
	}
}
