package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
	"gopkg.in/yaml.v3"
)

// 各运行时的订阅额度（5 小时 / 每周），照 Orca 的做法：读本机运行时自己存的登录凭据，调各家官方的额度接口。
// 凭据只在本机后端使用，不经过浏览器；结果缓存一会儿，避免每次打开面板都去请求。
// Claude：钥匙串「Claude Code-credentials」或 ~/.claude/.credentials.json → api.anthropic.com/api/oauth/usage
// Codex：~/.codex/auth.json → chatgpt.com/backend-api/wham/usage
// Grok：~/.grok/auth.json → cli-chat-proxy.grok.com/v1/billing?format=credits
// Milo Cloud：调度服务的订阅接口里的 quota。

type rateWindow struct {
	Kind          string  `json:"kind"` // session（5 小时）、weekly、model（某个模型的每周额度）、monthly
	Label         string  `json:"label,omitempty"`
	UsedPercent   float64 `json:"used_percent"`
	ResetsAt      int64   `json:"resets_at,omitempty"` // 毫秒时间戳，0 表示还没开始计时
	WindowMinutes int     `json:"window_minutes,omitempty"`
}

type rateProvider struct {
	ID      string       `json:"id"` // 和运行时 ID 一致：claude-code、codex、grok、remote
	Name    string       `json:"name"`
	Plan    string       `json:"plan,omitempty"`
	Status  string       `json:"status"` // ok、unavailable（没登录或不是订阅）、error
	Message string       `json:"message,omitempty"`
	Windows []rateWindow `json:"windows,omitempty"`
	Balance *rateBalance `json:"balance,omitempty"` // 按量付费的运行时（DeepSeek）没有额度窗口，显示账户余额
	Updated int64        `json:"updated_at"`
}

type rateBalance struct {
	Currency  string  `json:"currency"`
	Total     float64 `json:"total"`
	Granted   float64 `json:"granted"`
	ToppedUp  float64 `json:"topped_up"`
	Available bool    `json:"available"` // false 表示余额不足，不能继续调用
}

type rateLimitCache struct {
	mu      sync.Mutex
	at      time.Time
	value   []rateProvider
	running chan struct{}
}

const (
	rateLimitFresh   = 60 * time.Second // 一分钟内的结果直接复用
	rateLimitMinPoll = 15 * time.Second // 手动刷新也至少隔这么久
	rateLimitTimeout = 10 * time.Second
)

var rateLimits rateLimitCache

func (s *Service) registerRateLimits(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/rate-limits", s.getRateLimits)
}

func (s *Service) getRateLimits(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	force := r.URL.Query().Get("refresh") == "1"
	writeJSON(w, http.StatusOK, map[string]any{"providers": rateLimits.get(r.Context(), force, s.fetchAllRateLimits)})
}

func (c *rateLimitCache) get(ctx context.Context, force bool, fetch func(context.Context) []rateProvider) []rateProvider {
	c.mu.Lock()
	age := time.Since(c.at)
	if c.value != nil && (age < rateLimitMinPoll || (!force && age < rateLimitFresh)) {
		value := c.value
		c.mu.Unlock()
		return value
	}
	// 同一时间只有一次请求在跑，别的调用等它的结果。
	if c.running != nil {
		wait := c.running
		c.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
		}
		c.mu.Lock()
		value := c.value
		c.mu.Unlock()
		return value
	}
	done := make(chan struct{})
	c.running = done
	c.mu.Unlock()

	value := fetch(context.WithoutCancel(ctx))
	c.mu.Lock()
	c.value, c.at, c.running = value, time.Now(), nil
	c.mu.Unlock()
	close(done)
	return value
}

func (s *Service) fetchAllRateLimits(ctx context.Context) []rateProvider {
	ctx, cancel := context.WithTimeout(ctx, 2*rateLimitTimeout)
	defer cancel()
	fetchers := []func(context.Context) rateProvider{fetchClaudeRateLimits, fetchCodexRateLimits, fetchGrokRateLimits, s.fetchDeepSeekBalance, s.fetchMiloCloudRateLimits}
	out := make([]rateProvider, len(fetchers))
	var wg sync.WaitGroup
	for i, fetch := range fetchers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = fetch(ctx)
			out[i].Updated = time.Now().UnixMilli()
		}()
	}
	wg.Wait()
	return out
}

