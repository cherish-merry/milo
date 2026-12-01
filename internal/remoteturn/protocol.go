// Package remoteturn 实现远程推理的一轮执行：Agent 在推理服务器上运行，读写文件和执行命令回到用户本机。
//
// 客户端（用户电脑上的 Milo）经调度服务连到某台推理服务器，双方在同一条连接上交换 JSON 消息：
//   - ch=turn：这一轮的控制消息（开始、进度、审批请求与答复、结果、取消）；
//   - ch=exec：推理服务器调用客户端执行器（executor 包的协议），只能访问本轮的任务工作目录。
//
// 任务记录、任务文档、git 观察和产出都留在客户端；推理服务器只保存 Agent 会话、同步来的技能副本和
// 用户的记忆（见 skillsync 包），不保存用户的任务文件。
package remoteturn

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/runner"
)

// Protocol 是连接升级时使用的协议名。
const Protocol = "milo-turn/1"

const (
	turnPath    = "/api/infer/turn"
	chanTurn    = "turn"
	chanExec    = "exec"
	msgStart    = "start"
	msgProgress = "progress"
	msgAsk      = "permission"
	msgDecision = "decision"
	// 运行器向用户提问：推理服务器发 question，客户端回 answer（Start.Questions 表示客户端能回答）。
	msgQuestion = "question"
	msgAnswer   = "answer"
	msgDone     = "done"
	msgCancel   = "cancel"
	// 执行中插话：推理服务器开始执行时发 steerable 表示支持，客户端随后可以发 steer，推理服务器逐条回 steer_reply；
	// Agent 读到某条时发 steer_read。旧版推理服务器不发 steerable，客户端就把插话排到这一轮结束。
	msgSteerable  = "steerable"
	msgSteer      = "steer"
	msgSteerReply = "steer_reply"
	msgSteerRead  = "steer_read"
)

// Steer 是客户端追加给正在执行的这一轮的用户消息；ID 是客户端生成的 TurnInput.ID。
type Steer struct {
	ID     string             `json:"id"`
	Text   string             `json:"text"`
	Images []runner.ChatImage `json:"images,omitempty"`
}

// SteerReply 是推理服务器对一条插话的答复：NotSteerable 表示这一轮已经不能接收（客户端改为排队）。
type SteerReply struct {
	ID           string `json:"id"`
	NotSteerable bool   `json:"not_steerable,omitempty"`
	Error        string `json:"error,omitempty"`
}

// SteerRead 表示 Agent 已在这一轮里读到这条插话。
type SteerRead struct {
	ID string `json:"id"`
}

