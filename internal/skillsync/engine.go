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
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"
)

// verifyInterval 是本机没有变化时核对服务端清单的间隔。
const verifyInterval = 5 * time.Minute

// ErrNotConfigured 表示还没有设置推理服务，没有同步对象。
var ErrNotConfigured = errors.New("还没有设置推理服务")

// Engine 在用户电脑上运行：定期扫描技能，有变化时推给推理服务。
// 用户级技能总是同步；项目级技能只同步跑过远程推理的工作区。
type Engine struct {
	// DataDir 保存开关和已跟踪的工作区（skill-sync.json）。
	DataDir string
	Home    string
	// Service 返回推理服务地址和令牌；没设置时返回 ErrNotConfigured。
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
	endpoint string // remote 对应的推理服务地址和令牌摘要
	pushed   string // 推理服务已确认的清单摘要
	verified time.Time
	syncing  bool
	lastErr  string
	checked  time.Time
	wake     chan struct{}
}

type prefs struct {
	Excluded   []string `json:"excluded"`
	Workspaces []string `json:"workspaces"`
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

// Run 每隔 Interval 检查一次，有变化就同步；开关改动后立即检查。直到 ctx 结束。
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
		err := e.Sync(passCtx, false)
		cancel()
		if message := errorText(err); message != last && !errors.Is(err, ErrNotConfigured) {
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

// Sync 扫描一遍；清单和推理服务上的不同（或 force）时推送。
func (e *Engine) Sync(ctx context.Context, force bool) error {
	e.runMu.Lock()
	defer e.runMu.Unlock()
	if e.scanner == nil {
		e.scanner = NewScanner()
	}
	var url, token string
	serviceErr := ErrNotConfigured
	if e.Service != nil {
		url, token, serviceErr = e.Service()
	}
	if serviceErr != nil {
		// 没有同步对象时不扫描：只用本地运行时的用户不为此读文件。
		e.mu.Lock()
		e.items, e.remote, e.endpoint, e.pushed, e.lastErr = nil, nil, "", "", ""
		e.mu.Unlock()
		return serviceErr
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
	excluded := map[string]bool{}
	for _, key := range p.Excluded {
		excluded[key] = true
	}
	target := Target{Home: e.Home, Workspaces: slices.Clone(p.Workspaces), Excluded: excluded}
	e.mu.Unlock()

	items := e.scanner.Scan(target)
	bundles := []Bundle{}
	for _, item := range items {
		if !item.Excluded && item.Error == "" {
			bundles = append(bundles, item.Bundle)
		}
	}
	digest := ManifestDigest(bundles)

	e.mu.Lock()
	e.items = items
	sum := sha256.Sum256([]byte(url + "\x00" + token))
	endpoint := hex.EncodeToString(sum[:])
	if endpoint != e.endpoint {
		e.remote, e.endpoint, e.pushed = nil, endpoint, ""
	}
	// 本机没变时隔一段时间再核对一次服务端：服务端换了机器或丢了数据时能补上。
	// 服务端还在审核时每次都取一次状态，面板能看到审核结果。
	stale := time.Since(e.verified) > verifyInterval || e.reviewing()
	if !force && e.pushed == digest && !stale {
		e.mu.Unlock()
		return nil
	}
	check := !force && (e.pushed == "" || e.pushed == digest)
	e.syncing = true
	e.mu.Unlock()

	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	remote := Remote{URL: url, Header: header, Client: e.Client}
	state, err := remote.Push(ctx, bundles, e.open, check)

	e.mu.Lock()
	defer e.mu.Unlock()
	e.syncing = false
	if err != nil {
		if IsNotFound(err) {
			err = errors.New("推理服务不支持技能同步，请升级推理服务")
		}
		e.lastErr = err.Error()
		return err
	}
	e.lastErr, e.checked, e.verified = "", time.Now(), time.Now()
	e.pushed = state.Digest
	e.remote = map[string]Synced{}
	for _, b := range state.Bundles {
		e.remote[b.Key()] = b
	}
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

// Prepare 在一轮远程推理开始前调用：开始跟踪工作区，把变化同步上去，返回要开放的目录。
// 同步失败不妨碍这一轮执行，错误只用于提示。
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
	syncErr := e.Sync(ctx, false)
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

// SetExcluded 打开或关闭一个技能的同步，随后立即检查一次。
func (e *Engine) SetExcluded(key string, excluded bool) error {
	e.mu.Lock()
	p := e.loadPrefs()
	index := slices.Index(p.Excluded, key)
	switch {
	case excluded && index < 0:
		p.Excluded = append(p.Excluded, key)
		sort.Strings(p.Excluded)
	case !excluded && index >= 0:
		p.Excluded = slices.Delete(p.Excluded, index, index+1)
	default:
		e.mu.Unlock()
		return nil
	}
	err := e.savePrefs()
	// 面板马上显示新状态：关闭的显示已关闭，打开的在下一次扫描上传前显示同步中。
	for i := range e.items {
		if e.items[i].Key() == key {
			e.items[i].Excluded, e.items[i].digest = excluded, ""
		}
	}
	e.mu.Unlock()
	e.Wake()
	return err
}

// StatusItem 是面板里的一行。State：synced 已同步、pending 等待同步、reviewing 服务端审核中、
// rejected 服务端检查有风险（不下发）、failed 失败、excluded 已关闭。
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
	Configured bool         `json:"configured"`
	Syncing    bool         `json:"syncing"`
	CheckedAt  *time.Time   `json:"checked_at,omitempty"`
	Error      string       `json:"error,omitempty"`
	SkillsDir  string       `json:"skills_dir"`
	Items      []StatusItem `json:"items"`
}

// Status 返回面板展示用的状态：本机扫描到的每个技能，以及推理服务上对应内容的同步时间。
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	status := Status{Configured: e.endpoint != "", Syncing: e.syncing, Error: e.lastErr, SkillsDir: filepath.Join(e.Home, ".claude", "skills"), Items: []StatusItem{}}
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
		default:
			row.State = "pending"
		}
		status.Items = append(status.Items, row)
	}
	return status
}