var rateLimitClient = &http.Client{Timeout: rateLimitTimeout}

// getRateJSON 发一次 GET 并解析 JSON；401/403 说明登录过期。
func getRateJSON(ctx context.Context, url string, headers map[string]string, out any) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	response, err := rateLimitClient.Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return response.StatusCode, json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(out)
}

func clampPercent(v float64) float64 { return math.Max(0, math.Min(100, v)) }

// parseResetTime 兼容秒、毫秒和 RFC3339 三种写法（1e10 以上当毫秒，和 Orca 一致）。
func parseResetTime(value any) int64 {
	switch v := value.(type) {
	case float64:
		if v > 1e10 {
			return int64(v)
		}
		return int64(v * 1000)
	case string:
		if v == "" {
			return 0
		}
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return parseResetTime(n)
		}
		if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

// ---------- Claude ----------

type claudeWindow struct {
	Utilization    *float64 `json:"utilization"`
	UsedPercentage *float64 `json:"used_percentage"`
	ResetsAt       any      `json:"resets_at"`
}

func (w *claudeWindow) window(kind, label string, minutes int) *rateWindow {
	if w == nil {
		return nil
	}
	used := w.Utilization
	if used == nil {
		used = w.UsedPercentage
	}
	if used == nil {
		return nil
	}
	return &rateWindow{Kind: kind, Label: label, UsedPercent: clampPercent(*used), ResetsAt: parseResetTime(w.ResetsAt), WindowMinutes: minutes}
}

type claudeCredentials struct {
	ClaudeAiOauth *struct {
		AccessToken      string `json:"accessToken"`
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
	} `json:"claudeAiOauth"`
}

var keychainUserPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

// readClaudeCredentials 先读钥匙串（Claude Code 在 mac 上存这里），再读 ~/.claude/.credentials.json。
// 设了 CLAUDE_CONFIG_DIR 时，Claude 2.1+ 的钥匙串条目名带这个目录的哈希后缀。
func readClaudeCredentials(ctx context.Context) (claudeCredentials, bool) {
	var creds claudeCredentials
	configDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if runtime.GOOS == "darwin" {
		service := "Claude Code-credentials"
		if configDir != "" {
			sum := sha256.Sum256([]byte(configDir))
			service += "-" + hex.EncodeToString(sum[:])[:8]
		}
		account := os.Getenv("USER")
		if account == "" {
			if u, err := user.Current(); err == nil {
				account = u.Username
			}
		}
		if !keychainUserPattern.MatchString(account) {
			account = "claude-code-user"
		}
		out, err := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", service, "-a", account, "-w").Output()
		if err == nil && json.Unmarshal([]byte(strings.TrimSpace(string(out))), &creds) == nil && creds.ClaudeAiOauth != nil && creds.ClaudeAiOauth.AccessToken != "" {
			return creds, true
		}
	}
	if configDir == "" {
		home, _ := os.UserHomeDir()
		configDir = filepath.Join(home, ".claude")
	}
	if data, err := os.ReadFile(filepath.Join(configDir, ".credentials.json")); err == nil && json.Unmarshal(data, &creds) == nil && creds.ClaudeAiOauth != nil && creds.ClaudeAiOauth.AccessToken != "" {
		return creds, true
	}
	return creds, false
}

var claudeMaxTier = regexp.MustCompile(`(?i)(?:^|_)max_(\d+x)$`)

func claudePlanName(subscription, tier string) string {
	switch strings.ToLower(strings.TrimSpace(subscription)) {
	case "":
		return ""
	case "pro":
		return "Pro"
	case "max":
		if m := claudeMaxTier.FindStringSubmatch(tier); m != nil {
			return "Max " + strings.ToLower(m[1])
		}
		return "Max"
	case "team":
		return "Team"
	case "enterprise":
		return "Enterprise"
	default:
		return subscription
	}
}

func fetchClaudeRateLimits(ctx context.Context) rateProvider {
	p := rateProvider{ID: "claude-code", Name: "Claude"}
	creds, ok := readClaudeCredentials(ctx)
	if !ok {
		p.Status, p.Message = "unavailable", "没有登录 Claude 订阅账号"
		return p
	}
	p.Plan = claudePlanName(creds.ClaudeAiOauth.SubscriptionType, creds.ClaudeAiOauth.RateLimitTier)
	var data struct {
		FiveHour     *claudeWindow `json:"five_hour"`
		SevenDay     *claudeWindow `json:"seven_day"`
		SevenDayOpus *claudeWindow `json:"seven_day_opus"`
		FableWeekly  *claudeWindow `json:"seven_day_fable"`
		Limits       []struct {
			Kind     string   `json:"kind"`
			Percent  *float64 `json:"percent"`
			ResetsAt any      `json:"resets_at"`
			Scope    *struct {
				Model *struct {
					DisplayName string `json:"display_name"`
				} `json:"model"`
			} `json:"scope"`
		} `json:"limits"`
	}
	status, err := getRateJSON(ctx, "https://api.anthropic.com/api/oauth/usage", map[string]string{
		"Authorization":  "Bearer " + creds.ClaudeAiOauth.AccessToken,
		"anthropic-beta": "oauth-2025-04-20",
		"User-Agent":     "claude-code/2.1.0",
	}, &data)
	if err != nil {
		p.Status, p.Message = "error", rateErrorMessage("Claude", status, err)
		return p
	}
	p.Status = "ok"
	for _, w := range []*rateWindow{data.FiveHour.window("session", "", 300), data.SevenDay.window("weekly", "", 10080)} {
		if w != nil {
			p.Windows = append(p.Windows, *w)
		}
	}
	// 单个模型的每周额度（比如 Fable、Opus）：新版接口放在 limits 里，旧版是 seven_day_xxx。
	seen := map[string]bool{}
	for _, limit := range data.Limits {
		if limit.Kind != "weekly_scoped" || limit.Percent == nil || limit.Scope == nil || limit.Scope.Model == nil {
			continue
		}
		name := strings.TrimSpace(limit.Scope.Model.DisplayName)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		p.Windows = append(p.Windows, rateWindow{Kind: "model", Label: name, UsedPercent: clampPercent(*limit.Percent), ResetsAt: parseResetTime(limit.ResetsAt), WindowMinutes: 10080})
	}
	for name, w := range map[string]*claudeWindow{"Fable": data.FableWeekly, "Opus": data.SevenDayOpus} {
		if seen[strings.ToLower(name)] {
			continue
		}
		if win := w.window("model", name, 10080); win != nil {
			p.Windows = append(p.Windows, *win)
		}
	}
	return p
}

// ---------- Codex ----------

func fetchCodexRateLimits(ctx context.Context) rateProvider {
	p := rateProvider{ID: "codex", Name: "Codex"}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".codex")
	}
	var auth struct {
		Tokens *struct {
			AccessToken string `json:"access_token"`
			AccountID   string `json:"account_id"`
		} `json:"tokens"`
	}
	data, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if err != nil || json.Unmarshal(data, &auth) != nil || auth.Tokens == nil || auth.Tokens.AccessToken == "" {
		p.Status, p.Message = "unavailable", "没有用 ChatGPT 账号登录 Codex"
		return p
	}
	headers := map[string]string{
		"Authorization": "Bearer " + auth.Tokens.AccessToken,
		"User-Agent":    "codex-cli",
		"OpenAI-Beta":   "codex-1",
		"originator":    "Codex Desktop",
	}
	if auth.Tokens.AccountID != "" {
		headers["ChatGPT-Account-Id"] = auth.Tokens.AccountID
	}
	type window struct {
		UsedPercent        *float64 `json:"used_percent"`
		LimitWindowSeconds float64  `json:"limit_window_seconds"`
		ResetAt            any      `json:"reset_at"`
	}
	var usage struct {
		PlanType  string `json:"plan_type"`
		RateLimit *struct {
			Primary   *window `json:"primary_window"`
			Secondary *window `json:"secondary_window"`
		} `json:"rate_limit"`
	}
	status, err := getRateJSON(ctx, "https://chatgpt.com/backend-api/wham/usage", headers, &usage)
	if err != nil {
		p.Status, p.Message = "error", rateErrorMessage("Codex", status, err)
		return p
	}
	p.Status, p.Plan = "ok", codexPlanName(usage.PlanType)
	if usage.RateLimit == nil {
		return p
	}
	// 按窗口长度分：5 小时（300 分钟）和每周（10080 分钟），差一分钟也算。
	var session, weekly *rateWindow
	for i, w := range []*window{usage.RateLimit.Primary, usage.RateLimit.Secondary} {
		if w == nil || w.UsedPercent == nil {
			continue
		}
		minutes := int(math.Ceil(w.LimitWindowSeconds / 60))
		win := &rateWindow{UsedPercent: clampPercent(*w.UsedPercent), ResetsAt: parseResetTime(w.ResetAt), WindowMinutes: minutes}
		switch {
		case abs(minutes-300) <= 1:
			win.Kind = "session"
		case abs(minutes-10080) <= 1:
			win.Kind = "weekly"
		case i == 0:
			win.Kind, win.WindowMinutes = "session", 300
		default:
			win.Kind, win.WindowMinutes = "weekly", 10080
		}
		if win.Kind == "session" && session == nil {
			session = win
		} else if win.Kind == "weekly" && weekly == nil {
			weekly = win
		}
	}
	for _, w := range []*rateWindow{session, weekly} {
		if w != nil {
			p.Windows = append(p.Windows, *w)
		}
	}
	return p
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func codexPlanName(plan string) string {
	plan = strings.TrimSpace(plan)
	if plan == "" {
		return ""
	}
	return strings.ToUpper(plan[:1]) + plan[1:]
}

