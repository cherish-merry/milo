package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// 一次调用只发送一个用户回合；result 后关闭输入，让 CLI 正常退出。
var errClaudeTurnComplete = errors.New("claude turn complete")

const claudeExitGrace = 5 * time.Second

// 主 Agent 结束一轮但还有后台子 Agent 在跑时，继续等它们完成并唤醒主 Agent；
// 最长等 subagentWaitLimit。子 Agent 都已结束、只差主 Agent 读取结果时，
// 若 subagentHandoffGrace 内没有任何输出，说明 CLI 不会再唤醒，直接收尾。
const (
	subagentWaitLimit    = 30 * time.Minute
	subagentHandoffGrace = time.Minute
)

// DuplexProcessRunner 保持 stdin 开放，并允许协议事件异步响应原进程。
type DuplexProcessRunner interface {
	RunDuplex(context.Context, string, []string, string, func(context.Context, func(any) error, []byte) error) ([]byte, error)
}

func (OSProcessRunner) RunDuplex(ctx context.Context, name string, args []string, dir string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	if acpReuseRequested(ctx) {
		// ACP 运行器（grok、dsh）的一轮：进程留在池里给下一轮复用（见 acp_pool.go）。
		return runPooledDuplex(ctx, name, args, dir, receive)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := cancellableCommand(ctx, name, args...)
	cmd.Dir = dir
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr byteBuffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	var writeMu sync.Mutex
	send := func(message any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		return json.NewEncoder(stdin).Encode(message)
	}
	var protocolErr error
	var exitTimer *time.Timer
	defer func() {
		if exitTimer != nil {
			exitTimer.Stop()
		}
	}()
	completed := false
	if err = receive(ctx, send, nil); err != nil {
		protocolErr = err
		cancel()
	}
	readErr := readStreamLines(stdout, func(line []byte) {
		if protocolErr != nil || completed {
			return
		}
		if err := receive(ctx, send, line); errors.Is(err, errClaudeTurnComplete) {
			completed = true
			writeMu.Lock()
			protocolErr = stdin.Close()
			writeMu.Unlock()
			// 仅终态后限制退出时间；执行及等待审批期间不设此超时。
			exitTimer = time.AfterFunc(claudeExitGrace, cancel)
		} else if err != nil {
			protocolErr = err
			cancel()
		}
	})
	if readErr != nil {
		// 停止读取后结束进程组，避免其阻塞在写 stdout 上使 Wait 永不返回。
		cancel()
	}
	// 进程退出即撤销所有尚未返回的审批，绝不让其落入下一次执行。
	waitErr := cmd.Wait()
	cancel()
	// 终态结果已完整收到时，进程退出码或宽限期到点被结束都不改变本轮结果，避免已完成的回合被记为失败并重发。
	if completed && protocolErr == nil {
		return stderr.bytes(), nil
	}
	// 协议出错时是 Milo 自己结束了进程，退出信号（signal: killed）只是结果，不再报告。
	if protocolErr != nil {
		waitErr = nil
	}
	return stderr.bytes(), errors.Join(protocolErr, readErr, waitErr)
}

// ProviderPermissionRequest 只能由真实 control_request 产生，Input 不可由界面改写。
type ProviderPermissionRequest struct {
	RequestID string
	SessionID string
	ToolUseID string
	Tool      string
	Input     json.RawMessage
	Reason    string
}

type PermissionDecision string

const (
	PermissionDeny      PermissionDecision = "deny"
	PermissionAllowOnce PermissionDecision = "allow_once"
)

type ProviderPermissionHandler func(context.Context, ProviderPermissionRequest) (PermissionDecision, error)

// invokeClaudePermission 使用官方 Agent SDK 的 control_request/control_response 协议。
// 不应用 permission_suggestions，也不写入任何持久权限规则。
func invokeClaudePermission(ctx context.Context, runner DuplexProcessRunner, binary string, args []string, workspace, session, prompt, permissionMode string, images []ChatImage, observe func(AgentProgress), approve ProviderPermissionHandler, inbox *TurnInbox, ask ProviderQuestionHandler) (AgentResponse, []byte, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	if approve == nil {
		return AgentResponse{}, nil, errors.New("permission handler is required")
	}
	if err := validateReplayImages(images); err != nil {
		return AgentResponse{}, nil, err
	}
	args = append([]string(nil), args...)
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--permission-mode" {
			if permissionMode == "full" {
				return AgentResponse{}, nil, errors.New("full access is not supported by the Claude Code runtime")
			}
			if permissionMode == "ask" {
				args[i+1] = "default"
			} else {
				args[i+1] = "auto"
			}
		}
		if args[i] == "--permission-prompts" {
			args[i+1] = "host"
		}
	}
	// 回显用户消息：CLI 读到一条输入时把它原样输出，Milo 据此知道追加的消息是否已被读到。
	args = append(args, "--input-format", "stream-json", "--replay-user-messages", "--permission-prompt-tool", "stdio")
	userMessage := func(text string, images []ChatImage) (map[string]any, error) {
		blocks := make([]any, 0, len(images)+1)
		for _, image := range images {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": image.MediaType, "data": image.Data}})
		}
		blocks = append(blocks, map[string]string{"type": "text", "text": text})
		message := map[string]any{"type": "user", "session_id": session, "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": blocks}}
		if encoded, err := json.Marshal(message); err != nil {
			return nil, err
		} else if len(encoded) > MaxChatRequestBytes {
			return nil, errors.New("conversation input exceeds 9 MiB")
		}
		return message, nil
	}
	user, err := userMessage(prompt, images)
	if err != nil {
		return AgentResponse{}, nil, err
	}
	// 追加消息：sent 是写给 CLI 的用户消息数（含开头这条），replayed 是 CLI 回显、即已经读到的条数，
	// unread 是还没读到的追加消息。CLI 在下一次工具调用后读到追加消息；如果这一轮已经给出结果才读到，
	// 它会接着处理并再给一个结果，所以全部读到之后的那个结果才算这一轮结束。
	var steerMu sync.Mutex
	var sendInput func(any) error
	sent, replayed, closed := 0, 0, false
	var unread []string
	defer inbox.Close()
	steer := func(input TurnInput) error {
		if err := validateReplayImages(input.Images); err != nil {
			return err
		}
		message, err := userMessage(input.Text, input.Images)
		if err != nil {
			return err
		}
		steerMu.Lock()
		defer steerMu.Unlock()
		if closed || sendInput == nil {
			return ErrTurnNotSteerable
		}
		if err = sendInput(message); err != nil {
			return err
		}
		sent++
		unread = append(unread, input.ID)
		return nil
	}
	decoder := newClaudeStreamDecoder(observe)
	var mu sync.Mutex
	pending := map[string]context.CancelFunc{}
	seen := map[string]bool{}
	var workers sync.WaitGroup
	initialized := false
	const initializeID = "milo-initialize"
	// 等待子 Agent 的计时器在独立 goroutine 触发，只通过 forced 和 stop 结束进程。
	var forced atomic.Bool
	var waitDeadline time.Time
	var handoff *time.Timer
	finishWaiting := func() {
		forced.Store(true)
		stop()
	}
	defer func() {
		if handoff != nil {
			handoff.Stop()
		}
	}()
	receive := func(processCtx context.Context, send func(any) error, line []byte) error {
		if line != nil && handoff != nil {
			// 有新输出说明主 Agent 已被唤醒或子 Agent 仍在推进。
			handoff.Stop()
			handoff = nil
		}
		if line == nil {
			steerMu.Lock()
			sendInput = send
			steerMu.Unlock()
			return send(map[string]any{"type": "control_request", "request_id": initializeID, "request": map[string]any{"subtype": "initialize", "hooks": map[string]any{}}})
		}
		var message struct {
			Type      string `json:"type"`
			IsReplay  bool   `json:"isReplay"`
			RequestID string `json:"request_id"`
			Request   struct {
				Subtype   string          `json:"subtype"`
				Tool      string          `json:"tool_name"`
				Input     json.RawMessage `json:"input"`
				ToolUseID string          `json:"tool_use_id"`
				Reason    string          `json:"decision_reason"`
			} `json:"request"`
			Response struct {
				Subtype   string `json:"subtype"`
				RequestID string `json:"request_id"`
				Error     string `json:"error"`
			} `json:"response"`
		}
		if err := json.Unmarshal(line, &message); err != nil {
			return fmt.Errorf("invalid provider protocol: %w", err)
		}
		switch message.Type {
		case "control_response":
			if message.Response.RequestID != initializeID || initialized {
				// Milo 只主动发 initialize；CLI 额外回的 control_response（如对权限/提问回答的确认）
				// 不影响本轮，记录原文便于排查，跳过而不是中断流。
				raw := string(line)
				if len(raw) > 2000 {
					raw = raw[:2000] + "...(truncated)"
				}
				log.Printf("claude: ignoring unexpected control_response: %s", raw)
				return nil
			}
			if message.Response.Subtype != "success" {
				return errors.New("provider initialization rejected")
			}
			initialized = true
			steerMu.Lock()
			err := send(user)
			if err == nil {
				sent = 1
			}
			steerMu.Unlock()
			if err == nil {
				inbox.Open(steer)
			}
			return err
		case "user":
			if !message.IsReplay {
				decoder.consume(line)
				return nil
			}
			steerMu.Lock()
			replayed++
			read := ""
			if replayed > 1 && len(unread) > 0 {
				read, unread = unread[0], unread[1:]
			}
			steerMu.Unlock()
			if read != "" {
				inbox.Read(read)
			}
			return nil
		case "control_cancel_request":
			mu.Lock()
			if cancel := pending[message.RequestID]; cancel != nil {
				cancel()
				delete(pending, message.RequestID)
			}
			mu.Unlock()
			return nil
		case "control_request":
			if !initialized || message.RequestID == "" || message.Request.Subtype != "can_use_tool" || message.Request.Tool == "" || message.Request.ToolUseID == "" || !json.Valid(message.Request.Input) {
				return errors.New("unsupported or incomplete provider control request")
			}
			mu.Lock()
			if seen[message.RequestID] {
				mu.Unlock()
				return errors.New("duplicate provider permission request")
			}
			seen[message.RequestID] = true
			permissionCtx, cancel := context.WithCancel(processCtx)
			pending[message.RequestID] = cancel
			mu.Unlock()
			if ask != nil && message.Request.Tool == claudeAskUserQuestionTool {
				// 运行器自带的提问：交给问题卡，不当作审批。回答作为工具输入的 answers 放行，跳过则拒绝并说明。
				input := append(json.RawMessage(nil), message.Request.Input...)
				question := ProviderQuestion{RequestID: message.RequestID, SessionID: session, ToolUseID: message.Request.ToolUseID}
				items, parseErr := parseClaudeQuestions(input)
				question.Questions = items
				workers.Add(1)
				go func() {
					defer workers.Done()
					defer cancel()
					var answer QuestionAnswer
					err := parseErr
					if err == nil {
						answer, err = ask(permissionCtx, question)
					}
					mu.Lock()
					defer mu.Unlock()
					delete(pending, question.RequestID)
					// 提问已被撤回、进程已退出或这一轮已结束：迟到的回答直接丢弃。
					if permissionCtx.Err() != nil {
						return
					}
					decision := claudeQuestionDecision(input, items, answer, err)
					if err := send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": question.RequestID, "response": decision}}); err != nil {
						stop()
					}
				}()
				return nil
			}
			request := ProviderPermissionRequest{RequestID: message.RequestID, SessionID: session, ToolUseID: message.Request.ToolUseID, Tool: ToolDisplayName(message.Request.Tool), Input: append(json.RawMessage(nil), message.Request.Input...), Reason: message.Request.Reason}
			workers.Add(1)
			go func() {
				defer workers.Done()
				defer cancel()
				decisionValue, err := approve(permissionCtx, request)
				mu.Lock()
				defer mu.Unlock()
				delete(pending, request.RequestID)
				if permissionCtx.Err() != nil {
					return
				}
				decision := map[string]any{"behavior": "deny", "message": "User declined or approval unavailable"}
				if decisionValue != PermissionDeny && err == nil {
					// 只放行这一次请求，不回传 permission_suggestions，避免写入长期授权规则。
					decision = map[string]any{"behavior": "allow", "updatedInput": request.Input}
				}
				// 写失败时关闭当前调用，绝不尝试重放用户回合。
				if err := send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": request.RequestID, "response": decision}}); err != nil {
					stop()
				}
			}()
			return nil
		case "result":
			decoder.consume(line)
			if decoder.awaitingSubagents() {
				if waitDeadline.IsZero() {
					waitDeadline = time.Now().Add(subagentWaitLimit)
					timer := time.AfterFunc(subagentWaitLimit, finishWaiting)
					go func() {
						<-processCtx.Done()
						timer.Stop()
					}()
				}
				if time.Now().Before(waitDeadline) {
					if len(decoder.subagents) == 0 {
						handoff = time.AfterFunc(subagentHandoffGrace, finishWaiting)
					}
					return nil
				}
			}
			steerMu.Lock()
			// 不回显的 CLI（replayed 为 0）无从判断，按这个结果收尾。
			if replayed > 0 && replayed < sent {
				steerMu.Unlock()
				return nil
			}
			closed = true
			steerMu.Unlock()
			inbox.Close()
			mu.Lock()
			for _, cancel := range pending {
				cancel()
			}
			mu.Unlock()
			return errClaudeTurnComplete
		default:
			decoder.consume(line)
			return nil
		}
	}
	stderr, err := runner.RunDuplex(ctx, binary, args, workspace, receive)
	if forced.Load() && ctx.Err() != nil && decoder.got {
		// 等子 Agent 超时由本端结束进程：保留最后一轮答复，不算失败。
		decoder.abandonSubagents()
		err = nil
	}
	mu.Lock()
	for _, cancel := range pending {
		cancel()
	}
	mu.Unlock()
	workers.Wait()
	response, decodeErr := decoder.response()
	steerMu.Lock()
	closed = true
	response.Unconsumed = append([]string(nil), unread...)
	steerMu.Unlock()
	return response, stderr, errors.Join(err, decodeErr)
}
