package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
)

// defaultServerURL 是官方 Milo Cloud 的入口：打包时没有指定 MILO_SERVER_URL，就连这里。
const defaultServerURL = "https://service.amilo.top"

// builtinServerURL 是内置的推理服务入口（调度服务）地址：默认是官方 Milo Cloud；打包脚本设了 MILO_SERVER_URL 时
// 通过 -ldflags -X 换成那个地址（比如本机测试服务 http://127.0.0.1:8800），设成空（-X …builtinServerURL=）则不带 Milo Cloud。
// 客户端只连这一个入口：界面不显示、也不让用户填写地址；登录、模型目录、订阅、技能同步地址都向它要。
// 本机开发时可以用环境变量 MILO_SERVER_URL 临时覆盖（见 serviceURL）。
//
// 不登录也能使用 Milo 的本机功能；只有连接推理服务时才要认证。用什么方式认证（Google 登录 / 微信登录 / 访问令牌）
// 由推理服务决定：连接前读它的 /api/auth/methods，客户端照着显示，本机不决定要不要登录。
// 这里的「账号」就是推理服务的 Google 或微信登录：登录换来的令牌保存在推理服务设置里，退出登录就是断开推理服务。
var builtinServerURL = defaultServerURL

const (
	accountPrefix        = "/api/account"
	accountLoginCallback = "/api/account/login/callback"
	accountLoginTTL      = 10 * time.Minute
	// 每隔这么久向服务端核对一次令牌：管理员移除账号或令牌被收回后，几分钟内回到登录页。
	accountCheckInterval = 5 * time.Minute
)

// errNoService：这个版本没有内置推理服务入口（打包时把 MILO_SERVER_URL 显式设成了空）。
var errNoService = errors.New("这个版本的 Milo 没有配置 Milo Cloud，只能使用本机运行时")

// ActivateWindowLine 是登录完成后后端写给桌面外壳的一行：外壳读到后把 Milo 窗口切到前台。
const ActivateWindowLine = "Milo: bring the window to the front"

// serviceURL 是推理服务入口的地址：环境变量 MILO_SERVER_URL（本机开发用）优先，否则用打包内置的地址。
// 为空表示这个版本没有内置推理服务，只能用本机运行时。
func serviceURL() string {
	value := os.Getenv("MILO_SERVER_URL")
	if strings.TrimSpace(value) == "" {
		value = builtinServerURL
	}
	return strings.TrimSuffix(strings.TrimSpace(value), "/")
}

// pinInferenceService 在启动时丢掉连着别的地址的旧连接（以前允许用户自己填地址）：
// 那个令牌属于另一个服务，不再使用，用户按内置入口重新登录。没有内置入口时不动。
func pinInferenceService(dataDir string) {
	target := serviceURL()
	if target == "" {
		return
	}
	store := runner.ModelSettingsStore{Root: dataDir}
	saved, err := store.LoadInferenceService()
	if err != nil || saved.URL == "" || saved.URL == target {
		return
	}
	if _, err := store.SaveInferenceService(runner.InferenceServiceUpdate{}); err == nil {
		revokeInferenceLogin(saved)
	}
}

// accountLogin 是进行中的 Google 或微信登录；同一时间只保留最近一次，新的登录替换旧的。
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
	// previous 是发起登录时的推理服务地址：登录到另一个服务后，原来的令牌请原服务收回。
	previous runner.InferenceService
}

type accountState struct {
	mu      sync.Mutex
	login   *accountLogin
	checked time.Time
	// notice 是被服务端判定登录失效时给用户的说明，重新登录后清除。
	notice string
}

// accountView 是推理服务的登录状态：SignedIn 表示用 Google 或微信账号连着推理服务（填写令牌连接时为 false）。
// Provider 为 wechat 时是微信登录，Account 是服务端的用户名而不是邮箱。
type accountView struct {
	SignedIn bool   `json:"signed_in"`
	Account  string `json:"account,omitempty"`
	Name     string `json:"name,omitempty"`
	Picture  string `json:"picture,omitempty"`
	Provider string `json:"provider,omitempty"`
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

// session 返回推理服务的连接：服务地址和令牌（Google 登录换来的，或填写的）。
func (s *Service) session() (runner.InferenceService, bool) {
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	return service, err == nil && service.Token != "" && service.URL != ""
}

func (s *Service) getAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.accountView(r.Context()))
}