// ---------- Grok ----------

func fetchGrokRateLimits(ctx context.Context) rateProvider {
	p := rateProvider{ID: "grok", Name: "Grok"}
	home := os.Getenv("GROK_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".grok")
	}
	data, err := os.ReadFile(filepath.Join(home, "auth.json"))
	if errors.Is(err, os.ErrNotExist) {
		p.Status, p.Message = "unavailable", "没有登录 Grok"
		return p
	}
	var entries map[string]struct {
		Key       string `json:"key"`
		UserID    string `json:"user_id"`
		ExpiresAt string `json:"expires_at"`
	}
	if err != nil || json.Unmarshal(data, &entries) != nil {
		p.Status, p.Message = "error", "读不了 Grok 的登录信息"
		return p
	}
	// 优先用 xAI 自己签发的登录（auth.x.ai），Grok Build 2.0 经 Cursor 签发的登录查不了额度。
	var token, userID string
	var expires time.Time
	cursorOnly := false
	for key, e := range entries {
		if e.Key == "" {
			continue
		}
		if key == "cursor::session" {
			cursorOnly = true
			continue
		}
		preferred := key == "https://auth.x.ai" || strings.HasPrefix(key, "https://auth.x.ai::")
		if token == "" || preferred {
			token, userID = e.Key, e.UserID
			expires, _ = time.Parse(time.RFC3339Nano, e.ExpiresAt)
			if preferred {
				break
			}
		}
	}
	if token == "" {
		if cursorOnly {
			p.Status, p.Message = "unavailable", "Grok Build 2.0 的登录暂时查不了额度"
		} else {
			p.Status, p.Message = "unavailable", "没有登录 Grok"
		}
		return p
	}
	if !expires.IsZero() && time.Now().After(expires) {
		p.Status, p.Message = "error", "Grok 登录过期了，用一次 grok 就会自动续上"
		return p
	}
	headers := map[string]string{"Authorization": "Bearer " + token, "X-XAI-Token-Auth": "xai-grok-cli", "Accept": "application/json"}
	if userID != "" {
		headers["x-userid"] = userID
	}
	type config struct {
		CreditUsagePercent *float64 `json:"creditUsagePercent"`
		CurrentPeriod      *struct {
			End string `json:"end"`
		} `json:"currentPeriod"`
		BillingPeriodEnd string     `json:"billingPeriodEnd"`
		SubscriptionTier string     `json:"subscriptionTier"`
		MonthlyLimit     *grokMoney `json:"monthlyLimit"`
		Used             *grokMoney `json:"used"`
	}
	var body struct {
		config
		Config *config `json:"config"`
	}
	status, err := getRateJSON(ctx, "https://cli-chat-proxy.grok.com/v1/billing?format=credits", headers, &body)
	if err != nil {
		p.Status, p.Message = "error", rateErrorMessage("Grok", status, err)
		return p
	}
	c := body.config
	if body.Config != nil {
		c = *body.Config
	}
	p.Status, p.Plan = "ok", grokPlanName(c.SubscriptionTier)
	end := c.BillingPeriodEnd
	if c.CurrentPeriod != nil && c.CurrentPeriod.End != "" {
		end = c.CurrentPeriod.End
	}
	if c.CreditUsagePercent != nil {
		p.Windows = append(p.Windows, rateWindow{Kind: "weekly", UsedPercent: clampPercent(*c.CreditUsagePercent), ResetsAt: parseResetTime(end), WindowMinutes: 10080})
	} else if limit, used := moneyValue(c.MonthlyLimit), moneyValue(c.Used); limit > 0 && used >= 0 {
		p.Windows = append(p.Windows, rateWindow{Kind: "monthly", UsedPercent: clampPercent(used / limit * 100), ResetsAt: parseResetTime(end), WindowMinutes: 43200})
	}
	return p
}

