// Package memory 是 Milo 自己的长期记忆：按用户一份、跨任务、跨运行时共用。
// Claude Code、Codex、DeepSeek、Grok 在 Milo 任务里都通过同一组 Milo 工具（Remember / Recall / Forget）读写它，
// 各运行时自带的记忆在 Milo 任务里关掉（见 runner 包），两者不同步。
//
// 存储：数据目录下 memory/ 里一条一个 Markdown 文件（YAML 头 + 正文），MEMORY.md 是 Milo 生成的索引，给人看；
// 删掉的条目移进 memory/.trash/，可以找回。
package memory

import (
	"bytes"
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

// Types 是记忆的种类：user 用户是谁、feedback 用户的要求和纠正、project 进行中的工作和约束、reference 外部资源的位置。
var Types = []string{"user", "feedback", "project", "reference"}

// Limits：单条正文、描述和条数的上限，防止记忆无限膨胀。
const (
	MaxBody        = 8 << 10
	MaxDescription = 200
	MaxEntries     = 300
)

// namePattern：名字就是文件名，只允许字母（含中文）、数字、- 和 _。
var namePattern = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_-]{0,63}$`)

// Source 记下一条记忆从哪来：哪个任务、哪个运行时写的，或从哪个运行时的旧记忆导入。
type Source struct {
	Task      string `yaml:"task,omitempty" json:"task,omitempty"`
	TaskTitle string `yaml:"task_title,omitempty" json:"task_title,omitempty"`
	Runtime   string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	// Imported 是导入来源，如 "claude-code:/Users/x/.claude/projects/-a/memory/foo.md"；手动在界面写的是 "user"。
	Imported string `yaml:"imported,omitempty" json:"imported,omitempty"`
}

// Entry 是一条记忆。
type Entry struct {
	Name        string    `yaml:"name" json:"name"`
	Description string    `yaml:"description" json:"description"`
	Type        string    `yaml:"type" json:"type"`
	Created     time.Time `yaml:"created" json:"created"`
	Updated     time.Time `yaml:"updated" json:"updated"`
	Source      Source    `yaml:"source,omitempty" json:"source"`
	Body        string    `yaml:"-" json:"body"`
}

// Store 是一个用户的记忆目录。
type Store struct {
	Dir string
	Now func() time.Time
	mu  sync.Mutex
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

func validType(t string) bool {
	for _, known := range Types {
		if t == known {
			return true
		}
	}
	return false
}

func (s *Store) path(name string) string { return filepath.Join(s.Dir, name+".md") }

// List 返回全部记忆，按种类、名字排序；目录不存在时为空。
func (s *Store) List() ([]Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

func (s *Store) list() ([]Entry, error) {
	items, err := os.ReadDir(s.Dir)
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
		entry, err := s.read(name)
		if err != nil {
			continue
		}
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Type != entries[j].Type {
			return typeOrder(entries[i].Type) < typeOrder(entries[j].Type)
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

func typeOrder(t string) int {
	for i, known := range Types {
		if t == known {
			return i
		}
	}
	return len(Types)
}

// Get 读一条记忆。
func (s *Store) Get(name string) (Entry, error) {
	if !ValidName(name) {
		return Entry{}, ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read(name)
}

func (s *Store) read(name string) (Entry, error) {
	data, err := os.ReadFile(s.path(name))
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
	entry.Name = name
	return entry, nil
}

// Parse 解析一条记忆文件：--- 包住的 YAML 头加正文。没有头时整份当正文。
func Parse(data []byte) (Entry, error) {
	var entry Entry
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if rest, ok := strings.CutPrefix(text, "---\n"); ok {
		head, body, found := strings.Cut(rest, "\n---")
		if found {
			var raw struct {
				Entry    `yaml:",inline"`
				Metadata struct {
					Type string `yaml:"type"`
				} `yaml:"metadata"`
			}
			if err := yaml.Unmarshal([]byte(head), &raw); err != nil {
				return entry, err
			}
			entry = raw.Entry
			if entry.Type == "" {
				// Claude Code 的记忆把种类写在 metadata.type 下。
				entry.Type = raw.Metadata.Type
			}
			text = strings.TrimPrefix(body, "\n")
		}
	}
	entry.Body = strings.TrimSpace(text)
	return entry, nil
}

// Put 新增或改写一条记忆：同名覆盖，保留创建时间。返回是不是新建的。
func (s *Store) Put(entry Entry) (bool, error) {
	entry.Name = strings.TrimSpace(entry.Name)
	entry.Description = strings.TrimSpace(singleLine(entry.Description))
	entry.Body = strings.TrimSpace(entry.Body)
	if !ValidName(entry.Name) {
		return false, fmt.Errorf("名字 %q 不合法：只用字母、数字、- 和 _，不超过 64 个字符", entry.Name)
	}
	if entry.Type == "" {
		entry.Type = "user"
	}
	if !validType(entry.Type) {
		return false, fmt.Errorf("type 只能是 %s", strings.Join(Types, " / "))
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
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return false, err
	}
	now := s.now().UTC().Truncate(time.Second)
	created := true
	if old, err := s.read(entry.Name); err == nil {
		created = false
		entry.Created = old.Created
		if entry.Source == (Source{}) {
			entry.Source = old.Source
		}
	} else if !errors.Is(err, ErrNotFound) {
		return false, err
	}
	if created {
		existing, err := s.list()
		if err != nil {
			return false, err
		}
		if len(existing) >= MaxEntries {
			return false, fmt.Errorf("记忆已有 %d 条，到上限了：先合并或忘掉不再有用的", len(existing))
		}
	}
	if entry.Created.IsZero() {
		entry.Created = now
	}
	entry.Updated = now
	if err := writeAtomic(s.path(entry.Name), Format(entry)); err != nil {
		return false, err
	}
	return created, s.writeIndex()
}

// Delete 把一条记忆移进 .trash（同名旧的被替换）。
func (s *Store) Delete(name string) error {
	if !ValidName(name) {
		return ErrNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := os.Stat(s.path(name)); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	trash := filepath.Join(s.Dir, ".trash")
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return err
	}
	stamp := s.now().UTC().Format("20060102T150405")
	if err := platform.Rename(s.path(name), filepath.Join(trash, name+"."+stamp+".md")); err != nil {
		return err
	}
	return s.writeIndex()
}

// Format 把一条记忆写成文件内容。
func Format(entry Entry) []byte {
	head, _ := yaml.Marshal(struct {
		Name        string    `yaml:"name"`
		Description string    `yaml:"description"`
		Type        string    `yaml:"type"`
		Created     time.Time `yaml:"created"`
		Updated     time.Time `yaml:"updated"`
		Source      *Source   `yaml:"source,omitempty"`
	}{entry.Name, entry.Description, entry.Type, entry.Created, entry.Updated, sourcePtr(entry.Source)})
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

// writeIndex 重写 MEMORY.md：给人看的索引，Agent 拿到的索引由 Index 现算。
func (s *Store) writeIndex() error {
	entries, err := s.list()
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# Milo 记忆索引（Milo 生成，不要手改；在 Milo 的「记忆」页查看和修改）\n\n")
	for _, entry := range entries {
		fmt.Fprintf(&b, "- [%s](%s.md)（%s）— %s\n", entry.Name, entry.Name, entry.Type, entry.Description)
	}
	return writeAtomic(filepath.Join(s.Dir, "MEMORY.md"), []byte(b.String()))
}

// Index 是给 Agent 的索引：每条一行「名字（种类）— 描述」，正文用 Recall 读。没有记忆时为空串。
func (s *Store) Index() (string, error) {
	entries, err := s.List()
	if err != nil {
		return "", err
	}
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		lines = append(lines, fmt.Sprintf("- %s（%s）— %s", entry.Name, entry.Type, entry.Description))
	}
	return strings.Join(lines, "\n"), nil
}

func singleLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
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
