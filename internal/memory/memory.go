// Package memory 是 Milo 自己的长期记忆：按用户一份、跨任务、跨运行时共用。
// Claude Code、Codex、DeepSeek、Grok 在 Milo 任务里都通过同一组 Milo 工具（Remember / Recall / Forget）读写它，
// 各运行时自带的记忆在 Milo 任务里关掉（见 runner 包），两者不同步。
//
// 记忆分三级：全局（所有任务）、目录（在同一个工作目录里的任务）、群聊（同一个群里的任务）。
// 一个任务看到全局 + 它所在目录 + 它所在群的记忆。
//
// 存储：数据目录下 memory/global/、memory/dirs/<目录键>/、memory/groups/<群 ID>/，每级里一条一个 Markdown 文件
// （YAML 头 + 正文），.scope.json 记下这一级是哪个目录或哪个群，MEMORY.md 是 Milo 生成的索引给人看；
// 删掉的条目移进 memory/.trash/，可以找回。
package memory

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
	"gopkg.in/yaml.v3"
)

// 记忆的级别。
const (
	ScopeGlobal = "global"
	ScopeDir    = "dir"
	ScopeGroup  = "group"
)

// Limits：单条正文、描述和每一级条数的上限，防止记忆无限膨胀。
const (
	MaxBody        = 8 << 10
	MaxDescription = 200
	MaxEntries     = 300
)

