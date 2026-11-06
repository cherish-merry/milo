package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
)

// builtinServerURL 是打包时内置的团队 Milo 服务地址，由打包脚本通过 -ldflags -X 注入（MILO_SERVER_URL）。
// 设置了它，用户必须先用 Google 账号登录才能使用 Milo，推理服务也固定用这个账号连到这里、不能在设置里修改；
// 为空时（开发或自行构建）不需要登录，推理服务在设置里自行连接。
var builtinServerURL string

const (
	accountPrefix        = "/api/account"
	accountLoginCallback = "/api/account/login/callback"
	accountLoginTTL      = 10 * time.Minute
	// 每隔这么久向服务端核对一次令牌：管理员移除账号或令牌被收回后，几分钟内回到登录页。
	accountCheckInterval = 5 * time.Minute
)

// ActivateWindowLine 是登录完成后后端写给桌面外壳的一行：外壳读到后把 Milo 窗口切到前台。
const ActivateWindowLine = "Milo: bring the window to the front"

func accountServer() string { return strings.TrimSuffix(strings.TrimSpace(builtinServerURL), "/") }
func accountRequired() bool { return accountServer() != "" }
func accountPath(path string) bool {
	return path == accountPrefix || strings.HasPrefix(path, accountPrefix+"/")
}

// accountLogin 是进行中的 Google 登录；同一时间只保留最近一次，新的登录替换旧的。
type accountLogin struct {
	id      string
	login   *remoteturn.GoogleLogin
	expires time.Time
	// status：pending 等浏览器回来，finishing 正在换令牌，done 已登录，failed 失败（message 说明原因）。
	status  string
	message string
	account string
	// redirect 表示登录在界面所在的标签页里进行：完成后把这个标签页带回 Milo，而不是显示结果页。
	redirect bool
}

type accountState struct {
	mu      sync.Mutex
	login   *accountLogin
	checked time.Time
	// notice 是被服务端判定登录失效时给用户的说明，重新登录后清除。
	notice string
}

type accountView struct {
	Required bool   `json:"required"`
	SignedIn bool   `json:"signed_in"`
	Account  string `json:"account,omitempty"`
	Name     string `json:"name,omitempty"`
	Picture  string `json:"picture,omitempty"`
	Server   string `json:"server,omitempty"`
	Notice   string `json:"notice,omitempty"`
	// Desktop 表示界面在桌面外壳里：Google 登录要在系统浏览器里进行（Google 不允许在内嵌网页里登录）。
	Desktop bool `json:"desktop,omitempty"`
}

func (s *Service) registerAccount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/account", s.getAccount)
	mux.HandleFunc("POST /api/account/login", s.startAccountLogin)
	mux.HandleFunc("GET /api/account/login/{id}", s.accountLoginStatus)
	mux.HandleFunc("GET "+accountLoginCallback, s.finishAccountLogin)
	mux.HandleFunc("POST /api/account/logout", s.logoutAccount)
}

// session 返回登录后的连接：推理服务设置里保存着内置服务地址和登录换来的令牌。
func (s *Service) session() (runner.InferenceService, bool) {
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	return service, err == nil && service.Token != "" && service.URL == accountServer()
}

