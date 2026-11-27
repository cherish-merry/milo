package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
)

// fakeAccountServer 代替团队服务的登录接口：登记登录、用授权码和校验串换令牌、核对令牌、收回令牌。
type fakeAccountServer struct {
	mu        sync.Mutex
	challenge string
	redirect  string
	intent    string
	issued    int
	// me 是核对令牌时的回答，name 是账号当前的姓名。
	me      int
	name    string
	revoked chan string
	// methods 是 /api/auth/methods 的回答；为空时按旧版服务回 404。
	methods string
}

func (d *fakeAccountServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch r.URL.Path {
	case "/api/auth/google/login":
		var input struct {
			CodeChallenge string `json:"code_challenge"`
			RedirectURI   string `json:"redirect_uri"`
			Intent        string `json:"intent"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		d.challenge, d.redirect, d.intent = input.CodeChallenge, input.RedirectURI, input.Intent
		_ = json.NewEncoder(w).Encode(map[string]string{"login_url": "https://milo.example/auth/google/start?login=x"})
	case "/api/auth/google/token":
		var input struct {
			Code     string `json:"code"`
			Verifier string `json:"code_verifier"`
		}
		_ = json.NewDecoder(r.Body).Decode(&input)
		sum := sha256.Sum256([]byte(input.Verifier))
		if input.Code != "c1" || base64.RawURLEncoding.EncodeToString(sum[:]) != d.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"授权码无效或已过期，请重新登录"}`))
			return
		}
		d.issued++
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "milo-t" + string(rune('0'+d.issued)), "user": "alice@example.com", "email": "alice@example.com", "name": "Alice", "picture": "https://lh3.googleusercontent.com/a/alice", "expires_at": time.Now().Add(time.Hour)})
	case "/api/auth/me":
		w.WriteHeader(d.me)
		_ = json.NewEncoder(w).Encode(map[string]string{"user": "alice@example.com", "email": "alice@example.com", "name": d.name, "picture": "https://lh3.googleusercontent.com/a/alice"})
	case "/api/auth/methods":
		if d.methods == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(d.methods))
	case "/api/auth/logout":
		d.revoked <- r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (d *fakeAccountServer) answer(status int) {
	d.mu.Lock()
	d.me = status
	d.mu.Unlock()
}

type accountHarness struct {
	t       *testing.T
	s       *Service
	handler http.Handler
	now     time.Time
}

func newAccountHarness(t *testing.T, server string) *accountHarness {
	t.Setenv("MILO_SERVER_URL", "")
	previous := builtinServerURL
	builtinServerURL = server
	t.Cleanup(func() { builtinServerURL = previous })
	h := &accountHarness{t: t, now: time.Now()}
	h.s = &Service{DataDir: t.TempDir(), Now: func() time.Time { return h.now }, NewID: newUUID, skillSync: &skillsync.Engine{}}
	mux := http.NewServeMux()
	h.s.registerInference(mux)
	h.s.registerAccount(mux)
	mux.HandleFunc("GET /api/tasks", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, []string{}) })
	h.handler = localOnly(mux)
	return h
}

func (h *accountHarness) call(method, target, body string, crossSite bool) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
	if crossSite {
		request.Header.Set("Sec-Fetch-Site", "cross-site")
		request.Header.Set("Sec-Fetch-Mode", "navigate")
	} else {
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		request.Header.Set("Origin", "http://127.0.0.1:1423")
	}
	recorder := httptest.NewRecorder()
	h.handler.ServeHTTP(recorder, request)
	return recorder
}

func (h *accountHarness) account() accountView {
	var view accountView
	_ = json.Unmarshal(h.call(http.MethodGet, "/api/account", "", false).Body.Bytes(), &view)
	return view
}