type grokMoney struct {
	Val any `json:"val"`
}

func moneyValue(m *grokMoney) float64 {
	if m == nil {
		return -1
	}
	switch v := m.Val.(type) {
	case float64:
		return v
	case string:
		if n, err := strconv.ParseFloat(v, 64); err == nil {
			return n
		}
	}
	return -1
}

func grokPlanName(tier string) string {
	tier = strings.TrimPrefix(strings.TrimSpace(tier), "SUBSCRIPTION_TIER_")
	if tier == "" || strings.EqualFold(tier, "unspecified") {
		return ""
	}
	parts := strings.Split(strings.ToLower(tier), "_")
	for i, s := range parts {
		if s != "" {
			parts[i] = strings.ToUpper(s[:1]) + s[1:]
		}
	}
	return strings.Join(parts, "")
}

// ---------- DeepSeek ----------

// fetchDeepSeekBalance 用 Milo 设置里给 DeepSeek 填的 API key（没有就用 DEEPSEEK_API_KEY）查账户余额。
var deepSeekBalanceURL = "https://api.deepseek.com/user/balance"

func (s *Service) fetchDeepSeekBalance(ctx context.Context) rateProvider {
	p := rateProvider{ID: "deepseek", Name: "DeepSeek"}
	key := ""
	if config, err := (runner.ModelSettingsStore{Root: s.DataDir}).Load(runner.DeepSeekRuntime); err == nil {
		key = strings.TrimSpace(config.APIKey)
	}
	// dsh 用 API key 登录过时 key 存在它自己的凭据文件里，直接用，不用在 Milo 再填一遍。
	if key == "" {
		key = readDSHAPIKey()
	}
	if key == "" {
		key = strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
	}
	if key == "" {
		p.Status, p.Message = "unavailable", "填上 DeepSeek 的 API key 就能看到余额"
		return p
	}
	var body struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency        string `json:"currency"`
			TotalBalance    string `json:"total_balance"`
			GrantedBalance  string `json:"granted_balance"`
			ToppedUpBalance string `json:"topped_up_balance"`
		} `json:"balance_infos"`
	}
	status, err := getRateJSON(ctx, deepSeekBalanceURL, map[string]string{"Authorization": "Bearer " + key, "Accept": "application/json"}, &body)
	if err != nil {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			p.Status, p.Message = "error", "DeepSeek 的 API key 不对或已失效"
		} else {
			p.Status, p.Message = "error", rateErrorMessage("DeepSeek", status, err)
		}
		return p
	}
	if len(body.BalanceInfos) == 0 {
		p.Status, p.Message = "error", "DeepSeek 没有返回余额"
		return p
	}
	// 有人民币余额就显示人民币，否则取第一种币种。
	info := body.BalanceInfos[0]
	for _, item := range body.BalanceInfos {
		if item.Currency == "CNY" {
			info = item
		}
	}
	number := func(v string) float64 { n, _ := strconv.ParseFloat(strings.TrimSpace(v), 64); return n }
	p.Status, p.Plan = "ok", "按量付费"
	p.Balance = &rateBalance{Currency: info.Currency, Total: number(info.TotalBalance), Granted: number(info.GrantedBalance), ToppedUp: number(info.ToppedUpBalance), Available: body.IsAvailable}
	return p
}

