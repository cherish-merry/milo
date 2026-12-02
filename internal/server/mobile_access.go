package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/milo-dev/milo/internal/hostlink"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 手机访问：在设置里打开后，这台电脑主动连到 Milo Cloud（hostlink），登录同一个账号的手机网页经 Milo Cloud
// 看任务进度、发消息、回答提问和处理权限请求。
//
//   - 默认关闭。电脑不开任何入站端口，本机接口的同源校验（localOnly）不变。
//   - 手机只能用 mobileRoutes 里列出的接口（默认拒绝）：设置、密钥、数据目录、技能、连接器、运行时安装等一律不放行。
//   - 需要登录 Milo Cloud 且订阅有效；是否放行由 Milo Cloud 判断，这里只显示它给的原因。

const (
	mobileStatusOff        = "off"
	mobileStatusConnecting = "connecting"
	mobileStatusOnline     = "online"
	// blocked：Milo Cloud 明确拒绝了（没登录、没订阅），等用户处理；retrying：网络问题，会自己重连。
	mobileStatusBlocked  = "blocked"
	mobileStatusRetrying = "retrying"

	mobileCodeSignedOut    = "signed_out"
	mobileCodeSubscription = "subscription_required"
	mobileCodeUnsupported  = "unsupported"
)

// 这些是变量，测试里会调短。
var (
	// mobileEnableWait：打开开关时最多等这么久看第一次连接的结果。
	mobileEnableWait = 8 * time.Second
	// mobileBlockedRetry：被 Milo Cloud 拒绝后隔这么久再试一次（用户可能刚订阅或刚登录）。
	mobileBlockedRetry = time.Minute
	mobileRetryBase    = time.Second
	mobileRetryMax     = 30 * time.Second
)

type mobileSettings struct {
	Enabled bool `json:"enabled"`
	// HostID 是这台电脑在 Milo Cloud 上的编号，第一次打开时随机生成，之后不变。
	HostID string `json:"host_id,omitempty"`
}

type mobileAccess struct {
	service *Service
	path    string

	mu       sync.Mutex
	loaded   bool
	settings mobileSettings
	status   string
	code     string
	message  string
	cancel   context.CancelFunc
	changed  chan struct{}
	wake     chan struct{}
	// viewers 是正开着任务变化推送的手机页面数。
	viewers atomic.Int32
}

func (s *Service) mobileAccess() *mobileAccess {
	s.mobileOnce.Do(func() {
		s.mobile = &mobileAccess{service: s, path: filepath.Join(s.DataDir, "settings", "mobile.json"), status: mobileStatusOff, changed: make(chan struct{}), wake: make(chan struct{}, 1)}
	})
	return s.mobile
}

// load 读设置文件；调用方持有 m.mu。
func (m *mobileAccess) load() {
	if m.loaded {
		return
	}
	m.loaded = true
	if data, err := os.ReadFile(m.path); err == nil {
		_ = json.Unmarshal(data, &m.settings)
	}
}

// save 写设置文件；调用方持有 m.mu。
func (m *mobileAccess) save() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(m.settings, "", "  ")
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

// set 更新连接状态并叫醒等结果的人。
func (m *mobileAccess) set(status, code, message string) {
	m.mu.Lock()
	m.status, m.code, m.message = status, code, message
	close(m.changed)
	m.changed = make(chan struct{})
	m.mu.Unlock()
}

type mobileView struct {
	// Available 为 false 表示这个版本没有内置 Milo Cloud，用不了手机访问。
	Available bool   `json:"available"`
	Enabled   bool   `json:"enabled"`
	Status    string `json:"status"`
	Code      string `json:"code,omitempty"`
	Message   string `json:"message,omitempty"`
	// Name 是手机上看到的这台电脑的名字。
	Name string `json:"name"`
	// URL 是手机上要打开的地址（设置页把它画成二维码）。
	URL     string `json:"url,omitempty"`
	Viewers int    `json:"viewers"`
}

