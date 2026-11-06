package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/milo-dev/milo/internal/flow"
)

// Local 在当前进程所在的机器上执行。Milo 服务端（本地模式）和设备上的 agentd 用的是同一份实现。
type Local struct {
	Device  string
	DataDir string
	Roots   []string
}

func (l Local) Info(context.Context) (Info, error) {
	host, _ := os.Hostname()
	home, _ := os.UserHomeDir()
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	return Info{Device: l.Device, OS: runtime.GOOS, Arch: runtime.GOARCH, Hostname: host, Home: home, Shell: shell, DataDir: l.DataDir, Roots: l.Roots}, nil
}

func fileInfo(info fs.FileInfo) FileInfo {
	return FileInfo{Name: info.Name(), Size: info.Size(), Mode: info.Mode(), ModTime: info.ModTime()}
}

func (Local) Stat(_ context.Context, path string) (FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return FileInfo{}, err
	}
	return fileInfo(info), nil
}

func (Local) Lstat(_ context.Context, path string) (FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return FileInfo{}, err
	}
	return fileInfo(info), nil
}

func (Local) ReadFile(_ context.Context, path string, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = DefaultReadLimit
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, &fs.PathError{Op: "read", Path: path, Err: ErrTooLarge}
	}
	return data, nil
}

func (Local) WriteFile(_ context.Context, path string, data []byte, perm fs.FileMode) error {
	return flow.SyncWrite(path, data, perm)
}

func (Local) CreateFile(_ context.Context, path string, data []byte, perm fs.FileMode) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		_ = os.Remove(path)
		return err
	}
	return file.Close()
}

func (Local) AppendFile(_ context.Context, path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func (Local) MkdirAll(_ context.Context, path string, perm fs.FileMode) error {
	return os.MkdirAll(path, perm)
}

func (Local) Mkdir(_ context.Context, path string, perm fs.FileMode) error {
	return os.Mkdir(path, perm)
}

// Lock 用文件锁：同一台机器上的多个 Milo 进程选择同一工作目录时也能互斥。外部编辑器仍需自行原子保存。
func (Local) Lock(_ context.Context, path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(path+".lock", syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path+".lock")
	if err = syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, err
	}
	return func() { syscall.Flock(fd, syscall.LOCK_UN); file.Close() }, nil
}

func (Local) CheckDir(_ context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("请输入绝对目录路径")
	}
	canonical, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("工作空间必须是目录")
	}
	if err = syscall.Access(canonical, 7); err != nil {
		return "", errors.New("工作空间目录需要当前用户的读、写和进入权限")
	}
	dir, err := os.Open(canonical)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if _, err = dir.Readdirnames(1); err != nil && err != io.EOF {
		return "", err
	}
	return canonical, nil
}

func (Local) ReadConfined(_ context.Context, req ConfinedRead) (ConfinedFile, error) {
	file, size, closeAll, err := openConfined(req.Base, req.Name)
	if err != nil {
		return ConfinedFile{}, err
	}
	defer closeAll()
	result := ConfinedFile{Size: size}
	if req.Hash {
		digest := sha256.New()
		if _, err = io.Copy(digest, file); err != nil {
			return ConfinedFile{}, err
		}
		result.SHA256 = hex.EncodeToString(digest.Sum(nil))
	}
	if req.Limit > 0 && req.Offset < size {
		if _, err = file.Seek(req.Offset, io.SeekStart); err != nil {
			return ConfinedFile{}, err
		}
		result.Content, err = io.ReadAll(io.LimitReader(file, req.Limit))
		if err != nil {
			return ConfinedFile{}, err
		}
	}
	return result, nil
}

// openConfined 独立打开每级目录并拒绝符号链接和硬链接；即使并发重命名，os.Root 仍限制在根目录内。
func openConfined(base, name string) (*os.File, int64, func(), error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) != name {
		return nil, 0, nil, errors.New("invalid artifact path")
	}
	info, err := os.Lstat(base)
	if err != nil {
		return nil, 0, nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, 0, nil, errors.New("workspace must not be a symlink")
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, 0, nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, 0, nil, errors.New("workspace changed")
	}
	parts := strings.Split(name, string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		info, e := root.Lstat(part)
		if e != nil {
			root.Close()
			return nil, 0, nil, e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			root.Close()
			return nil, 0, nil, errors.New("artifact directory must not be a symlink")
		}
		child, e := root.OpenRoot(part)
		if e != nil {
			root.Close()
			return nil, 0, nil, e
		}
		opened, e := child.Stat(".")
		if e != nil || !os.SameFile(info, opened) {
			child.Close()
			root.Close()
			return nil, 0, nil, errors.New("artifact directory changed")
		}
		root.Close()
		root = child
	}
	file, err := root.OpenFile(parts[len(parts)-1], os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		root.Close()
		return nil, 0, nil, err
	}
	info, err = file.Stat()
	if err != nil {
		file.Close()
		root.Close()
		return nil, 0, nil, err
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Nlink != 1 {
		file.Close()
		root.Close()
		return nil, 0, nil, errors.New("artifact must not be a hard link")
	}
	if !info.Mode().IsRegular() {
		file.Close()
		root.Close()
		return nil, 0, nil, errors.New("artifact must be a regular file")
	}
	return file, info.Size(), func() { file.Close(); root.Close() }, nil
}

// limitedBuffer 只保留前 limit 字节，命令输出过多时不撑爆内存。
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room < len(p) {
		if room > 0 {
			b.buf.Write(p[:room])
		}
		b.truncated = true
		return len(p), nil
	}
	return b.buf.Write(p)
}

// Run 只取消本次调用创建的进程组，包括持续占用输出的子进程。
func (Local) Run(ctx context.Context, c Command) (Result, error) {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	limit := c.MaxOutput
	if limit <= 0 {
		limit = 1 << 20
	}
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	stdout, stderr := &limitedBuffer{limit: limit}, &limitedBuffer{limit: limit}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	result := Result{Stdout: stdout.buf.Bytes(), Stderr: stderr.buf.Bytes(), Truncated: stdout.truncated || stderr.truncated}
	if err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded) && c.Timeout > 0:
			result.TimedOut, result.ExitCode = true, -1
			return result, nil
		case ctx.Err() != nil:
			return result, ctx.Err()
		case errors.As(err, &exit):
			result.ExitCode = exit.ExitCode()
			return result, nil
		default:
			return result, err
		}
	}
	return result, nil
}