// requireAccount 在内置了团队服务地址时，没登录就只开放登录相关的接口。界面资源照常提供，由界面显示登录页。
func (s *Service) requireAccount(next http.Handler) http.Handler {
	if !accountRequired() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path := r.URL.Path; strings.HasPrefix(path, "/api/") && !accountPath(path) && path != "/api/health" {
			if _, ok := s.session(); !ok {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录 Milo", "login_required": true})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Service) getAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.accountView(r.Context()))
}

// accountView 返回登录状态；距上次核对超过 accountCheckInterval 时先向服务端核对令牌。
// 服务端明确拒绝时退出登录；连不上服务端（离线）时保持登录，本机任务照常可用。
func (s *Service) accountView(ctx context.Context) accountView {
	if !accountRequired() {
		return accountView{}
	}
	view := accountView{Required: true, Server: accountServer(), Desktop: s.Desktop}
	service, ok := s.session()
	s.account.mu.Lock()
	stale := ok && s.Now().Sub(s.account.checked) >= accountCheckInterval
	if stale {
		s.account.checked = s.Now()
	}
	s.account.mu.Unlock()
	if stale {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		profile, err := remoteturn.CheckToken(ctx, service.URL, service.Token)
		cancel()
		switch {
		case errors.Is(err, remoteturn.ErrTokenRejected):
			s.signOut(err.Error())
			ok = false
		case err == nil && profile.Email != "" && (profile.Email != service.Account || profile.Name != service.AccountName || profile.Picture != service.AccountPicture):
			// 账号资料（姓名、头像）在 Google 那边改了：跟着更新。
			account := runner.ServiceAccount{Email: profile.Email, Name: profile.Name, Picture: profile.Picture}
			if (runner.ModelSettingsStore{Root: s.DataDir}).SaveInferenceAccount(service.Token, account) == nil {
				service.Account, service.AccountName, service.AccountPicture = account.Email, account.Name, account.Picture
			}
		}
	}
	if ok {
		view.SignedIn, view.Account, view.Name, view.Picture = true, service.Account, service.AccountName, service.AccountPicture
		return view
	}
	s.account.mu.Lock()
	view.Notice = s.account.notice
	s.account.mu.Unlock()
	return view
}

// signOut 清除本机保存的令牌。notice 非空时在登录页说明原因。
func (s *Service) signOut(notice string) error {
	if _, err := (runner.ModelSettingsStore{Root: s.DataDir}).SaveInferenceService(runner.InferenceServiceUpdate{}); err != nil {
		return err
	}
	s.account.mu.Lock()
	s.account.notice = notice
	s.account.mu.Unlock()
	s.skillSync.Wake()
	return nil
}

// startAccountLogin 在团队服务登记一次 Google 注册或登录，返回浏览器要打开的登录地址。
// 回调地址用界面所在的本机地址（开发时是 Vite，它把 /api 转给后端），授权码只回到这台电脑。
func (s *Service) startAccountLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		// Register 为 true 时是注册：第一次用这个 Google 账号时建用户。
		Register bool `json:"register"`
		// Redirect 为 true 时登录在界面所在的标签页里进行，完成后回到 Milo。
		Redirect bool `json:"redirect"`
	}
	if r.ContentLength != 0 {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, errors.New("invalid login request"))
			return
		}
	}
	if !accountRequired() {
		writeError(w, http.StatusNotFound, errors.New("这个 Milo 版本不需要登录"))
		return
	}
	if !runner.ValidInferenceServiceURL(accountServer()) {
		writeError(w, http.StatusInternalServerError, errors.New("这个 Milo 版本内置的服务地址无效，请联系管理员"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	login, err := remoteturn.StartGoogleLogin(ctx, accountServer(), "http://"+r.Host+accountLoginCallback, input.Register)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	current := &accountLogin{id: s.NewID(), login: login, expires: s.Now().Add(accountLoginTTL), status: "pending", redirect: input.Redirect}
	s.account.mu.Lock()
	s.account.login = current
	s.account.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]string{"id": current.id, "login_url": login.LoginURL})
}

// accountLoginStatus 让登录页轮询登录结果。
func (s *Service) accountLoginStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s.account.mu.Lock()
	current := s.account.login
	var status, message, account string
	if current != nil && current.id == r.PathValue("id") {
		status, message, account = current.status, current.message, current.account
		switch {
		case status == "finishing":
			status = "pending"
		case status == "pending" && !s.Now().Before(current.expires):
			status, message = "failed", "登录超时，请重新登录"
		}
	}
	s.account.mu.Unlock()
	if status == "" {
		writeError(w, http.StatusNotFound, errors.New("这次登录已失效，请重新登录"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status, "error": message, "account": account})
}

