// Package toolbridge 把执行器包装成 MCP 工具（Read/Write/Edit/Bash/Glob/Grep）提供给运行器。
//
// 远程模式下运行器在服务端启动、关掉自带的文件和命令工具，经工具桥调用这些工具；工具通过执行器在任务工作目录所在的设备上执行。
// 本地模式也可以打开工具桥（-proxy-tools），用同一条路径在一台机器上验证远程执行。
package toolbridge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"github.com/milo-dev/milo/internal/prompt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/milo-dev/milo/internal/executor"
)

// Session 是一轮执行的工具上下文；令牌只在本轮有效，轮次结束即作废。
type Session struct {
	Exec executor.Executor
	// Root 是任务工作目录（在设备上的绝对路径），相对路径和命令都以它为准。
	Root string
	// ReadRoots 是 Read/Glob/Grep 在任务工作目录之外还能免确认读取的目录，比如技能目录。
	ReadRoots []string
	// DeviceDecides 表示工作目录之外的路径交给设备一侧决定：Milo Cloud 的客户端按任务的权限模式放行、
	// 弹权限卡片或拒绝（见 oss 客户端 remoteturn/access.go），工具桥不再一律拒绝。
	DeviceDecides bool
	Shell         string
	// Server 是推理服务器本机开放给 Agent 的目录（记忆目录）：这里面的路径不转回设备，在推理服务器上读写。
	Server *ServerDir
}

// ServerDir 是推理服务器上开放给 Agent 读写的一个目录，Policy 限定只能访问它里面的路径（解析符号链接后）。
type ServerDir struct {
	Dir    string
	Policy executor.PathPolicy
	// MaxBytes、MaxFiles 是目录里文件的总大小和个数上限（0 为不限）：写满后拒绝新的写入，免得把服务器磁盘写满。
	MaxBytes int64
	MaxFiles int
	// rejected 是被拒绝的操作次数（越界、超出配额、执行命令），用于风控记录。
	rejected atomic.Int64
}

// Rejected 返回被拒绝的操作次数。
func (d *ServerDir) Rejected() int64 { return d.rejected.Load() }

// NewServerDir 开放推理服务器上的 dir，目录不存在时创建。
func NewServerDir(dir string) (*ServerDir, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	policy, err := executor.RootsPolicy([]string{dir})
	if err != nil {
		return nil, err
	}
	return &ServerDir{Dir: filepath.Clean(dir), Policy: policy}, nil
}

type Bridge struct {
	mu       sync.Mutex
	sessions map[string]*Session
}

func New() *Bridge { return &Bridge{sessions: map[string]*Session{}} }

// Open 登记一轮执行，返回令牌和撤销函数。
func (b *Bridge) Open(s *Session) (string, func()) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	token := hex.EncodeToString(raw)
	b.mu.Lock()
	b.sessions[token] = s
	b.mu.Unlock()
	var once sync.Once
	return token, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.sessions, token)
			b.mu.Unlock()
		})
	}
}

func (b *Bridge) session(token string) *Session {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.sessions[token]
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

var supportedVersions = map[string]bool{"2025-11-25": true, "2025-06-18": true, "2025-03-26": true, "2024-11-05": true}

const maxRequestBytes = 64 << 20

// ServeHTTP 实现 MCP Streamable HTTP 的最小子集：每个 POST 一个 JSON-RPC 请求，直接以 JSON 回复，不开 SSE 流。
// 路由需提供 {token} 路径参数。
func (b *Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s := b.session(r.PathValue("token"))
	if s == nil {
		http.Error(w, "unknown or expired tool session", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req rpcRequest
	if err = json.Unmarshal(body, &req); err != nil {
		writeRPC(w, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
		return
	}
	if len(req.ID) == 0 {
		// 通知不需要回复。
		w.WriteHeader(http.StatusAccepted)
		return
	}
	response := rpcResponse{JSONRPC: "2.0", ID: req.ID}
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := params.ProtocolVersion
		if !supportedVersions[version] {
			version = "2025-06-18"
		}
		response.Result = map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]string{"name": "milo", "version": "1"},
			"instructions":    "这些工具作用于任务工作目录所在的设备：" + s.Root,
		}
	case "ping":
		response.Result = map[string]any{}
	case "tools/list":
		response.Result = map[string]any{"tools": toolDefinitions}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err = json.Unmarshal(req.Params, &params); err != nil {
			response.Error = &rpcError{Code: -32602, Message: "invalid params"}
			break
		}
		blocks, failed := s.call(r.Context(), params.Name, params.Arguments)
		response.Result = map[string]any{"content": blocks, "isError": failed}
	default:
		response.Error = &rpcError{Code: -32601, Message: "method not found: " + req.Method}
	}
	writeRPC(w, response)
}

func writeRPC(w http.ResponseWriter, response rpcResponse) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// Brief 写进运行器的系统提示词：运行器自带的环境信息描述的是服务端，任务的文件和命令在设备上。
func Brief(store *prompt.PromptStore, info executor.Info, root string) string {
	device := info.Device
	if device == "" {
		device = info.Hostname
	}
	return "\n" + prompt.Text(store, "agent_remote_env", "device", device, "os", info.OS, "arch", info.Arch, "shell", info.Shell, "workspace", root) + "\n"
}
