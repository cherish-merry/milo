// Package server 是 Milo 的本地 HTTP 后端：任务、自动化、连接器和设置的接口都在这里。
package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/memory"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
	"github.com/milo-dev/milo/internal/toolbridge"
)

type Service struct {
	DebugPrompts     bool
	PromptStore      *prompt.PromptStore
	DiscoverRuntimes func(context.Context) task.TaskProviders
	modelSettings    *runner.ModelSettingsStore
	DataDir          string
	// Version 是这个构建的版本号，问题反馈里带上它；空表示没有标版本。
	Version string
	// Memory 是 Milo 自己的长期记忆（数据目录下 memory/），本机运行的四个运行时共用。
	Memory *memory.Store
	// features 是功能开关（见 feature_settings.go）。
	features *featureStore
	// BaseDir 是默认数据目录，自定义目录的指向记在这里（见 internal/datadir）；为空时与 DataDir 相同。
	BaseDir string
	// DataDirWarning 说明启动时自定义数据目录为何没能使用。
	DataDirWarning string
	ProjectRoot    string
	Agent          runner.Agent
	Store          *task.Store
	Now            func() time.Time
	NewID          func() string

	mu      sync.Mutex
	active  map[string]bool
	queued  map[string][]queuedMessage
	closing map[string]bool
	// inboxes 是执行中的任务把用户消息送进正在进行的那一轮的入口（见 task.TaskInbox）。
	inboxes         map[string]*task.TaskInbox
	turns           *turnRegistry
	permissions     *permissionRegistry
	questionsOnce   sync.Once
	questions       *questionRegistry
	auth            *authRegistry
	larkAuthCommand authCommand
	schedulerOnce   sync.Once
	// slots 分配执行名额（全局并行上限、同一工作目录互斥，见 task_slots.go）；waiting 是正在排队的任务。
	slotsOnce sync.Once
	slots     *runSlots
	waiting   map[string]bool
	// runtimeCache 缓存本地 CLI 的发现结果（见 runtime_cache.go）。
	// streamOnce/changes 是向界面推送任务变化的连接（见 task_stream.go）。
	streamOnce       sync.Once
	changes          *changeHub
	runtimeCacheOnce sync.Once
	runtimeCache     *runtimeCache
	// runtimeActions 是进行中的运行时安装/登录（见 runtime_actions.go）；runtimeCommandFor 由测试注入假命令。
	runtimeActionsOnce sync.Once
	runtimeActions     *runtimeActionState
	runtimeCommandFor  func(id, kind string) (runtimeCommand, error)
	// onboarding 记录首次启动引导是否完成（见 onboarding_settings.go）。
	onboarding *onboardingStore
	// automationMu 串行化自动化文件的读改写；automationJobs 是进程内仍在执行前置检查或脚本的运行。
	automationMu   sync.Mutex
	automationJobs map[string]bool
	// dataDirMu 串行化数据目录设置的读改写。
	dataDirMu sync.Mutex
	// teamStore 是角色目录和群（见 internal/team）；delegationMu 串行化各任务 delegations.json 的读改写。
	teamOnce     sync.Once
	teamStore    *team.Store
	delegationMu sync.Mutex
	// notes 是群主正在说话时攒下的群聊灰字（任务做好了、停了、用户对任务说的话），这一轮结束时写进群聊。
	notes map[string][]task.AutonomousEvent
	// topicCache 是群聊话题消息流的缓存（team_inbox.go topics），键是父任务 id。
	topicCache sync.Map
	// ownerSent 记群主已经送出的 messages（任务/项/内容），文档再被观察到时不重发。
	ownerSent map[string]bool
	// ownerAsks 记正在群主手上的成员提问，键是成员子任务（见 team_owner_asks.go）。
	ownerAsks map[string]*ownerAsk
	feishu    *feishuConnector
	// skillSync 把技能同步到推理服务，只在设置了推理服务后工作。
	skillSync *skillsync.Engine
	// account 是 Google 登录的状态；只在内置了团队服务地址时启用。
	account accountState
	// Desktop 表示运行在桌面外壳里：Google 登录在系统浏览器里进行，完成后调用 Activate 请外壳把窗口切到前台。
	Desktop  bool
	Activate func()
	// 远程执行：hub 管理设备连接，bridge 把执行器包装成运行器工具。
	hub        *executor.Hub
	bridge     *toolbridge.Bridge
	bridgeBase string
	proxyTools bool
	remoteOnly bool
	// mobile 是手机访问的开关和到 Milo Cloud 的连接（见 mobile_access.go）。
	mobileOnce sync.Once
	mobile     *mobileAccess
	// mobileDirectState 是手机 App 的同网直连入口、配对和已配对的手机（见 mobile_direct.go）。
	mobileDirectOnce  sync.Once
	mobileDirectState *mobileDirect
	// mobilePushState 盯着任务变化给手机发系统通知（见 mobile_push.go）。
	mobilePushOnce  sync.Once
	mobilePushState *mobilePusher
}

func New(dataDir, projectRoot string) *Service {
	return NewWithAgent(dataDir, projectRoot, runner.ClaudeCodeAgent{})
}

