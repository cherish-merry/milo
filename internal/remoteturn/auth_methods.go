package remoteturn

// AuthMethods 是推理服务接受的认证方式。
type AuthMethods struct {
	// Google 表示可以用 Google 账号注册和登录。
	Google bool `json:"google"`
	// WeChat 表示可以用微信扫码注册和登录。
	WeChat bool `json:"wechat"`
	// Token 表示可以填写管理员分配的令牌。
	Token bool `json:"token"`
}
