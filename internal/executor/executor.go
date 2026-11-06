// Package executor 是 Milo 访问任务工作目录的唯一入口：任务文档、git 观察、产出归档和 Agent 的文件/命令工具都经过它。
//
// Local 直接操作本机；Remote 把同样的调用转给用户设备上的 milo agentd，由那边的 Local 执行。
// 业务代码只依赖 Executor 接口，本地与远程模式只在启动装配时区分。
package executor

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

type Executor interface {
	Info(ctx context.Context) (Info, error)
	Stat(ctx context.Context, path string) (FileInfo, error)
	Lstat(ctx context.Context, path string) (FileInfo, error)
	// ReadFile 读取整个文件；超过 limit（0 为 DefaultReadLimit）时返回 ErrTooLarge。
	ReadFile(ctx context.Context, path string, limit int64) ([]byte, error)
	// WriteFile 先写临时文件、同步后改名，读者不会看到写到一半的内容。
	WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error
	// CreateFile 只在文件不存在时创建（O_EXCL）。
	CreateFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error
	// AppendFile 追加到已存在的文件，用于分块写入大文件。
	AppendFile(ctx context.Context, path string, data []byte) error
	MkdirAll(ctx context.Context, path string, perm fs.FileMode) error
	Mkdir(ctx context.Context, path string, perm fs.FileMode) error
	// Lock 按路径串行化任务文档的读改写。
	Lock(ctx context.Context, path string) (func(), error)
	// CheckDir 校验工作目录：绝对路径、存在、是目录、可读写进入；返回解析符号链接后的路径。
	CheckDir(ctx context.Context, path string) (string, error)
	// ReadConfined 逐级打开 Base 下的相对路径，拒绝符号链接、硬链接和非普通文件。
	ReadConfined(ctx context.Context, req ConfinedRead) (ConfinedFile, error)
	// Run 执行命令；非零退出码记在 Result 里，不作为 error，调用方用 Result.Err 判断。
	Run(ctx context.Context, cmd Command) (Result, error)
	Glob(ctx context.Context, q GlobQuery) (GlobResult, error)
	Grep(ctx context.Context, q GrepQuery) (GrepResult, error)
}

// Resolver 按设备取执行器；空设备名是 Milo 服务所在的机器。
type Resolver interface {
	For(device string) (Executor, error)
}

// Static 只有本机执行器，是本地模式的装配。
type Static struct{ Local Executor }

func (s Static) For(device string) (Executor, error) {
	if device != "" {
		return nil, fmt.Errorf("%w：%s（当前未启用远程执行）", ErrDeviceOffline, device)
	}
	return s.Local, nil
}

type Info struct {
	Device   string `json:"device,omitempty"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	Hostname string `json:"hostname,omitempty"`
	Home     string `json:"home,omitempty"`
	Shell    string `json:"shell,omitempty"`
	// DataDir 是该设备上 Milo 自己的目录，新建的任务工作目录放在它下面。
	DataDir string   `json:"data_dir,omitempty"`
	Roots   []string `json:"roots,omitempty"`
}

type FileInfo struct {
	Name    string      `json:"name"`
	Size    int64       `json:"size"`
	Mode    fs.FileMode `json:"mode"`
	ModTime time.Time   `json:"mod_time"`
}

func (i FileInfo) IsDir() bool { return i.Mode.IsDir() }

type ConfinedRead struct {
	Base string `json:"base"`
	Name string `json:"name"`
	// Hash 计算整个文件的 SHA-256。
	Hash bool `json:"hash,omitempty"`
	// 从 Offset 起最多返回 Limit 字节内容；Limit 为 0 时不返回内容。
	Offset int64 `json:"offset,omitempty"`
	Limit  int64 `json:"limit,omitempty"`
}

type ConfinedFile struct {
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256,omitempty"`
	Content []byte `json:"content,omitempty"`
}

type Command struct {
	Name string   `json:"name"`
	Args []string `json:"args,omitempty"`
	Dir  string   `json:"dir,omitempty"`
	// Env 追加在执行方自身环境之后，同名变量以这里为准。
	Env     []string      `json:"env,omitempty"`
	Stdin   []byte        `json:"stdin,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
	// MaxOutput 是 stdout、stderr 各自保留的字节数，0 为 1 MiB。
	MaxOutput int `json:"max_output,omitempty"`
}

type Result struct {
	Stdout    []byte `json:"stdout,omitempty"`
	Stderr    []byte `json:"stderr,omitempty"`
	ExitCode  int    `json:"exit_code"`
	TimedOut  bool   `json:"timed_out,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Err 把非零退出和超时转成 error，供只关心成败的调用方使用。
func (r Result) Err() error {
	if r.TimedOut {
		return ErrTimeout
	}
	if r.ExitCode != 0 {
		return &ExitError{Code: r.ExitCode, Stderr: string(r.Stderr)}
	}
	return nil
}

type ExitError struct {
	Code   int
	Stderr string
}

func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

type GlobQuery struct {
	Root    string `json:"root"`
	Pattern string `json:"pattern"`
	Limit   int    `json:"limit,omitempty"`
}

type GlobResult struct {
	// Paths 是绝对路径，按修改时间从新到旧。
	Paths     []string `json:"paths"`
	Truncated bool     `json:"truncated,omitempty"`
}

type GrepQuery struct {
	Root       string `json:"root"`
	Pattern    string `json:"pattern"`
	Glob       string `json:"glob,omitempty"`
	IgnoreCase bool   `json:"ignore_case,omitempty"`
	// Mode 为 content（默认）、files_with_matches 或 count。
	Mode  string `json:"mode,omitempty"`
	Limit int    `json:"limit,omitempty"`
}

type GrepResult struct {
	Lines     []string `json:"lines"`
	Truncated bool     `json:"truncated,omitempty"`
}

const DefaultReadLimit = 64 << 20

var (
	ErrTooLarge      = errors.New("file too large")
	ErrTimeout       = errors.New("command timed out")
	ErrDeviceOffline = errors.New("设备不在线")
	ErrOutsideRoots  = errors.New("路径不在设备允许的目录内")
)