// readDSHAPIKey 读 dsh 自己保存的 DeepSeek API key（$DSH_HOME 或 ~/.dsh 下的 .credentials.yaml）：
// 用 API key 登录 dsh 时，key 存在 refs 段的 DEEPSEEK_API_KEY，或者一条 kind 为 api-key 的记录里。账号登录的令牌不用。
func readDSHAPIKey() string {
	home := os.Getenv("DSH_HOME")
	if home == "" {
		h, _ := os.UserHomeDir()
		home = filepath.Join(h, ".dsh")
	}
	data, err := os.ReadFile(filepath.Join(home, ".credentials.yaml"))
	if err != nil {
		return ""
	}
	var creds struct {
		Refs    map[string]any `yaml:"refs"`
		Records map[string]struct {
			Kind string `yaml:"kind"`
			Key  string `yaml:"key"`
			Env  any    `yaml:"env"`
		} `yaml:"records"`
	}
	if yaml.Unmarshal(data, &creds) != nil {
		return ""
	}
	if v, ok := creds.Refs["DEEPSEEK_API_KEY"].(string); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	// 多条 api-key 记录时优先挂在 DEEPSEEK_API_KEY 上的那条。
	fallback := ""
	for _, r := range creds.Records {
		if r.Kind != "api-key" || strings.TrimSpace(r.Key) == "" {
			continue
		}
		if env, _ := r.Env.(string); env == "DEEPSEEK_API_KEY" {
			return strings.TrimSpace(r.Key)
		}
		if list, ok := r.Env.([]any); ok {
			for _, e := range list {
				if e == "DEEPSEEK_API_KEY" {
					return strings.TrimSpace(r.Key)
				}
			}
		}
		if fallback == "" {
			fallback = strings.TrimSpace(r.Key)
		}
	}
	return fallback
}