// accountView 返回登录状态；距上次核对超过 accountCheckInterval 时先向服务端核对令牌。
// 服务端明确拒绝时断开推理服务（本机功能照常可用），下次连接时重新认证；连不上服务端（离线）时保持连接。
func (s *Service) accountView(ctx context.Context) accountView {
	view := accountView{Desktop: s.Desktop}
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
		case err == nil && loginAccount(profile) != "" && (loginAccount(profile) != service.Account || profile.Name != service.AccountName || profile.Picture != service.AccountPicture || profile.Provider != service.AccountProvider):
			// 账号资料（姓名、头像）在 Google 或微信那边改了：跟着更新。
			account := runner.ServiceAccount{Email: loginAccount(profile), Name: profile.Name, Picture: profile.Picture, Provider: profile.Provider}
			if (runner.ModelSettingsStore{Root: s.DataDir}).SaveInferenceAccount(service.Token, account) == nil {
				service.Account, service.AccountName, service.AccountPicture, service.AccountProvider = account.Email, account.Name, account.Picture, account.Provider
			}
		}
	}
	if ok && service.Account != "" {
		view.SignedIn, view.Account, view.Name, view.Picture, view.Provider = true, service.Account, service.AccountName, service.AccountPicture, service.AccountProvider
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

// loginAccount 是本机记下的账号标识：Google 登录是邮箱；微信账号没有邮箱，用服务端的用户名。
func loginAccount(profile remoteturn.Profile) string {
	if profile.Provider == remoteturn.ProviderWeChat {
		return profile.User
	}
	return profile.Email
}

// startAccountLogin 在推理服务登记一次 Google 或微信的注册、登录，返回浏览器要打开的登录地址。
// 回调地址用界面所在的本机地址（开发时是 Vite，它把 /api 转给后端），授权码只回到这台电脑。
func (s *Service) startAccountLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		// Register 为 true 时是注册：第一次用这个 Google 账号时建用户。
		Register bool `json:"register"`
		// Redirect 为 true 时登录在界面所在的标签页里进行，完成后回到 Milo。
		Redirect bool `json:"redirect"`
		// Provider 是登录方式：空或 google 是 Google，wechat 是微信扫码。
		Provider string `json:"provider"`
	}
	if r.ContentLength != 0 {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil {
			writeError(w, http.StatusBadRequest, errors.New("invalid login request"))
			return
		}
	}
	store := runner.ModelSettingsStore{Root: s.DataDir}
	previous, _ := store.LoadInferenceService()
	target := serviceURL()
	if target == "" {
		writeError(w, http.StatusConflict, errNoService)
		return
	}
	if input.Provider != "" && input.Provider != "google" && input.Provider != remoteturn.ProviderWeChat {
		writeError(w, http.StatusBadRequest, errors.New("invalid login request"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var login *remoteturn.GoogleLogin
	var err error
	if input.Provider == remoteturn.ProviderWeChat {
		login, err = remoteturn.StartWeChatLogin(ctx, target, "http://"+r.Host+accountLoginCallback)
	} else {
		login, err = remoteturn.StartGoogleLogin(ctx, target, "http://"+r.Host+accountLoginCallback, input.Register)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	current := &accountLogin{id: s.NewID(), login: login, expires: s.Now().Add(accountLoginTTL), status: "pending", redirect: input.Redirect, previous: previous}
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
		remoteturn.WriteLoginPage(w, http.StatusBadRequest, "登录链接已失效", "请回到 Milo，重新点击登录。")
		return
	}
	result, err := s.completeAccountLogin(r.Context(), current, query.Get("code"), query.Get("error"))
	s.account.mu.Lock()
	if err != nil {
		current.status, current.message = "failed", err.Error()
		if current.redirect {
			// 回到 Milo 后在登录页上说明原因。
			s.account.notice = "登录没有完成：" + err.Error()
		}
	} else {
		current.status, current.account = "done", loginAccount(result.Profile)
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
	who := result.Email
	if result.Provider == remoteturn.ProviderWeChat {
		who = "微信用户「" + result.Name + "」"
	}
	message := fmt.Sprintf("账号 %s 已登录。现在可以关闭这个页面，回到 Milo。", who)
	if s.Activate != nil {
		message = fmt.Sprintf("账号 %s 已登录，已切回 Milo 窗口。这个页面可以关闭。", who)
	}
	remoteturn.WriteLoginPage(w, http.StatusOK, "已登录 Milo Cloud", message)
}

func (s *Service) completeAccountLogin(ctx context.Context, current *accountLogin, code, failure string) (remoteturn.LoginResult, error) {
	login := current.login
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
	if old.Token == "" {
		old = current.previous
	}
	if _, err = store.SaveInferenceLogin(login.ServiceURL, result.Token, runner.ServiceAccount{Email: loginAccount(result.Profile), Name: result.Name, Picture: result.Picture, Provider: result.Provider}); err != nil {
		return remoteturn.LoginResult{}, errors.New("保存登录失败")
	}
	if old.Token != result.Token {
		revokeInferenceLogin(old)
	}
	// 换了账号：立即按新的账号同步技能。
	s.skillSync.Wake()
	// 开着手机访问的话，用新的登录马上重连。
	s.mobileAccess().nudge()
	return result, nil
}

// logoutAccount 退出登录：断开推理服务、清除本机令牌，并请服务端收回它。本机功能照常可用。
func (s *Service) logoutAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	old, _ := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err := s.signOut(""); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	revokeInferenceLogin(old)
	s.mobileAccess().nudge()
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
