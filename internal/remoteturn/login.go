package remoteturn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/milo-dev/milo/internal/skillsync"
)

// GoogleLogin 是客户端发起的一次推理服务登录（Google 或微信，流程见 google.go、wechat.go）。
// PKCE 校验串只留在本机后端，调度服务只拿到它的摘要；State 用来认出浏览器带回来的回调。
type GoogleLogin struct {
	ServiceURL string
	LoginURL   string
	State      string
	// Provider 是登录方式：空是 Google，wechat 是微信。
	Provider string
	verifier string
}

// ProviderWeChat 是微信登录。
const ProviderWeChat = "wechat"

// LoginResult 是登录换来的个人令牌和账号。
type LoginResult struct {
	Token string `json:"token"`
	Profile
	ExpiresAt time.Time `json:"expires_at"`
}

// Profile 是登录账号的资料：Google 登录建的用户有邮箱、姓名和头像；微信登录建的用户没有邮箱，Provider 为 wechat。
type Profile struct {
	User     string `json:"user"`
	Email    string `json:"email"`
	Name     string `json:"name"`
	Picture  string `json:"picture"`
	Provider string `json:"provider,omitempty"`
}

// clean 去掉不像样的资料：过长、带控制字符，或头像不是 https 地址。
func (p Profile) clean() Profile {
	text := func(value string, limit int) string {
		value = strings.TrimSpace(value)
		if len(value) > limit || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return ""
		}
		return value
	}
	p.User, p.Email, p.Name = text(p.User, 254), text(p.Email, 254), text(p.Name, 200)
	if p.Provider != ProviderWeChat {
		p.Provider = ""
	}
	if u, err := url.Parse(p.Picture); err != nil || u.Scheme != "https" || u.Host == "" || text(p.Picture, 2048) == "" {
		p.Picture = ""
	}
	return p
}

var authClient = &http.Client{Timeout: 15 * time.Second}

// StartGoogleLogin 在调度服务登记一次登录，redirectURI 是本机后端的回环回调地址。
// register 为 true 时是注册：没注册过的 Google 账号建用户；否则没注册过的账号会被拒绝。
func StartGoogleLogin(ctx context.Context, serviceURL, redirectURI string, register bool) (*GoogleLogin, error) {
	intent := "login"
	if register {
		intent = "register"
	}
	return startLogin(ctx, "", serviceURL, redirectURI, intent)
}

// StartWeChatLogin 在调度服务登记一次微信扫码登录；第一次用这个微信登录时自动注册。
func StartWeChatLogin(ctx context.Context, serviceURL, redirectURI string) (*GoogleLogin, error) {
	return startLogin(ctx, ProviderWeChat, serviceURL, redirectURI, "")
}

func startLogin(ctx context.Context, provider, serviceURL, redirectURI, intent string) (*GoogleLogin, error) {
	login := &GoogleLogin{ServiceURL: serviceURL, Provider: provider, State: randomToken(), verifier: randomToken()}
	sum := sha256.Sum256([]byte(login.verifier))
	var answer struct {
		LoginURL string `json:"login_url"`
	}
	body := map[string]string{"code_challenge": base64.RawURLEncoding.EncodeToString(sum[:]), "redirect_uri": redirectURI, "state": login.State}
	path, off := googleLoginPath, "Milo Cloud 没有开启 Google 登录"
	if provider == ProviderWeChat {
		path, off = wechatLoginPath, "Milo Cloud 没有开启微信登录"
	} else {
		body["intent"] = intent
	}
	status, err := postJSON(ctx, serviceURL+path, "", body, &answer)
	if status == http.StatusNotFound {
		return nil, errors.New(off)
	}
	if err != nil {
		return nil, err
	}
	if u, err := url.Parse(answer.LoginURL); err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil {
		return nil, errors.New("Milo Cloud 返回的登录地址无效")
	}
	login.LoginURL = answer.LoginURL
	return login, nil
}

