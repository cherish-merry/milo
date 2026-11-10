package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
)

// 连接器是 Milo 内置的三方平台认证，首版只有飞书，基于飞书官方命令行 lark-cli（见 lark_cli.go）。
// lark-cli 不随客户端打包，本机没有时从官方发布页下载固定版本并校验（见 connector_install.go）。
// 应用和本机其他 Agent 一样：复用本机 lark-cli 已注册的应用；本机也没有时用 `lark-cli config init --new`
// 在浏览器注册一个自己的应用，之后长期复用。自行打包时可以注入一个内置应用（见 builtinFeishuApp），用户只需扫码授权。
// 应用密钥和用户 token 始终由 lark-cli 存在系统钥匙串里，Milo 只是调用方，不持有凭据。
//
// 飞书状态：not_installed 找不到 lark-cli，需要先安装；login_required 需要连接；registering 等待在浏览器注册应用；
// authorizing 等待扫码授权；connected 已连接；error 状态读取失败。
type connectorState struct {
	ID        string     `json:"id"`
	Status    string     `json:"status"`
	Account   string     `json:"account,omitempty"`
	ActionURL string     `json:"action_url,omitempty"`
	QRCodeURL string     `json:"qrcode_url,omitempty"`
	UserCode  string     `json:"user_code,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Message   string     `json:"message,omitempty"`
	// Version 是 Milo 安装的版本；使用本机已有的命令行工具时为空。
	Version string `json:"version,omitempty"`
}

type feishuConnector struct {
	mu          sync.Mutex
	login       string
	loginCancel context.CancelFunc
	// registerURL 非空表示正在等用户在浏览器完成应用注册；registerCancel 结束后台的 config init 进程。
	registerURL    string
	registerCancel context.CancelFunc
	installing     bool
	// lark-cli 状态缓存，见 cachedLarkStatus。
	status    larkStatusOutput
	statusErr error
	statusAt  time.Time
}

// 可选的内置飞书应用：自行打包时用 -ldflags -X 注入，或在启动后端的环境里设置 MILO_FEISHU_APP_ID / MILO_FEISHU_APP_SECRET。
// 代码仓库里不放任何应用凭据；都没有时复用本机应用或引导用户注册自己的应用。
var (
	builtinFeishuAppID     string
	builtinFeishuAppSecret string
)

func builtinFeishuApp() (string, string, bool) {
	id, secret := builtinFeishuAppID, builtinFeishuAppSecret
	if value := strings.TrimSpace(os.Getenv("MILO_FEISHU_APP_ID")); value != "" {
		id, secret = value, strings.TrimSpace(os.Getenv("MILO_FEISHU_APP_SECRET"))
	}
	return id, secret, id != "" && secret != ""
}

const feishuQRCodeURL = "/api/connectors/feishu/qrcode"

func (s *Service) registerConnectors(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/connectors", permissionLocalOnly(s.listConnectors))
	mux.HandleFunc("POST /api/connectors/feishu/install", permissionLocalOnly(s.installFeishu))
	mux.HandleFunc("POST /api/connectors/feishu/connect", permissionLocalOnly(s.connectFeishu))
	mux.HandleFunc("GET /api/connectors/feishu/qrcode", permissionLocalOnly(s.feishuConnectorQRCode))
	mux.HandleFunc("DELETE /api/connectors/feishu", permissionLocalOnly(s.disconnectFeishu))
}

func (s *Service) listConnectors(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"connectors": []connectorState{s.feishuConnectorState(r.Context())}})
}

type larkStatusOutput struct {
	AppID string `json:"appId"`
	Error *struct {
		Type    string `json:"type"`
		Subtype string `json:"subtype"`
		Message string `json:"message"`
	} `json:"error"`
	Identities struct {
		User struct {
			Available bool   `json:"available"`
			UserName  string `json:"userName"`
		} `json:"user"`
	} `json:"identities"`
}

// larkJSON 兼容 lark-cli 在 JSON 前后混入的提示行。
func larkJSON(out []byte, value any) error {
	if json.Unmarshal(out, value) == nil {
		return nil
	}
	start, end := bytes.IndexByte(out, '{'), bytes.LastIndexByte(out, '}')
	if start < 0 || end <= start {
		return errors.New("invalid lark-cli output")
	}
	return json.Unmarshal(out[start:end+1], value)
}

// readLarkStatus 返回内置 lark-cli 当前配置的应用；未配置时 appID 为空。
func (s *Service) readLarkStatus(ctx context.Context) (larkStatusOutput, error) {
	value, err := s.queryLarkStatus(ctx)
	c := s.feishu
	c.mu.Lock()
	c.status, c.statusErr, c.statusAt = value, err, time.Now()
	c.mu.Unlock()
	return value, err
}

// cachedLarkStatus 给被动读取用（连接器列表轮询、每轮提示词）。lark-cli 每次都会从钥匙串读主密钥，
// 钥匙串锁定时每次调用都会弹一个解锁框，所以结果缓存 30 秒，读钥匙串失败后 10 分钟内不再自动重试；
// 用户点连接或解绑时会先清掉缓存。等待扫码或注册期间要及时发现完成，不走缓存。
func (s *Service) cachedLarkStatus(ctx context.Context) (larkStatusOutput, error) {
	c := s.feishu
	c.mu.Lock()
	loginID, registering := c.login, c.registerURL != ""
	value, err, at := c.status, c.statusErr, c.statusAt
	c.mu.Unlock()
	s.auth.mu.Lock()
	session, ok := s.auth.sessions[loginID]
	s.auth.mu.Unlock()
	ttl := 30 * time.Second
	if err != nil && (strings.Contains(err.Error(), "keychain") || strings.Contains(err.Error(), "钥匙串")) {
		ttl = 10 * time.Minute
	}
	if registering || ok && s.Now().Before(session.ExpiresAt) || at.IsZero() || time.Since(at) >= ttl {
		return s.readLarkStatus(ctx)
	}
	return value, err
}

func (c *feishuConnector) forgetStatus() {
	c.mu.Lock()
	c.statusAt = time.Time{}
	c.mu.Unlock()
}

func (s *Service) queryLarkStatus(ctx context.Context) (larkStatusOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, _ := s.larkAuthCommand(ctx, "", "auth", "status", "--json")
	var value larkStatusOutput
	if ctx.Err() != nil {
		// lark-cli 卡住多半是钥匙串锁定、security 在等用户输入解锁密码。
		return value, errors.New("读取飞书连接状态超时：登录钥匙串可能处于锁定状态")
	}
	if larkJSON(out, &value) != nil {
		return value, errors.New("无法读取飞书连接状态")
	}
	if value.Error != nil {
		if value.Error.Type == "config" || value.Error.Subtype == "not_configured" || value.Error.Subtype == "invalid_config" {
			value.Error, value.AppID = nil, ""
			return value, nil
		}
		message := strings.TrimSpace(value.Error.Message)
		if message == "" {
			message = "无法读取飞书连接状态"
		}
		return value, errors.New(message)
	}
	return value, nil
}

func (s *Service) feishuConnectorState(ctx context.Context) connectorState {
	state := connectorState{ID: "feishu"}
	if _, err := exec.LookPath("lark-cli"); err != nil {
		state.Status, state.Message = "not_installed", "需要先安装飞书命令行工具 lark-cli"
		return state
	}
	if record, ok := s.feishuInstalled(); ok {
		state.Version = record.Version
	}
	appID, _, builtin := builtinFeishuApp()
	value, err := s.cachedLarkStatus(ctx)
	if err != nil {
		state.Status, state.Message = "error", err.Error()
		return state
	}
	// 有内置应用时只认内置应用下的授权；配置成其他应用时按未连接处理，连接时会切回内置应用。
	if value.Identities.User.Available && (!builtin || value.AppID == appID) {
		state.Status, state.Account = "connected", strings.TrimSpace(value.Identities.User.UserName)
		return state
	}
	state.Status = "login_required"
	c := s.feishu
	c.mu.Lock()
	loginID, registerURL := c.login, c.registerURL
	c.mu.Unlock()
	if registerURL != "" {
		state.Status, state.ActionURL, state.QRCodeURL = "registering", registerURL, feishuQRCodeURL
		return state
	}
	if loginID == "" {
		return state
	}
	s.auth.mu.Lock()
	session, ok := s.auth.sessions[loginID]
	s.auth.mu.Unlock()
	if ok && s.Now().Before(session.ExpiresAt) {
		expires := session.ExpiresAt
		state.Status, state.ActionURL, state.UserCode, state.ExpiresAt, state.QRCodeURL = "authorizing", session.URL, session.UserCode, &expires, feishuQRCodeURL
	}
	return state
}

// connectFeishu 先确保内置 lark-cli 有可用的应用，再发起用户扫码授权。
// 有内置应用时切到内置应用；没有时复用本机已注册的应用，本机也没有就先在浏览器注册。
func (s *Service) connectFeishu(w http.ResponseWriter, r *http.Request) {
	s.feishu.forgetStatus()
	state := s.feishuConnectorState(r.Context())
	if state.Status != "login_required" {
		writeJSON(w, http.StatusOK, state)
		return
	}
	value, err := s.readLarkStatus(r.Context())
	if appID, secret, builtin := builtinFeishuApp(); builtin {
		if err != nil || value.AppID != appID {
			if _, err := configureLarkCredentials(r.Context(), appID, secret); err != nil {
				writeError(w, http.StatusBadGateway, errors.New("unable to configure the built-in Feishu app"))
				return
			}
		}
	} else if err == nil && value.AppID == "" {
		if !importLocalLarkApp() {
			if err := s.startFeishuRegistration(); err != nil {
				writeError(w, http.StatusBadGateway, err)
				return
			}
			writeJSON(w, http.StatusOK, s.feishuConnectorState(r.Context()))
			return
		}
		// 本机已登录时复用后直接就是已连接，不需要再扫码。
		if state := s.feishuConnectorState(r.Context()); state.Status != "login_required" {
			writeJSON(w, http.StatusOK, state)
			return
		}
	}
	if err := s.startFeishuLogin(r.Context()); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, s.feishuConnectorState(r.Context()))
}

// startFeishuLogin 发起用户扫码授权，并结束上一次未完成的授权。
func (s *Service) startFeishuLogin(ctx context.Context) error {
	wait, cancel := context.WithCancel(context.Background())
	session, err := s.startLarkDeviceLogin(ctx, wait, "feishu-connector")
	if err != nil {
		cancel()
		return err
	}
	c := s.feishu
	c.mu.Lock()
	if c.loginCancel != nil {
		c.loginCancel()
	}
	c.login, c.loginCancel = session.ID, cancel
	c.mu.Unlock()
	return nil
}

// importLocalLarkApp 复用本机 lark-cli（终端或其他 Agent）已注册的应用：只复制它的 config.json。
// config.json 里只有应用 ID 和指向钥匙串的引用，密钥和用户 token 由 lark-cli 按应用 ID 存在
// ~/Library/Application Support/lark-cli/，复制后两边共用，不重复注册。
func importLocalLarkApp() bool {
	if larkConfigDir == "" || localLarkConfigDir == "" || filepath.Clean(localLarkConfigDir) == filepath.Clean(larkConfigDir) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(localLarkConfigDir, "config.json"))
	if err != nil || len(larkConfigApps(data)) == 0 {
		return false
	}
	return os.WriteFile(filepath.Join(larkConfigDir, "config.json"), data, 0o600) == nil
}

// sharesLocalLarkApp 判断 Milo 当前用的应用是否也登记在本机终端的 lark-cli 配置里，这时两边共用同一份登录。
func sharesLocalLarkApp(appID string) bool {
	if appID == "" || localLarkConfigDir == "" || filepath.Clean(localLarkConfigDir) == filepath.Clean(larkConfigDir) {
		return false
	}
	data, err := os.ReadFile(filepath.Join(localLarkConfigDir, "config.json"))
	return err == nil && slices.Contains(larkConfigApps(data), appID)
}

func larkConfigApps(data []byte) []string {
	var config struct {
		Apps []struct {
			AppID string `json:"appId"`
		} `json:"apps"`
	}
	if json.Unmarshal(data, &config) != nil {
		return nil
	}
	var ids []string
	for _, app := range config.Apps {
		if app.AppID != "" {
			ids = append(ids, app.AppID)
		}
	}
	return ids
}

var larkLinkPattern = regexp.MustCompile(`https://\S+`)

// startFeishuRegistration 在后台运行 `lark-cli config init --new`，把它打印的注册链接交给界面展示。
// 用户在浏览器完成注册后 lark-cli 把应用写进内置配置并退出，随后自动发起扫码授权。
func (s *Service) startFeishuRegistration() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	cmd := platform.CommandContext(ctx, "lark-cli", "config", "init", "--new", "--brand", "feishu")
	// npm 安装的 lark-cli 是 node 包装脚本，真正轮询的是它派生的子进程；取消时结束整个进程组。
	platform.PrepareCommand(cmd)
	cmd.Cancel = func() error { return platform.KillCommand(cmd) }
	cmd.WaitDelay = time.Second
	output, writer := io.Pipe()
	cmd.Stderr = writer
	if err := cmd.Start(); err != nil {
		cancel()
		return errors.New("unable to start Feishu app registration")
	}
	// 链接打印在 stderr；找到后继续读完输出，避免管道写满卡住 lark-cli。
	found := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(output)
		for sent := false; scanner.Scan(); {
			if link := larkLinkPattern.FindString(scanner.Text()); !sent && validHTTPSURL(link) {
				found <- link
				sent = true
			}
		}
		_, _ = io.Copy(io.Discard, output)
	}()
	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		writer.Close()
		cancel()
		exited <- err
	}()
	var link string
	select {
	case link = <-found:
	case <-exited:
	case <-time.After(30 * time.Second):
		cancel()
	}
	if link == "" {
		return errors.New("Feishu did not return an app registration link")
	}
	c := s.feishu
	c.mu.Lock()
	if c.registerCancel != nil {
		c.registerCancel()
	}
	c.registerURL, c.registerCancel = link, cancel
	c.mu.Unlock()
	go func() {
		err := <-exited
		c.mu.Lock()
		current := c.registerURL == link
		if current {
			c.registerURL, c.registerCancel = "", nil
		}
		c.mu.Unlock()
		// 被取消、过期或被新的注册替换时不继续。
		if !current || err != nil {
			return
		}
		if value, err := s.readLarkStatus(context.Background()); err == nil && value.AppID != "" && !value.Identities.User.Available {
			_ = s.startFeishuLogin(context.Background())
		}
	}()
	return nil
}

