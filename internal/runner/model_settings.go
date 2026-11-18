package runner

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/platform"
)

// ModelSettings 的密钥仅供调用适配器使用，永不进入公共 JSON。
type ModelSettings struct {
	Runtime   string `json:"runtime"`
	Provider  string `json:"provider"`
	BaseURL   string `json:"base_url"`
	Model     string `json:"model"`
	HasAPIKey bool   `json:"has_api_key"`
	APIKey    string `json:"-"`
	// Connections 是 Claude Code、Codex 的 Milo 自定义连接，每条有自己的地址、模型和密钥（见 model_connections.go）。
	// 有连接时 Provider、BaseURL、Model、HasAPIKey 是第一条连接，兼容只认一条连接的旧调用方；DeepSeek、Grok 没有这个列表。
	Connections []ModelConnection `json:"connections,omitempty"`
}

type ModelSettingsUpdate struct {
	Provider    string `json:"provider"`
	BaseURL     string `json:"base_url"`
	Model       string `json:"model"`
	APIKey      string `json:"api_key"`
	ClearAPIKey bool   `json:"clear_api_key"`
}

type ModelSettingsStore struct{ Root string }

var ErrModelSettingsValidation = errors.New("invalid model settings")
var ErrModelSettingsStorage = errors.New("model settings storage unavailable")