func (m *mobileAccess) view() mobileView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	view := mobileView{Available: serviceURL() != "", Enabled: m.settings.Enabled, Status: m.status, Code: m.code, Message: m.message, Name: mobileHostName(), Viewers: int(m.viewers.Load())}
	if view.Available && m.settings.Enabled && m.settings.HostID != "" {
		view.URL = serviceURL() + "/m/?host=" + m.settings.HostID
	}
	return view
}

func mobileHostName() string {
	name, _ := os.Hostname()
	name = strings.TrimSuffix(strings.TrimSpace(name), ".local")
	if name == "" {
		name = "Milo"
	}
	return name
}

// start 在设置里开着时启动连接；Milo 启动时和打开开关时调用。
func (m *mobileAccess) start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load()
	if !m.settings.Enabled || m.cancel != nil || serviceURL() == "" {
		return
	}
	if m.settings.HostID == "" {
		raw := make([]byte, 18)
		_, _ = rand.Read(raw)
		m.settings.HostID = base64.RawURLEncoding.EncodeToString(raw)
		_ = m.save()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.status, m.code, m.message = mobileStatusConnecting, "", ""
	go m.run(ctx, m.settings.HostID)
}

func (m *mobileAccess) stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.set(mobileStatusOff, "", "")
}

// nudge 让等着重试的连接马上再试一次（登录或订阅状态变了）。
func (m *mobileAccess) nudge() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *mobileAccess) pause(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	case <-m.wake:
	}
}

func (m *mobileAccess) run(ctx context.Context, hostID string) {
	handler := m.service.mobileHandler()
	backoff := mobileRetryBase
	for ctx.Err() == nil {
		service, err := (runner.ModelSettingsStore{Root: m.service.DataDir}).LoadInferenceService()
		if err != nil || service.URL == "" || service.Token == "" {
			m.set(mobileStatusBlocked, mobileCodeSignedOut, "手机访问需要先登录 Milo Cloud")
			m.pause(ctx, mobileBlockedRetry)
			continue
		}
		header := http.Header{}
		header.Set("Authorization", "Bearer "+service.Token)
		header.Set(hostlink.HostIDHeader, hostID)
		header.Set(hostlink.HostNameHeader, base64.RawURLEncoding.EncodeToString([]byte(mobileHostName())))
		conn, reader, err := hostlink.Dial(ctx, service.URL, header)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			var reject *hostlink.RejectError
			if !errors.As(err, &reject) {
				m.set(mobileStatusRetrying, "", "连不上 Milo Cloud，正在重试")
				m.pause(ctx, backoff)
				backoff = min(backoff*2, mobileRetryMax)
				continue
			}
			switch {
			case reject.Status == http.StatusPaymentRequired:
				m.set(mobileStatusBlocked, mobileCodeSubscription, reject.Error())
			case reject.Status == http.StatusUnauthorized || reject.Status == http.StatusForbidden:
				m.set(mobileStatusBlocked, mobileCodeSignedOut, "Milo Cloud 登录已失效，请重新登录后再打开手机访问")
			case reject.Status == http.StatusNotFound || reject.Status == http.StatusMethodNotAllowed:
				m.set(mobileStatusBlocked, mobileCodeUnsupported, "这个 Milo Cloud 还不支持手机访问")
			default:
				m.set(mobileStatusBlocked, reject.Code, reject.Error())
			}
			m.pause(ctx, mobileBlockedRetry)
			continue
		}
		backoff = mobileRetryBase
		m.set(mobileStatusOnline, "", "")
		var notice hostlink.Notice
		_ = hostlink.Serve(ctx, conn, reader, handler, func(n hostlink.Notice) { notice = n })
		m.viewers.Store(0)
		if ctx.Err() != nil {
			return
		}
		if notice.Code != "" && notice.Code != "replaced" {
			// Milo Cloud 说明了为什么断开（订阅到期、退出登录）：显示出来，过一会儿再试。
			m.set(mobileStatusBlocked, notice.Code, notice.Message)
			m.pause(ctx, mobileBlockedRetry)
			continue
		}
		m.set(mobileStatusRetrying, "", "和 Milo Cloud 的连接断了，正在重连")
		m.pause(ctx, mobileRetryBase)
	}
}

