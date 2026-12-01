package remoteturn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
)

// Client 是客户端的远程运行时：把一轮执行交给推理服务，在本机执行它发回的文件和命令操作。
type Client struct {
	Settings *runner.ModelSettingsStore
	// Sync 在每轮开始前把技能的变化同步上去；为空时不同步。
	Sync *skillsync.Engine
}

// SyncEndpoint 让技能同步使用推理服务下发的同步地址：先用推理服务设置里的地址和令牌读取客户端配置，
// 服务端说往哪里同步就往哪里同步，客户端不写死地址。连不上推理服务时返回 *skillsync.OfflineError，
// 服务端没开放（或旧版服务没有这个接口）时返回 skillsync.ErrSyncDisabled。
func SyncEndpoint(settings *runner.ModelSettingsStore) func() (string, string, error) {
	cache := &syncDiscovery{}
	return func() (string, string, error) {
		if settings == nil {
			return "", "", skillsync.ErrNotConfigured
		}
		service, err := settings.LoadInferenceService()
		if err != nil {
			return "", "", err
		}
		if service.URL == "" || service.Token == "" {
			return "", "", skillsync.ErrNotConfigured
		}
		syncURL, err := cache.resolve(service.URL, service.Token)
		return syncURL, service.Token, err
	}
}

// syncDiscoveryTTL 是下发的同步地址在本机缓存的时间；失败不缓存，下一轮重新问。
const syncDiscoveryTTL = 5 * time.Minute

type syncDiscovery struct {
	mu      sync.Mutex
	key     string
	url     string
	err     error
	fetched time.Time
}