func NewWithAgent(dataDir, projectRoot string, agent runner.Agent) *Service {
	prepareBuiltinLarkCLI(dataDir)
	pinInferenceService(dataDir)
	settings := &runner.ModelSettingsStore{Root: dataDir}
	agent = runner.WithAgentModelSettings(agent, settings)
	service := &Service{modelSettings: settings, DataDir: dataDir, ProjectRoot: projectRoot, Agent: agent, Store: task.NewStore(dataDir), Now: time.Now, NewID: newUUID, active: map[string]bool{}, turns: &turnRegistry{jobs: map[string]context.CancelCauseFunc{}}, permissions: newPermissionRegistry(), auth: newAuthRegistry(), larkAuthCommand: runLarkAuthCommand}
	service.changes = &changeHub{}
	service.Memory = &memory.Store{Dir: filepath.Join(dataDir, "memory")}
	service.Store.Changed = service.taskChanged
	service.features = newFeatureStore(dataDir)
	service.onboarding = newOnboardingStore(dataDir)
	service.Store.Outcomes = func() bool { return service.features.Get().Outcomes }
	service.Store.GroupFolders = func(groupID string) []task.TaskWorkspace {
		if g, err := service.team().LoadGroup(groupID); err == nil {
			return g.Folders
		}
		return nil
	}
	service.permissions.changed = service.publishPermissions
	service.feishu = &feishuConnector{}
	service.bridge = toolbridge.New()
	home, _ := os.UserHomeDir()
	service.skillSync = &skillsync.Engine{DataDir: dataDir, Home: home, Service: remoteturn.SyncEndpoint(settings), Logger: log.Default()}
	return service
}

// ActiveTaskCount reports in-process task turns. The server uses it to avoid
// terminating every conversation when one task tries to restart its own host.
func (s *Service) ActiveTaskCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for key, active := range s.active {
		if active && strings.HasPrefix(key, "task:") {
			count++
		}
	}
	return count
}

func (s *Service) Handler() http.Handler {
	s.schedulerOnce.Do(func() {
		go s.runTaskScheduler()
		go s.runAutomationScheduler()
		if s.skillSync != nil {
			go s.skillSync.Run(context.Background())
		}
		// 上次开着手机访问的，启动后自动连回 Milo Cloud。
		s.mobileAccess().start()
		_ = s.mobileDirect().start()
		go s.mobilePusher().run(context.Background())
	})
	mux := http.NewServeMux()
	s.registerTasks(mux)
	s.registerTeam(mux)
	s.registerAutomations(mux)
	s.registerPermissionRoutes(mux)
	s.registerQuestionRoutes(mux)
	s.registerTaskStream(mux)
	s.registerAuthRoutes(mux)
	s.registerModelSettings(mux)
	s.registerInference(mux)
	s.registerRateLimits(mux)
	s.registerAccount(mux)
	s.registerConnectors(mux)
	s.registerRemote(mux)
	s.registerMobileAccess(mux)
	s.registerMobileDirect(mux)
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /api/health", s.health)
	mux.HandleFunc("GET /api/debug", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]bool{"debug_prompts": s.DebugPrompts})
	})
	mux.HandleFunc("GET /api/debug/prompts", s.debugPrompts)
	mux.HandleFunc("PUT /api/debug/prompts", s.debugPrompts)
	mux.HandleFunc("POST /api/debug/prompts/reset", s.debugPrompts)
	mux.HandleFunc("GET /api/debug/prompts/defaults", func(w http.ResponseWriter, _ *http.Request) {
		if !s.DebugPrompts {
			writeError(w, 404, http.ErrNotSupported)
			return
		}
		writeJSON(w, 200, prompt.DefaultPromptCatalog())
	})
	s.registerSkills(mux)
	s.registerDataDirSettings(mux)
	s.registerFeatureSettings(mux)
	s.registerOnboardingSettings(mux)
	s.registerRuntimeActions(mux)
	s.registerSkillTransfer(mux)
	s.registerSkillRuntimes(mux)
	return localOnly(mux)
}

// localOnly 对全部接口执行与工作空间相同的本机同源校验：Host 必须是回环地址（防 DNS 重绑定），
// 浏览器请求的 Origin/Sec-Fetch-Site 必须同源（localhost 其他端口的页面也不行）。不发 CORS 头，跨源预检一律拒绝。
// 唯一的例外是 Google 登录回调：浏览器从团队服务的登录页跳回来，是跨站导航，仍要求回环地址，
// 并且只认本机发起登录时生成的一次性 state，其他页面伪造不了。
func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == accountLoginCallback && loopbackRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		if !localWorkspaceRequest(r) {
			writeError(w, http.StatusForbidden, errors.New("Milo 接口仅允许本机同源访问；请在运行 Milo 的电脑上通过 localhost 打开界面"))
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func decodeChatJSON(r *http.Request, value any) error {
	defer r.Body.Close()
	data, err := io.ReadAll(io.LimitReader(r.Body, runner.MaxChatRequestBytes+1))
	if err != nil {
		return err
	}
	if len(data) > runner.MaxChatRequestBytes {
		return errors.New("chat request exceeds 9 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}

func decodeJSON(r *http.Request, value any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("request must contain one JSON value")
	}
	return nil
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
func writeLoadError(w http.ResponseWriter, err error) {
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, 404, err)
	} else {
		writeError(w, 400, err)
	}
}
func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex.EncodeToString(b[:4]), hex.EncodeToString(b[4:6]), hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]), hex.EncodeToString(b[10:]))
}
