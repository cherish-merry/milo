package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ask_tool.go 给没有自带提问通道的运行器（Codex、DeepSeek、Grok）提供 Milo 的提问工具 AskUser：
// 每轮在本机回环地址上开一个只有这一个工具的最小 MCP 服务（Streamable HTTP，每个 POST 一个 JSON-RPC 请求、直接回 JSON），
// 运行器调用时阻塞等待用户在问题卡上回答，答案交给同一个 ProviderQuestionHandler。
// 输入和 Claude Code 的 AskUserQuestion 一致，每道题都可以自由回答。这一轮结束时关闭服务，未回答的提问随之撤回。

// AskUserToolName 是 Milo 提问工具的名字；MCP 服务名是 askToolServerName，Codex 里的全名为 mcp__milo__AskUser。
const AskUserToolName = "AskUser"

const askToolServerName = "milo"

// askToolTimeoutSeconds 是告诉运行器的工具调用超时：等用户回答可能要很久，这一轮结束时 Milo 自己撤回。
const askToolTimeoutSeconds = 86400

var askUserToolDefinition = map[string]any{
	"name": AskUserToolName,
	"description": "Ask the user 1-4 multiple-choice questions and wait for the answers. Use it only when the direction is genuinely ambiguous and the answer would materially change the result; " +
		"do not ask what you can decide yourself. Give 2-4 distinct options per question and put the recommended option first (say so in its description). " +
		"The user can always type their own answer instead of picking an option. Returns one line per question with the user's answer. " +
		"This is the only way to ask the user to choose or to provide information: whenever you need their answer (including when they ask you to ask them questions or to discuss options), call this tool. " +
		"Never end your turn with numbered options, a question list, or 'reply 1, 2 or 3' in your reply text.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"questions"},
		"properties": map[string]any{
			"questions": map[string]any{
				"type": "array", "minItems": 1, "maxItems": 4,
				"description": "Questions to ask the user (1-4 questions)",
				"items": map[string]any{
					"type":     "object",
					"required": []string{"question", "header", "options", "multiSelect"},
					"properties": map[string]any{
						"question": map[string]any{"type": "string", "description": "The complete question, ending with a question mark."},
						"header":   map[string]any{"type": "string", "description": "Very short label shown as a chip (max 12 chars)."},
						"options": map[string]any{
							"type": "array", "minItems": 2, "maxItems": 4,
							"description": "2-4 distinct choices; no 'Other' option, a free-text answer is always available.",
							"items": map[string]any{
								"type":     "object",
								"required": []string{"label", "description"},
								"properties": map[string]any{
									"label":       map[string]any{"type": "string", "description": "Concise choice text (1-5 words)."},
									"description": map[string]any{"type": "string", "description": "What this choice means or its trade-offs."},
								},
							},
						},
						"multiSelect": map[string]any{"type": "boolean", "description": "Allow selecting more than one option."},
					},
				},
			},
		},
	},
	"annotations": map[string]any{"title": "Ask the user", "readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
}

// askToolServer 是一轮的 AskUser MCP 服务；URL 带这一轮专用的随机路径，只在回环地址上监听。
type askToolServer struct {
	URL      string
	session  string
	ask      ProviderQuestionHandler
	progress ProgressHandler
	extra    []MiloTool
	ctx      context.Context
	cancel   context.CancelFunc
	server   *http.Server
	seq      atomic.Int64
	once     sync.Once
}

// startAskToolServer 开启这一轮的 AskUser 服务；ctx 结束或调用 Close 时撤回所有未回答的提问。
func startAskToolServer(ctx context.Context, session string, ask ProviderQuestionHandler) (*askToolServer, error) {
	return startMiloToolServer(ctx, session, ask, nil)
}