// Finish 用浏览器带回来的授权码和本机的校验串换取个人令牌。
func (l *GoogleLogin) Finish(ctx context.Context, code string) (LoginResult, error) {
	var result LoginResult
	path := googleTokenPath
	if l.Provider == ProviderWeChat {
		path = wechatTokenPath
	}
	if _, err := postJSON(ctx, l.ServiceURL+path, "", map[string]string{"code": code, "code_verifier": l.verifier}, &result); err != nil {
		return LoginResult{}, err
	}
	result.Profile = result.Profile.clean()
	if result.Token == "" || len(result.Token) > 4096 || strings.IndexFunc(result.Token, unicode.IsControl) >= 0 {
		return LoginResult{}, errors.New("Milo Cloud 返回的登录结果无效")
	}
	return result, nil
}

// ErrAuthMethodsUnsupported 表示推理服务是还不会告诉客户端认证方式的旧版本。
var ErrAuthMethodsUnsupported = errors.New("Milo Cloud 是旧版本，不提供认证方式")

// FetchAuthMethods 读取推理服务接受的认证方式（GET /api/auth/methods，不需要令牌）。
// 要不要登录、用什么登录由服务端决定，客户端照着显示。
func FetchAuthMethods(ctx context.Context, serviceURL string) (AuthMethods, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, serviceURL+authMethodsPath, nil)
	if err != nil {
		return AuthMethods{}, err
	}
	response, err := authClient.Do(request)
	if err != nil {
		return AuthMethods{}, errors.New("暂时连不上 Milo Cloud，请检查网络后重试")
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusNotFound:
		return AuthMethods{}, ErrAuthMethodsUnsupported
	case response.StatusCode != http.StatusOK:
		return AuthMethods{}, fmt.Errorf("Milo Cloud 返回 %d", response.StatusCode)
	}
	var methods AuthMethods
	if err = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&methods); err != nil {
		return AuthMethods{}, errors.New("Milo Cloud 的回复无法解析，请稍后重试")
	}
	return methods, nil
}

// ErrTokenRejected 表示服务端不再接受这个令牌：已过期、被收回，或账号已被管理员移除。
var ErrTokenRejected = errors.New("登录已过期或账号已被停用，请重新登录")

// CheckToken 向服务端核对令牌是否仍然有效，并取回账号资料；连不上服务端时返回其他错误，调用方据此决定是否保持登录。
func CheckToken(ctx context.Context, serviceURL, token string) (Profile, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, serviceURL+mePath, nil)
	if err != nil {
		return Profile{}, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := authClient.Do(request)
	if err != nil {
		return Profile{}, err
	}
	defer response.Body.Close()
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return Profile{}, ErrTokenRejected
	case response.StatusCode != http.StatusOK:
		return Profile{}, fmt.Errorf("service answered %d", response.StatusCode)
	}
	var profile Profile
	if err = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&profile); err != nil {
		return Profile{}, err
	}
	return profile.clean(), nil
}

// Logout 请调度服务收回登录签发的令牌。
func Logout(ctx context.Context, serviceURL, token string) error {
	_, err := postJSON(ctx, serviceURL+logoutPath, token, map[string]string{}, nil)
	return err
}

// ErrUsageUnsupported 表示调度服务是不统计用量的旧版本。
var ErrUsageUnsupported = errors.New("Milo Cloud 还不支持用量统计，请联系管理员升级调度服务")

// FetchUsage 读取令牌所属用户在推理服务上的用量（调度服务的 /api/usage），原样返回 JSON。
func FetchUsage(ctx context.Context, serviceURL, token string, query url.Values) (json.RawMessage, error) {
	target := serviceURL + usagePath
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	return callService(ctx, http.MethodGet, target, token, nil, ErrUsageUnsupported)
}

// ErrBillingUnsupported 表示 Milo Cloud 没有开启订阅（旧版调度服务，或者不收费）。
var ErrBillingUnsupported = errors.New("Milo Cloud 没有开启订阅")

// FetchBilling 读取令牌所属用户的订阅状态、套餐、订阅记录和订单（调度服务的 /api/billing），原样返回 JSON。
func FetchBilling(ctx context.Context, serviceURL, token string) (json.RawMessage, error) {
	return callService(ctx, http.MethodGet, serviceURL+billingPath, token, nil, ErrBillingUnsupported)
}

