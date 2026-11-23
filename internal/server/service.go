// Package server 是 Milo 的本地 HTTP 后端：任务、Flow、自动化、连接器和设置的接口都在这里。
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
	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/memory"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
	"github.com/milo-dev/milo/internal/toolbridge"
)

type appFlow struct {
	Presentation *flow.Presentation    `json:"presentation,omitempty"`
	Transitions  []flow.Transition     `json:"transitions"`
	ID           string                `json:"id"`
	Revision     int                   `json:"revision"`
	Name         string                `json:"name"`
	Description  string                `json:"description"`
	Inputs       []flow.RequiredInput  `json:"inputs"`
	Nodes        []appFlowNode         `json:"nodes"`
	Edges        []appFlowEdge         `json:"edges"`
	Source       *flow.FlowSource      `json:"source,omitempty"`
	Readme       string                `json:"readme,omitempty"`
	Dependencies flow.FlowDependencies `json:"dependencies,omitempty"`
	// Flow 只有节点（名称和一篇 Markdown 文档）和连线（推荐顺序）。
	Objective string `json:"objective"`
}

type appFlowNode struct {
	RequiresHumanApproval  bool     `json:"requires_human_approval"`
	Owner                  string   `json:"owner,omitempty"`
	DeliverableDescription string   `json:"deliverable_description,omitempty"`
	ReferenceMaterials     string   `json:"reference_materials,omitempty"`
	CompletionCriteria     string   `json:"completion_criteria,omitempty"`
	ID                     string   `json:"id"`
	Title                  string   `json:"title"`
	Description            string   `json:"description"`
	Dependencies           []string `json:"dependencies"`
	X                      float64  `json:"x,omitempty"`
	Y                      float64  `json:"y,omitempty"`
}

type appFlowEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Type   string `json:"type,omitempty"`
	Label  string `json:"label,omitempty"`
}

type Service struct {
	DebugPrompts     bool
	PromptStore      *prompt.PromptStore
	DiscoverRuntimes func(context.Context) task.TaskProviders
	modelSettings    *runner.ModelSettingsStore
	DataDir          string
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
}

func New(dataDir, projectRoot string) *Service {
	return NewWithAgent(dataDir, projectRoot, runner.ClaudeCodeAgent{})
}