// mobileRefusal 是 Milo Cloud 不让打开手机访问的原因；code 让界面给出对应的入口（登录、订阅）。
type mobileRefusal struct{ code, message string }

func (e *mobileRefusal) Error() string { return e.message }

// enable 打开或关闭手机访问。打开时等第一次连接的结果：被 Milo Cloud 拒绝（没登录、没订阅）就不打开，把原因告诉用户。
func (m *mobileAccess) enable(on bool) (mobileView, error) {
	if serviceURL() == "" {
		return m.view(), errNoService
	}
	m.mu.Lock()
	m.load()
	m.settings.Enabled = on
	err := m.save()
	m.mu.Unlock()
	if err != nil {
		return m.view(), err
	}
	if !on {
		m.stop()
		return m.view(), nil
	}
	m.start()
	deadline := time.After(mobileEnableWait)
	for {
		m.mu.Lock()
		status, code, message, changed := m.status, m.code, m.message, m.changed
		m.mu.Unlock()
		switch status {
		case mobileStatusOnline:
			return m.view(), nil
		case mobileStatusBlocked:
			m.mu.Lock()
			m.settings.Enabled = false
			_ = m.save()
			m.mu.Unlock()
			m.stop()
			return m.view(), &mobileRefusal{code: code, message: message}
		}
		select {
		case <-changed:
		case <-deadline:
			// 网络慢或暂时连不上：保持打开，后台继续重连，界面显示当前状态。
			return m.view(), nil
		}
	}
}

func (s *Service) registerMobileAccess(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/mobile", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.mobileAccess().view())
	})
	mux.HandleFunc("PUT /api/settings/mobile", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decodeJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		view, err := s.mobileAccess().enable(input.Enabled)
		if err != nil {
			status, code := http.StatusConflict, ""
			var refusal *mobileRefusal
			if errors.As(err, &refusal) {
				code = refusal.code
			}
			if code == mobileCodeSubscription {
				status = http.StatusPaymentRequired
			}
			writeJSON(w, status, map[string]any{"error": err.Error(), "code": code})
			return
		}
		writeJSON(w, http.StatusOK, view)
	})
}

// ---------------------------------------------------------------------------
// 手机能用的接口

type mobileRequestKey struct{}

// trustedMobileRequest 表示这个请求是经手机访问的白名单进来的：它不是本机同源请求，但来自登录了同一个
// Milo Cloud 账号、用户自己打开了手机访问的手机页面。只有 mobileHandler 会给请求打这个标记。
func trustedMobileRequest(r *http.Request) bool {
	trusted, _ := r.Context().Value(mobileRequestKey{}).(bool)
	return trusted
}

