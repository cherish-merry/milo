package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
)

// larkScopePattern 是飞书开放平台权限名的形状，例如 space:folder:create、im:message:send_as_bot。
var larkScopePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(:[a-z0-9_.-]+)+$`)

// authCommand 在 dir（为空时沿用后端的当前目录）里运行一次 lark-cli。
type authCommand func(ctx context.Context, dir string, args ...string) ([]byte, error)

func runLarkAuthCommand(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := platform.CommandContext(ctx, "lark-cli", args...)
	cmd.Dir = dir
	// lark-cli 会调用 security 从钥匙串读主密钥，npm 版还多一层 node 包装进程。超时时结束整个进程组，
	// 否则留下的 security 会一直挂着钥匙串解锁弹窗。
	platform.PrepareCommand(cmd)
	cmd.Cancel = func() error { return platform.KillCommand(cmd) }
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}

type authSession struct {
	ID         string
	DeviceCode string
	ClientID   string
	ExpiresAt  time.Time
	Interval   int
	URL        string
	UserCode   string
	Provider   string
	// Scopes 是本次申请、需要确认已授予的飞书权限；Created 用来判断令牌是不是这次授权换来的。
	Scopes  []string
	Created time.Time
	// Finished/Failure 记录后台等待授权的 lark-cli 是否已经返回，以及失败时的说明。
	Finished bool
	Failure  string
	// cancel 结束为该会话在后台等待授权的 lark-cli 进程；没有后台进程时为 nil。
	cancel context.CancelFunc
}

type authRegistry struct {
	mu       sync.Mutex
	sessions map[string]authSession
}

func newAuthRegistry() *authRegistry { return &authRegistry{sessions: map[string]authSession{}} }

// put 登记新会话，同时清理已过期的会话；replace 为 true 时还会结束同一 provider 的旧会话及其后台进程。
func (r *authRegistry) put(session authSession, now time.Time, replace bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, old := range r.sessions {
		if !now.Before(old.ExpiresAt) || replace && old.Provider == session.Provider {
			if old.cancel != nil {
				old.cancel()
			}
			delete(r.sessions, id)
		}
	}
	r.sessions[session.ID] = session
}

func (r *authRegistry) get(id string) (authSession, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	session, ok := r.sessions[id]
	return session, ok
}

// finish 记下后台授权进程已返回；会话已被替换或删除时什么也不做。
func (r *authRegistry) finish(id, failure string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if session, ok := r.sessions[id]; ok {
		session.Finished, session.Failure = true, failure
		r.sessions[id] = session
	}
}

func (r *authRegistry) remove(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if session, ok := r.sessions[id]; ok {
		if session.cancel != nil {
			session.cancel()
		}
		delete(r.sessions, id)
	}
}

func (s *Service) registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/lark", permissionLocalOnly(s.larkAuthStatus))
	mux.HandleFunc("POST /api/auth/lark/start", permissionLocalOnly(s.startLarkAuth))
	mux.HandleFunc("POST /api/auth/lark/{id}/poll", permissionLocalOnly(s.pollLarkAuth))
	mux.HandleFunc("GET /api/auth/lark/{id}/qrcode", permissionLocalOnly(s.larkAuthQRCode))
}

type larkAuthStatusValue struct {
	AppID      string `json:"appId"`
	Brand      string `json:"brand"`
	Identities struct {
		User struct {
			Verified  bool   `json:"verified"`
			Scope     string `json:"scope"`
			GrantedAt string `json:"grantedAt"`
		} `json:"user"`
	} `json:"identities"`
}

// requestedLarkScopes 只保留形状合法、去重后的权限名，最多 20 个；都不合法时为空，只要求重新登录。
func requestedLarkScopes(values []string) []string {
	var scopes []string
	for _, value := range values {
		scope := strings.TrimSpace(value)
		if larkScopePattern.MatchString(scope) && !slices.Contains(scopes, scope) && len(scopes) < 20 {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

func missingLarkScopes(value larkAuthStatusValue, required []string) []string {
	if !value.Identities.User.Verified {
		return append([]string(nil), required...)
	}
	granted := strings.Fields(value.Identities.User.Scope)
	var missing []string
	for _, scope := range required {
		if !slices.Contains(granted, scope) {
			missing = append(missing, scope)
		}
	}
	return missing
}

// larkScopeConsoleURL 是飞书开放平台为应用申请权限的页面，链接格式与 lark-cli 报权限缺失时给出的一致。
func larkScopeConsoleURL(value larkAuthStatusValue, scopes []string) string {
	if value.AppID == "" {
		return ""
	}
	host := "open.feishu.cn"
	if value.Brand == "lark" {
		host = "open.larksuite.com"
	}
	return "https://" + host + "/page/scope-apply?clientID=" + url.QueryEscape(value.AppID) + "&scopes=" + url.QueryEscape(strings.Join(scopes, ","))
}

func (s *Service) readLarkAuthStatus(ctx context.Context) (larkAuthStatusValue, error) {
	out, err := s.larkAuthCommand(ctx, "", "auth", "status", "--json", "--verify")
	var value larkAuthStatusValue
	if err != nil || json.Unmarshal(out, &value) != nil {
		return value, errors.New("unable to check Feishu authorization")
	}
	return value, nil
}

func (s *Service) larkAuthStatus(w http.ResponseWriter, r *http.Request) {
	value, err := s.readLarkAuthStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	missing := missingLarkScopes(value, requestedLarkScopes(strings.Split(r.URL.Query().Get("scope"), ",")))
	writeJSON(w, http.StatusOK, map[string]any{"provider": "lark", "authenticated": value.Identities.User.Verified && len(missing) == 0, "missing": missing})
}

func (s *Service) startLarkAuth(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Scopes []string `json:"scopes"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var scopeArgs []string
	if scopes := requestedLarkScopes(input.Scopes); len(scopes) > 0 {
		scopeArgs = []string{"--scope", strings.Join(scopes, " ")}
	}
	session, err := s.startLarkDeviceLogin(r.Context(), context.Background(), "lark", scopeArgs...)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": session.ID, "provider": "lark", "state": "pending", "verification_url": session.URL, "user_code": session.UserCode, "expires_at": session.ExpiresAt, "poll_interval": session.Interval, "qrcode_url": "/api/auth/lark/" + session.ID + "/qrcode"})
}