// ---------- Milo Cloud ----------

func (s *Service) fetchMiloCloudRateLimits(ctx context.Context) rateProvider {
	p := rateProvider{ID: "remote", Name: "Milo Cloud"}
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil || service.URL == "" || service.Token == "" {
		p.Status, p.Message = "unavailable", "没有连接 Milo Cloud"
		return p
	}
	raw, err := remoteturn.FetchBilling(ctx, service.URL, service.Token)
	if errors.Is(err, remoteturn.ErrBillingUnsupported) {
		p.Status, p.Message = "unavailable", "这个 Milo Cloud 没有额度"
		return p
	}
	if err != nil {
		p.Status, p.Message = "error", serviceError(err).Error()
		return p
	}
	type window struct {
		Limited bool    `json:"limited"`
		Percent float64 `json:"percent"`
		Reset   string  `json:"reset"`
	}
	var billing struct {
		Active bool   `json:"active"`
		Exempt bool   `json:"exempt"`
		Plan   string `json:"plan"`
		Plans  []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"plans"`
		Quota *struct {
			Limited  bool   `json:"limited"`
			FiveHour window `json:"five_hour"`
			Weekly   window `json:"weekly"`
		} `json:"quota"`
	}
	if json.Unmarshal(raw, &billing) != nil {
		p.Status, p.Message = "error", "Milo Cloud 返回的额度看不懂"
		return p
	}
	for _, plan := range billing.Plans {
		if plan.ID == billing.Plan {
			p.Plan = plan.Name
		}
	}
	if p.Plan == "" && billing.Active {
		p.Plan = "已订阅"
	}
	p.Status = "ok"
	if billing.Quota == nil || !billing.Quota.Limited {
		if !billing.Active && !billing.Exempt {
			p.Status, p.Message = "unavailable", "还没有订阅 Milo Cloud"
		}
		return p
	}
	for _, w := range []struct {
		kind    string
		minutes int
		window  window
	}{{"session", 300, billing.Quota.FiveHour}, {"weekly", 10080, billing.Quota.Weekly}} {
		if w.window.Limited {
			p.Windows = append(p.Windows, rateWindow{Kind: w.kind, UsedPercent: clampPercent(w.window.Percent), ResetsAt: parseResetTime(w.window.Reset), WindowMinutes: w.minutes})
		}
	}
	return p
}

func rateErrorMessage(name string, status int, err error) string {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return name + " 登录过期了，用一次 " + name + " 就会自动续上"
	case status == http.StatusTooManyRequests:
		return name + " 额度查询太频繁，稍后再试"
	case status >= 500:
		return name + " 额度服务暂时不可用"
	case status == 0:
		return "连不上 " + name + " 的额度服务"
	default:
		return name + " 额度暂时查不到（" + err.Error() + "）"
	}
}
