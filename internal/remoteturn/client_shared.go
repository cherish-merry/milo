package remoteturn

// 本文件只放客户端也要用的接口路径、类型和小工具；它们的服务端实现（调度服务、推理服务器、
// 管理端、计费）不在这个仓库里。下面的定义与服务端保持一致，修改时两边同步。

import (
	"crypto/rand"
	"encoding/base64"

	"github.com/milo-dev/milo/internal/streamproxy"
)

const (
	googleLoginPath = "/api/auth/google/login"
	googleTokenPath = "/api/auth/google/token"
	wechatLoginPath = "/api/auth/wechat/login"
	wechatTokenPath = "/api/auth/wechat/token"
	logoutPath      = "/api/auth/logout"
	// mePath 让客户端核对令牌是否仍然有效（账号可能被管理员移除，或令牌已过期、被收回）。
	mePath = "/api/auth/me"
	// authMethodsPath 告诉客户端这个服务接受哪些认证方式（不需要令牌）：客户端据此显示 Google 登录或令牌输入框。
	authMethodsPath = "/api/auth/methods"
)

const (
	billingPath          = "/api/billing"
	billingSubscribePath = "/api/billing/subscribe"
)

// clientConfigPath 是登录后的客户端读取服务端下发配置（如技能同步地址）的接口。
const clientConfigPath = "/api/client/config"

// ClientConfig 是推理服务下发给客户端的配置。
type ClientConfig struct {
	SkillSync struct {
		Enabled bool `json:"enabled"`
		// URL 是技能同步地址；相对路径时相对于推理服务地址。
		URL string `json:"url,omitempty"`
	} `json:"skill_sync"`
}

// usagePath 让客户端查看登录用户自己的用量。
const usagePath = "/api/usage"

func randomToken() string {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	return base64.RawURLEncoding.EncodeToString(raw)
}

// TurnUsage 是推理服务器计量的一轮模型用量：运行器经转发口调用模型网关，每次请求都计入，
// 包括子 Agent、权限分类等后台调用，以及被停止的轮次在停止前用掉的部分。
type TurnUsage struct {
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	streamproxy.Usage
}