func NewWithAgent(dataDir, projectRoot string, agent runner.Agent) *Service {
	prepareBuiltinLarkCLI(dataDir)
	settings := &runner.ModelSettingsStore{Root: dataDir}
	agent = runner.WithAgentModelSettings(agent, settings)
	service := &Service{modelSettings: settings, DataDir: dataDir, ProjectRoot: projectRoot, Agent: agent, Store: task.NewStore(dataDir), Now: time.Now, NewID: newUUID, active: map[string]bool{}, turns: &turnRegistry{jobs: map[string]context.CancelCauseFunc{}}, permissions: newPermissionRegistry(), auth: newAuthRegistry(), larkAuthCommand: runLarkAuthCommand}
	service.changes = &changeHub{}
	service.Memory = &memory.Store{Dir: filepath.Join(dataDir, "memory")}
	service.Store.Changed = service.taskChanged
	service.features = newFeatureStore(dataDir)
	service.onboarding = newOnboardingStore(dataDir)
	service.Store.Outcomes = func() bool { return service.features.Get().Outcomes }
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
	s.registerAccount(mux)
	s.registerConnectors(mux)
	s.registerRemote(mux)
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
	mux.HandleFunc("GET /api/flows", s.listFlows)
	mux.HandleFunc("POST /api/flows", s.createFlow)
	mux.HandleFunc("GET /api/flows/{id}", s.getFlow)
	mux.HandleFunc("PATCH /api/flows/{id}", s.editFlow)
	s.registerFlowTransfer(mux)
	s.registerMiloHub(mux)
	s.registerSkills(mux)
	s.registerMemory(mux)
	s.registerDataDirSettings(mux)
	s.registerFeatureSettings(mux)
	s.registerOnboardingSettings(mux)
	s.registerRuntimeActions(mux)
	s.registerSkillTransfer(mux)
	s.registerMiloHubAssets(mux)
	s.registerFlowHistory(mux)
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

func projectFlow(spec flow.FlowSpec) appFlow {
	// 界面只认环节：MiloHub 预览、安装、导入等来源的早期模板在这里统一转换。
	spec = spec.Normalized()
	nodes := make([]appFlowNode, 0, len(spec.Steps))
	edges := []appFlowEdge{}
	seen := map[string]bool{}
	position := func(id string) flow.NodePosition {
		if spec.Presentation == nil {
			return flow.NodePosition{}
		}
		return spec.Presentation.NodePositions[id]
	}
	link := func(id string, dependsOn []string) {
		for _, dependency := range dependsOn {
			seen[dependency+"\x00"+id] = true
			edges = append(edges, appFlowEdge{Source: dependency, Target: id, Type: "success"})
		}
	}
	for _, step := range spec.Steps {
		at := position(step.ID)
		nodes = append(nodes, appFlowNode{RequiresHumanApproval: step.RequiresHumanApproval, Owner: step.Owner, DeliverableDescription: step.DeliverableDescription, ReferenceMaterials: step.ReferenceMaterials, CompletionCriteria: step.CompletionCriteria, ID: step.ID, Title: step.Title, Description: step.Objective, Dependencies: step.DependsOn, X: at.X, Y: at.Y})
		link(step.ID, step.DependsOn)
	}
	for _, transition := range spec.Transitions {
		if transition.On == "success" && seen[transition.From+"\x00"+transition.To] {
			continue
		}
		edges = append(edges, appFlowEdge{Source: transition.From, Target: transition.To, Type: transition.On, Label: transition.On})
	}
	readme := spec.Readme
	return appFlow{Objective: spec.Objective, Presentation: spec.Presentation, Transitions: spec.Transitions, ID: spec.ID, Revision: spec.Revision, Name: spec.Name, Description: spec.Summary, Inputs: spec.RequiredInputs, Nodes: nodes, Edges: edges, Source: spec.Source, Readme: readme, Dependencies: spec.Dependencies}
}

func (s *Service) listFlows(w http.ResponseWriter, _ *http.Request) {
	flows, err := s.Store.ListFlows()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	canonical := map[string]flow.FlowSpec{}
	order := []string{}
	for _, flow := range flows {
		key := strings.TrimSpace(flow.Name)
		if key == "" {
			key = flow.ID
		}
		current, exists := canonical[key]
		if !exists {
			order = append(order, key)
		}
		if !exists || flow.Revision > current.Revision || flow.Revision == current.Revision && flow.ID < current.ID {
			canonical[key] = flow
		}
	}
	items := make([]appFlow, 0, len(canonical))
	for _, key := range order {
		items = append(items, projectFlow(canonical[key]))
	}
	writeJSON(w, 200, map[string]any{"flows": items})
}

func (s *Service) createFlow(w http.ResponseWriter, r *http.Request) {
	var spec flow.FlowSpec
	if err := decodeJSON(r, &spec); err != nil {
		writeError(w, 400, err)
		return
	}
	if err := s.Store.SaveFlow(spec); err != nil {
		status := 400
		if errors.Is(err, flow.ErrFlowRevisionConflict) {
			status = 409
		}
		writeError(w, status, err)
		return
	}
	saved, err := s.Store.LoadFlow(spec.ID, spec.Revision)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 201, map[string]any{"flow": projectFlow(saved)})
}

func (s *Service) getFlow(w http.ResponseWriter, r *http.Request) {
	spec, err := s.requestedFlow(r)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"flow": projectFlow(spec)})
}

// requestedFlow 读取路径里的 Flow，默认取最新版本，revision 查询参数取指定版本。
func (s *Service) requestedFlow(r *http.Request) (flow.FlowSpec, error) {
	if value := strings.TrimSpace(r.URL.Query().Get("revision")); value != "" {
		var revision int
		if _, err := fmt.Sscanf(value, "%d", &revision); err != nil || revision < 1 {
			return flow.FlowSpec{}, errors.New("invalid revision")
		}
		return s.Store.LoadFlow(r.PathValue("id"), revision)
	}
	flows, err := s.Store.ListFlows()
	if err != nil {
		return flow.FlowSpec{}, err
	}
	for _, flow := range flows {
		if flow.ID == r.PathValue("id") {
			return flow, nil
		}
	}
	return flow.FlowSpec{}, os.ErrNotExist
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