func (c *syncDiscovery) resolve(serviceURL, token string) (string, error) {
	key := serviceURL + "\x00" + token
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key && time.Since(c.fetched) < syncDiscoveryTTL {
		return c.url, c.err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	config, err := FetchClientConfig(ctx, serviceURL, token)
	var syncURL string
	switch {
	case err != nil:
		return "", err
	case !config.SkillSync.Enabled || config.SkillSync.URL == "":
		err = skillsync.ErrSyncDisabled
	default:
		if syncURL, err = resolveServiceURL(serviceURL, config.SkillSync.URL); err != nil {
			err = &skillsync.OfflineError{Reason: "Milo Cloud 下发的技能同步地址无效：" + err.Error()}
			return "", err
		}
	}
	c.key, c.url, c.err, c.fetched = key, syncURL, err, time.Now()
	return syncURL, err
}

// steerReplyTimeout 是等推理服务器答复一条插话的上限。
var steerReplyTimeout = 15 * time.Second

var errConnectionLost = errors.New("与 Milo Cloud 的连接中断，本轮没有完成；已有成果保留，可以继续执行")

func (c Client) Invoke(ctx context.Context, r runner.AgentRequest) (result runner.AgentResponse, invokeErr error) {
	// 没有收到推理服务的结果时，请求里的会话 ID 不算已建立的会话。
	defer func() {
		if invokeErr != nil && result.SessionID == "" {
			result.SessionUnconfirmed = true
		}
	}()
	model, ok := runner.ServiceModelID(r.Model)
	if !ok {
		return runner.AgentResponse{}, errors.New("远程推理需要选择 Milo Cloud 的模型")
	}
	if r.Workspace == "" || !runner.UUIDPattern.MatchString(r.SessionID) {
		return runner.AgentResponse{}, errors.New("workspace and valid UUID session are required")
	}
	if c.Settings == nil {
		return runner.AgentResponse{}, runner.ErrInferenceServiceUnset
	}
	service, err := c.Settings.LoadInferenceService()
	if err != nil {
		return runner.AgentResponse{}, err
	}
	if service.URL == "" || service.Token == "" {
		return runner.AgentResponse{}, runner.ErrInferenceServiceUnset
	}
	// 本机执行器只开放这一轮的任务工作目录、任务文件目录，以及 Agent 要用到的技能目录。
	roots := []string{r.Workspace}
	var local skillsync.Local
	if c.Sync != nil {
		prepareCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		local, err = c.Sync.Prepare(prepareCtx, r.Workspace)
		cancel()
		if err != nil {
			// 同步失败不挡住这一轮：推理服务器用已有的副本，面板里能看到原因。
			log.Printf("skill sync before remote turn: %v", err)
		}
		roots = local.Roots
	}
	// 任务文件目录（task.json、交付物）在 Milo 数据目录里，不在工作目录下，一并开放。
	roots = append(roots, r.TaskDirs...)
	policy, err := executor.RootsPolicy(roots)
	if err != nil {
		return runner.AgentResponse{}, err
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+service.Token)
	// 同一会话交给同一台推理服务器，Agent 的会话记录在那里。
	header.Set("X-Milo-Session", r.SessionID)
	header.Set("X-Milo-Model", model)
	conn, reader, err := Dial(ctx, service.URL, turnPath, header)
	if err != nil {
		var upstream *UpstreamError
		if errors.As(err, &upstream) {
			return runner.AgentResponse{}, fmt.Errorf("Milo Cloud 拒绝了这一轮：%s", upstream.Message)
		}
		return runner.AgentResponse{}, fmt.Errorf("连不上 Milo Cloud：%w", err)
	}
	link := newLink(reader, conn, conn)
	defer link.close()
	stop := context.AfterFunc(ctx, func() { _ = link.send(chanTurn, msgCancel, struct{}{}); link.close() })
	defer stop()
	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	// 允许目录之外的访问按权限模式决定：帮我批准时只有敏感位置弹权限卡片（见 access.go）。
	guard := newAccessGuard(r.Locale, r.PermissionMode, r.SessionID, r.PermissionHandler, c.Settings.Root)
	go func() {
		_ = executor.ServeGuarded(serveCtx, link.execIn, link.execWriter(), executor.Local{}, policy, guard.check)
	}()

	done := make(chan Done, 1)
	var asks sync.WaitGroup
	defer asks.Wait()
	// 本轮结束时作废还在等用户的审批（先于 asks.Wait 执行），不让迟到的答复落到下一轮。
	turnCtx, endTurn := context.WithCancel(ctx)
	defer endTurn()
	ended := make(chan error, 1)
	// 插话：推理服务器表示支持后才挂上投递函数，每条等它答复送没送进这一轮。本轮结束时先摘下，迟到的插话由调用方排队。
	var steerMu sync.Mutex
	steerReplies := map[string]chan SteerReply{}
	defer r.Inbox.Close()
	deliver := func(input runner.TurnInput) error {
		reply := make(chan SteerReply, 1)
		steerMu.Lock()
		steerReplies[input.ID] = reply
		steerMu.Unlock()
		defer func() { steerMu.Lock(); delete(steerReplies, input.ID); steerMu.Unlock() }()
		if err := link.send(chanTurn, msgSteer, Steer{ID: input.ID, Text: input.Text, Images: input.Images}); err != nil {
			return runner.ErrTurnNotSteerable
		}
		select {
		case answer := <-reply:
			if answer.NotSteerable {
				return runner.ErrTurnNotSteerable
			}
			if answer.Error != "" {
				return errors.New(answer.Error)
			}
			return nil
		case <-turnCtx.Done():
			return runner.ErrTurnNotSteerable
		case <-time.After(steerReplyTimeout):
			// 没等到答复不能确定送没送达；按没送达处理，消息会在这一轮结束后再发。
			return runner.ErrTurnNotSteerable
		}
	}
	go func() {
		ended <- link.run(func(kind string, data json.RawMessage) {
			switch kind {
			case msgSteerable:
				r.Inbox.Open(deliver)
			case msgSteerReply:
				var answer SteerReply
				if json.Unmarshal(data, &answer) != nil {
					return
				}
				steerMu.Lock()
				reply := steerReplies[answer.ID]
				steerMu.Unlock()
				if reply != nil {
					select {
					case reply <- answer:
					default:
					}
				}
			case msgSteerRead:
				var read SteerRead
				if json.Unmarshal(data, &read) == nil {
					r.Inbox.Read(read.ID)
				}
			case msgProgress:
				var progress runner.AgentProgress
				if json.Unmarshal(data, &progress) == nil && r.Observe != nil {
					r.Observe(progress)
				}
			case msgAsk:
				var ask Ask
				if json.Unmarshal(data, &ask) != nil {
					return
				}
				// 审批可能要等用户很久，不能挡住读循环；答复与原请求的 ID 对应。
				asks.Add(1)
				go func() {
					defer asks.Done()
					reply := Decision{ID: ask.ID, Decision: runner.PermissionDeny}
					if r.PermissionHandler != nil {
						decision, err := r.PermissionHandler(turnCtx, ask.Request)
						reply.Decision = decision
						if err != nil {
							reply.Decision, reply.Error = runner.PermissionDeny, err.Error()
						}
					}
					_ = link.send(chanTurn, msgDecision, reply)
				}()
			case msgQuestion:
				var question Question
				if json.Unmarshal(data, &question) != nil {
					return
				}
				// 和审批一样在单独的协程里等用户回答；这一轮结束（turnCtx）时提问随之撤回。
				asks.Add(1)
				go func() {
					defer asks.Done()
					reply := Answer{ID: question.ID, Skipped: true}
					if r.QuestionHandler != nil {
						answer, err := r.QuestionHandler(turnCtx, question.Request)
						reply.Answers, reply.Skipped = answer.Answers, answer.Skipped
						if err != nil {
							reply.Answers, reply.Skipped, reply.Error = nil, true, err.Error()
						}
					}
					_ = link.send(chanTurn, msgAnswer, reply)
				}()
			case msgDone:
				var result Done
				if json.Unmarshal(data, &result) == nil {
					select {
					case done <- result:
					default:
					}
				}
			}
		})
	}()
	start := Start{SessionID: r.SessionID, Resume: r.Resume, Model: model, Prompt: r.Prompt, Instructions: r.Instructions, Effort: r.Effort, Images: r.Images, PermissionMode: r.PermissionMode, Locale: r.Locale, Task: r.Task, OutputSchema: r.OutputSchema, Reporting: r.Reporting, RequirementReadiness: r.RequirementReadiness, MaxBudgetUSD: r.MaxBudgetUSD, Workspace: r.Workspace}
	start.ReadRoots = append(append([]string(nil), local.SkillRoots...), r.TaskDirs...)
	start.Questions = r.QuestionHandler != nil
	start.DeviceDecides = true
	if err = link.send(chanTurn, msgStart, start); err != nil {
		return runner.AgentResponse{}, errConnectionLost
	}
	select {
	case result := <-done:
		return finish(result)
	case <-ctx.Done():
		return runner.AgentResponse{}, ctx.Err()
	case <-ended:
		// 连接已断：结果可能和断开同时到达，先看一眼。
		select {
		case result := <-done:
			return finish(result)
		default:
		}
		if ctx.Err() != nil {
			return runner.AgentResponse{}, ctx.Err()
		}
		return runner.AgentResponse{}, errConnectionLost
	}
}

func finish(result Done) (runner.AgentResponse, error) {
	response := result.Response
	response.SessionMissing, response.SessionUnconfirmed = result.SessionMissing, result.SessionUnconfirmed
	response.Unconsumed = result.Unconsumed
	if result.MaxTurns != nil {
		return response, &runner.MaxTurnsError{Reason: result.MaxTurns.Reason, Diagnostic: result.MaxTurns.Diagnostic}
	}
	if result.Error != "" {
		return response, errors.New(result.Error)
	}
	return response, nil
}