// 私有文件一次性提交公开配置与密钥，避免部分写入造成不一致。
type modelSettingsDisk struct {
	Provider string `json:"provider"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	Secret   string `json:"secret"`
	// Connections 是多条自定义连接（第 2 版格式）；旧文件只有上面一条，读取时按一条连接迁移（见 loadConnections）。
	Connections []modelConnectionDisk `json:"connections,omitempty"`
}

func validModelRuntime(runtime string) bool {
	return runtime == "claude-code" || runtime == "codex" || runtime == DeepSeekRuntime || runtime == GrokRuntime
}

// DeepSeekAPIKeyProvider 是 DeepSeek 运行时的 API key 连接：地址由 dsh 决定，Milo 只把密钥交给这次运行的 dsh。
const DeepSeekAPIKeyProvider = "deepseek-api-key"

func settingsValidation(message string) error {
	return errors.Join(ErrModelSettingsValidation, errors.New(message))
}

func validateModelSettings(v ModelSettings) error {
	if !validModelRuntime(v.Runtime) {
		return settingsValidation("unsupported runtime")
	}
	if len(v.Model) > 256 || !utf8.ValidString(v.Model) || strings.IndexFunc(v.Model, unicode.IsControl) >= 0 {
		return settingsValidation("invalid model name")
	}
	if len(v.APIKey) > 16384 || !utf8.ValidString(v.APIKey) || strings.IndexFunc(v.APIKey, unicode.IsControl) >= 0 {
		return settingsValidation("invalid API key")
	}
	if v.Provider == "native" {
		if v.BaseURL != "" || v.APIKey != "" {
			return settingsValidation("native provider does not accept base URL or API key")
		}
		return nil
	}
	// DeepSeek 和 Grok 的连接地址由各自的 CLI 决定，Milo 只保存 API key。
	if v.Runtime == DeepSeekRuntime || v.Runtime == GrokRuntime {
		provider := DeepSeekAPIKeyProvider
		if v.Runtime == GrokRuntime {
			provider = GrokAPIKeyProvider
		}
		if v.Provider != provider || v.BaseURL != "" {
			return settingsValidation("unsupported provider for runtime")
		}
		if v.APIKey == "" {
			return settingsValidation("custom provider requires an API key")
		}
		return nil
	}
	if !(v.Runtime == "claude-code" && v.Provider == "anthropic") && !(v.Runtime == "codex" && v.Provider == "openai-responses") {
		return settingsValidation("unsupported provider for runtime")
	}
	if v.APIKey == "" {
		return settingsValidation("custom provider requires an API key")
	}
	return validateBaseURL(v.BaseURL)
}

func validateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") || u.Opaque != "" {
		return settingsValidation("invalid base URL")
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || (ip != nil && ip.IsLoopback()))) {
		return settingsValidation("base URL requires HTTPS or loopback HTTP")
	}
	return nil
}

func (s ModelSettingsStore) directory(create bool) (string, error) {
	if s.Root == "" {
		return "", ErrModelSettingsStorage
	}
	dir := filepath.Join(s.Root, "model-settings")
	if create {
		if err := os.MkdirAll(s.Root, 0700); err != nil {
			return "", ErrModelSettingsStorage
		}
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", ErrModelSettingsStorage
		}
	}
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) && !create {
		return dir, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", ErrModelSettingsStorage
	}
	if create {
		if err := os.Chmod(dir, 0700); err != nil {
			return "", ErrModelSettingsStorage
		}
	}
	return dir, nil
}

func (s ModelSettingsStore) Load(runtime string) (ModelSettings, error) {
	v := ModelSettings{Runtime: runtime, Provider: "native"}
	if !validModelRuntime(runtime) {
		return ModelSettings{}, settingsValidation("unsupported runtime")
	}
	dir, err := s.directory(false)
	if err != nil {
		return ModelSettings{}, err
	}
	f, err := platform.OpenRead(filepath.Join(dir, runtime+".json"))
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxModelSettingsFile {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	var disk modelSettingsDisk
	dec := json.NewDecoder(io.LimitReader(f, maxModelSettingsFile+1))
	if dec.Decode(&disk) != nil {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	if multiConnectionRuntime(runtime) {
		return settingsFromDisk(runtime, disk)
	}
	v.Provider = disk.Provider
	v.BaseURL = disk.BaseURL
	v.Model = disk.Model
	v.APIKey = disk.Secret
	v.HasAPIKey = disk.Secret != ""
	if validateModelSettings(v) != nil {
		return ModelSettings{}, ErrModelSettingsStorage
	}
	return v, nil
}

func (s ModelSettingsStore) Save(runtime string, input ModelSettingsUpdate) (ModelSettings, error) {
	if !validModelRuntime(runtime) {
		return ModelSettings{}, settingsValidation("unsupported runtime")
	}
	input.APIKey = strings.TrimSpace(input.APIKey)
	if input.ClearAPIKey && input.APIKey != "" {
		return ModelSettings{}, settingsValidation("cannot replace and clear API key together")
	}
	dir, err := s.directory(true)
	if err != nil {
		return ModelSettings{}, err
	}
	// 独立命名空间不复用运行记录锁，避免记录删除语义干扰配置。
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
	if multiConnectionRuntime(runtime) {
		return s.saveFirstConnection(dir, runtime, old, input)
	}
	key := old.APIKey
	if input.APIKey != "" {
		key = input.APIKey
	}
	if input.ClearAPIKey {
		key = ""
	}
	// 已保存的密钥只沿用到原连接地址；换了主机还留空密钥会把旧密钥发给新地址，必须重新填写。
	if input.APIKey == "" && key != "" && input.Provider != "native" && baseURLOrigin(old.BaseURL) != baseURLOrigin(input.BaseURL) {
		return ModelSettings{}, settingsValidation("base URL changed; enter the API key again")
	}
	v := ModelSettings{Runtime: runtime, Provider: input.Provider, BaseURL: input.BaseURL, Model: input.Model, APIKey: key, HasAPIKey: key != ""}
	if err := validateModelSettings(v); err != nil {
		return ModelSettings{}, err
	}
	if err := writeModelSettingsDisk(dir, runtime, modelSettingsDisk{Provider: v.Provider, BaseURL: v.BaseURL, Model: v.Model, Secret: v.APIKey}); err != nil {
		return ModelSettings{}, err
	}
	return v, nil
}

// maxModelSettingsFile 是设置文件的大小上限：多条连接各带一个密钥，比单条连接时放宽。
const maxModelSettingsFile = 1 << 20

// writeModelSettingsDisk 原子地写入一个运行时的设置文件（仅本人可读写）。调用方持有设置锁。
func writeModelSettingsDisk(dir, runtime string, disk modelSettingsDisk) error {
	data, err := json.Marshal(disk)
	if err != nil {
		return ErrModelSettingsStorage
	}
	f, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return ErrModelSettingsStorage
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, runtime+".json"))
	}
	if err != nil {
		return ErrModelSettingsStorage
	}
	return nil
}

func baseURLOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}
