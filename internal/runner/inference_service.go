package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/platform"
)

// InferenceService 是多人共用的 Milo 推理服务（milo-gateway）。Agent 和工具仍在本机，
// 只有模型调用发往服务；服务把请求分发到哪台机器由服务端决定。令牌只交给运行器子进程。
type InferenceService struct {
	URL      string `json:"url"`
	HasToken bool   `json:"has_token"`
	Token    string `json:"-"`
	// Account 是用 Google 登录时的账号邮箱（微信登录时是服务端的用户名），AccountName、AccountPicture 是姓名和头像地址；
	// AccountProvider 是登录方式（空是 Google，wechat 是微信）。填写令牌连接时都为空。
	Account         string `json:"account,omitempty"`
	AccountName     string `json:"account_name,omitempty"`
	AccountPicture  string `json:"account_picture,omitempty"`
	AccountProvider string `json:"account_provider,omitempty"`
}

// ServiceAccount 是登录账号的资料。微信账号没有邮箱，Email 填服务端的用户名，Provider 为 wechat。
type ServiceAccount struct {
	Email    string
	Name     string
	Picture  string
	Provider string
}

func (a ServiceAccount) valid() bool {
	picture, err := url.Parse(a.Picture)
	return (a.Provider == "" || a.Provider == "wechat") && validServiceSecret(a.Email) && len(a.Email) <= 254 && validServiceSecret(a.Name) && len(a.Name) <= 200 &&
		validServiceSecret(a.Picture) && len(a.Picture) <= 2048 && (a.Picture == "" || err == nil && picture.Scheme == "https" && picture.Host != "")
}

type InferenceServiceUpdate struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	ClearToken bool   `json:"clear_token"`
}

// ServiceModelPrefix 标记经推理服务调用的模型：任务的模型值 "service:<模型 ID>"。
// 其他模型值仍由本机 CLI 的登录或自定义连接处理。
const ServiceModelPrefix = "service:"

// ServiceRuntime 是推理服务模型所用的运行时：Agent 在远端推理服务器上运行，文件和命令工具回到本机执行。
// 推理服务只认模型，不区分 Claude Code 和 Codex，用哪个引擎由推理服务器决定。
const ServiceRuntime = "remote"

// CheckRuntimeModel 校验模型与运行时是否匹配：远程运行时只跑推理服务的模型，本机运行时不能用推理服务的模型。
func CheckRuntimeModel(runtime, model string) error {
	_, service := ServiceModelID(model)
	switch {
	case runtime == ServiceRuntime && !service:
		return errors.New("这个任务在云端服务器上运行，只能使用 Milo Cloud 的模型；本机模型需要新建任务使用")
	case runtime != ServiceRuntime && service:
		return errors.New("这个任务在本机运行，Milo Cloud 的模型需要新建任务使用")
	}
	return nil
}

// TaskRuntimeFor 返回任务实际使用的运行时：推理服务模型固定由 ServiceRuntime 驱动，本机模型沿用所选运行时。
func TaskRuntimeFor(runtime, model string) string {
	if _, ok := ServiceModelID(model); ok {
		return ServiceRuntime
	}
	return runtime
}

func ServiceModelID(model string) (string, bool) {
	id, ok := strings.CutPrefix(strings.TrimSpace(model), ServiceModelPrefix)
	return id, ok && id != ""
}

var ErrInferenceServiceUnset = errors.New("还没有连接 Milo Cloud：请在设置里用 Google 登录或填写令牌")

type inferenceServiceDisk struct {
	URL            string `json:"url"`
	Secret         string `json:"secret"`
	Account        string `json:"account,omitempty"`
	AccountName    string `json:"account_name,omitempty"`
	AccountPicture string `json:"account_picture,omitempty"`
	// AccountProvider 为 wechat 表示微信登录；空是 Google 登录。
	AccountProvider string `json:"account_provider,omitempty"`
}

func (d inferenceServiceDisk) view() InferenceService {
	return InferenceService{URL: d.URL, Token: d.Secret, HasToken: d.Secret != "", Account: d.Account, AccountName: d.AccountName, AccountPicture: d.AccountPicture, AccountProvider: d.AccountProvider}
}

const inferenceServiceFile = "inference-service.json"

