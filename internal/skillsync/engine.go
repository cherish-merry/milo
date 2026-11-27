package skillsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// verifyInterval 是后台读取服务端清单（只读状态，不上传）的间隔，用来在面板上显示哪些技能有更新没同步。
const verifyInterval = 5 * time.Minute

// ErrPrivacyRequired 表示用户还没有看过并同意技能同步的隐私说明，不能上传。
var ErrPrivacyRequired = errors.New("第一次同步前请先阅读并同意技能同步的隐私说明")

// ErrNotConfigured 表示还没有设置推理服务，没有同步对象。
var ErrNotConfigured = errors.New("还没有设置 Milo Cloud")

// ErrSyncDisabled 表示推理服务没有开放技能同步（服务端关闭了，或者是不下发同步地址的旧版服务）。
var ErrSyncDisabled = errors.New("Milo Cloud 没有开放技能同步")

// OfflineError 表示设置了推理服务但现在连不上（网络不通、服务没启动、登录过期）：这时不同步，
// 也不把每个技能标成失败，连上后自动继续。
type OfflineError struct{ Reason string }

func (e *OfflineError) Error() string { return e.Reason }

// 同步状态：unconfigured 没设置推理服务，offline 连不上，disabled 服务端没开放，ready 可以同步。
const (
	StateUnconfigured = "unconfigured"
	StateOffline      = "offline"
	StateDisabled     = "disabled"
	StateReady        = "ready"
)

// Engine 在用户电脑上运行：后台只在本机扫描技能、定期读取 Milo Cloud 上的清单，不自动上传。
// 技能默认不同步：用户打开某个技能的开关或点「同步」时才上传（Milo Cloud 会用模型审核新内容，会用掉 token）。
// 第一次上传前用户要先同意隐私说明（AcceptPrivacy）。项目级技能只列出跑过远程推理的工作区。
type Engine struct {
	// DataDir 保存开关和已跟踪的工作区（skill-sync.json）。
	DataDir string
	Home    string
	// Service 返回技能同步地址（推理服务下发，含路径；只有主机时用默认路径）和令牌。
	// 没设置推理服务时返回 ErrNotConfigured，连不上时返回 *OfflineError，服务端没开放时返回 ErrSyncDisabled。
	Service  func() (url, token string, err error)
	Interval time.Duration
	Logger   *log.Logger
	Client   *http.Client

	runMu   sync.Mutex // 一次只跑一轮同步
	scanner *Scanner

	mu       sync.Mutex
	prefs    *prefs
	items    []Item
	remote   map[string]Synced
	endpoint string // remote 对应的 Milo Cloud 地址和令牌摘要
	pushed   string // Milo Cloud 已确认的清单摘要
	verified time.Time
	syncing  bool
	lastErr  string
	state    string // 最近一轮的同步状态，见 State* 常量
	notice   string // offline、disabled 时给用户看的原因
	checked  time.Time
	wake     chan struct{}
}

// prefs 保存在 skill-sync.json。旧版本按「默认同步、excluded 关闭」保存，升级后一律按默认不同步处理。
type prefs struct {
	Included          []string   `json:"included"`
	Workspaces        []string   `json:"workspaces"`
	PrivacyAcceptedAt *time.Time `json:"privacy_accepted_at,omitempty"`
}

// Local 是一轮远程推理在用户电脑上要开放的目录。
type Local struct {
	// SkillRoots 是用户家目录下存在的技能目录（Claude Code、通用、Codex），Agent 可以免确认读取。
	SkillRoots []string
	// Roots 是执行器允许访问的目录：工作区、各技能目录和各技能链接到的实际目录。
	Roots []string
}

func (e *Engine) prefsPath() string { return filepath.Join(e.DataDir, "skill-sync.json") }

func (e *Engine) loadPrefs() *prefs {
	if e.prefs != nil {
		return e.prefs
	}
	e.prefs = &prefs{}
	if data, err := os.ReadFile(e.prefsPath()); err == nil {
		_ = json.Unmarshal(data, e.prefs)
	}
	return e.prefs
}