type envelope struct {
	Ch   string          `json:"ch"`
	Type string          `json:"type,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Start 是客户端发起一轮执行的请求；Workspace 是客户端上的任务工作目录。
type Start struct {
	SessionID string `json:"session_id"`
	Resume    bool   `json:"resume"`
	Model     string `json:"model"`
	// Effort 是思考强度；为空时沿用推理服务器上 CLI 的设置。
	Effort string `json:"effort,omitempty"`
	Prompt string `json:"prompt"`
	// Instructions 是会话级说明（任务规则等），推理服务器上的运行器把它放进系统提示。
	Instructions         string             `json:"instructions,omitempty"`
	Images               []runner.ChatImage `json:"images,omitempty"`
	PermissionMode       string             `json:"permission_mode,omitempty"`
	Locale               string             `json:"locale,omitempty"`
	Task                 bool               `json:"task,omitempty"`
	OutputSchema         string             `json:"output_schema,omitempty"`
	Reporting            bool               `json:"reporting,omitempty"`
	RequirementReadiness bool               `json:"requirement_readiness,omitempty"`
	MaxBudgetUSD         float64            `json:"max_budget_usd,omitempty"`
	Workspace            string             `json:"workspace"`
	// ReadRoots 是客户端在工作目录之外开放读取的目录（技能）。
	ReadRoots []string `json:"read_roots,omitempty"`
	// DeviceDecides 表示客户端会按权限模式自己决定工作目录之外的访问（放行、弹权限卡片或拒绝）；
	// 老客户端不带这一项，推理服务器照旧只让免确认的读取工具看开放的目录。
	DeviceDecides bool `json:"device_decides,omitempty"`
	// Questions 表示客户端能回答运行器的提问；旧版客户端不带，推理服务器就不开放提问工具。
	Questions bool `json:"questions,omitempty"`
}

// Ask 是推理服务器转来的真实审批请求，由客户端交给用户确认。
type Ask struct {
	ID      string                           `json:"id"`
	Request runner.ProviderPermissionRequest `json:"request"`
}

// Question 是推理服务器转来的运行器提问，由客户端交给用户回答。
type Question struct {
	ID      string                  `json:"id"`
	Request runner.ProviderQuestion `json:"request"`
}

// Answer 是用户对一次提问的回答（以 QuestionItem.ID 为键）；Skipped 表示跳过，Error 表示没能拿到回答。
type Answer struct {
	ID      string              `json:"id"`
	Answers map[string][]string `json:"answers,omitempty"`
	Skipped bool                `json:"skipped,omitempty"`
	Error   string              `json:"error,omitempty"`
}

type Decision struct {
	ID       string                    `json:"id"`
	Decision runner.PermissionDecision `json:"decision"`
	Error    string                    `json:"error,omitempty"`
}

// Done 是一轮的结果。会话是否确认、是否已不存在单独传递：AgentResponse 里这两项不参与 JSON 序列化。
type Done struct {
	Response           runner.AgentResponse `json:"response"`
	SessionMissing     bool                 `json:"session_missing,omitempty"`
	SessionUnconfirmed bool                 `json:"session_unconfirmed,omitempty"`
	// Unconsumed 是送进这一轮、但结束前 Agent 没读到的插话 ID（AgentResponse 里同名字段不参与序列化）。
	Unconsumed []string  `json:"unconsumed,omitempty"`
	Error      string    `json:"error,omitempty"`
	MaxTurns   *MaxTurns `json:"max_turns,omitempty"`
	// Usage 由推理服务器计量；调度服务转发结果时据此按用户记账。客户端发来的同名字段不被采信。
	Usage *TurnUsage `json:"usage,omitempty"`
	// Security 是推理服务器在这一轮里拦下或处理的可疑情况，调度服务记进风控记录。
	Security []SecurityEvent `json:"security,omitempty"`
}

// SecurityEvent 是一条风控记录：Kind 是类别，Detail 是给管理员看的说明，Count 是这一轮里发生的次数。
type SecurityEvent struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
	Count  int    `json:"count,omitempty"`
}

type MaxTurns struct {
	Reason     string `json:"reason"`
	Diagnostic string `json:"diagnostic,omitempty"`
}

// link 把一条连接拆成两个通道：turn 消息交给回调，exec 消息写进管道供执行器读取。
type link struct {
	reader  io.Reader
	closer  io.Closer
	encoder *json.Encoder
	writeMu sync.Mutex
	execIn  *io.PipeReader
	execOut *io.PipeWriter
	// filter 在发出前处理每条消息的内容（推理服务器用它遮掉服务器路径和服务端令牌）；为空时原样发出。
	filter func([]byte) []byte
}

func newLink(r io.Reader, w io.Writer, c io.Closer) *link {
	in, out := io.Pipe()
	return &link{reader: r, closer: c, encoder: json.NewEncoder(w), execIn: in, execOut: out}
}

func (l *link) send(channel, kind string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if l.filter != nil {
		data = l.filter(data)
	}
	l.writeMu.Lock()
	defer l.writeMu.Unlock()
	return l.encoder.Encode(envelope{Ch: channel, Type: kind, Data: data})
}

func (l *link) close() { _ = l.closer.Close(); _ = l.execOut.CloseWithError(io.EOF) }

// execWriter 把执行器写出的每条 JSON 消息包成 exec 通道的一条消息。
func (l *link) execWriter() io.Writer { return &execWriter{link: l} }

type execWriter struct {
	link    *link
	pending []byte
}

func (w *execWriter) Write(p []byte) (int, error) {
	w.pending = append(w.pending, p...)
	for {
		index := bytes.IndexByte(w.pending, '\n')
		if index < 0 {
			return len(p), nil
		}
		line := bytes.TrimSpace(w.pending[:index])
		w.pending = w.pending[index+1:]
		if len(line) == 0 {
			continue
		}
		if w.link.filter != nil {
			line = w.link.filter(line)
		}
		w.link.writeMu.Lock()
		err := w.link.encoder.Encode(envelope{Ch: chanExec, Data: append(json.RawMessage(nil), line...)})
		w.link.writeMu.Unlock()
		if err != nil {
			return 0, err
		}
	}
}

// run 读取连接直到断开：exec 消息送进管道，turn 消息交给 onTurn。
func (l *link) run(onTurn func(kind string, data json.RawMessage)) error {
	decoder := json.NewDecoder(l.reader)
	for {
		var message envelope
		if err := decoder.Decode(&message); err != nil {
			_ = l.execOut.CloseWithError(err)
			return err
		}
		switch message.Ch {
		case chanExec:
			if _, err := l.execOut.Write(append(append([]byte(nil), message.Data...), '\n')); err != nil {
				return err
			}
		case chanTurn:
			onTurn(message.Type, message.Data)
		}
	}
}

// Dial 发起连接升级，返回升级后的连接和读端（可能已缓冲了对端的首批数据）。
func Dial(ctx context.Context, base, path string, header http.Header) (net.Conn, *bufio.Reader, error) {
	target, err := url.Parse(strings.TrimSuffix(base, "/") + path)
	if err != nil || target.Host == "" || target.Scheme != "http" && target.Scheme != "https" {
		return nil, nil, fmt.Errorf("invalid service URL %q", base)
	}
	host := target.Host
	if target.Port() == "" {
		port := "80"
		if target.Scheme == "https" {
			port = "443"
		}
		host = net.JoinHostPort(target.Hostname(), port)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	var conn net.Conn
	if target.Scheme == "https" {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: &tls.Config{ServerName: target.Hostname()}}).DialContext(ctx, "tcp", host)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", host)
	}
	if err != nil {
		return nil, nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	for key, values := range header {
		request.Header[key] = values
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", Protocol)
	if err = request.Write(conn); err != nil {
		conn.Close()
		return nil, nil, err
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		response.Body.Close()
		conn.Close()
		return nil, nil, &UpstreamError{Status: response.StatusCode, Message: errorMessage(body)}
	}
	return conn, reader, nil
}

// UpstreamError 是对端拒绝升级时的状态和原因。
type UpstreamError struct {
	Status  int
	Message string
}

func (e *UpstreamError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("service answered %d", e.Status)
}

func errorMessage(body []byte) string {
	var parsed struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		switch value := parsed.Error.(type) {
		case string:
			return value
		case map[string]any:
			if message, ok := value["message"].(string); ok {
				return message
			}
		}
	}
	return strings.TrimSpace(string(body))
}

// accept 校验升级请求并接管连接，回复 101。
func accept(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.ReadWriter, error) {
	if r.Header.Get("Upgrade") != Protocol {
		writeError(w, http.StatusUpgradeRequired, "upgrade required")
		return nil, nil, errors.New("upgrade required")
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		writeError(w, http.StatusInternalServerError, "connection upgrade unsupported")
		return nil, nil, errors.New("hijack unsupported")
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	if _, err = buffered.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: " + Protocol + "\r\nConnection: Upgrade\r\n\r\n"); err == nil {
		err = buffered.Flush()
	}
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	return conn, buffered, nil
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func bearer(r *http.Request) string {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return strings.TrimSpace(token)
}