// ValidInferenceServiceURL 要求 HTTPS；内网部署常没有证书，所以回环和私有网段地址允许 HTTP。
func ValidInferenceServiceURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(raw, "#") || u.Opaque != "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	return u.Scheme == "http" && (host == "localhost" || ip != nil && (ip.IsLoopback() || ip.IsPrivate()))
}

func (s ModelSettingsStore) LoadInferenceService() (InferenceService, error) {
	dir, err := s.directory(false)
	if err != nil {
		return InferenceService{}, err
	}
	f, err := platform.OpenRead(filepath.Join(dir, inferenceServiceFile))
	if os.IsNotExist(err) {
		return InferenceService{}, nil
	}
	if err != nil {
		return InferenceService{}, ErrModelSettingsStorage
	}
	defer f.Close()
	var disk inferenceServiceDisk
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || json.NewDecoder(io.LimitReader(f, 32768)).Decode(&disk) != nil {
		return InferenceService{}, ErrModelSettingsStorage
	}
	if disk.URL != "" && !ValidInferenceServiceURL(disk.URL) {
		return InferenceService{}, ErrModelSettingsStorage
	}
	return disk.view(), nil
}

// SaveInferenceService 与模型连接一样：已保存的令牌只沿用到原服务地址，换地址必须重新填写。
func (s ModelSettingsStore) SaveInferenceService(input InferenceServiceUpdate) (InferenceService, error) {
	input.URL = strings.TrimSuffix(strings.TrimSpace(input.URL), "/")
	input.Token = strings.TrimSpace(input.Token)
	if input.URL != "" && !ValidInferenceServiceURL(input.URL) {
		return InferenceService{}, settingsValidation("service URL requires HTTPS, or HTTP on a loopback or private address")
	}
	if !validServiceSecret(input.Token) {
		return InferenceService{}, settingsValidation("invalid token")
	}
	dir, unlock, err := s.lockInferenceService()
	if err != nil {
		return InferenceService{}, err
	}
	defer unlock()
	old, err := s.LoadInferenceService()
	if err != nil {
		return InferenceService{}, err
	}
	token := old.Token
	if input.Token != "" {
		token = input.Token
	}
	if input.ClearToken || input.URL == "" {
		token = ""
	}
	if input.Token == "" && token != "" && baseURLOrigin(old.URL) != baseURLOrigin(input.URL) {
		return InferenceService{}, settingsValidation("service URL changed; enter the token again")
	}
	if input.URL != "" && token == "" {
		return InferenceService{}, settingsValidation("Milo Cloud requires a token")
	}
	disk := inferenceServiceDisk{URL: input.URL, Secret: token}
	// 沿用原令牌时账号不变；换成填写的令牌后不再是 Google 登录。
	if token == old.Token {
		disk.Account, disk.AccountName, disk.AccountPicture, disk.AccountProvider = old.Account, old.AccountName, old.AccountPicture, old.AccountProvider
	}
	return writeInferenceService(dir, disk)
}

// SaveInferenceLogin 保存 Google 或微信登录换来的令牌和账号资料。
func (s ModelSettingsStore) SaveInferenceLogin(serviceURL, token string, account ServiceAccount) (InferenceService, error) {
	if !ValidInferenceServiceURL(serviceURL) || token == "" || !validServiceSecret(token) || !account.valid() {
		return InferenceService{}, settingsValidation("invalid Milo Cloud login")
	}
	dir, unlock, err := s.lockInferenceService()
	if err != nil {
		return InferenceService{}, err
	}
	defer unlock()
	return writeInferenceService(dir, inferenceServiceDisk{URL: serviceURL, Secret: token, Account: account.Email, AccountName: account.Name, AccountPicture: account.Picture, AccountProvider: account.Provider})
}

// SaveInferenceAccount 更新登录账号的资料（服务端核对令牌时取回的最新姓名、头像）。
// 只在保存的令牌还是 token 时更新：期间退出或换了账号就不动。
func (s ModelSettingsStore) SaveInferenceAccount(token string, account ServiceAccount) error {
	if !account.valid() {
		return settingsValidation("invalid Milo Cloud account")
	}
	dir, unlock, err := s.lockInferenceService()
	if err != nil {
		return err
	}
	defer unlock()
	old, err := s.LoadInferenceService()
	if err != nil || old.Token != token || token == "" {
		return err
	}
	_, err = writeInferenceService(dir, inferenceServiceDisk{URL: old.URL, Secret: old.Token, Account: account.Email, AccountName: account.Name, AccountPicture: account.Picture, AccountProvider: account.Provider})
	return err
}