// namePattern：名字就是文件名，只允许字母（含中文）、数字、- 和 _。
var namePattern = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_-]{0,63}$`)

// Scope 是一条记忆所属的级别：全局；某个工作目录（Key 是目录键，见 DirKey）；某个群（Key 是群 ID）。
type Scope struct {
	Kind string `json:"kind"`
	Key  string `json:"key,omitempty"`
}

// Global 是全局级别。
func Global() Scope { return Scope{Kind: ScopeGlobal} }

// Dir 是某个工作目录的级别；device 为空表示 Milo 服务所在的机器。
func Dir(device, path string) Scope { return Scope{Kind: ScopeDir, Key: DirKey(device, path)} }

// Group 是某个群的级别。
func Group(id string) Scope { return Scope{Kind: ScopeGroup, Key: id} }

// DirKey 是工作目录的标识：本机直接用路径，其他设备在前面加「设备:」。
func DirKey(device, path string) string {
	path = filepath.Clean(path)
	if device == "" {
		return path
	}
	return device + ":" + path
}

// Valid 判断级别是否合法。
func (s Scope) Valid() bool {
	switch s.Kind {
	case ScopeGlobal:
		return s.Key == ""
	case ScopeDir:
		return s.Key != ""
	case ScopeGroup:
		return s.Key != "" && !strings.ContainsAny(s.Key, `/\`) && s.Key != "." && s.Key != ".."
	}
	return false
}

// Source 记下一条记忆从哪来：哪个任务、哪个运行时写的；手动在界面写的 Imported 为 "user"。
type Source struct {
	Task      string `yaml:"task,omitempty" json:"task,omitempty"`
	TaskTitle string `yaml:"task_title,omitempty" json:"task_title,omitempty"`
	Runtime   string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	Imported  string `yaml:"imported,omitempty" json:"imported,omitempty"`
}

// Entry 是一条记忆。
type Entry struct {
	Name        string    `yaml:"name" json:"name"`
	Description string    `yaml:"description" json:"description"`
	Created     time.Time `yaml:"created" json:"created"`
	Updated     time.Time `yaml:"updated" json:"updated"`
	Source      Source    `yaml:"source,omitempty" json:"source"`
	Body        string    `yaml:"-" json:"body"`
	Scope       Scope     `yaml:"-" json:"scope"`
}

// Store 是一个用户的记忆目录。
type Store struct {
	Dir      string
	Now      func() time.Time
	mu       sync.Mutex
	migrated bool
}

// ErrNotFound 表示没有这个名字的记忆。
var ErrNotFound = errors.New("没有这条记忆")

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ValidName 判断名字能不能当记忆名。
func ValidName(name string) bool { return namePattern.MatchString(name) }

// scopeDir 是一级记忆在磁盘上的目录。
func (s *Store) scopeDir(scope Scope) string {
	switch scope.Kind {
	case ScopeDir:
		sum := sha256.Sum256([]byte(scope.Key))
		return filepath.Join(s.Dir, "dirs", hex.EncodeToString(sum[:8]))
	case ScopeGroup:
		return filepath.Join(s.Dir, "groups", scope.Key)
	}
	return filepath.Join(s.Dir, "global")
}

func (s *Store) path(scope Scope, name string) string {
	return filepath.Join(s.scopeDir(scope), name+".md")
}

// migrate 把三级之前平铺在 memory/ 下的记忆挪进全局级（只做一次）。
func (s *Store) migrate() error {
	if s.migrated {
		return nil
	}
	items, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		s.migrated = true
		return nil
	}
	if err != nil {
		return err
	}
	moved := false
	for _, item := range items {
		name, ok := strings.CutSuffix(item.Name(), ".md")
		if !ok || item.IsDir() {
			continue
		}
		if name == "MEMORY" {
			_ = os.Remove(filepath.Join(s.Dir, item.Name()))
			continue
		}
		if !ValidName(name) {
			continue
		}
		if err = os.MkdirAll(s.scopeDir(Global()), 0o700); err != nil {
			return err
		}
		if err = platform.Rename(filepath.Join(s.Dir, item.Name()), s.path(Global(), name)); err != nil {
			return err
		}
		moved = true
	}
	s.migrated = true
	if moved {
		return s.writeIndex(Global())
	}
	return nil
}

// Scopes 返回已有记忆的全部级别（有过记忆的目录和群）。
func (s *Store) Scopes() ([]Scope, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s.scopes()
}

func (s *Store) scopes() ([]Scope, error) {
	scopes := []Scope{Global()}
	for _, kind := range []string{"dirs", "groups"} {
		items, err := os.ReadDir(filepath.Join(s.Dir, kind))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if !item.IsDir() {
				continue
			}
			data, err := os.ReadFile(filepath.Join(s.Dir, kind, item.Name(), ".scope.json"))
			if err != nil {
				continue
			}
			var scope Scope
			if json.Unmarshal(data, &scope) == nil && scope.Valid() {
				scopes = append(scopes, scope)
			}
		}
	}
	return scopes, nil
}

// List 返回一级里的全部记忆，按名字排序；没有时为空。
func (s *Store) List(scope Scope) ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s.list(scope)
}

// ListAll 返回所有级别的记忆：全局在前，然后是各目录、各群。
func (s *Store) ListAll() ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.migrate(); err != nil {
		return nil, err
	}
	scopes, err := s.scopes()
	if err != nil {
		return nil, err
	}
	all := []Entry{}
	for _, scope := range scopes {
		entries, err := s.list(scope)
		if err != nil {
			return nil, err
		}
		all = append(all, entries...)
	}
	return all, nil
}

func (s *Store) list(scope Scope) ([]Entry, error) {
	if !scope.Valid() {
		return nil, errors.New("记忆级别不合法")
	}
	items, err := os.ReadDir(s.scopeDir(scope))
	if errors.Is(err, os.ErrNotExist) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	entries := []Entry{}
	for _, item := range items {
		name, ok := strings.CutSuffix(item.Name(), ".md")
		if !ok || item.IsDir() || name == "MEMORY" || !ValidName(name) {
			continue
		}
		entry, err := s.read(scope, name)
		if err != nil {
			continue
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

// Get 读一条记忆。
func (s *Store) Get(scope Scope, name string) (Entry, error) {
	if !ValidName(name) || !scope.Valid() {
		return Entry{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.migrate(); err != nil {
		return Entry{}, err
	}
	return s.read(scope, name)
}

func (s *Store) read(scope Scope, name string) (Entry, error) {
	data, err := os.ReadFile(s.path(scope, name))
	if errors.Is(err, os.ErrNotExist) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	entry, err := Parse(data)
	if err != nil {
		return Entry{}, err
	}
	entry.Name, entry.Scope = name, scope
	return entry, nil
}

// Parse 解析一条记忆文件：--- 包住的 YAML 头加正文。没有头时整份当正文。
func Parse(data []byte) (Entry, error) {
	var entry Entry
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		head, body, found := strings.Cut(rest, "\n---")
		if found {
			if err := yaml.Unmarshal([]byte(head), &entry); err != nil {
				return entry, err
			}
			text = strings.TrimPrefix(body, "\n")
		}
	}
	entry.Body = strings.TrimSpace(text)
	return entry, nil
}

// Put 新增或改写一条记忆：同一级里同名覆盖，保留创建时间。返回是不是新建的。
func (s *Store) Put(scope Scope, entry Entry) (bool, error) {
	entry.Name = strings.TrimSpace(entry.Name)
	entry.Description = strings.TrimSpace(strings.Join(strings.Fields(entry.Description), " "))
	entry.Body = strings.TrimSpace(entry.Body)
	if !scope.Valid() {
		return false, errors.New("记忆级别不合法")
	}
	if !ValidName(entry.Name) {
		return false, fmt.Errorf("名字 %q 不合法：只用字母、数字、- 和 _，不超过 64 个字符", entry.Name)
	}
	if entry.Description == "" {
		return false, errors.New("缺少 description（一句话说明这条记忆，用来判断什么时候用得上）")
	}
	if len([]rune(entry.Description)) > MaxDescription {
		return false, fmt.Errorf("description 太长，控制在 %d 字以内", MaxDescription)
	}
	if entry.Body == "" {
		return false, errors.New("缺少正文")
	}
	if len(entry.Body) > MaxBody {
		return false, fmt.Errorf("正文太长（%d 字节），一条记忆只记一件事，控制在 %d 字节以内", len(entry.Body), MaxBody)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.migrate(); err != nil {
		return false, err
	}
	dir := s.scopeDir(scope)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	if scope.Kind != ScopeGlobal {
		marker, _ := json.Marshal(scope)
		if err := writeAtomic(filepath.Join(dir, ".scope.json"), marker); err != nil {
			return false, err
		}
	}
	now := s.now().UTC().Truncate(time.Second)
	created := true
	if old, err := s.read(scope, entry.Name); err == nil {
		created = false
		entry.Created = old.Created
		if entry.Source == (Source{}) {
			entry.Source = old.Source
		}
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if created {
		existing, err := s.list(scope)
		if err != nil {
			return false, err
		}
		if len(existing) >= MaxEntries {
			return false, fmt.Errorf("这一级记忆已有 %d 条，到上限了：先合并或忘掉不再有用的", len(existing))
		}
	}
	if entry.Created.IsZero() {
		entry.Created = now
	}
	entry.Updated = now
	if err := writeAtomic(s.path(scope, entry.Name), Format(entry)); err != nil {
		return false, err
	}
	return created, s.writeIndex(scope)
}

// Delete 把一条记忆移进 .trash（可找回）。
func (s *Store) Delete(scope Scope, name string) error {
	if !ValidName(name) || !scope.Valid() {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.migrate(); err != nil {
		return err
	}
	if _, err := os.Stat(s.path(scope, name)); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	trash := filepath.Join(s.Dir, ".trash")
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return err
	}
	stamp := s.now().UTC().Format("20060102T150405")
	if err := platform.Rename(s.path(scope, name), filepath.Join(trash, scope.Kind+"-"+name+"."+stamp+".md")); err != nil {
		return err
	}
	return s.writeIndex(scope)
}

// Format 把一条记忆写成文件内容。
func Format(entry Entry) []byte {
	head, _ := yaml.Marshal(struct {
		Name        string    `yaml:"name"`
		Description string    `yaml:"description"`
		Created     time.Time `yaml:"created"`
		Updated     time.Time `yaml:"updated"`
		Source      *Source   `yaml:"source,omitempty"`
	}{entry.Name, entry.Description, entry.Created, entry.Updated, sourcePtr(entry.Source)})
	var b bytes.Buffer
	b.WriteString("---\n")
	b.Write(head)
	b.WriteString("---\n\n")
	b.WriteString(entry.Body)
	b.WriteString("\n")
	return b.Bytes()
}

func sourcePtr(s Source) *Source {
	if s == (Source{}) {
		return nil
	}
	return &s
}

// writeIndex 重写这一级的 MEMORY.md：给人看的索引，Agent 拿到的索引由 Index 现算。
func (s *Store) writeIndex(scope Scope) error {
	entries, err := s.list(scope)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Milo 记忆索引（Milo 生成，不要手改；记忆由 Agent 在任务里用 Remember / Forget 维护）\n\n")
	for _, entry := range entries {
		fmt.Fprintf(&b, "- [%s](%s.md) — %s\n", entry.Name, entry.Name, entry.Description)
	}
	return writeAtomic(filepath.Join(s.scopeDir(scope), "MEMORY.md"), []byte(b.String()))
}

// Index 是给 Agent 的一级索引：每条一行「名字 — 描述」，正文用 Recall 读。没有记忆时为空串。
func (s *Store) Index(scope Scope) (string, error) {
	entries, err := s.List(scope)
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, fmt.Sprintf("- %s — %s", entry.Name, entry.Description))
	}
	return strings.Join(lines, "\n"), nil
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = platform.Rename(name, path)
	}
	if err != nil {
		os.Remove(name)
	}
	return err
}
