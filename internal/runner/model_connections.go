package runner

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/platform"
)

// ModelConnection 是一条 Milo 自定义连接：自己的地址、模型和密钥。Claude Code、Codex 各可以有多条。
// 密钥只供调用适配器使用，永不进入公共 JSON。
type ModelConnection struct {
	ID        string `json:"id"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	HasAPIKey bool   `json:"has_api_key"`
	APIKey    string `json:"-"`
}

type modelConnectionDisk struct {
	ID      string `json:"id"`
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Secret  string `json:"secret"`
}

// ModelConnectionInput 是新增或修改一条连接的请求；APIKey 留空表示沿用已保存的密钥（地址的主机不变时）。
type ModelConnectionInput struct {
	BaseURL     string `json:"base_url"`
	Model       string `json:"model"`
	APIKey      string `json:"api_key"`
	ClearAPIKey bool   `json:"clear_api_key"`
}

// legacyConnectionID 是旧格式里唯一那条连接迁移后的 id：固定不变，已有任务的引用（按模型名）照常解析到它。
const legacyConnectionID = "c0"

// CustomModelPrefix 标出「指定某条自定义连接」的模型值：同名模型在不同连接上时靠它区分（见 ResolveConnection）。
const CustomModelPrefix = "milo-custom:"

const maxModelConnections = 64

var ErrModelConnectionNotFound = errors.New("这个自定义模型的连接已不存在，请在模型菜单里换一个模型")

var connectionIDPattern = regexp.MustCompile(`^[a-z0-9]{1,32}$`)

// multiConnectionRuntime 报告运行时是否支持多条自定义连接；DeepSeek、Grok 的地址由 CLI 决定，只有一个 API key。
func multiConnectionRuntime(runtime string) bool {
	return runtime == "claude-code" || runtime == "codex"
}

func customProvider(runtime string) string {
	if runtime == "claude-code" {
		return "anthropic"
	}
	return "openai-responses"
}

// CustomModelValue 是指定某条连接的模型值。
func CustomModelValue(id string) string { return CustomModelPrefix + id }

func validModelName(model string) bool {
	return len(model) <= 256 && utf8.ValidString(model) && strings.IndexFunc(model, unicode.IsControl) < 0
}

func validateConnection(c ModelConnection) error {
	if !connectionIDPattern.MatchString(c.ID) {
		return settingsValidation("invalid connection id")
	}
	if !validModelName(c.Model) || strings.HasPrefix(c.Model, CustomModelPrefix) {
		return settingsValidation("invalid model name")
	}
	if len(c.APIKey) > 16384 || !utf8.ValidString(c.APIKey) || strings.IndexFunc(c.APIKey, unicode.IsControl) >= 0 {
		return settingsValidation("invalid API key")
	}
	if c.APIKey == "" {
		return settingsValidation("custom provider requires an API key")
	}
	return validateBaseURL(c.BaseURL)
}

// settingsFromDisk 读出 Claude Code、Codex 的设置。旧格式（只有一条连接：provider、base_url、model、secret）
// 在读取时迁移成一条 id 为 legacyConnectionID 的连接；下次保存时按新格式写回。
func settingsFromDisk(runtime string, disk modelSettingsDisk) (ModelSettings, error) {
	var connections []ModelConnection
	nativeModel := ""
	switch {
	case len(disk.Connections) > 0:
		if disk.Provider != "native" || disk.BaseURL != "" || disk.Secret != "" || disk.Model != "" {
			return ModelSettings{}, ErrModelSettingsStorage
		}
		seen := map[string]bool{}
		for _, item := range disk.Connections {
			c := ModelConnection{ID: item.ID, BaseURL: item.BaseURL, Model: item.Model, APIKey: item.Secret, HasAPIKey: item.Secret != ""}
			if seen[c.ID] || validateConnection(c) != nil {
				return ModelSettings{}, ErrModelSettingsStorage
			}
			seen[c.ID] = true
			connections = append(connections, c)
		}
	case disk.Provider == "native" || disk.Provider == "":
		if disk.BaseURL != "" || disk.Secret != "" || !validModelName(disk.Model) {
			return ModelSettings{}, ErrModelSettingsStorage
		}
		nativeModel = disk.Model
	default:
		if disk.Provider != customProvider(runtime) {
			return ModelSettings{}, ErrModelSettingsStorage
		}
		c := ModelConnection{ID: legacyConnectionID, BaseURL: disk.BaseURL, Model: disk.Model, APIKey: disk.Secret, HasAPIKey: disk.Secret != ""}
		if validateConnection(c) != nil {
			return ModelSettings{}, ErrModelSettingsStorage
		}
		connections = []ModelConnection{c}
	}
	return settingsView(runtime, nativeModel, connections), nil
}

// settingsView 组出对外的设置：有连接时顶层字段是第一条连接（兼容只认一条连接的调用方），没有时是原生连接和它的默认模型。
func settingsView(runtime, nativeModel string, connections []ModelConnection) ModelSettings {
	v := ModelSettings{Runtime: runtime, Provider: "native", Model: nativeModel, Connections: connections}
	if v.Connections == nil {
		v.Connections = []ModelConnection{}
	}
	if len(connections) > 0 {
		first := connections[0]
		v.Provider, v.BaseURL, v.Model, v.APIKey, v.HasAPIKey = customProvider(runtime), first.BaseURL, first.Model, first.APIKey, first.APIKey != ""
	}
	return v
}

func diskFromSettings(v ModelSettings) modelSettingsDisk {
	disk := modelSettingsDisk{Provider: "native"}
	if len(v.Connections) == 0 {
		disk.Model = v.Model
	}
	for _, c := range v.Connections {
		disk.Connections = append(disk.Connections, modelConnectionDisk{ID: c.ID, BaseURL: c.BaseURL, Model: c.Model, Secret: c.APIKey})
	}
	return disk
}

func newConnectionID(existing []ModelConnection) (string, error) {
	for range 8 {
		var buf [5]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", ErrModelSettingsStorage
		}
		id := hex.EncodeToString(buf[:])
		taken := false
		for _, c := range existing {
			taken = taken || c.ID == id
		}
		if !taken {
			return id, nil
		}
	}
	return "", ErrModelSettingsStorage
}

// updatedConnection 按请求改一条连接。已保存的密钥只沿用到原来的主机：换了主机还留空密钥会把旧密钥发给新地址，必须重新填写。
func updatedConnection(old ModelConnection, input ModelConnectionInput) (ModelConnection, error) {
	input.APIKey = strings.TrimSpace(input.APIKey)
	input.Model = strings.TrimSpace(input.Model)
	input.BaseURL = strings.TrimSpace(input.BaseURL)
	if input.ClearAPIKey && input.APIKey != "" {
		return ModelConnection{}, settingsValidation("cannot replace and clear API key together")
	}
	key := old.APIKey
	if input.APIKey != "" {
		key = input.APIKey
	}
	if input.ClearAPIKey {
		key = ""
	}
	if input.APIKey == "" && key != "" && baseURLOrigin(old.BaseURL) != baseURLOrigin(input.BaseURL) {
		return ModelConnection{}, settingsValidation("base URL changed; enter the API key again")
	}
	c := ModelConnection{ID: old.ID, BaseURL: input.BaseURL, Model: input.Model, APIKey: key, HasAPIKey: key != ""}
	if err := validateConnection(c); err != nil {
		return ModelConnection{}, err
	}
	return c, nil
}

// mutate 在设置锁内读出、修改、原子写回一个运行时的设置。
func (s ModelSettingsStore) mutate(runtime string, change func(ModelSettings) (ModelSettings, error)) (ModelSettings, error) {
	if !multiConnectionRuntime(runtime) {
		return ModelSettings{}, settingsValidation("unsupported runtime")
	}
	dir, err := s.directory(true)
	if err != nil {
		return ModelSettings{}, err
	}
	lock, err := platform.OpenLockFile(filepath.Join(dir, ".lock"), 0o600)
	if err != nil {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	defer lock.Close()
	if err = platform.Lock(lock, true, true); err != nil {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	defer platform.Unlock(lock)
	old, err := s.Load(runtime)
	if err != nil {
		return ModelSettings{}, err
	}
	old.Connections = append([]ModelConnection(nil), old.Connections...)
	next, err := change(old)
	if err != nil {
		return ModelSettings{}, err
	}
	if err := writeModelSettingsDisk(dir, runtime, diskFromSettings(next)); err != nil {
		return ModelSettings{}, err
	}
	return next, nil
}

// nativeModelOf 是没有自定义连接时原生连接的默认模型。
func nativeModelOf(v ModelSettings) string {
	if len(v.Connections) > 0 {
		return ""
	}
	return v.Model
}

// AddModelConnection 新增一条自定义连接，返回新的设置和这条连接。
func (s ModelSettingsStore) AddModelConnection(runtime string, input ModelConnectionInput) (ModelSettings, ModelConnection, error) {
	var added ModelConnection
	v, err := s.mutate(runtime, func(old ModelSettings) (ModelSettings, error) {
		if len(old.Connections) >= maxModelConnections {
			return ModelSettings{}, settingsValidation("too many custom connections")
		}
		id, err := newConnectionID(old.Connections)
		if err != nil {
			return ModelSettings{}, err
		}
		if added, err = updatedConnection(ModelConnection{ID: id}, input); err != nil {
			return ModelSettings{}, err
		}
		return settingsView(runtime, "", append(old.Connections, added)), nil
	})
	return v, added, err
}

// UpdateModelConnection 修改指定的一条连接，其他连接不变。
func (s ModelSettingsStore) UpdateModelConnection(runtime, id string, input ModelConnectionInput) (ModelSettings, ModelConnection, error) {
	var updated ModelConnection
	v, err := s.mutate(runtime, func(old ModelSettings) (ModelSettings, error) {
		for index, c := range old.Connections {
			if c.ID != id {
				continue
			}
			var err error
			if updated, err = updatedConnection(c, input); err != nil {
				return ModelSettings{}, err
			}
			old.Connections[index] = updated
			return settingsView(runtime, "", old.Connections), nil
		}
		return ModelSettings{}, ErrModelConnectionNotFound
	})
	return v, updated, err
}

// DeleteModelConnection 删除指定的一条连接；删掉最后一条后回到原生连接。
func (s ModelSettingsStore) DeleteModelConnection(runtime, id string) (ModelSettings, error) {
	return s.mutate(runtime, func(old ModelSettings) (ModelSettings, error) {
		for index, c := range old.Connections {
			if c.ID == id {
				return settingsView(runtime, "", append(old.Connections[:index], old.Connections[index+1:]...)), nil
			}
		}
		return ModelSettings{}, ErrModelConnectionNotFound
	})
}

// saveFirstConnection 保留旧的单连接接口（PUT /api/model-settings/{runtime}）：原生连接清掉全部自定义连接；
// 自定义提供方只改第一条连接（没有时新增），其余连接不变。调用方持有设置锁。
func (s ModelSettingsStore) saveFirstConnection(dir, runtime string, old ModelSettings, input ModelSettingsUpdate) (ModelSettings, error) {
	var next ModelSettings
	switch input.Provider {
	case "native":
		if input.BaseURL != "" || input.APIKey != "" || !validModelName(input.Model) {
			return ModelSettings{}, settingsValidation("native provider does not accept base URL or API key")
		}
		next = settingsView(runtime, input.Model, nil)
	case customProvider(runtime):
		connections := append([]ModelConnection(nil), old.Connections...)
		first := ModelConnection{}
		if len(connections) > 0 {
			first = connections[0]
		} else {
			id, err := newConnectionID(nil)
			if err != nil {
				return ModelSettings{}, err
			}
			first.ID = id
			connections = []ModelConnection{{}}
		}
		updated, err := updatedConnection(first, ModelConnectionInput{BaseURL: input.BaseURL, Model: input.Model, APIKey: input.APIKey, ClearAPIKey: input.ClearAPIKey})
		if err != nil {
			return ModelSettings{}, err
		}
		connections[0] = updated
		next = settingsView(runtime, "", connections)
	default:
		return ModelSettings{}, settingsValidation("unsupported provider for runtime")
	}
	if err := writeModelSettingsDisk(dir, runtime, diskFromSettings(next)); err != nil {
		return ModelSettings{}, err
	}
	return next, nil
}

// connectionAlias 是连接在模型目录里的名字：配置的模型；没配模型时是运行时的默认模型名（Claude Code 是 default，Codex 没有）。
func connectionAlias(c ModelConnection, defaultAlias string) string {
	if c.Model == "" {
		return defaultAlias
	}
	return c.Model
}

// ResolveConnection 找出所选模型走哪条自定义连接：
//   - milo-custom:<id> 指定某条连接（同名模型在不同地址上时靠它区分）；连接已删除时报错；
//   - 不指定模型时走第一条连接（与只有一条连接时一致）；
//   - 其他模型名走第一条配置了这个模型的连接（旧任务按模型名记录，迁移后照常解析）；
//   - 都不匹配时走原生连接（ok 为 false）。
func (v ModelSettings) ResolveConnection(model, defaultAlias string) (ModelConnection, bool, error) {
	model = strings.TrimSpace(model)
	if id, ok := strings.CutPrefix(model, CustomModelPrefix); ok {
		for _, c := range v.Connections {
			if c.ID == id {
				return c, true, nil
			}
		}
		return ModelConnection{}, false, ErrModelConnectionNotFound
	}
	if len(v.Connections) == 0 {
		return ModelConnection{}, false, nil
	}
	if model == "" {
		return v.Connections[0], true, nil
	}
	for _, c := range v.Connections {
		if alias := connectionAlias(c, defaultAlias); alias != "" && alias == model {
			return c, true, nil
		}
	}
	return ModelConnection{}, false, nil
}

// connectionValue 是连接在模型目录里的值：第一条配置了某个模型的连接直接用模型名（旧任务的记录照常选中），
// 其余（同名模型的第二条连接、没配模型的 Codex 连接）用 milo-custom:<id>。与 ResolveConnection 的匹配顺序一致。
func connectionValues(connections []ModelConnection, defaultAlias string) []string {
	seen := map[string]bool{}
	values := make([]string, len(connections))
	for index, c := range connections {
		alias := connectionAlias(c, defaultAlias)
		if alias != "" && !seen[alias] {
			seen[alias] = true
			values[index] = alias
			continue
		}
		values[index] = CustomModelValue(c.ID)
	}
	return values
}

func connectionHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// mergeCustomModels 把自定义连接的模型并进目录：同名的目录模型改走这条连接，不在目录里的另外列出；每行带连接 id 和主机。
func mergeCustomModels(result *RuntimeModels, connections []ModelConnection, defaultAlias string) {
	for index, value := range connectionValues(connections, defaultAlias) {
		c := connections[index]
		found := false
		for row := range result.Models {
			if result.Models[row].Value == value {
				result.Models[row].Connection, result.Models[row].ConnectionID, result.Models[row].ConnectionHost = ConnectionCustom, c.ID, connectionHost(c.BaseURL)
				found = true
			}
		}
		if found {
			continue
		}
		name := connectionAlias(c, defaultAlias)
		if name == "" {
			name = "default"
		}
		result.Models = append(result.Models, RuntimeModel{Value: value, DisplayName: name, Connection: ConnectionCustom, ConnectionID: c.ID, ConnectionHost: connectionHost(c.BaseURL)})
	}
}

func loadModelSettings(store *ModelSettingsStore, runtime string) (ModelSettings, error) {
	if store == nil {
		return settingsView(runtime, "", nil), nil
	}
	return store.Load(runtime)
}

// connectionRunner 让这次调用的子进程走指定的连接：只给子进程这条连接的地址和密钥，不改宿主环境或 CLI 配置。
func connectionRunner(runtime string, c ModelConnection, runner ProcessRunner) (ProcessRunner, error) {
	if runner == nil {
		runner = OSProcessRunner{}
	}
	env := modelProcessEnvironment{}
	var prefix []string
	switch customProvider(runtime) {
	case "anthropic":
		env["ANTHROPIC_API_KEY"] = c.APIKey
		env["ANTHROPIC_BASE_URL"] = c.BaseURL
		// 显式 API 连接不混用宿主 OAuth 或云提供方选择。
		for _, key := range []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
			env[key] = ""
		}
	case "openai-responses":
		env["MILO_MODEL_API_KEY"] = c.APIKey
		prefix = []string{"-c", `model_provider="milo"`, "-c", `model_providers.milo.name="Milo"`, "-c", "model_providers.milo.base_url=" + strconv.Quote(openAIResponsesBaseURL(c.BaseURL)), "-c", `model_providers.milo.env_key="MILO_MODEL_API_KEY"`, "-c", `model_providers.milo.wire_api="responses"`, "-c", `model_providers.milo.requires_openai_auth=false`}
	default:
		return nil, ErrModelSettingsValidation
	}
	return modelConfiguredRunner{runner: runner, env: env, prefix: prefix, secret: c.APIKey}, nil
}
