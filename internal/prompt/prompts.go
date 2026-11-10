package prompt

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed system_prompts/*.md
var promptFiles embed.FS

//go:embed system_prompts/task_contract.md
var TaskContract string

//go:embed system_prompts/task_outputs.md
var TaskOutputs string

//go:embed system_prompts/task_step_node.md
var StepNode string

//go:embed system_prompts/task_step_nodes.md
var StepNodes string

//go:embed system_prompts/task_step_checks.md
var StepChecks string

const MaxPromptCatalogBytes = 1 << 20

var ErrPromptConflict = errors.New("prompt catalog revision conflict; reload before saving")

type PromptCatalog struct {
	Revision int               `json:"revision"`
	Prompts  map[string]string `json:"prompts"`
}

func DefaultPromptCatalog() PromptCatalog {
	c := PromptCatalog{Revision: 1, Prompts: map[string]string{}}
	systemEntries, err := promptFiles.ReadDir("system_prompts")
	if err != nil {
		panic(err)
	}
	for _, entry := range systemEntries {
		data, err := promptFiles.ReadFile("system_prompts/" + entry.Name())
		if err != nil {
			panic(err)
		}
		c.Prompts[strings.TrimSuffix(entry.Name(), ".md")] = string(data)
	}
	return c
}

// DecodePromptCatalog rejects ambiguous duplicate keys as well as unknown fields.
func DecodePromptCatalog(data []byte) (PromptCatalog, error) {
	c, err := parsePromptCatalog(data)
	if err != nil {
		return c, err
	}
	return c, ValidatePromptCatalog(c)
}

func parsePromptCatalog(data []byte) (PromptCatalog, error) {
	var c PromptCatalog
	if len(data) > MaxPromptCatalogBytes {
		return c, errors.New("prompt catalog exceeds 1 MiB")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	var value func() error
	value = func() error {
		t, e := d.Token()
		if e != nil {
			return e
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return nil
		}
		if delim == '{' {
			seen := map[string]bool{}
			for d.More() {
				k, e := d.Token()
				if e != nil {
					return e
				}
				s := k.(string)
				if seen[s] {
					return fmt.Errorf("duplicate JSON key: %s", s)
				}
				seen[s] = true
				if e = value(); e != nil {
					return e
				}
			}
		} else if delim == '[' {
			for d.More() {
				if e = value(); e != nil {
					return e
				}
			}
		} else {
			return errors.New("invalid JSON")
		}
		_, e = d.Token()
		return e
	}
	if err := value(); err != nil {
		return c, err
	}
	if _, err := d.Token(); err != io.EOF {
		return c, errors.New("expected one JSON document")
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	return c, nil
}
func placeholders(text string) (map[string]int, error) {
	found := map[string]int{}
	for {
		i := strings.Index(text, "{{")
		if i < 0 {
			// Adjacent closing braces are normal in embedded JSON examples.
			return found, nil
		}
		end := strings.Index(text[i+2:], "}}")
		if end < 0 {
			return nil, errors.New("unmatched placeholder")
		}
		j := i + 2 + end
		key := text[i+2 : j]
		if key == "" || strings.ContainsAny(key, "{} \t\n") {
			return nil, errors.New("invalid placeholder")
		}
		found[key]++
		text = text[j+2:]
	}
}
func ValidatePromptCatalog(c PromptCatalog) error {
	defaults := DefaultPromptCatalog()
	if c.Revision < 1 || c.Revision >= 9007199254740991 || len(c.Prompts) != len(defaults.Prompts) {
		return errors.New("positive revision and every known prompt key required")
	}
	for key, text := range c.Prompts {
		original, ok := defaults.Prompts[key]
		if !ok || strings.TrimSpace(text) == "" || len(text) > 256000 {
			return fmt.Errorf("invalid prompt: %s", key)
		}
		want, _ := placeholders(original)
		got, err := placeholders(text)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if len(want) != len(got) {
			return fmt.Errorf("%s: preserve required placeholders", key)
		}
		for name, n := range want {
			if got[name] != n {
				return fmt.Errorf("%s: preserve {{%s}} exactly %d time(s)", key, name, n)
			}
		}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if len(b)+1 > MaxPromptCatalogBytes {
		return errors.New("prompt catalog exceeds 1 MiB")
	}
	return nil
}
func cloneCatalog(c PromptCatalog) PromptCatalog {
	out := PromptCatalog{Revision: c.Revision, Prompts: make(map[string]string, len(c.Prompts))}
	for k, v := range c.Prompts {
		out.Prompts[k] = v
	}
	return out
}

// PromptStore is instance-scoped. Each caller receives an immutable snapshot;
// changes apply to the next prompt construction, never an in-flight request.
type PromptStore struct {
	mu      sync.RWMutex
	path    string
	catalog PromptCatalog
}

func NewPromptStore(dataDir string) (*PromptStore, error) {
	p := &PromptStore{path: filepath.Join(dataDir, "prompts.json"), catalog: DefaultPromptCatalog()}
	b, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := decodeAndMigratePromptCatalog(b)
	if err != nil {
		return nil, fmt.Errorf("load prompts.json: %w", err)
	}
	p.catalog = c
	return p, nil
}

// decodeAndMigratePromptCatalog keeps saved edits for current prompts while
// normalizing the file to the exact built-in key set.
func decodeAndMigratePromptCatalog(data []byte) (PromptCatalog, error) {
	c, err := DecodePromptCatalog(data)
	if err == nil {
		return c, nil
	}
	legacy, decodeErr := parsePromptCatalog(data)
	if decodeErr != nil {
		return PromptCatalog{}, err
	}
	defaults := DefaultPromptCatalog()
	for key := range legacy.Prompts {
		if _, current := defaults.Prompts[key]; !current {
			delete(legacy.Prompts, key)
		}
	}
	for key := range defaults.Prompts {
		if _, exists := legacy.Prompts[key]; !exists {
			legacy.Prompts[key] = defaults.Prompts[key]
		}
	}
	if validateErr := ValidatePromptCatalog(legacy); validateErr != nil {
		return PromptCatalog{}, err
	}
	return legacy, nil
}
func ResolvePrompt(store *PromptStore, key, fallback string) string {
	if store != nil {
		if v, ok := store.Snapshot().Prompts[key]; ok && v != "" {
			return v
		}
	}
	if v, ok := DefaultPromptCatalog().Prompts[key]; ok {
		return v
	}
	return fallback
}

// Text 取当前生效的 Prompt（Debug 覆盖优先，否则内置），替换占位符并去掉首尾空白。
// values 按 key、value 成对传入，key 不含花括号。
func Text(store *PromptStore, key string, values ...string) string {
	text := ResolvePrompt(store, key, "")
	if text == "" {
		panic("unknown prompt: " + key)
	}
	pairs := make([]string, 0, len(values))
	for i := 0; i+1 < len(values); i += 2 {
		pairs = append(pairs, "{{"+values[i]+"}}", values[i+1])
	}
	return strings.TrimSpace(strings.NewReplacer(pairs...).Replace(text))
}

func (p *PromptStore) Snapshot() PromptCatalog {
	if p == nil {
		return DefaultPromptCatalog()
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneCatalog(p.catalog)
}
func (c PromptCatalog) Render(key string, values ...string) string {
	text, ok := c.Prompts[key]
	if !ok {
		panic("unknown prompt: " + key)
	}
	pairs := make([]string, 0, len(values))
	for i := 0; i < len(values); i += 2 {
		pairs = append(pairs, "{{"+values[i]+"}}", values[i+1])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
func (p *PromptStore) Render(key string, values ...string) string {
	return p.Snapshot().Render(key, values...)
}
func (p *PromptStore) Save(c PromptCatalog) (PromptCatalog, error) {
	c = cloneCatalog(c)
	if err := ValidatePromptCatalog(c); err != nil {
		return PromptCatalog{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.Revision != p.catalog.Revision {
		return PromptCatalog{}, ErrPromptConflict
	}
	c.Revision++
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return PromptCatalog{}, err
	}
	if err = os.MkdirAll(filepath.Dir(p.path), 0700); err != nil {
		return PromptCatalog{}, err
	}
	f, err := os.CreateTemp(filepath.Dir(p.path), ".prompts-*")
	if err != nil {
		return PromptCatalog{}, err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return PromptCatalog{}, err
	}
	if err = os.Rename(name, p.path); err != nil {
		return PromptCatalog{}, err
	}
	p.catalog = c
	return cloneCatalog(c), nil
}
func (p *PromptStore) Reset(revision int) (PromptCatalog, error) {
	c := DefaultPromptCatalog()
	c.Revision = revision
	return p.Save(c)
}
