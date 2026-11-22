package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/milo-dev/milo/internal/platform"
)

// Codex 原生连接用的是 CLI 自己的配置（$CODEX_HOME/config.toml，默认 ~/.codex）：选中的 provider 可以用
// env_key 要求一个放 API key 的环境变量。后端不是从终端启动时（桌面应用、自动化、被其他程序拉起），
// 这个变量常常只在 ~/.zshrc 里导出，后端环境里没有。启动 Codex 之前先检查：后端环境里有就照常；
// 没有就从登录 shell 补上（只取这一个变量，只交给 Codex 子进程）；两边都没有就不启动，直接说明缺什么。

type codexProviderConfig struct {
	ModelProvider string `toml:"model_provider"`
	Profile       string `toml:"profile"`
	Profiles      map[string]struct {
		ModelProvider string `toml:"model_provider"`
	} `toml:"profiles"`
	ModelProviders map[string]struct {
		EnvKey                  string `toml:"env_key"`
		ExperimentalBearerToken string `toml:"experimental_bearer_token"`
	} `toml:"model_providers"`
}

// codexEnvRequirement 是 Codex 配置要求的 provider 变量。Name 为空表示不需要：内置 provider、
// 没有配置文件或读不懂时都按不需要处理，交给 Codex 自己报告。
type codexEnvRequirement struct {
	Name     string
	Provider string
	Config   string
}

func codexHome() string {
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return home
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

// selectedCodexProvider 是当前生效配置里的 provider：Milo 不传 --profile，profile 指定的那一份覆盖顶层。
func selectedCodexProvider(config codexProviderConfig) string {
	provider := config.ModelProvider
	if profile, ok := config.Profiles[config.Profile]; ok && config.Profile != "" && profile.ModelProvider != "" {
		provider = profile.ModelProvider
	}
	return provider
}

func codexRequiredEnv() codexEnvRequirement {
	dir := codexHome()
	if dir == "" {
		return codexEnvRequirement{}
	}
	path := filepath.Join(dir, "config.toml")
	var config codexProviderConfig
	if _, err := toml.DecodeFile(path, &config); err != nil {
		return codexEnvRequirement{}
	}
	provider := selectedCodexProvider(config)
	entry, ok := config.ModelProviders[provider]
	// 配了固定令牌的 provider 不读环境变量。
	if !ok || entry.EnvKey == "" || entry.ExperimentalBearerToken != "" || !platform.ValidEnvName(entry.EnvKey) {
		return codexEnvRequirement{}
	}
	return codexEnvRequirement{Name: entry.EnvKey, Provider: provider, Config: path}
}

// CodexConfiguredAuth 报告当前 Codex 配置选中的 provider 是否自带凭据、不需要 `codex login`：
// 固定 bearer token，或配置了 env_key（变量由 withCodexNativeEnvironment 在启动前补齐；真的缺失时
// 模型目录会标出来，而不是把可用的 Codex 卡在“未登录”）。内置 provider 或读不到配置时返回 false，
// 交给 `codex login status` 判断。
func CodexConfiguredAuth() bool {
	dir := codexHome()
	if dir == "" {
		return false
	}
	var config codexProviderConfig
	if _, err := toml.DecodeFile(filepath.Join(dir, "config.toml"), &config); err != nil {
		return false
	}
	entry, ok := config.ModelProviders[selectedCodexProvider(config)]
	if !ok {
		return false
	}
	if strings.TrimSpace(entry.ExperimentalBearerToken) != "" {
		return true
	}
	return entry.EnvKey != "" && platform.ValidEnvName(entry.EnvKey)
}

// MissingEnvironmentError 表示 Codex 原生连接要求的环境变量拿不到。错误文字只含变量名和配置位置，不含任何值。
type MissingEnvironmentError struct {
	Name string
	// Source 是要求这个变量的配置位置，例如 ~/.codex/config.toml 的 model_providers.tokenhub；未知时为空。
	Source string
	// Alternative 是 Milo 自定义连接配置的模型，可以改用它。
	Alternative string
	// Checked 表示 Milo 已经在后端环境和登录 shell 里都找过；为假时是 Codex 运行时自己报告的。
	Checked bool
}

func (e *MissingEnvironmentError) Error() string {
	var text strings.Builder
	fmt.Fprintf(&text, "缺少环境变量 %s：本机 Codex 配置", e.Name)
	if e.Source != "" {
		fmt.Fprintf(&text, "（%s）", e.Source)
	}
	if e.Checked {
		text.WriteString("要求它，但 Milo 后端环境和登录 shell 里都没有找到。")
	} else {
		text.WriteString("要求它，但 Codex 运行时没有拿到。")
	}
	if runtime.GOOS == "windows" {
		text.WriteString("请在系统环境变量里设置它，然后重新打开 Milo。")
	} else {
		text.WriteString("请把它写进登录 shell 的配置文件（例如 ~/.zshrc）后重试，Milo 会自动读取，不需要重启。")
	}
	if e.Alternative != "" {
		fmt.Fprintf(&text, "也可以改用 Milo 自定义连接的模型 %s。", e.Alternative)
	}
	text.WriteString("不要把凭据粘贴到任务、日志或配置快照里。")
	return text.String()
}

// codexMissingEnvironment 补全 Codex 报告的缺失变量：变量正是配置要求的那个时附上配置位置。
func codexMissingEnvironment(name, alternative string, checked bool) *MissingEnvironmentError {
	missing := &MissingEnvironmentError{Name: name, Alternative: alternative, Checked: checked}
	if need := codexRequiredEnv(); need.Name == name {
		missing.Source = displayPath(need.Config) + " 的 model_providers." + need.Provider
	}
	return missing
}

// displayPath 把用户目录写成 ~，提示里不暴露完整的本机路径。
func displayPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return path
}