// mobileRoutes 是手机访问放行的全部接口；没列在这里的一律拒绝。新增接口不会自动对手机开放。
func (s *Service) mobileRoutes(mux *http.ServeMux) {
	// 看：任务列表、任务内容、任务变化推送、产出文件和对话里的图片。
	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("GET /api/tasks/{id}", s.getTask)
	mux.HandleFunc("GET /api/stream", s.taskStream)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{artifactID}", s.taskArtifact)
	mux.HandleFunc("GET /api/tasks/{id}/files", s.taskFile)
	// 回话：发消息（含附件）、停止、回答提问、处理权限请求。
	mux.HandleFunc("POST /api/tasks/{id}/messages", s.taskMessage)
	mux.HandleFunc("POST /api/uploads", s.uploadChatFile)
	mux.HandleFunc("POST /api/tasks/{id}/stop", s.stopTask)
	mux.HandleFunc("GET /api/tasks/{id}/questions", permissionLocalOnly(s.listQuestions))
	mux.HandleFunc("POST /api/tasks/{id}/questions/{questionID}/answer", permissionLocalOnly(s.answerQuestion))
	mux.HandleFunc("GET /api/tasks/{id}/permissions", permissionLocalOnly(s.listPermissions))
	mux.HandleFunc("POST /api/tasks/{id}/permissions/{permissionID}/answer", permissionLocalOnly(s.answerPermission))
	// 新建任务：只能用电脑上已经登记的工作目录，模型和权限沿用最近一个任务的。
	mux.HandleFunc("POST /api/tasks", s.mobileCreateTask)
	mux.HandleFunc("GET /api/mobile/defaults", s.mobileDefaults)
	// 只读的功能开关（对话组件要用）。
	mux.HandleFunc("GET /api/settings/features", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.features.Get())
	})
}

func (s *Service) mobileHandler() http.Handler {
	mux := http.NewServeMux()
	s.mobileRoutes(mux)
	access := s.mobileAccess()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern == "" {
			writeError(w, http.StatusForbidden, errors.New("手机访问不支持这个操作，请在电脑上进行"))
			return
		}
		if r.URL.Path == "/api/stream" {
			access.viewers.Add(1)
			defer access.viewers.Add(-1)
		}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mobileRequestKey{}, true)))
	})
}

// mobileCreateTask 是手机上的新建任务：不接受「完全访问」权限，也不能指定执行设备，其余和电脑上一样。
func (s *Service) mobileCreateTask(w http.ResponseWriter, r *http.Request) {
	data, err := io.ReadAll(io.LimitReader(r.Body, runner.MaxChatRequestBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var probe struct {
		PermissionMode string `json:"permission_mode"`
		Device         string `json:"device"`
	}
	if json.Unmarshal(data, &probe) == nil && (probe.PermissionMode == "full" || probe.Device != "") {
		writeError(w, http.StatusForbidden, errors.New("手机上新建的任务不能使用完全访问权限或指定执行设备，请在电脑上新建"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	s.createTask(w, r)
}

// mobileDefaults 给手机上的新建任务提供默认值：沿用最近一个普通任务的运行时、模型和工作目录，并列出已登记的工作目录。
func (s *Service) mobileDefaults(w http.ResponseWriter, _ *http.Request) {
	view := map[string]any{"permission_mode": task.DefaultTaskPermissionMode, "name": mobileHostName()}
	if tasks, err := s.Store.ListTaskSummaries(); err == nil {
		sort.SliceStable(tasks, func(i, j int) bool { return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt) })
		for _, item := range tasks {
			if item.Parent != nil || item.GroupID != "" || item.Automation != nil || item.Archived || item.Mode == task.TaskModeChat {
				continue
			}
			full, err := s.Store.LoadTask(item.ID)
			if err != nil {
				continue
			}
			view["runtime"], view["model"], view["effort"] = full.EffectiveRuntime(), full.Model, full.Effort
			if full.PermissionMode != "" && full.PermissionMode != "full" {
				view["permission_mode"] = full.PermissionMode
			}
			if full.Workspace != nil && !full.Workspace.Managed && full.Workspace.Device == "" {
				view["workspace_id"] = full.Workspace.ID
			}
			break
		}
	}
	type workspaceView struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Path string `json:"path"`
	}
	workspaces := []workspaceView{}
	if items, err := s.Store.ListTaskWorkspaces(""); err == nil {
		for _, item := range items {
			if !item.Managed {
				workspaces = append(workspaces, workspaceView{ID: item.ID, Name: item.Name, Path: item.Path})
			}
		}
	}
	view["workspaces"] = workspaces
	writeJSON(w, http.StatusOK, view)
}