// startLarkDeviceLogin 发起设备码登录，并在后台等待用户在飞书里完成授权；取消 wait 即放弃等待。
func (s *Service) startLarkDeviceLogin(ctx, wait context.Context, provider string, scopeArgs ...string) (authSession, error) {
	args := append(append([]string{"auth", "login"}, scopeArgs...), "--no-wait", "--json")
	out, err := s.larkAuthCommand(ctx, "", args...)
	var value struct {
		DeviceCode              string `json:"device_code"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
		UserCode                string `json:"user_code"`
		VerificationURL         string `json:"verification_url"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
	}
	if err != nil || json.Unmarshal(out, &value) != nil || value.DeviceCode == "" {
		return authSession{}, errors.New("unable to start Feishu authorization")
	}
	verificationURL := value.VerificationURL
	if verificationURL == "" {
		verificationURL = value.VerificationURIComplete
	}
	if verificationURL == "" {
		verificationURL = value.VerificationURI
	}
	parsed, parseErr := url.Parse(verificationURL)
	if parseErr != nil || parsed.Scheme != "https" || parsed.Hostname() == "" {
		return authSession{}, errors.New("Feishu returned an invalid verification URL")
	}
	if value.ExpiresIn <= 0 {
		value.ExpiresIn = 600
	}
	if value.Interval < 2 {
		value.Interval = 5
	}
	waitCtx, cancel := context.WithTimeout(wait, time.Duration(value.ExpiresIn)*time.Second)
	session := authSession{ID: s.NewID(), DeviceCode: value.DeviceCode, ExpiresAt: s.Now().Add(time.Duration(value.ExpiresIn) * time.Second), Interval: value.Interval, URL: verificationURL, UserCode: value.UserCode, Provider: provider, Scopes: larkScopeArgs(scopeArgs), Created: s.Now(), cancel: cancel}
	// 重新发起授权时结束上一次的后台等待，避免每点一次就多一个最长 10 分钟的 lark-cli 进程。
	s.auth.put(session, s.Now(), true)
	// 记下后台进程的结果：用户拒绝、授权过期或飞书没给全权限时，轮询据此给出结论，而不是一直等待。
	go func(id, deviceCode string) {
		defer cancel()
		out, err := s.larkAuthCommand(waitCtx, "", "auth", "login", "--device-code", deviceCode, "--json")
		failure := ""
		if err != nil {
			failure = larkLoginFailure(out)
		}
		s.auth.finish(id, failure)
	}(session.ID, value.DeviceCode)
	return session, nil
}