func (e *Engine) savePrefs() error {
	data, err := json.MarshalIndent(e.prefs, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(e.DataDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(e.prefsPath(), data, 0o600)
}

func (e *Engine) logf(format string, args ...any) {
	if e.Logger != nil {
		e.Logger.Printf(format, args...)
	}
}

// Run 每隔 Interval 在本机扫描一次并按需读取服务端清单（不上传）；设置变了后立即检查。直到 ctx 结束。
func (e *Engine) Run(ctx context.Context) {
	interval := e.Interval
	if interval <= 0 {
		interval = 3 * time.Second
	}
	e.mu.Lock()
	if e.wake == nil {
		e.wake = make(chan struct{}, 1)
	}
	wake := e.wake
	e.mu.Unlock()
	timer := time.NewTimer(0)
	defer timer.Stop()
	last := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-wake:
		}
		passCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err := e.Refresh(passCtx)
		cancel()
		var offline *OfflineError
		if message := errorText(err); message != last && !errors.Is(err, ErrNotConfigured) && !errors.Is(err, ErrSyncDisabled) && !errors.As(err, &offline) {
			if message != "" {
				e.logf("skill sync: %s", message)
			}
			last = message
		}
		timer.Reset(interval)
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Wake 让后台立即检查一次，比如推理服务设置变了之后。
func (e *Engine) Wake() {
	e.mu.Lock()
	wake := e.wake
	e.mu.Unlock()
	if wake != nil {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// endpointInfo 取同步地址；没有同步对象（没设置、连不上、服务端没开放）时清空列表、只显示原因，连上后自动继续。
func (e *Engine) endpointInfo() (url, token string, err error) {
	serviceErr := ErrNotConfigured
	if e.Service != nil {
		url, token, serviceErr = e.Service()
	}
	if serviceErr == nil {
		return url, token, nil
	}
	state, notice := StateUnconfigured, ""
	var offline *OfflineError
	switch {
	case errors.As(serviceErr, &offline):
		state, notice = StateOffline, offline.Reason
	case errors.Is(serviceErr, ErrSyncDisabled):
		state, notice = StateDisabled, ErrSyncDisabled.Error()
	case !errors.Is(serviceErr, ErrNotConfigured):
		state, notice = StateOffline, serviceErr.Error()
	}
	e.mu.Lock()
	e.items, e.remote, e.endpoint, e.pushed, e.lastErr = nil, nil, "", "", ""
	e.state, e.notice = state, notice
	e.mu.Unlock()
	return "", "", serviceErr
}

// scan 在本机扫描一遍（只读取用户选了同步的技能的内容），更新面板列表。调用方持有 e.runMu。
func (e *Engine) scan(url, token string) {
	if e.scanner == nil {
		e.scanner = NewScanner()
	}
	e.mu.Lock()
	p := e.loadPrefs()
	// 已删除的工作区（比如清理掉的任务目录）不再跟踪。
	kept := p.Workspaces[:0:0]
	for _, workspace := range p.Workspaces {
		if info, err := os.Stat(workspace); err == nil && info.IsDir() {
			kept = append(kept, workspace)
		}
	}
	if len(kept) != len(p.Workspaces) {
		p.Workspaces = kept
		if err := e.savePrefs(); err != nil {
			e.logf("skill sync: %v", err)
		}
	}
	included := map[string]bool{}
	for _, key := range p.Included {
		included[key] = true
	}
	target := Target{Home: e.Home, Workspaces: slices.Clone(p.Workspaces), Included: included}
	e.mu.Unlock()

	items := e.scanner.Scan(target)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.items = items
	e.state, e.notice = StateReady, ""
	sum := sha256.Sum256([]byte(url + "\x00" + token))
	if endpoint := hex.EncodeToString(sum[:]); endpoint != e.endpoint {
		e.remote, e.endpoint, e.pushed, e.verified, e.lastErr = nil, endpoint, "", time.Time{}, ""
	}
}

func (e *Engine) remoteFor(url, token string) Remote {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	base, prefix := splitSyncURL(url)
	return Remote{URL: base, Prefix: prefix, Header: header, Client: e.Client}
}

// record 记下服务端返回的清单。调用方持有 e.mu。
func (e *Engine) record(state State) {
	e.lastErr, e.checked, e.verified = "", time.Now(), time.Now()
	e.pushed = state.Digest
	e.remote = map[string]Synced{}
	for _, b := range state.Bundles {
		e.remote[b.Key()] = b
	}
}

// Refresh 在本机扫描一遍，并隔一段时间（或服务端还在审核时）读取一次服务端清单。只读，不上传、不触发审核。
func (e *Engine) Refresh(ctx context.Context) error {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	url, token, err := e.endpointInfo()
	if err != nil {
		return err
	}
	e.scan(url, token)
	e.mu.Lock()
	stale := e.verified.IsZero() || time.Since(e.verified) > verifyInterval || e.reviewing()
	e.mu.Unlock()
	if !stale {
		return nil
	}
	state, err := e.remoteFor(url, token).State(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		if IsNotFound(err) {
			err = errors.New("Milo Cloud 不支持技能同步，请升级 Milo Cloud")
		}
		e.lastErr = err.Error()
		return err
	}
	e.record(state)
	return nil
}

// Sync 把用户选了同步的技能推到 Milo Cloud。keys 为 nil 时上传所有选了的技能的本机最新内容；
// 否则只上传 keys 里的技能，其余选了的技能保持服务端已有的版本（没上传过的不传），取消选择的从服务端移除。
// 用户还没同意隐私说明时返回 ErrPrivacyRequired。
func (e *Engine) Sync(ctx context.Context, keys []string) error {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	e.mu.Lock()
	accepted := e.loadPrefs().PrivacyAcceptedAt != nil
	e.mu.Unlock()
	if !accepted {
		return ErrPrivacyRequired
	}
	url, token, err := e.endpointInfo()
	if err != nil {
		return err
	}
	e.scan(url, token)
	remote := e.remoteFor(url, token)
	e.mu.Lock()
	known := e.remote != nil
	e.mu.Unlock()
	if !known {
		// 还没读过服务端清单：先读，未选中上传的技能才能沿用服务端版本。
		state, err := remote.State(ctx)
		if err != nil {
			e.mu.Lock()
			e.lastErr = err.Error()
			e.mu.Unlock()
			return err
		}
		e.mu.Lock()
		e.record(state)
		e.mu.Unlock()
	}

	var only map[string]bool
	if keys != nil {
		only = map[string]bool{}
		for _, key := range keys {
			only[key] = true
		}
	}
	e.mu.Lock()
	bundles := []Bundle{}
	for _, item := range e.items {
		key := item.Key()
		switch {
		case item.Excluded:
		case only == nil || only[key]:
			if item.Error == "" {
				bundles = append(bundles, item.Bundle)
			} else if old, ok := e.remote[key]; ok && only != nil {
				bundles = append(bundles, old.Bundle)
			}
		default:
			if old, ok := e.remote[key]; ok {
				bundles = append(bundles, old.Bundle)
			}
		}
	}
	if ManifestDigest(bundles) == e.pushed {
		e.lastErr = ""
		e.mu.Unlock()
		return nil
	}
	e.syncing = true
	e.mu.Unlock()

	state, err := remote.Push(ctx, bundles, e.open, false)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.syncing = false
	if err != nil {
		if IsNotFound(err) {
			err = errors.New("Milo Cloud 不支持技能同步，请升级 Milo Cloud")
		}
		e.lastErr = err.Error()
		return err
	}
	e.record(state)
	return nil
}

// reviewing 判断服务端是否还有审核中的技能。调用方持有 e.mu。
func (e *Engine) reviewing() bool {
	for _, b := range e.remote {
		if b.Review != nil && b.Review.Status == ReviewPending {
			return true
		}
	}
	return false
}

// open 读取要上传的本机文件，并确认内容和扫描时一致；扫描后被改过的等下一轮再传。
func (e *Engine) open(sha string) ([]byte, error) {
	path, ok := e.scanner.Blob(sha)
	if !ok {
		return nil, fmt.Errorf("找不到内容 %s", sha[:12])
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != sha {
		return nil, fmt.Errorf("%s 在同步时被修改，稍后重试", path)
	}
	return data, nil
}

// Prepare 在一轮远程推理开始前调用：开始跟踪工作区（项目级技能出现在面板里，由用户决定是否同步），
// 返回要开放的目录。不上传任何内容：远程执行用 Milo Cloud 上已有的技能。
func (e *Engine) Prepare(ctx context.Context, workspace string) (Local, error) {
	workspace = filepath.Clean(workspace)
	local := Local{}
	for _, root := range SkillRoots(e.Home) {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			local.SkillRoots = append(local.SkillRoots, root)
		}
	}
	e.mu.Lock()
	p := e.loadPrefs()
	var saveErr error
	if !slices.Contains(p.Workspaces, workspace) {
		p.Workspaces = append(p.Workspaces, workspace)
		sort.Strings(p.Workspaces)
		saveErr = e.savePrefs()
	}
	e.mu.Unlock()
	syncErr := e.Refresh(ctx)
	local.Roots = append([]string{workspace}, local.SkillRoots...)
	e.mu.Lock()
	for _, item := range e.items {
		if item.Kind == KindSkill && item.Source == SourceUser {
			local.Roots = append(local.Roots, item.LocalDir)
		}
	}
	e.mu.Unlock()
	return local, errors.Join(saveErr, syncErr)
}

// SetIncluded 打开或关闭一个技能的同步。打开时立即上传这一个技能（要先同意隐私说明），
// 关闭时把它从 Milo Cloud 移除；其他技能保持服务端已有的版本，不顺带上传。
func (e *Engine) SetIncluded(ctx context.Context, key string, included bool) error {
	e.mu.Lock()
	p := e.loadPrefs()
	if included && p.PrivacyAcceptedAt == nil {
		e.mu.Unlock()
		return ErrPrivacyRequired
	}
	index := slices.Index(p.Included, key)
	var err error
	switch {
	case included && index < 0:
		p.Included = append(p.Included, key)
		sort.Strings(p.Included)
		err = e.savePrefs()
	case !included && index >= 0:
		p.Included = slices.Delete(p.Included, index, index+1)
		err = e.savePrefs()
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	keys := []string{}
	if included {
		keys = append(keys, key)
	}
	return e.Sync(ctx, keys)
}

// AcceptPrivacy 记下用户同意了技能同步的隐私说明；之后同步不再询问。
func (e *Engine) AcceptPrivacy() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.loadPrefs()
	if p.PrivacyAcceptedAt != nil {
		return nil
	}
	now := time.Now().UTC()
	p.PrivacyAcceptedAt = &now
	return e.savePrefs()
}

// StatusItem 是面板里的一行。State：excluded 没有选择同步（默认）、pending 选了但还没上传过、
// outdated 本机改过、Milo Cloud 上还是旧版本、synced 已同步、reviewing 服务端审核中、
// rejected 服务端检查有风险（不下发）、failed 失败。
type StatusItem struct {
	Key         string     `json:"key"`
	Kind        string     `json:"kind"`
	Source      string     `json:"source"`
	Workspace   string     `json:"workspace,omitempty"`
	Dir         string     `json:"dir"`
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	LocalDir    string     `json:"local_dir"`
	Files       int        `json:"files"`
	State       string     `json:"state"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
	Error       string     `json:"error,omitempty"`
	// Skipped 是没有上传的文件（过大、二进制、疑似凭据或密钥）；它们只在用户电脑上使用。
	Skipped []Skipped `json:"skipped,omitempty"`
	// Issues 是服务端审核发现的风险。
	Issues []Issue `json:"issues,omitempty"`
}

type Status struct {
	Configured bool `json:"configured"`
	// State 是 unconfigured、offline、disabled 或 ready；只有 ready 时才有技能列表。
	State string `json:"state"`
	// Notice 是 offline、disabled 时的原因。
	Notice  string `json:"notice,omitempty"`
	Syncing bool   `json:"syncing"`
	// PrivacyAccepted 表示用户已同意隐私说明；没同意时界面在第一次同步前先展示说明。
	PrivacyAccepted bool         `json:"privacy_accepted"`
	CheckedAt       *time.Time   `json:"checked_at,omitempty"`
	Error           string       `json:"error,omitempty"`
	SkillsDir       string       `json:"skills_dir"`
	Items           []StatusItem `json:"items"`
}

// Status 返回面板展示用的状态：本机扫描到的每个技能，以及推理服务上对应内容的同步时间。
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	state := e.state
	if state == "" {
		state = StateUnconfigured
	}
	status := Status{Configured: state != StateUnconfigured, State: state, Notice: e.notice, Syncing: e.syncing, PrivacyAccepted: e.loadPrefs().PrivacyAcceptedAt != nil, Error: e.lastErr, SkillsDir: filepath.Join(e.Home, ".claude", "skills"), Items: []StatusItem{}}
	if !e.checked.IsZero() {
		checked := e.checked
		status.CheckedAt = &checked
	}
	for _, item := range e.items {
		row := StatusItem{Key: item.Key(), Kind: item.Kind, Source: item.Source, Workspace: item.Workspace, Dir: item.Dir, Name: item.Name, Description: item.Description, LocalDir: item.LocalDir, Files: len(item.Files), Error: item.Error, Skipped: item.Skipped}
		remote, onServer := e.remote[row.Key]
		switch {
		case item.Excluded:
			row.State = "excluded"
		case item.Error != "":
			row.State = "failed"
		case onServer && remote.Digest == item.digest && remote.Review != nil && remote.Review.Status == ReviewPending:
			row.State = "reviewing"
		case onServer && remote.Digest == item.digest && remote.Review != nil && remote.Review.Status == ReviewRejected:
			row.State, row.Error, row.Issues = "rejected", remote.Review.Reason, remote.Review.Issues
		case onServer && remote.Digest == item.digest:
			row.State = "synced"
			synced := remote.SyncedAt
			row.SyncedAt = &synced
		case e.lastErr != "":
			row.State, row.Error = "failed", e.lastErr
		case onServer:
			row.State = "outdated"
			synced := remote.SyncedAt
			row.SyncedAt = &synced
		default:
			row.State = "pending"
		}
		status.Items = append(status.Items, row)
	}
	return status
}

// splitSyncURL 把同步地址拆成主机部分和接口前缀；没有路径时用默认前缀。
func splitSyncURL(raw string) (base, prefix string) {
	parsed, err := neturl.Parse(raw)
	if err != nil || parsed.Host == "" {
		return raw, ""
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	parsed.Path, parsed.RawPath = "", ""
	return parsed.String(), path
}