func validServiceSecret(value string) bool {
	return len(value) <= 4096 && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// lockInferenceService 串行化推理服务设置的读改写，返回设置目录和解锁函数。
func (s ModelSettingsStore) lockInferenceService() (string, func(), error) {
	dir, err := s.directory(true)
	if err != nil {
		return "", nil, err
	}
	lock, err := platform.OpenLockFile(filepath.Join(dir, ".lock"), 0o600)
	if err != nil {
		return "", nil, ErrModelSettingsStorage
	}
	if err = platform.Lock(lock, true, true); err != nil {
		lock.Close()
		return "", nil, ErrModelSettingsStorage
	}
	return dir, func() { _ = platform.Unlock(lock); lock.Close() }, nil
}

func writeInferenceService(dir string, disk inferenceServiceDisk) (InferenceService, error) {
	data, err := json.Marshal(disk)
	if err != nil {
		return InferenceService{}, ErrModelSettingsStorage
	}
	f, err := os.CreateTemp(dir, ".service-*")
	if err != nil {
		return InferenceService{}, ErrModelSettingsStorage
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, inferenceServiceFile))
	}
	if err != nil {
		return InferenceService{}, ErrModelSettingsStorage
	}
	return disk.view(), nil
}

// ServiceModel 是推理服务目录里的一个模型；Value 是任务里保存的模型值。
type ServiceModel struct {
	Value         string `json:"value"`
	ID            string `json:"id"`
	DisplayName   string `json:"display_name"`
	Description   string `json:"description,omitempty"`
	Group         string `json:"group,omitempty"`
	Price         string `json:"price,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
}

type ServiceCatalog struct {
	Models       []ServiceModel `json:"models"`
	DefaultModel string         `json:"default_model"`
}

// 目录很少变化，同一服务和令牌缓存一会儿，免得每轮执行都多一次请求。
const serviceCatalogTTL = 5 * time.Minute

var serviceCatalogCache struct {
	sync.Mutex
	key     string
	fetched time.Time
	value   ServiceCatalog
}

// FetchServiceCatalog 读取推理服务的模型目录，令牌只在本机后端使用，不经过浏览器。
func FetchServiceCatalog(ctx context.Context, service InferenceService, fresh bool) (ServiceCatalog, error) {
	key := service.URL + "\x00" + service.Token
	serviceCatalogCache.Lock()
	if !fresh && serviceCatalogCache.key == key && time.Since(serviceCatalogCache.fetched) < serviceCatalogTTL {
		cached := serviceCatalogCache.value
		serviceCatalogCache.Unlock()
		return cached, nil
	}
	serviceCatalogCache.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, service.URL+"/api/models", nil)
	if err != nil {
		return ServiceCatalog{}, err
	}
	request.Header.Set("Authorization", "Bearer "+service.Token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return ServiceCatalog{}, errors.New("暂时连不上 Milo Cloud，请检查网络后重试")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return ServiceCatalog{}, errors.New("Milo Cloud 拒绝了令牌（登录可能已过期），请在设置里重新登录或填写令牌")
	}
	if response.StatusCode != http.StatusOK {
		return ServiceCatalog{}, fmt.Errorf("Milo Cloud 返回 %d", response.StatusCode)
	}
	var raw struct {
		Models []struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Description   string `json:"description"`
			Group         string `json:"group"`
			Price         string `json:"price"`
			ContextWindow int    `json:"context_window"`
		} `json:"models"`
		DefaultModel string `json:"default_model"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&raw); err != nil {
		return ServiceCatalog{}, errors.New("Milo Cloud 返回的模型目录无法解析")
	}
	catalog := ServiceCatalog{Models: []ServiceModel{}}
	for _, item := range raw.Models {
		id := strings.TrimSpace(item.ID)
		if id == "" || len(catalog.Models) >= 200 || !ValidTaskModel(ServiceModelPrefix+id) || !ValidTaskModel(item.Name) {
			continue
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = id
		}
		model := ServiceModel{Value: ServiceModelPrefix + id, ID: id, DisplayName: name, Description: clip(item.Description, 200), Group: clip(item.Group, 40), Price: clip(item.Price, 4), ContextWindow: max(item.ContextWindow, 0)}
		if id == raw.DefaultModel {
			catalog.DefaultModel = model.Value
		}
		catalog.Models = append(catalog.Models, model)
	}
	if catalog.DefaultModel == "" && len(catalog.Models) > 0 {
		catalog.DefaultModel = catalog.Models[0].Value
	}
	serviceCatalogCache.Lock()
	serviceCatalogCache.key, serviceCatalogCache.fetched, serviceCatalogCache.value = key, time.Now(), catalog
	serviceCatalogCache.Unlock()
	return catalog, nil
}

