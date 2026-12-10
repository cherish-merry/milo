package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type codexRPCMessage struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

// Codex 同一会话只允许一个进程写入，锁随进程退出释放。上一轮的进程还没退干净，或用户在 Codex 应用、
// 终端里打开着同一会话时，thread/resume 会报 already has an active writer。
const codexBusyRetries = 4

var codexBusyDelay = 750 * time.Millisecond

func codexThreadBusy(detail string) bool {
	return strings.Contains(detail, "already has an active writer")
}

// SessionBusyError 表示会话被另一个 Codex 进程占用，且没能分出新会话。错误文字直接给用户看，不带进程日志。
type SessionBusyError struct{}

func (e *SessionBusyError) Error() string {
	return "这段对话正被另一个 Codex 占用，暂时接不上。请关掉其他打开着它的 Codex 窗口，再发一次。"
}

// invokeCodexPermission uses Codex app-server's bidirectional JSON-RPC protocol.
// Approval answers are one-shot only; imagePaths 由调用方写在工作区外的临时目录。
func invokeCodexPermission(ctx context.Context, runner DuplexProcessRunner, binary, workspace, session, prompt, model, effort, outputSchema, permissionMode string, resume bool, imagePaths []string, observe func(AgentProgress), approve ProviderPermissionHandler, inbox *TurnInbox, ask ProviderQuestionHandler, update ProgressHandler, tools ...MiloTool) (AgentResponse, []byte, error) {
	if approve == nil {
		return AgentResponse{}, nil, errors.New("permission handler is required")
	}
	if outputSchema != "" {
		strict, err := codexStrictSchema(outputSchema)
		if err != nil {
			return AgentResponse{}, nil, err
		}
		outputSchema = strict
	}
	inputs := []any{map[string]any{"type": "text", "text": prompt}}
	for _, path := range imagePaths {
		inputs = append(inputs, map[string]any{"type": "localImage", "path": path})
	}

	response := AgentResponse{}
	processCtx, stopProcess := context.WithCancel(ctx)
	defer stopProcess()
	approvalPolicy, reviewer, sandbox := codexPermissionSettings(permissionMode)
	var mu sync.Mutex
	pending := map[string]context.CancelFunc{}
	// questionIDs 标出 pending 里哪些是提问，serverRequest/resolved 只撤回提问。
	questionIDs := map[string]bool{}
	var workers sync.WaitGroup
	initialized, threadReady, turnStarted := false, false, false
	// 续聊时会话可能正被另一个 Codex 进程占用（见 codexThreadBusy）：先重试 thread/resume，再改用 thread/fork。
	var threadParams map[string]any
	busyRetries, forking := 0, false
	// 进程包装层会把错误脱敏成纯文字，类型在这里另外留一份。
	var busyErr error
	requestID := func(raw json.RawMessage) string { return string(raw) }
	sendRequest := func(send func(any) error, id int, method string, params any) error {
		return send(map[string]any{"id": id, "method": method, "params": params})
	}
	// 追加消息经 turn/steer 送进正在执行的这一轮。请求 ID 从 steerBaseID 起编号，应答交给等待中的 steer；
	// Codex 把消息插进这一轮时会发出带 clientId 的 userMessage 条目，unread 里留下的就是这一轮没读到的。
	const steerBaseID = 100
	var steerMu sync.Mutex
	var sendInput func(any) error
	var turnID, steerScratch string
	steerID, steerOpen := steerBaseID, false
	// streamed 记下已经按增量（item/agentMessage/delta、item/reasoning/summaryTextDelta）发给界面的条目，
	// 条目完成时不再整段重发；lastStreamed 用于在同类的新一段前补空行，界面上仍分段显示。
	streamed, lastStreamed, lastStreamedKind := map[string]bool{}, "", ""
	steerReplies := map[string]chan error{}
	var unread []string
	finished := make(chan struct{})
	defer func() {
		inbox.Close()
		close(finished)
		if steerScratch != "" {
			_ = os.RemoveAll(steerScratch)
		}
	}()
	markRead := func(clientID string) bool {
		for i, id := range unread {
			if id == clientID {
				unread = append(unread[:i], unread[i+1:]...)
				return true
			}
		}
		return false
	}
	steer := func(input TurnInput) error {
		if err := validateReplayImages(input.Images); err != nil {
			return err
		}
		steerMu.Lock()
		if !steerOpen {
			steerMu.Unlock()
			return ErrTurnNotSteerable
		}
		items := []any{map[string]any{"type": "text", "text": input.Text}}
		for i, image := range input.Images {
			if steerScratch == "" {
				dir, err := os.MkdirTemp("", "milo-codex-steer-")
				if err != nil {
					steerMu.Unlock()
					return err
				}
				steerScratch = dir
			}
			data, _ := base64.StdEncoding.Strict().DecodeString(image.Data) // 已完整校验。
			extension := ".png"
			if image.MediaType == "image/jpeg" {
				extension = ".jpg"
			}
			path := filepath.Join(steerScratch, input.ID+"-"+strconv.Itoa(i+1)+extension)
			if err := os.WriteFile(path, data, 0600); err != nil {
				steerMu.Unlock()
				return err
			}
			items = append(items, map[string]any{"type": "localImage", "path": path})
		}
		steerID++
		id := strconv.Itoa(steerID)
		reply := make(chan error, 1)
		steerReplies[id] = reply
		unread = append(unread, input.ID)
		err := sendRequest(sendInput, steerID, "turn/steer", map[string]any{"threadId": response.SessionID, "expectedTurnId": turnID, "clientUserMessageId": input.ID, "input": items})
		steerMu.Unlock()
		if err == nil {
			select {
			case err = <-reply:
			case <-finished:
				err = ErrTurnNotSteerable
			case <-time.After(15 * time.Second):
				err = errors.New("codex did not answer the steer request")
			}
		}
		if err != nil {
			steerMu.Lock()
			delete(steerReplies, id)
			markRead(input.ID)
			steerMu.Unlock()
		}
		return err
	}
	receive := func(processCtx context.Context, send func(any) error, line []byte) error {
		if line == nil {
			steerMu.Lock()
			sendInput = send
			steerMu.Unlock()
			return sendRequest(send, 1, "initialize", map[string]any{"clientInfo": map[string]string{"name": "milo", "version": "1"}})
		}
		var message codexRPCMessage
		if err := json.Unmarshal(line, &message); err != nil {
			return fmt.Errorf("invalid codex app-server protocol: %w", err)
		}
		if len(message.ID) > 0 && message.Method == "" {
			steerMu.Lock()
			reply := steerReplies[requestID(message.ID)]
			delete(steerReplies, requestID(message.ID))
			steerMu.Unlock()
			if reply != nil {
				// 追加消息被拒（例如这一轮刚好结束）只影响这条消息，由调用方改为下一轮再发。
				if len(message.Error) > 0 && string(message.Error) != "null" {
					reply <- fmt.Errorf("codex turn/steer: %s", codexError(message.Error))
				} else {
					reply <- nil
				}
				return nil
			}
		}
		if len(message.Error) > 0 && string(message.Error) != "null" {
			detail := codexError(message.Error)
			if resume && !threadReady && requestID(message.ID) == "2" && (forking || codexThreadBusy(detail)) {
				if forking {
					busyErr = &SessionBusyError{}
					return busyErr
				}
				if busyRetries < codexBusyRetries {
					busyRetries++
					select {
					case <-processCtx.Done():
						return processCtx.Err()
					case <-time.After(codexBusyDelay):
					}
					return sendRequest(send, 2, "thread/resume", threadParams)
				}
				// 一直被占用：从已保存的历史分出一个新会话接着这一轮，不动占用它的进程。
				forking = true
				return sendRequest(send, 2, "thread/fork", threadParams)
			}
			return fmt.Errorf("codex app-server: %s", detail)
		}
		if len(message.ID) > 0 && message.Method == "" {
			switch requestID(message.ID) {
			case "1":
				if initialized {
					return errors.New("duplicate codex initialization response")
				}
				initialized = true
				if err := send(map[string]any{"method": "initialized"}); err != nil {
					return err
				}
				params := map[string]any{"cwd": workspace, "sandbox": sandbox, "approvalPolicy": approvalPolicy, "approvalsReviewer": reviewer}
				if roots := writableRoots(ctx); len(roots) > 0 && sandbox == "workspace-write" {
					params["config"] = map[string]any{"sandbox_workspace_write": map[string]any{"writable_roots": roots}}
				}
				if model != "" {
					params["model"] = model
				}
				if resume {
					params["threadId"] = session
					threadParams = params
					return sendRequest(send, 2, "thread/resume", params)
				}
				return sendRequest(send, 2, "thread/start", params)
			case "2":
				var value struct {
					Thread struct {
						ID string `json:"id"`
					} `json:"thread"`
				}
				if err := json.Unmarshal(message.Result, &value); err != nil || value.Thread.ID == "" {
					return errors.New("codex app-server did not identify its thread")
				}
				if resume && (value.Thread.ID == session) == forking {
					return errors.New("codex returned unexpected session")
				}
				if forking {
					response.ForkedFrom = session
				}
				response.SessionID, threadReady = value.Thread.ID, true
				if observe != nil {
					observe(AgentProgress{Kind: "session", SessionID: value.Thread.ID, Summary: "Codex session started"})
				}
				params := map[string]any{"threadId": value.Thread.ID, "input": inputs, "approvalPolicy": approvalPolicy, "approvalsReviewer": reviewer}
				// 思考强度按轮次生效，优先于 Codex 配置里的 model_reasoning_effort。
				if effort != "" {
					params["effort"] = effort
				}
				if outputSchema != "" {
					var schema any
					if err := json.Unmarshal([]byte(outputSchema), &schema); err != nil {
						return err
					}
					params["outputSchema"] = schema
				}
				return sendRequest(send, 3, "turn/start", params)
			case "3":
				if !threadReady {
					return errors.New("codex turn started before thread")
				}
				turnStarted = true
				var value struct {
					Turn struct {
						ID string `json:"id"`
					} `json:"turn"`
				}
				if json.Unmarshal(message.Result, &value) == nil && value.Turn.ID != "" {
					steerMu.Lock()
					turnID, steerOpen = value.Turn.ID, true
					steerMu.Unlock()
					inbox.Open(steer)
				}
			}
			return nil
		}

		if message.Method == "item/commandExecution/requestApproval" || message.Method == "item/fileChange/requestApproval" || message.Method == "item/permissions/requestApproval" {
			if !turnStarted || len(message.ID) == 0 {
				return errors.New("unexpected codex approval request")
			}
			var params struct {
				ItemID, ApprovalID, Reason, Command string
				Permissions                         json.RawMessage `json:"permissions"`
				ThreadID                            string          `json:"threadId"`
			}
			if err := json.Unmarshal(message.Params, &params); err != nil || params.ItemID == "" || params.ThreadID != response.SessionID {
				return errors.New("incomplete codex approval request")
			}
			id := requestID(message.ID)
			tool := "File change"
			input := message.Params
			if message.Method == "item/commandExecution/requestApproval" {
				tool = "Shell command"
			}
			if message.Method == "item/permissions/requestApproval" {
				tool = "Additional permissions"
			}
			permissionCtx, cancel := context.WithCancel(processCtx)
			mu.Lock()
			if pending[id] != nil {
				mu.Unlock()
				cancel()
				return errors.New("duplicate codex approval request")
			}
			pending[id] = cancel
			mu.Unlock()
			workers.Add(1)
			go func(method string, rpcID json.RawMessage) {
				defer workers.Done()
				defer cancel()
				decisionValue, err := approve(permissionCtx, ProviderPermissionRequest{RequestID: id, SessionID: response.SessionID, ToolUseID: params.ItemID, Tool: tool, Input: append(json.RawMessage(nil), input...), Reason: params.Reason})
				mu.Lock()
				delete(pending, id)
				mu.Unlock()
				if permissionCtx.Err() != nil {
					return
				}
				result := map[string]any{"decision": "decline"}
				if method == "item/permissions/requestApproval" {
					result = map[string]any{"permissions": map[string]any{}, "scope": "turn"}
					if decisionValue != PermissionDeny && err == nil {
						var raw map[string]any
						_ = json.Unmarshal(params.Permissions, &raw)
						result["permissions"] = raw
					}
				} else if err == nil && decisionValue == PermissionAllowOnce {
					// 只接受这一次；不回 acceptForSession/acceptWithExecpolicyAmendment，避免写入会话或长期规则。
					result["decision"] = "accept"
				}
				if err := send(map[string]any{"id": json.RawMessage(rpcID), "result": result}); err != nil {
					return
				}
			}(message.Method, append(json.RawMessage(nil), message.ID...))
			return nil
		}
		if message.Method == "item/tool/requestUserInput" && ask != nil {
			// 运行器自带的提问：和审批一样异步等用户回答；参数不完整时按没有提问处理回空答案。
			itemID, threadID, items, parseErr := parseCodexQuestions(message.Params)
			if !turnStarted || parseErr != nil || threadID != response.SessionID {
				return send(codexServerRequestReply(message.ID, message.Method))
			}
			id := requestID(message.ID)
			questionCtx, cancel := context.WithCancel(processCtx)
			mu.Lock()
			if pending[id] != nil {
				mu.Unlock()
				cancel()
				return errors.New("duplicate codex user input request")
			}
			pending[id] = cancel
			questionIDs[id] = true
			mu.Unlock()
			workers.Add(1)
			go func(rpcID json.RawMessage) {
				defer workers.Done()
				defer cancel()
				answer, err := ask(questionCtx, ProviderQuestion{RequestID: id, SessionID: threadID, ToolUseID: itemID, Questions: items})
				mu.Lock()
				delete(pending, id)
				delete(questionIDs, id)
				mu.Unlock()
				// 提问已被撤回、进程已退出或这一轮已结束：迟到的回答直接丢弃。
				if questionCtx.Err() != nil {
					return
				}
				_ = send(map[string]any{"id": rpcID, "result": codexQuestionResult(items, answer, err)})
			}(append(json.RawMessage(nil), message.ID...))
			return nil
		}
		if message.Method == "serverRequest/resolved" {
			// Codex 自己了结了提问（例如非阻塞提问超时自动作答、这一轮被中断）：撤回问题卡。
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			if json.Unmarshal(message.Params, &p) == nil {
				id := requestID(p.RequestID)
				mu.Lock()
				if questionIDs[id] {
					if cancel := pending[id]; cancel != nil {
						cancel()
					}
					delete(pending, id)
					delete(questionIDs, id)
				}
				mu.Unlock()
			}
			return nil
		}
		if len(message.ID) > 0 && message.Method != "" {
			// 其余服务端请求必须立即应答，否则 app-server 会一直等到整轮超时。
			return send(codexServerRequestReply(message.ID, message.Method))
		}
		if (message.Method == "item/agentMessage/delta" || message.Method == "item/reasoning/summaryTextDelta") && observe != nil {
			// 正文和推理摘要逐段流式交给界面；整段仍在 item/completed 里作为本轮结果。
			var p struct {
				ItemID string `json:"itemId"`
				Delta  string `json:"delta"`
			}
			if json.Unmarshal(message.Params, &p) == nil && p.Delta != "" {
				kind := "text_delta"
				if message.Method != "item/agentMessage/delta" {
					kind = "thinking_delta"
				}
				text := p.Delta
				if !streamed[p.ItemID] && lastStreamed != "" && lastStreamedKind == kind {
					text = "\n\n" + text
				}
				streamed[p.ItemID], lastStreamed, lastStreamedKind = true, p.ItemID, kind
				observe(AgentProgress{Kind: kind, SessionID: response.SessionID, Summary: text})
			}
			return nil
		}
		if message.Method == "turn/plan/updated" && observe != nil {
			// Codex 的计划（update_plan）：整份清单，变成待办进度（见 todos.go）。
			if progress, ok := codexPlanProgress(response.SessionID, message.Params); ok {
				observe(progress)
			}
			return nil
		}
		if message.Method == "thread/tokenUsage/updated" && observe != nil {
			var p struct {
				TokenUsage struct {
					Last struct {
						InputTokens  int `json:"inputTokens"`
						OutputTokens int `json:"outputTokens"`
					} `json:"last"`
					ModelContextWindow int `json:"modelContextWindow"`
				} `json:"tokenUsage"`
			}
			// last 是最近一次模型调用：输入（已含缓存）加输出，就是这次调用之后的上下文大小。
			if json.Unmarshal(message.Params, &p) == nil && p.TokenUsage.Last.InputTokens > 0 {
				observe(AgentProgress{Kind: "context", ContextUsed: p.TokenUsage.Last.InputTokens + p.TokenUsage.Last.OutputTokens, ContextWindow: p.TokenUsage.ModelContextWindow})
			}
		}
		if message.Method == "item/started" || message.Method == "item/completed" {
			var p struct {
				Item struct {
					Type     string
					ClientID string `json:"clientId"`
				} `json:"item"`
			}
			if json.Unmarshal(message.Params, &p) == nil && p.Item.Type == "userMessage" && p.Item.ClientID != "" {
				steerMu.Lock()
				read := markRead(p.Item.ClientID)
				steerMu.Unlock()
				if read {
					inbox.Read(p.Item.ClientID)
				}
			}
		}
		if message.Method == "item/completed" {
			var p struct {
				Item struct {
					Type, ID, Text, Command, Status, AggregatedOutput string
					Server, Tool                                      string
					ExitCode                                          *int `json:"exitCode"`
					Changes, Result, Error                            json.RawMessage
				} `json:"item"`
			}
			if json.Unmarshal(message.Params, &p) == nil {
				types := map[string]string{"agentMessage": "agent_message", "commandExecution": "command_execution", "fileChange": "file_change", "mcpToolCall": "mcp_tool_call", "webSearch": "web_search"}
				e := codexEvent{Type: "item.completed", ThreadID: response.SessionID}
				e.Item.Type, e.Item.ID, e.Item.Text, e.Item.Command, e.Item.Status, e.Item.Output, e.Item.ExitCode, e.Item.Changes, e.Item.Result, e.Item.Error = types[p.Item.Type], p.Item.ID, p.Item.Text, p.Item.Command, p.Item.Status, p.Item.AggregatedOutput, p.Item.ExitCode, p.Item.Changes, p.Item.Result, p.Item.Error
				e.Item.Server, e.Item.Tool = p.Item.Server, p.Item.Tool
				if e.Item.Type == "agent_message" {
					response.Result = e.Item.Text
				}
				if (e.Item.Type == "agent_message" || e.Item.Type == "reasoning") && streamed[e.Item.ID] {
					// 已经逐段流式发过，不再整段重发。
					delete(streamed, e.Item.ID)
				} else {
					if e.Item.Type != "agent_message" && e.Item.Type != "reasoning" && e.Item.Type != "" {
						lastStreamed, lastStreamedKind = "", ""
					}
					emitCodexProgress(e, observe)
				}
			}
		}
		if message.Method == "turn/completed" {
			var p struct {
				Turn struct {
					Status string
					Error  json.RawMessage
				} `json:"turn"`
			}
			if err := json.Unmarshal(message.Params, &p); err != nil || p.Turn.Status == "" {
				return errors.New("codex app-server returned an incomplete turn completion event")
			}
			steerMu.Lock()
			steerOpen = false
			steerMu.Unlock()
			inbox.Close()
			mu.Lock()
			for _, cancel := range pending {
				cancel()
			}
			mu.Unlock()
			if p.Turn.Status != "completed" {
				detail := codexError(p.Turn.Error)
				if detail == "" {
					detail = p.Turn.Status
				}
				if name := codexMissingVariable(detail); name != "" {
					return &MissingEnvironmentError{Name: name}
				}
				return fmt.Errorf("codex turn %s: %s", p.Turn.Status, detail)
			}
			return errClaudeTurnComplete
		}
		return nil
	}
	// Milo 任务用 Milo 自己的共享记忆：Codex 自带的记忆既不读也不生成。
	// 角色没勾的技能也在这里关掉（同样要放在 app-server 之前）。
	skillsOff := codexSkillsOffArgs(skillsOffFrom(ctx))
	args := append(append(codexNativeMemoryOff(), skillsOff...), "app-server", "--stdio")
	if ask != nil || update != nil || len(tools) > 0 {
		// 除了 Codex 自带的 requestUserInput（只在部分协作模式下可用），再接入 Milo 的 AskUser 工具，平时也能提问；
		// 同一个服务里还有更新进度的 UpdateProgress。
		server, err := startMiloToolServer(processCtx, session, ask, update, tools...)
		if err != nil {
			return response, nil, err
		}
		defer server.Close()
		// -c 必须放在 app-server 之前：子命令自己带 -c 时，Codex 会丢掉子命令前的全部 -c（包括 developer_instructions 和自定义连接）。
		args = append(append(append(codexNativeMemoryOff(), skillsOff...), codexAskToolArgs(server.URL)...), "app-server", "--stdio")
	}
	stderr, err := runner.RunDuplex(processCtx, binary, args, workspace, receive)
	mu.Lock()
	for _, cancel := range pending {
		cancel()
	}
	mu.Unlock()
	workers.Wait()
	steerMu.Lock()
	steerOpen = false
	response.Unconsumed = append([]string(nil), unread...)
	steerMu.Unlock()
	if busyErr != nil {
		return response, stderr, busyErr
	}
	if err != nil {
		return response, stderr, err
	}
	if response.SessionID == "" || response.Result == "" {
		return response, stderr, errors.New("codex app-server ended without a completed turn and final message")
	}
	if json.Valid([]byte(response.Result)) {
		response.StructuredOutput = json.RawMessage(response.Result)
	}
	return response, stderr, nil
}