// signIn 走一遍登录：连接推理服务时发起，浏览器从推理服务跳回本机回调。body 为空时登录当前连接的（或默认的）服务。
func (h *accountHarness) signIn(body string) string {
	h.t.Helper()
	response := h.call(http.MethodPost, "/api/account/login", body, false)
	var started struct {
		ID       string `json:"id"`
		LoginURL string `json:"login_url"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &started)
	if response.Code != http.StatusOK || started.LoginURL == "" {
		h.t.Fatalf("start answered %d %s", response.Code, response.Body)
	}
	if code := h.call(http.MethodGet, accountLoginCallback+"?state=wrong&code=c1", "", true).Code; code != http.StatusBadRequest {
		h.t.Fatalf("wrong state answered %d", code)
	}
	state := url.QueryEscape(h.s.account.login.login.State)
	response = h.call(http.MethodGet, accountLoginCallback+"?state="+state+"&code=c1", "", true)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "alice@example.com") {
		h.t.Fatalf("callback answered %d %s", response.Code, response.Body)
	}
	if body := h.call(http.MethodGet, "/api/account/login/"+started.ID, "", false).Body.String(); !strings.Contains(body, `"status":"done"`) {
		h.t.Fatalf("login should be done: %s", body)
	}
	return started.ID
}

// 不登录也能用 Milo；连接推理服务时按服务端给的方式用 Google 登录，令牌被服务端拒绝时只断开推理服务。
func TestInferenceLoginIsOptional(t *testing.T) {
	remote := &fakeAccountServer{me: http.StatusOK, revoked: make(chan string, 4), methods: `{"google":true,"token":false}`}
	server := httptest.NewServer(remote)
	defer server.Close()
	h := newAccountHarness(t, server.URL+"/")

	if view := h.account(); view.SignedIn {
		t.Fatalf("unexpected account before login: %+v", view)
	}
	if code := h.call(http.MethodGet, "/api/tasks", "", false).Code; code != http.StatusOK {
		t.Fatalf("local features must work without signing in, answered %d", code)
	}
	// 只有登录回调放行跨站导航。
	if code := h.call(http.MethodGet, "/api/account", "", true).Code; code != http.StatusForbidden {
		t.Fatalf("cross-site request to another route answered %d", code)
	}
	// 认证方式由推理服务决定，本机照着显示。
	if body := h.call(http.MethodGet, "/api/inference/auth", "", false).Body.String(); !strings.Contains(body, `"google":true`) || !strings.Contains(body, `"token":false`) {
		t.Fatalf("auth methods %s", body)
	}
	remote.mu.Lock()
	remote.methods = ""
	remote.mu.Unlock()
	if body := h.call(http.MethodGet, "/api/inference/auth", "", false).Body.String(); !strings.Contains(body, `"legacy":true`) {
		t.Fatalf("an older service should offer both methods: %s", body)
	}
	// 界面不能指定地址：请求里带 url 被拒绝。
	if code := h.call(http.MethodPost, "/api/account/login", `{"url":"https://evil.example"}`, false).Code; code != http.StatusBadRequest {
		t.Fatalf("login with a typed address answered %d", code)
	}

	h.signIn("")
	if remote.redirect != "http://127.0.0.1:1423"+accountLoginCallback {
		t.Fatalf("callback address %q", remote.redirect)
	}
	if view := h.account(); !view.SignedIn || view.Account != "alice@example.com" {
		t.Fatalf("unexpected account after login: %+v", view)
	}
	if body := h.call(http.MethodGet, "/api/inference", "", false).Body.String(); !strings.Contains(body, `"connected":true`) || !strings.Contains(body, `"account":"alice@example.com"`) || strings.Contains(body, "milo-t1") || strings.Contains(body, server.URL) || strings.Contains(body, "127.0.0.1") {
		t.Fatalf("unexpected inference settings %s", body)
	}

	// 离线（服务端没有明确拒绝）时保持登录。
	remote.answer(http.StatusServiceUnavailable)
	h.now = h.now.Add(accountCheckInterval)
	if view := h.account(); !view.SignedIn {
		t.Fatal("an unreachable server must not sign the user out")
	}
	// 服务端拒绝令牌（账号被移除、令牌被收回或管理员关了这种认证方式）：断开推理服务并说明原因，本机功能照常。
	remote.answer(http.StatusUnauthorized)
	h.now = h.now.Add(accountCheckInterval)
	if view := h.account(); view.SignedIn || !strings.Contains(view.Notice, "登录已过期") {
		t.Fatalf("a rejected token should sign out: %+v", view)
	}
	if code := h.call(http.MethodGet, "/api/tasks", "", false).Code; code != http.StatusOK {
		t.Fatalf("api after the token was rejected answered %d", code)
	}
	if body := h.call(http.MethodGet, "/api/inference/models", "", false).Body.String(); !strings.Contains(body, `"configured":false`) {
		t.Fatalf("Milo Cloud should be disconnected: %s", body)
	}

	// 重新登录后提示清除；退出登录时请服务端收回令牌。
	remote.answer(http.StatusOK)
	h.signIn("")
	if view := h.account(); !view.SignedIn || view.Notice != "" {
		t.Fatalf("unexpected account after signing in again: %+v", view)
	}
	response := h.call(http.MethodPost, "/api/account/logout", "", false)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"signed_in":false`) {
		t.Fatalf("logout answered %d %s", response.Code, response.Body)
	}
	select {
	case header := <-remote.revoked:
		if header != "Bearer milo-t2" {
			t.Fatalf("revoked %q", header)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("token was not revoked on logout")
	}
}

// 推理服务的地址是打包内置的唯一入口：界面拿不到地址，也不能换成别的地址；没有内置入口时不能连接。
func TestServiceAddressIsBuiltinAndHidden(t *testing.T) {
	remote := &fakeAccountServer{me: http.StatusOK, revoked: make(chan string, 4)}
	server := httptest.NewServer(remote)
	defer server.Close()
	h := newAccountHarness(t, server.URL+"/")
	if code := h.call(http.MethodGet, "/api/tasks", "", false).Code; code != http.StatusOK {
		t.Fatalf("api answered %d", code)
	}
	if body := h.call(http.MethodGet, "/api/inference", "", false).Body.String(); !strings.Contains(body, `"available":true`) || strings.Contains(body, "url") || strings.Contains(body, "127.0.0.1") {
		t.Fatalf("inference settings must not expose the address: %s", body)
	}
	if body := h.call(http.MethodGet, "/api/account", "", false).Body.String(); strings.Contains(body, "127.0.0.1") {
		t.Fatalf("account must not expose the address: %s", body)
	}
	h.signIn("")
	// 填令牌连接：地址总是内置入口，请求里带地址被拒绝。
	if code := h.call(http.MethodPut, "/api/inference", `{"url":"https://milo.example","token":"milo-admin"}`, false).Code; code != http.StatusBadRequest {
		t.Fatalf("a typed address answered %d", code)
	}
	if code := h.call(http.MethodPut, "/api/inference", `{"token":"milo-admin"}`, false).Code; code != http.StatusOK {
		t.Fatalf("token connect answered %d", code)
	}
	saved, _ := (runner.ModelSettingsStore{Root: h.s.DataDir}).LoadInferenceService()
	if saved.URL != server.URL || saved.Token != "milo-admin" {
		t.Fatalf("token should connect the built-in service: %+v", saved)
	}
	if view := h.account(); view.SignedIn {
		t.Fatalf("a typed token is not a Google login: %+v", view)
	}
	if code := h.call(http.MethodPut, "/api/inference", `{"disconnect":true}`, false).Code; code != http.StatusOK {
		t.Fatalf("disconnect answered %d", code)
	}
	if body := h.call(http.MethodGet, "/api/inference", "", false).Body.String(); !strings.Contains(body, `"connected":false`) {
		t.Fatalf("should be disconnected: %s", body)
	}

	// 以前连着别的地址：启动时丢掉，按内置入口重新登录。
	store := runner.ModelSettingsStore{Root: h.s.DataDir}
	if _, err := store.SaveInferenceService(runner.InferenceServiceUpdate{URL: "https://old.example", Token: "milo-old"}); err != nil {
		t.Fatal(err)
	}
	pinInferenceService(h.s.DataDir)
	if saved, _ := store.LoadInferenceService(); saved.URL != "" || saved.Token != "" {
		t.Fatalf("a connection to another address should be dropped: %+v", saved)
	}

	// 没有内置入口：不能连接，也不能登录。
	builtinServerURL = ""
	if body := h.call(http.MethodGet, "/api/inference", "", false).Body.String(); !strings.Contains(body, `"available":false`) {
		t.Fatalf("no built-in service: %s", body)
	}
	for _, call := range [][3]string{{http.MethodGet, "/api/inference/auth", ""}, {http.MethodPost, "/api/account/login", ""}, {http.MethodPut, "/api/inference", `{"token":"milo-admin"}`}} {
		if code := h.call(call[0], call[1], call[2], false).Code; code != http.StatusConflict {
			t.Fatalf("%s %s without a built-in service answered %d", call[0], call[1], code)
		}
	}
}

func TestInferenceSettingsKeepAccountOnlyWithItsToken(t *testing.T) {
	store := runner.ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.SaveInferenceLogin("https://milo.example", "milo-t1", runner.ServiceAccount{Email: "alice@example.com"}); err != nil {
		t.Fatal(err)
	}
	kept, err := store.SaveInferenceService(runner.InferenceServiceUpdate{URL: "https://milo.example/"})
	if err != nil || kept.Account != "alice@example.com" || kept.Token != "milo-t1" {
		t.Fatalf("saving the same service should keep the login: %+v %v", kept, err)
	}
	replaced, err := store.SaveInferenceService(runner.InferenceServiceUpdate{URL: "https://milo.example", Token: "milo-admin"})
	if err != nil || replaced.Account != "" || replaced.Token != "milo-admin" {
		t.Fatalf("a typed token is not a Google login: %+v %v", replaced, err)
	}
}

// 浏览器里在界面所在的标签页登录：完成后这个标签页回到 Milo；失败时回到登录页说明原因。
func TestAccountLoginInTheSameTab(t *testing.T) {
	remote := &fakeAccountServer{me: http.StatusOK, name: "Alice", revoked: make(chan string, 4)}
	server := httptest.NewServer(remote)
	defer server.Close()
	h := newAccountHarness(t, server.URL)
	start := func(body string) {
		t.Helper()
		if response := h.call(http.MethodPost, "/api/account/login", body, false); response.Code != http.StatusOK {
			t.Fatalf("start answered %d %s", response.Code, response.Body)
		}
	}

	start(`{"register":true,"redirect":true}`)
	if remote.intent != "register" {
		t.Fatalf("intent %q", remote.intent)
	}
	state := url.QueryEscape(h.s.account.login.login.State)
	response := h.call(http.MethodGet, accountLoginCallback+"?state="+state+"&error="+url.QueryEscape("Google 账号 a@x 还没有注册 Milo，请先点「注册」"), "", true)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/" {
		t.Fatalf("failed callback answered %d %v", response.Code, response.Header())
	}
	if view := h.account(); view.SignedIn || !strings.Contains(view.Notice, "还没有注册") {
		t.Fatalf("the reason should show on the login page: %+v", view)
	}

	start(`{"redirect":true}`)
	if remote.intent != "login" {
		t.Fatalf("intent %q", remote.intent)
	}
	state = url.QueryEscape(h.s.account.login.login.State)
	response = h.call(http.MethodGet, accountLoginCallback+"?state="+state+"&code=c1", "", true)
	if response.Code != http.StatusFound || response.Header().Get("Location") != "/" {
		t.Fatalf("callback answered %d %v", response.Code, response.Header())
	}
	if view := h.account(); !view.SignedIn || view.Notice != "" || view.Name != "Alice" || view.Picture != "https://lh3.googleusercontent.com/a/alice" || view.Desktop {
		t.Fatalf("unexpected account after login: %+v", view)
	}

	// 账号在 Google 改了姓名：下次核对令牌时跟着更新。
	remote.mu.Lock()
	remote.name = "Alice Zhang"
	remote.mu.Unlock()
	h.now = h.now.Add(accountCheckInterval)
	if view := h.account(); view.Name != "Alice Zhang" {
		t.Fatalf("profile not refreshed: %+v", view)
	}
}