// loginShellVariable 可在测试中替换。
var loginShellVariable = platform.LoginShellVariable

// 读到的值缓存一段时间，避免每轮都启动一次登录 shell；没读到时隔得短一些，
// 用户把变量写进 ~/.zshrc 后刷新模型列表或重发就能生效，不用重启 Milo。
const (
	loginEnvHitTTL  = 10 * time.Minute
	loginEnvMissTTL = 15 * time.Second
	loginEnvTimeout = 10 * time.Second
)

type loginEnvEntry struct {
	value string
	found bool
	at    time.Time
}

var loginEnvCache = struct {
	sync.Mutex
	entries map[string]loginEnvEntry
}{entries: map[string]loginEnvEntry{}}

func lookupLoginEnv(ctx context.Context, name string) (string, bool) {
	loginEnvCache.Lock()
	defer loginEnvCache.Unlock()
	if entry, ok := loginEnvCache.entries[name]; ok {
		ttl := loginEnvMissTTL
		if entry.found {
			ttl = loginEnvHitTTL
		}
		if time.Since(entry.at) < ttl {
			return entry.value, entry.found
		}
	}
	ctx, cancel := context.WithTimeout(ctx, loginEnvTimeout)
	defer cancel()
	value, found := loginShellVariable(ctx, name)
	loginEnvCache.entries[name] = loginEnvEntry{value: value, found: found, at: time.Now()}
	return value, found
}

// withCodexNativeEnvironment 返回走 Codex 原生连接时用的 runner：配置要求的变量后端环境里没有、
// 登录 shell 里有时，把它只交给子进程，并在输出里脱敏；两边都没有时返回 MissingEnvironmentError。
func withCodexNativeEnvironment(ctx context.Context, runner ProcessRunner) (ProcessRunner, error) {
	need := codexRequiredEnv()
	if need.Name == "" || strings.TrimSpace(os.Getenv(need.Name)) != "" {
		return runner, nil
	}
	value, ok := lookupLoginEnv(ctx, need.Name)
	if !ok {
		return nil, codexMissingEnvironment(need.Name, "", true)
	}
	return modelConfiguredRunner{runner: runner, env: modelProcessEnvironment{need.Name: value}, secret: value}, nil
}