func larkScopeArgs(args []string) []string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--scope" {
			return strings.Fields(args[i+1])
		}
	}
	return nil
}

// larkLoginFailure 从 lark-cli 的输出里取一句可读的失败原因。
func larkLoginFailure(out []byte) string {
	var value struct {
		Message string `json:"message"`
		Error   any    `json:"error"`
	}
	if json.Unmarshal(out, &value) == nil {
		if detail, ok := value.Error.(map[string]any); ok {
			if message, ok := detail["message"].(string); ok && message != "" {
				return clipRunes(message, 300)
			}
		}
		if message, ok := value.Error.(string); ok && message != "" {
			return clipRunes(message, 300)
		}
		if value.Message != "" {
			return clipRunes(value.Message, 300)
		}
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if text := strings.TrimSpace(lines[len(lines)-1]); text != "" {
		return clipRunes(text, 300)
	}
	return "飞书授权没有完成"
}

// pollLarkAuth 判断这次授权的结论。用户确认授权后飞书可能只给部分权限（应用没开通的权限会被去掉），
// 这时返回 scope_missing 和开通链接，而不是一直报等待中。
func (s *Service) pollLarkAuth(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	session, ok := s.auth.get(id)
	if !ok || session.Provider != "lark" {
		writeError(w, http.StatusNotFound, errors.New("authorization session not found"))
		return
	}
	if !s.Now().Before(session.ExpiresAt) {
		s.auth.remove(id)
		writeJSON(w, http.StatusOK, map[string]any{"provider": "lark", "state": "expired"})
		return
	}
	required := requestedLarkScopes(session.Scopes)
	value, err := s.readLarkAuthStatus(r.Context())
	missing := missingLarkScopes(value, required)
	if err == nil && value.Identities.User.Verified && len(missing) == 0 {
		s.auth.remove(id)
		writeJSON(w, http.StatusOK, map[string]any{"provider": "lark", "state": "authenticated"})
		return
	}
	// 后台授权进程返回后才下结论：成功返回、或返回了错误但令牌是这次授权之后换来的，都说明用户已经同意，
	// 缺的权限是飞书没有给（通常是应用没开通）；否则是用户拒绝或授权失败。
	granted, _ := time.Parse(time.RFC3339, value.Identities.User.GrantedAt)
	renewed := !granted.IsZero() && !granted.Before(session.Created.Add(-30*time.Second))
	if session.Finished && err == nil && (session.Failure == "" || renewed) {
		s.auth.remove(id)
		writeJSON(w, http.StatusOK, map[string]any{"provider": "lark", "state": "scope_missing", "missing": missing, "app_id": value.AppID, "console_url": larkScopeConsoleURL(value, missing)})
		return
	}
	if session.Finished {
		s.auth.remove(id)
		writeJSON(w, http.StatusOK, map[string]any{"provider": "lark", "state": "failed", "message": session.Failure})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"provider": "lark", "state": "pending"})
}

func (s *Service) larkAuthQRCode(w http.ResponseWriter, r *http.Request) {
	s.auth.mu.Lock()
	session, ok := s.auth.sessions[r.PathValue("id")]
	s.auth.mu.Unlock()
	if !ok || session.Provider != "lark" || !s.Now().Before(session.ExpiresAt) {
		writeError(w, http.StatusNotFound, errors.New("authorization session not found"))
		return
	}
	png, err := s.larkQRCode(r.Context(), session.URL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}

// larkQRCode 用 lark-cli 把授权链接渲染成 PNG。
func (s *Service) larkQRCode(ctx context.Context, target string) ([]byte, error) {
	// lark-cli only accepts QR outputs under cwd, /tmp or ~/files. The system
	// temp dir is none of these (/var/folders on macOS, and Windows has no /tmp),
	// so run it inside a fresh temp dir and write to a relative path.
	dir, err := os.MkdirTemp("", "milo-lark-auth-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	if _, err = s.larkAuthCommand(ctx, dir, "auth", "qrcode", target, "--output", "qrcode.png"); err != nil {
		return nil, errors.New("unable to generate authorization QR code")
	}
	png, err := os.ReadFile(filepath.Join(dir, "qrcode.png"))
	if err != nil {
		return nil, errors.New("unable to read authorization QR code")
	}
	return png, nil
}