func clip(value string, limit int) string {
	value = strings.TrimSpace(value)
	if runes := []rune(value); len(runes) > limit {
		return string(runes[:limit])
	}
	return value
}

// ModelGateway 是推理服务器上 CLI 调模型用的统一模型网关；令牌属于这台推理服务器，不属于用户。
type ModelGateway struct {
	URL   string
	Token string
	// ContextWindow 来自网关目录，告诉 Claude Code 网关模型的真实上下文窗口；0 为未声明。
	ContextWindow int
}

// gatewayModelRunner 让 Claude Code 经模型网关调用 model，返回的 cleanup 在本轮结束后删除临时设置。
//
// 连接参数通过 --settings 临时文件传入：用户级 settings.json 的 env 会覆盖进程环境变量，而 --settings 优先级更高；
// 令牌写在仅本进程用户可读的文件里，不出现在命令行参数中。推理服务器上的 Agent 没有自带的命令和文件工具，读不到这个文件。
func gatewayModelRunner(gateway ModelGateway, model string, extra map[string]any, runner ProcessRunner) (ProcessRunner, func(), error) {
	if runner == nil {
		runner = OSProcessRunner{}
	}
	if gateway.URL == "" || gateway.Token == "" {
		return nil, nil, errors.New("云端服务器没有配置模型网关")
	}
	env := modelProcessEnvironment{
		"ANTHROPIC_BASE_URL":   gateway.URL,
		"ANTHROPIC_AUTH_TOKEN": gateway.Token,
		"ANTHROPIC_MODEL":      model,
		// Claude Code 的子 Agent 和后台小任务默认会换用其他型号；网关只提供目录里的模型，统一用所选模型。
		"ANTHROPIC_DEFAULT_FABLE_MODEL":  model,
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   model,
		"ANTHROPIC_DEFAULT_SONNET_MODEL": model,
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  model,
		"CLAUDE_CODE_SUBAGENT_MODEL":     model,
	}
	if gateway.ContextWindow > 0 {
		// 网关模型 ID 不是 Claude Code 认识的型号时，按目录声明的窗口压缩上下文，避免超出上游限制。
		env["CLAUDE_CODE_MAX_CONTEXT_TOKENS"] = strconv.Itoa(gateway.ContextWindow)
	}
	// 设置文件只写有值的变量；清理用的空值只作用于进程环境，写进设置文件可能被当成已设置。
	settings := map[string]any{"env": env}
	for key, value := range extra {
		settings[key] = value
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return nil, nil, err
	}
	for _, key := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		env[key] = ""
	}
	// 推理服务器上的 Claude Code 只拿到运行必需的环境变量：服务器进程环境里的其他东西（部署时注入的配置、密钥）一律不带过去。
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if _, set := env[key]; !set && !gatewayProcessKeeps(key) {
			env[key] = ""
		}
	}
	dir, err := os.MkdirTemp("", "milo-gateway-")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	if err = os.WriteFile(filepath.Join(dir, "settings.json"), data, 0o600); err != nil {
		cleanup()
		return nil, nil, err
	}
	return modelConfiguredRunner{runner: runner, env: env, prefix: []string{"--settings", filepath.Join(dir, "settings.json")}, secret: gateway.Token}, cleanup, nil
}

// gatewayProcessKeeps 是推理服务器上的 Claude Code 保留的环境变量：运行时、语言区域、临时目录、证书和代理。
func gatewayProcessKeeps(key string) bool {
	switch key {
	case "PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TERM", "TZ", "TMPDIR", "TMP", "TEMP",
		"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
		"CLAUDE_CODE_PROMPT_CACHE_TTL", "SystemRoot", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "ComSpec", "PATHEXT":
		return true
	}
	return strings.HasPrefix(key, "LC_") || strings.HasPrefix(key, "XDG_")
}