// codexServerRequestReply 应答 Milo 不承接的服务端请求：能以拒绝/取消表达的返回协议内结果，
// 旧版审批一律明确拒绝，其余返回 method not found。不代用户回答问题、不提供凭据。
func codexServerRequestReply(id json.RawMessage, method string) map[string]any {
	result := func(value any) map[string]any { return map[string]any{"id": id, "result": value} }
	switch method {
	case "applyPatchApproval", "execCommandApproval":
		return result(map[string]any{"decision": map[string]any{"denied": map[string]string{"rejection": "Milo does not answer legacy approval requests; use the current approval flow"}}})
	case "mcpServer/elicitation/request":
		return result(map[string]any{"action": "cancel"})
	case "item/tool/requestUserInput":
		return result(map[string]any{"answers": map[string]any{}})
	case "item/tool/call":
		return result(map[string]any{"success": false, "contentItems": []any{map[string]string{"type": "inputText", "text": "Milo did not register this tool"}}})
	case "currentTime/read":
		return result(map[string]any{"currentTimeAt": time.Now().Unix()})
	}
	return map[string]any{"id": id, "error": map[string]any{"code": -32601, "message": "method not supported by Milo: " + method}}
}

func codexPermissionSettings(mode string) (approvalPolicy, reviewer, sandbox string) {
	switch mode {
	case "ask":
		return "untrusted", "user", "workspace-write"
	case "full":
		return "never", "user", "danger-full-access"
	default:
		// “帮我批准” delegates risk assessment to Codex. Low-risk escalations can
		// proceed without interrupting the user; uncertain or risky actions remain
		// blocked by the runtime instead of being silently granted by Milo.
		return "on-request", "auto_review", "workspace-write"
	}
}

// codexNativeMemoryOff 是关掉 Codex 自带记忆的 -c 参数（必须放在子命令之前）。
func codexNativeMemoryOff() []string {
	return []string{"-c", "memories.use_memories=false", "-c", "memories.generate_memories=false"}
}

type writableRootsKey struct{}

// withWritableRoots 带上工作目录之外也要可写的目录（任务文件目录），Codex 审批通道建线程时放进沙箱配置。
func withWritableRoots(ctx context.Context, roots []string) context.Context {
	if len(roots) == 0 {
		return ctx
	}
	return context.WithValue(ctx, writableRootsKey{}, append([]string(nil), roots...))
}

func writableRoots(ctx context.Context) []string {
	roots, _ := ctx.Value(writableRootsKey{}).([]string)
	return roots
}