// finishAccountLogin 接住浏览器从团队服务带回的授权码，换取令牌并保存。
// 在界面所在的标签页里登录时把这个标签页带回 Milo；在系统浏览器里登录时给一个结果页，并请桌面外壳把窗口切到前台。
func (s *Service) finishAccountLogin(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	state := query.Get("state")
	s.account.mu.Lock()
	current := s.account.login
	ok := current != nil && current.status == "pending" && s.Now().Before(current.expires) && state != "" && subtle.ConstantTimeCompare([]byte(state), []byte(current.login.State)) == 1
	if ok {
		current.status = "finishing"
	}
	s.account.mu.Unlock()
	if !ok {
		remoteturn.WriteLoginPage(w, http.StatusBadRequest, "登录链接已失效", "请回到 Milo，重新点击「使用 Google 账号登录」。")
		return
	}
	result, err := s.completeAccountLogin(r.Context(), current.login, query.Get("code"), query.Get("error"))
	s.account.mu.Lock()
	if err != nil {
		current.status, current.message = "failed", err.Error()
		if current.redirect {
			// 回到 Milo 后在登录页上说明原因。
			s.account.notice = "登录没有完成：" + err.Error()
		}
	} else {
		current.status, current.account = "done", result.Email
		s.account.notice, s.account.checked = "", s.Now()
	}
	s.account.mu.Unlock()
	if current.redirect {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if s.Activate != nil {
		s.Activate()
	}
	if err != nil {
		remoteturn.WriteLoginPage(w, http.StatusBadRequest, "登录没有完成", err.Error()+"。请回到 Milo 重试。")
		return
	}
	message := fmt.Sprintf("账号 %s 已登录。现在可以关闭这个页面，回到 Milo。", result.Email)
	if s.Activate != nil {
		message = fmt.Sprintf("账号 %s 已登录，已切回 Milo 窗口。这个页面可以关闭。", result.Email)
	}
	remoteturn.WriteLoginPage(w, http.StatusOK, "已登录 Milo", message)
}

func (s *Service) completeAccountLogin(ctx context.Context, login *remoteturn.GoogleLogin, code, failure string) (remoteturn.LoginResult, error) {
	if failure != "" {
		return remoteturn.LoginResult{}, errors.New(strings.TrimRight(clipRunes(strings.TrimSpace(failure), 200), "。"))
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := login.Finish(ctx, code)
	if err != nil {
		return remoteturn.LoginResult{}, errors.New(strings.TrimRight(err.Error(), "。"))
	}
	store := runner.ModelSettingsStore{Root: s.DataDir}
	old, _ := store.LoadInferenceService()
	if _, err = store.SaveInferenceLogin(login.ServiceURL, result.Token, runner.ServiceAccount{Email: result.Email, Name: result.Name, Picture: result.Picture}); err != nil {
		return remoteturn.LoginResult{}, errors.New("保存登录失败")
	}
	if old.Token != result.Token {
		revokeInferenceLogin(old)
	}
	// 换了账号：立即按新的账号同步技能。
	s.skillSync.Wake()
	return result, nil
}

// logoutAccount 退出登录：清除本机令牌，并请服务端收回它。
func (s *Service) logoutAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !accountRequired() {
		writeError(w, http.StatusNotFound, errors.New("这个 Milo 版本不需要登录"))
		return
	}
	old, _ := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err := s.signOut(""); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	revokeInferenceLogin(old)
	writeJSON(w, http.StatusOK, s.accountView(r.Context()))
}

// revokeInferenceLogin 请服务端收回不再使用的登录令牌；失败也不影响本机，令牌到期后自然失效。
// 管理员分配的令牌不由客户端收回。
func revokeInferenceLogin(old runner.InferenceService) {
	if old.Account == "" || old.Token == "" || old.URL == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = remoteturn.Logout(ctx, old.URL, old.Token)
	}()
}