// 桌面端在系统浏览器里登录：完成后给结果页，并请外壳把窗口切到前台。
func TestAccountLoginInTheDesktopShell(t *testing.T) {
	remote := &fakeAccountServer{me: http.StatusOK, revoked: make(chan string, 4)}
	server := httptest.NewServer(remote)
	defer server.Close()
	h := newAccountHarness(t, server.URL)
	activated := 0
	h.s.Desktop, h.s.Activate = true, func() { activated++ }
	if view := h.account(); !view.Desktop {
		t.Fatalf("the interface should know it runs in the desktop shell: %+v", view)
	}
	h.signIn("")
	if activated != 1 {
		t.Fatalf("window activated %d times", activated)
	}
}

// 微信登录：账号没有邮箱，本机按服务端的用户名记下，界面显示微信昵称；核对令牌时昵称跟着更新。
func TestAccountLoginWithWeChat(t *testing.T) {
	var mu sync.Mutex
	var challenge, name = "", "老王"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/auth/wechat/login":
			var input map[string]string
			_ = json.NewDecoder(r.Body).Decode(&input)
			if _, ok := input["intent"]; ok {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			challenge = input["code_challenge"]
			_ = json.NewEncoder(w).Encode(map[string]string{"login_url": "https://milo.example/auth/wechat/start?login=x"})
		case "/api/auth/wechat/token":
			var input struct {
				Code     string `json:"code"`
				Verifier string `json:"code_verifier"`
			}
			_ = json.NewDecoder(r.Body).Decode(&input)
			sum := sha256.Sum256([]byte(input.Verifier))
			if input.Code != "c1" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "milo-wx", "user": "wechat-0123456789ab", "provider": "wechat", "name": name, "picture": "https://thirdwx.qlogo.cn/mmopen/wang/132", "expires_at": time.Now().Add(time.Hour)})
		case "/api/auth/me":
			_ = json.NewEncoder(w).Encode(map[string]string{"user": "wechat-0123456789ab", "provider": "wechat", "name": name, "picture": "https://thirdwx.qlogo.cn/mmopen/wang/132"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	h := newAccountHarness(t, server.URL)
	if response := h.call(http.MethodPost, "/api/account/login", `{"provider":"weibo"}`, false); response.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider answered %d", response.Code)
	}
	if response := h.call(http.MethodPost, "/api/account/login", `{"provider":"wechat"}`, false); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "/auth/wechat/start") {
		t.Fatalf("start answered %d %s", response.Code, response.Body)
	}
	state := url.QueryEscape(h.s.account.login.login.State)
	response := h.call(http.MethodGet, accountLoginCallback+"?state="+state+"&code=c1", "", true)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "微信用户「老王」") {
		t.Fatalf("callback answered %d %s", response.Code, response.Body)
	}
	if view := h.account(); !view.SignedIn || view.Provider != "wechat" || view.Account != "wechat-0123456789ab" || view.Name != "老王" || view.Picture != "https://thirdwx.qlogo.cn/mmopen/wang/132" {
		t.Fatalf("unexpected account after wechat login: %+v", view)
	}
	mu.Lock()
	name = "王大锤"
	mu.Unlock()
	h.now = h.now.Add(accountCheckInterval)
	if view := h.account(); view.Name != "王大锤" || view.Provider != "wechat" {
		t.Fatalf("wechat profile not refreshed: %+v", view)
	}
}