// CreateSubscription 按套餐创建一笔订阅订单，返回含收银台链接的 JSON。
func CreateSubscription(ctx context.Context, serviceURL, token, plan string) (json.RawMessage, error) {
	body, _ := json.Marshal(map[string]string{"plan": plan})
	return callService(ctx, http.MethodPost, serviceURL+billingSubscribePath, token, body, ErrBillingUnsupported)
}

// callService 带令牌调用调度服务的 JSON 接口；404 返回 missing，其他错误换成给用户看的说明。
func callService(ctx context.Context, method, target, token string, body []byte, missing error) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := authClient.Do(request)
	if err != nil {
		return nil, errors.New("暂时连不上 Milo Cloud，请检查网络后重试")
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	switch {
	case response.StatusCode == http.StatusUnauthorized:
		return nil, ErrTokenRejected
	case response.StatusCode == http.StatusNotFound && errorMessage(payload) == "":
		return nil, missing
	case response.StatusCode != http.StatusOK:
		if message := errorMessage(payload); message != "" && len(message) < 500 {
			return nil, errors.New(message)
		}
		return nil, fmt.Errorf("Milo Cloud 返回 %d", response.StatusCode)
	case !json.Valid(payload):
		return nil, errors.New("Milo Cloud 的回复无法解析")
	}
	return payload, nil
}

func postJSON(ctx context.Context, target, token string, body, answer any) (int, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := authClient.Do(request)
	if err != nil {
		return 0, errors.New("暂时连不上 Milo Cloud，请检查网络后重试")
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, err
	}
	if response.StatusCode/100 != 2 {
		if message := errorMessage(payload); message != "" && len(message) < 500 {
			return response.StatusCode, errors.New(message)
		}
		return response.StatusCode, fmt.Errorf("Milo Cloud 返回 %d", response.StatusCode)
	}
	if answer != nil {
		if err = json.Unmarshal(payload, answer); err != nil {
			return response.StatusCode, errors.New("Milo Cloud 的回复无法解析")
		}
	}
	return response.StatusCode, nil
}

// errClientConfigMissing 表示推理服务没有客户端配置接口（旧版调度服务）。
var errClientConfigMissing = errors.New("client config not supported")

// FetchClientConfig 读取推理服务下发给客户端的配置。连不上或令牌失效时返回 *skillsync.OfflineError；
// 旧版服务没有这个接口时返回「技能同步未开放」的配置。
func FetchClientConfig(ctx context.Context, serviceURL, token string) (ClientConfig, error) {
	var config ClientConfig
	payload, err := callService(ctx, http.MethodGet, serviceURL+clientConfigPath, token, nil, errClientConfigMissing)
	switch {
	case errors.Is(err, errClientConfigMissing):
		return config, nil
	case errors.Is(err, ErrTokenRejected):
		return config, &skillsync.OfflineError{Reason: "Milo Cloud 登录已过期，请在设置里重新登录"}
	case err != nil:
		return config, &skillsync.OfflineError{Reason: "暂时连不上 Milo Cloud，连上后自动同步"}
	}
	if err = json.Unmarshal(payload, &config); err != nil {
		return config, &skillsync.OfflineError{Reason: "Milo Cloud 的回复无法解析"}
	}
	return config, nil
}

// resolveServiceURL 把下发的地址（绝对地址或相对路径）解析成完整地址，只接受 http(s)。
func resolveServiceURL(serviceURL, ref string) (string, error) {
	// 以 / 开头的路径接在推理服务地址后面（服务地址可能带路径前缀，如 https://example.com/milo）。
	if strings.HasPrefix(ref, "/") && !strings.HasPrefix(ref, "//") {
		ref = strings.TrimSuffix(serviceURL, "/") + ref
	}
	base, err := url.Parse(serviceURL + "/")
	if err != nil {
		return "", err
	}
	target, err := base.Parse(ref)
	if err != nil {
		return "", err
	}
	if (target.Scheme != "https" && target.Scheme != "http") || target.Host == "" || target.User != nil {
		return "", errors.New("只接受 http(s) 地址")
	}
	target.RawQuery, target.Fragment = "", ""
	return strings.TrimSuffix(target.String(), "/"), nil
}