// startMiloToolServer 开启这一轮 Milo 自带工具的服务：有提问处理时带 AskUser，有进度处理时带 UpdateProgress，至少要有一个。
func startMiloToolServer(ctx context.Context, session string, ask ProviderQuestionHandler, progress ProgressHandler, extra ...MiloTool) (*askToolServer, error) {
	if ask == nil && progress == nil && len(extra) == 0 {
		return nil, errors.New("question, progress or extra tool handler is required")
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &askToolServer{session: session, ask: ask, progress: progress, extra: extra}
	s.ctx, s.cancel = context.WithCancel(ctx)
	token := hex.EncodeToString(raw)
	mux := http.NewServeMux()
	mux.Handle("/mcp/"+token, s)
	s.server = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	s.URL = "http://" + listener.Addr().String() + "/mcp/" + token
	go func() { _ = s.server.Serve(listener) }()
	go func() {
		<-s.ctx.Done()
		s.Close()
	}()
	return s, nil
}

// Close 撤回未回答的提问并关闭服务；可以重复调用。
func (s *askToolServer) Close() {
	s.once.Do(func() {
		s.cancel()
		_ = s.server.Close()
	})
}

func (s *askToolServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var request struct {
		ID     json.RawMessage `json:"id,omitempty"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params,omitempty"`
	}
	if json.Unmarshal(body, &request) != nil {
		writeAskRPC(w, json.RawMessage("null"), nil, &askRPCError{Code: -32700, Message: "parse error"})
		return
	}
	if len(request.ID) == 0 {
		// 通知不需要回复。
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch request.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(request.Params, &params)
		version := params.ProtocolVersion
		if version == "" {
			version = "2025-06-18"
		}
		writeAskRPC(w, request.ID, map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]string{"name": askToolServerName, "version": "1"},
		}, nil)
	case "ping":
		writeAskRPC(w, request.ID, map[string]any{}, nil)
	case "tools/list":
		tools := []any{}
		if s.ask != nil {
			tools = append(tools, askUserToolDefinition)
		}
		if s.progress != nil {
			tools = append(tools, updateProgressToolDefinition)
		}
		for _, tool := range s.extra {
			tools = append(tools, tool.Definition)
		}
		writeAskRPC(w, request.ID, map[string]any{"tools": tools}, nil)
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(request.Params, &params) != nil {
			writeAskRPC(w, request.ID, nil, &askRPCError{Code: -32602, Message: "invalid params"})
			return
		}
		if params.Name == UpdateProgressToolName && s.progress != nil {
			text, err := s.progress(r.Context(), params.Arguments)
			if err != nil {
				writeAskRPC(w, request.ID, askToolResult("进度没有更新："+err.Error(), true), nil)
				return
			}
			writeAskRPC(w, request.ID, askToolResult(text, false), nil)
			return
		}
		for _, tool := range s.extra {
			if tool.Name() == params.Name && tool.Handle != nil {
				text, err := tool.Handle(r.Context(), params.Arguments)
				if err != nil {
					writeAskRPC(w, request.ID, askToolResult(params.Name+" 没有完成："+err.Error(), true), nil)
					return
				}
				writeAskRPC(w, request.ID, askToolResult(text, false), nil)
				return
			}
		}
		if params.Name != AskUserToolName || s.ask == nil {
			writeAskRPC(w, request.ID, askToolResult("unknown tool: "+params.Name, true), nil)
			return
		}
		text, failed := s.call(r.Context(), string(request.ID), params.Arguments)
		writeAskRPC(w, request.ID, askToolResult(text, failed), nil)
	default:
		writeAskRPC(w, request.ID, nil, &askRPCError{Code: -32601, Message: "method not found: " + request.Method})
	}
}

// call 把一次 AskUser 调用交给提问处理并等用户回答；连接断开、这一轮结束都会撤回提问。
func (s *askToolServer) call(requestCtx context.Context, callID string, arguments json.RawMessage) (string, bool) {
	items, err := parseClaudeQuestions(arguments)
	if err == nil && len(items) > 4 {
		err = errors.New("ask at most 4 questions at a time")
	}
	if err != nil {
		return "Invalid AskUser input: " + err.Error(), true
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	stop := context.AfterFunc(requestCtx, cancel)
	defer stop()
	question := ProviderQuestion{RequestID: fmt.Sprintf("askuser-%d", s.seq.Add(1)), SessionID: s.session, ToolUseID: callID, Questions: items}
	answer, err := s.ask(ctx, question)
	if ctx.Err() != nil {
		return "这个问题已撤回（这一轮已结束），没有得到用户的回答。", true
	}
	return askToolAnswerText(items, answer, err), false
}

// askToolAnswerText 是 AskUser 的结果：每题一行「题目」：答案（多选用 ", " 连接）；没有回答时说明怎么继续。
func askToolAnswerText(items []QuestionItem, answer QuestionAnswer, err error) string {
	if !answered(items, answer, err) {
		return questionUnansweredMessage
	}
	lines := make([]string, 0, len(items))
	for _, item := range items {
		value := "（未回答）"
		if values := answerValues(item, answer.Answers[item.ID]); len(values) > 0 {
			value = strings.Join(values, ", ")
		}
		lines = append(lines, "「"+item.Question+"」："+value)
	}
	return "用户的回答：\n" + strings.Join(lines, "\n")
}

type askRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func askToolResult(text string, failed bool) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": failed}
}

func writeAskRPC(w http.ResponseWriter, id json.RawMessage, result any, rpcErr *askRPCError) {
	response := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		response["error"] = rpcErr
	} else {
		response["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// codexAskToolArgs 是给 codex app-server 的 -c 参数：接入这一轮的 AskUser 服务，调用不再要求审批，超时放宽到由 Milo 撤回。
// 同时在默认模式下打开 Codex 自带的 request_user_input：它总在工具列表里，不打开时调用只会得到
// 「unavailable in Default mode」，模型随后改在回复里列选项；打开后由 item/tool/requestUserInput 交给 Milo。
func codexAskToolArgs(url string) []string {
	prefix := "mcp_servers." + askToolServerName + "."
	return []string{
		"-c", "features.default_mode_request_user_input=true",
		"-c", prefix + "url=" + tomlString(url),
		"-c", fmt.Sprintf("%stool_timeout_sec=%d", prefix, askToolTimeoutSeconds),
		"-c", prefix + "startup_timeout_sec=15",
		"-c", prefix + `default_tools_approval_mode="approve"`,
	}
}

// acpAskToolServers 是 ACP session/new、session/resume 的 mcpServers：运行器支持 HTTP MCP 时接入这一轮的 AskUser 服务。
func acpAskToolServers(url string) []any {
	if url == "" {
		return []any{}
	}
	return []any{map[string]any{"type": "http", "name": askToolServerName, "url": url, "headers": []any{}}}
}

// mcpServers 是这一轮 session/new、session/resume 带上的 MCP 服务：只有 AskUser，运行器不支持 HTTP MCP 时为空。
func (t *acpTurn) mcpServers() []any {
	if !t.askHTTP {
		return []any{}
	}
	return acpAskToolServers(t.askURL)
}
