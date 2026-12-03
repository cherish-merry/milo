package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/hostlink"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// fakeMobileCloud 代替 Milo Cloud 的电脑接入口：令牌是 good 就接受，否则按没订阅拒绝。
type fakeMobileCloud struct {
	server   *httptest.Server
	sessions chan *hostlink.Session
	hostID   chan string
}

func newFakeMobileCloud(t *testing.T) *fakeMobileCloud {
	cloud := &fakeMobileCloud{sessions: make(chan *hostlink.Session, 4), hostID: make(chan string, 4)}
	cloud.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != hostlink.ConnectPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer good" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":"手机访问是 Milo Cloud 订阅用户的功能","code":"subscription_required"}`)
			return
		}
		id := r.Header.Get(hostlink.HostIDHeader)
		conn, reader, err := hostlink.Accept(w, r)
		if err != nil {
			return
		}
		session := hostlink.NewSession(conn, reader)
		cloud.hostID <- id
		cloud.sessions <- session
		_ = session.Run()
	}))
	t.Cleanup(cloud.server.Close)
	return cloud
}

func newMobileService(t *testing.T, cloudURL, token string) *Service {
	t.Helper()
	t.Setenv("MILO_SERVER_URL", cloudURL)
	s := New(t.TempDir(), t.TempDir())
	if token != "" {
		if _, err := (runner.ModelSettingsStore{Root: s.DataDir}).SaveInferenceService(runner.InferenceServiceUpdate{URL: cloudURL, Token: token}); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { s.mobileAccess().stop() })
	return s
}

func phoneCall(t *testing.T, session *hostlink.Session, method, path, body string) (int, string) {
	t.Helper()
	header := http.Header{"Content-Type": {"application/json"}, "X-Milo-Workspace": {"1"}}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	response, err := session.Do(ctx, method, path, header, reader)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response.Status, string(data)
}

// 打开开关后电脑连上 Milo Cloud；手机只能用白名单里的接口，设置、密钥、任务管理一律被拒；关掉开关连接立刻断开。
func TestMobileAccessServesOnlyAllowlistedRoutes(t *testing.T) {
	cloud := newFakeMobileCloud(t)
	s := newMobileService(t, cloud.server.URL, "good")
	if view := s.mobileAccess().view(); view.Enabled || view.Status != mobileStatusOff || !view.Available || view.URL != "" {
		t.Fatalf("mobile access must start off: %+v", view)
	}
	view, err := s.mobileAccess().enable(true)
	if err != nil {
		t.Fatal(err)
	}
	hostID := <-cloud.hostID
	session := <-cloud.sessions
	if !view.Enabled || view.Status != mobileStatusOnline || view.URL != cloud.server.URL+"/m/?host="+hostID || len(hostID) < 16 {
		t.Fatalf("view after enabling: %+v host=%q", view, hostID)
	}
	if status, body := phoneCall(t, session, "GET", "/api/tasks?view=summary", ""); status != http.StatusOK || strings.TrimSpace(body) != "[]" {
		t.Fatalf("task list answered %d %s", status, body)
	}
	if status, body := phoneCall(t, session, "GET", "/api/mobile/defaults", ""); status != http.StatusOK || !strings.Contains(body, `"permission_mode":"auto"`) || !strings.Contains(body, `"workspaces":[]`) {
		t.Fatalf("defaults answered %d %s", status, body)
	}
	// 提问和权限接口原本只允许本机同源：经白名单进来的手机请求能用（任务不存在回 404，而不是 403）。
	if status, body := phoneCall(t, session, "GET", "/api/tasks/missing/questions", ""); status == http.StatusForbidden {
		t.Fatalf("questions refused the phone: %d %s", status, body)
	}
	denied := [][2]string{
		{"GET", "/api/settings/data-dir"}, {"PUT", "/api/settings/data-dir"}, {"PUT", "/api/settings/features"}, {"PUT", "/api/settings/mobile"},
		{"PUT", "/api/model-settings/codex"}, {"POST", "/api/model-settings/codex/connections"}, {"PUT", "/api/inference"}, {"POST", "/api/inference/billing/subscribe"}, {"POST", "/api/inference/sync/privacy"}, {"POST", "/api/account/login"}, {"POST", "/api/account/logout"},
		{"DELETE", "/api/skills/x"}, {"POST", "/api/skills/x/share"}, {"POST", "/api/skills/import"}, {"POST", "/api/connectors/feishu/install"}, {"DELETE", "/api/connectors/feishu"}, {"GET", "/api/debug/prompts"}, {"PUT", "/api/debug/prompts"},
		{"POST", "/api/workspaces"}, {"POST", "/api/workspaces/pick"}, {"POST", "/api/open-url"}, {"POST", "/api/tasks/t1/open"},
		{"POST", "/api/tasks/t1/artifacts/a1/open"}, {"PUT", "/api/tasks/t1/document"}, {"POST", "/api/runtimes/codex/install"}, {"POST", "/api/automations/notify-test"}, {"PUT", "/api/settings/onboarding"}, {"GET", "/api/settings/mobile/direct"}, {"POST", "/api/inference/sync"},
		{"GET", "/"}, {"GET", "/api/mcp/token"},
	}
	for _, item := range denied {
		if status, body := phoneCall(t, session, item[0], item[1], "{}"); status != http.StatusForbidden || !strings.Contains(body, "手机访问不支持") {
			t.Fatalf("%s %s answered %d %s", item[0], item[1], status, body)
		}
	}
	for _, body := range []string{`{"goal":"hi","permission_mode":"full"}`, `{"goal":"hi","device":"laptop"}`} {
		if status, answer := phoneCall(t, session, "POST", "/api/tasks", body); status != http.StatusForbidden {
			t.Fatalf("create %s answered %d %s", body, status, answer)
		}
	}
	// 手机开着任务变化推送时，电脑上能看到有手机页面在看。
	stream, err := session.Do(context.Background(), "GET", "/api/stream", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(stream.Body).ReadString('\n'); err != nil || !strings.HasPrefix(line, "retry:") {
		t.Fatalf("stream line %q err %v", line, err)
	}
	if viewers := s.mobileAccess().view().Viewers; viewers != 1 {
		t.Fatalf("viewers = %d", viewers)
	}
	stream.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for s.mobileAccess().view().Viewers != 0 {
		if time.Now().After(deadline) {
			t.Fatal("viewer count stuck after the phone left")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if view, err = s.mobileAccess().enable(false); err != nil || view.Enabled || view.Status != mobileStatusOff {
		t.Fatalf("view after disabling: %+v err=%v", view, err)
	}
	select {
	case <-session.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("the link stayed up after mobile access was turned off")
	}
	// 开关写在设置文件里：重启后保持关闭。
	again := &mobileAccess{service: s, path: s.mobileAccess().path}
	again.mu.Lock()
	again.load()
	enabled, id := again.settings.Enabled, again.settings.HostID
	again.mu.Unlock()
	if enabled || id != hostID {
		t.Fatalf("saved settings enabled=%v host=%q", enabled, id)
	}
}

// Milo Cloud 拒绝（没订阅）或没登录时开关打不开，并说明原因。
func TestMobileAccessStaysOffWhenNotEntitled(t *testing.T) {
	cloud := newFakeMobileCloud(t)
	s := newMobileService(t, cloud.server.URL, "no-subscription")
	view, err := s.mobileAccess().enable(true)
	if err == nil || !strings.Contains(err.Error(), "订阅") || view.Enabled || view.Status != mobileStatusOff {
		t.Fatalf("enable without a subscription: view=%+v err=%v", view, err)
	}
	signedOut := newMobileService(t, cloud.server.URL, "")
	view, err = signedOut.mobileAccess().enable(true)
	if err == nil || !strings.Contains(err.Error(), "登录") || view.Enabled {
		t.Fatalf("enable while signed out: view=%+v err=%v", view, err)
	}
	// 设置接口把订阅问题标出来，界面据此给出订阅入口。
	request := httptest.NewRequest(http.MethodPut, "/api/settings/mobile", strings.NewReader(`{"enabled":true}`))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:8766"
	recorder := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.registerMobileAccess(mux)
	localOnly(mux).ServeHTTP(recorder, request)
	var answer struct{ Error, Code string }
	if _ = json.Unmarshal(recorder.Body.Bytes(), &answer); recorder.Code != http.StatusPaymentRequired || answer.Code != mobileCodeSubscription || !strings.Contains(answer.Error, "订阅") {
		t.Fatalf("settings answered %d %s", recorder.Code, recorder.Body)
	}
}

// 手机访问的开关本身只能在电脑本机改；经连接转进来的请求在本机接口眼里不是本机请求。
func TestMobileSettingsAreLocalOnly(t *testing.T) {
	s := newMobileService(t, "http://127.0.0.1:1", "good")
	mux := http.NewServeMux()
	s.registerMobileAccess(mux)
	s.registerTasks(mux)
	handler := localOnly(mux)
	for _, target := range []string{"/api/settings/mobile", "/api/tasks"} {
		request := httptest.NewRequest(http.MethodGet, target, nil)
		request.RemoteAddr, request.Host = "192.0.2.1:0", "mobile.milo.invalid"
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Fatalf("%s from outside answered %d", target, recorder.Code)
		}
	}
	request := httptest.NewRequest(http.MethodGet, "/api/tasks/x/permissions", nil)
	request.RemoteAddr, request.Host = "192.0.2.1:0", "mobile.milo.invalid"
	if localWorkspaceRequest(request) {
		t.Fatal("an unmarked outside request passed the local check")
	}
}

// 手机经连接回答 Agent 的提问、批准它的权限请求后，电脑上的这一轮带着答案继续做完。
func TestPhoneAnswersQuestionAndPermissionThroughTheLink(t *testing.T) {
	cloud := newFakeMobileCloud(t)
	s := newMobileService(t, cloud.server.URL, "good")
	agent := &askingAgent{steps: []func(context.Context, runner.AgentRequest) string{
		func(ctx context.Context, r runner.AgentRequest) string {
			answer, err := r.QuestionHandler(ctx, sampleQuestion)
			if err != nil {
				return "error: " + err.Error()
			}
			decision, err := r.PermissionHandler(ctx, runner.ProviderPermissionRequest{RequestID: "p1", SessionID: r.SessionID, ToolUseID: "tu2", Tool: "Bash", Input: json.RawMessage(`{"command":"make release"}`), Reason: "发布"})
			if err != nil {
				return "error: " + err.Error()
			}
			return "选了 " + answer.Answers["q1"][0] + "，权限 " + string(decision)
		},
	}}
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: {Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: agent}}
	}
	created, err := s.Store.CreateTaskInWorkspace("选数据库", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	if _, err := s.mobileAccess().enable(true); err != nil {
		t.Fatal(err)
	}
	<-cloud.hostID
	session := <-cloud.sessions
	if status, body := phoneCall(t, session, "POST", "/api/tasks/"+id+"/messages", `{"message":"开始"}`); status >= 300 {
		t.Fatalf("start from the phone: %d %s", status, body)
	}
	pending := func(kind string) string {
		deadline := time.Now().Add(10 * time.Second)
		for {
			status, body := phoneCall(t, session, "GET", "/api/tasks/"+id+"/"+kind, "")
			var items []struct{ ID string }
			if status == http.StatusOK && json.Unmarshal([]byte(body), &items) == nil && len(items) == 1 {
				return items[0].ID
			}
			if time.Now().After(deadline) {
				t.Fatalf("no pending %s: %d %s", kind, status, body)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	question := pending("questions")
	if status, body := phoneCall(t, session, "POST", "/api/tasks/"+id+"/questions/"+question+"/answer", `{"answers":{"q1":["Postgres"],"q2":["导出"]},"skipped":false}`); status != http.StatusOK {
		t.Fatalf("answer from the phone: %d %s", status, body)
	}
	permission := pending("permissions")
	if status, body := phoneCall(t, session, "POST", "/api/tasks/"+id+"/permissions/"+permission+"/answer", `{"decision":"allow_once"}`); status != http.StatusOK {
		t.Fatalf("permission from the phone: %d %s", status, body)
	}
	deadline := time.Now().Add(20 * time.Second)
	for s.taskActive(id) {
		if time.Now().After(deadline) {
			t.Fatal("the turn did not finish after the phone answered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status, body := phoneCall(t, session, "GET", "/api/tasks/"+id, ""); status != http.StatusOK || !strings.Contains(body, "选了 Postgres，权限 allow_once") {
		t.Fatalf("task after the answers: %d %s", status, body)
	}
}

// 手机能管理任务，但只限安全的那几样：改名、归档等可以，删除、复制、完全访问不行；
// 模型和运行时清单可以读，返回里没有密钥。
func TestPhoneManagesTasksWithinLimits(t *testing.T) {
	cloud := newFakeMobileCloud(t)
	s := newMobileService(t, cloud.server.URL, "good")
	if _, err := (runner.ModelSettingsStore{Root: s.DataDir}).Save("claude-code", runner.ModelSettingsUpdate{Provider: "anthropic", BaseURL: "https://gateway.example.com", Model: "claude-x", APIKey: "sk-secret-do-not-leak"}); err != nil {
		t.Fatal(err)
	}
	created, err := s.Store.CreateTaskInWorkspace("原来的名字", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.mobileAccess().enable(true); err != nil {
		t.Fatal(err)
	}
	<-cloud.hostID
	session := <-cloud.sessions
	manage := "/api/tasks/" + created.ID + "/manage"
	if status, body := phoneCall(t, session, "POST", manage, `{"action":"rename","name":"手机上改的名字"}`); status != http.StatusOK {
		t.Fatalf("rename from the phone: %d %s", status, body)
	}
	if renamed, _ := s.Store.LoadTask(created.ID); renamed == nil || renamed.Name != "手机上改的名字" {
		t.Fatalf("task after rename: %+v", renamed)
	}
	if status, body := phoneCall(t, session, "POST", manage, `{"action":"archive"}`); status != http.StatusOK {
		t.Fatalf("archive from the phone: %d %s", status, body)
	}
	for _, body := range []string{`{"action":"delete"}`, `{"action":"duplicate"}`, `{"action":"delete_workflow","node_ids":["a"]}`, `{"action":"delete_version","artifact_id":"a"}`, `{"action":"set_permission_mode","permission_mode":"full"}`, `{"action":"something_new"}`, `not json`} {
		if status, answer := phoneCall(t, session, "POST", manage, body); status != http.StatusForbidden {
			t.Fatalf("manage %s answered %d %s", body, status, answer)
		}
	}
	if still, err := s.Store.LoadTask(created.ID); err != nil || still == nil {
		t.Fatalf("the task was removed from the phone: %v", err)
	}
	for _, path := range []string{"/api/model-settings", "/api/runtimes", "/api/inference"} {
		status, body := phoneCall(t, session, "GET", path, "")
		if status != http.StatusOK || strings.Contains(body, "sk-secret-do-not-leak") || strings.Contains(body, `"token":"good"`) {
			t.Fatalf("%s answered %d and leaked a secret: %v", path, status, strings.Contains(body, "sk-secret"))
		}
		// 确认读到的是真的设置（有这条连接），只是不带密钥。
		if path == "/api/model-settings" && (!strings.Contains(body, "gateway.example.com") || !strings.Contains(body, `"has_api_key":true`)) {
			t.Fatalf("model settings over the phone: %s", body)
		}
	}
}

// 手机上用的是电脑端同一套界面：它要读的状态（账号、群和角色、自动化、技能、工作目录等）手机读得到，
// 群和角色可以在手机上建；账号令牌不在返回里。
func TestPhoneReadsWhatTheDesktopInterfaceNeeds(t *testing.T) {
	cloud := newFakeMobileCloud(t)
	s := newMobileService(t, cloud.server.URL, "good")
	if _, err := s.mobileAccess().enable(true); err != nil {
		t.Fatal(err)
	}
	<-cloud.hostID
	session := <-cloud.sessions
	for _, path := range []string{"/api/account", "/api/settings/onboarding", "/api/roles", "/api/groups", "/api/automations", "/api/skills", "/api/workspaces", "/api/agent/devices", "/api/debug", "/api/settings/features"} {
		status, body := phoneCall(t, session, "GET", path, "")
		if status != http.StatusOK || strings.Contains(body, `"good"`) {
			t.Fatalf("%s answered %d %s", path, status, body)
		}
	}
	// 建角色的请求到得了角色自己的校验（这里缺运行时绑定，被它退回），而不是被手机白名单挡住。
	if status, body := phoneCall(t, session, "POST", "/api/roles", `{"name":"写手","job":"负责写稿","enabled":true,"avatar":{"glyph":"写","color":"c2"}}`); status == http.StatusForbidden || !strings.Contains(body, "运行时") {
		t.Fatalf("create a role from the phone: %d %s", status, body)
	}
}

// Milo Cloud 配了独立中转服务时，电脑改连那里，配对二维码里的中转地址也指向它；手机网页链接不再给出。
func TestMobileAccessConnectsToAdvertisedRelay(t *testing.T) {
	relay := newFakeMobileCloud(t)
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/mobile/relay" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"url":"`+relay.server.URL+`/"}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(main.Close)
	s := newMobileService(t, main.URL, "good")
	view, err := s.mobileAccess().enable(true)
	if err != nil {
		t.Fatal(err)
	}
	hostID := <-relay.hostID
	if view.Status != mobileStatusOnline || view.URL != "" {
		t.Fatalf("view: %+v", view)
	}
	if got, want := s.mobileDirect().relayURL(), "ws"+strings.TrimPrefix(relay.server.URL, "http")+"/api/mobile/link/"+hostID; got != want {
		t.Fatalf("relay url %q, want %q", got, want)
	}
}