func (s *Service) feishuConnectorQRCode(w http.ResponseWriter, r *http.Request) {
	state := s.feishuConnectorState(r.Context())
	if state.Status != "authorizing" && state.Status != "registering" || !validHTTPSURL(state.ActionURL) {
		writeError(w, http.StatusNotFound, errors.New("no pending Feishu authorization"))
		return
	}
	png, err := s.larkQRCode(r.Context(), state.ActionURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(png)
}

// disconnectFeishu 取消进行中的注册和授权，并让 Milo 内置 lark-cli 不再以用户身份登录。
func (s *Service) disconnectFeishu(w http.ResponseWriter, r *http.Request) {
	c := s.feishu
	c.forgetStatus()
	c.mu.Lock()
	if c.loginCancel != nil {
		c.loginCancel()
	}
	if c.registerCancel != nil {
		c.registerCancel()
	}
	c.login, c.loginCancel, c.registerURL, c.registerCancel = "", nil, "", nil
	c.mu.Unlock()
	// 和本机终端共用同一个应用时只移除 Milo 这份配置，不退出终端和其他 Agent 的登录；
	// 否则退出用户登录，未登录时 logout 也会报错，以退出后的实际状态为准。
	if value, err := s.readLarkStatus(r.Context()); err == nil && sharesLocalLarkApp(value.AppID) {
		_ = os.Remove(filepath.Join(larkConfigDir, "config.json"))
	} else {
		_, _ = s.larkAuthCommand(r.Context(), "", "auth", "logout", "--json")
	}
	state := s.feishuConnectorState(r.Context())
	if state.Status == "connected" {
		writeError(w, http.StatusBadGateway, errors.New("unable to disconnect Feishu"))
		return
	}
	writeJSON(w, http.StatusOK, state)
}

// connectorBrief 告诉本轮 Agent 当前可用的连接器；没有连接时不占用提示词。
func (s *Service) connectorBrief(ctx context.Context) string {
	var lines []string
	if state := s.feishuConnectorState(ctx); state.Status == "connected" {
		account := ""
		if state.Account != "" {
			account = "（账号：" + state.Account + "）"
		}
		lines = append(lines, "- 飞书"+account+"：用户已在 Milo 连接飞书。需要操作飞书/Lark（消息、云文档、电子表格、多维表格、日历、任务、审批、知识库等）时直接使用命令行 `lark-cli`，默认以该用户身份执行；不清楚用法时先看 `lark-cli --help` 或对应子命令的 `--help`。不要改用其他飞书凭据，也不要运行 `lark-cli config` 修改连接配置。")
	}
	if len(lines) == 0 {
		return ""
	}
	return "# 已连接的平台\n\n" + strings.Join(lines, "\n")
}

func configureLarkCredentials(ctx context.Context, appID, appSecret string) ([]byte, error) {
	cmd := platform.CommandContext(ctx, "lark-cli", "config", "init", "--app-id", appID, "--app-secret-stdin", "--brand", "feishu")
	cmd.Stdin = strings.NewReader(appSecret + "\n")
	return cmd.CombinedOutput()
}

func validHTTPSURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}
