package prompt

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed system_prompts/*.md
var promptFiles embed.FS

const MaxPromptCatalogBytes = 1 << 20

var ErrPromptConflict = errors.New("prompt catalog revision conflict; reload before saving")

// PromptCatalog 是当前生效的全部 Prompt：内置版本叠加 Debug 里保存的覆盖。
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

// DecodePromptCatalog 解码编辑器提交的整份目录并校验。
func DecodePromptCatalog(data []byte) (PromptCatalog, error) {
	var c PromptCatalog
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, err
	}
	return c, ValidatePromptCatalog(c)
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
		if err := validatePrompt(defaults, key, text); err != nil {
			return err
		}
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	if len(b)+1 > MaxPromptCatalogBytes {
		return errors.New("prompt catalog exceeds 1 MiB")
	}
	return nil
}

// validatePrompt 检查一份覆盖能否替代内置版本：键必须存在，占位符与可选段落和内置版本一致。
func validatePrompt(defaults PromptCatalog, key, text string) error {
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
	if err = checkSections(text); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

// checkSections 要求可选段落 {{#name}}…{{/name}} 成对出现、按层次嵌套，同名段落不套在自己里面。
func checkSections(text string) error {
	var open []string
	for {
		i := strings.Index(text, "{{")
		if i < 0 {
			break
		}
		end := strings.Index(text[i+2:], "}}")
		if end < 0 {
			break
		}
		key := text[i+2 : i+2+end]
		text = text[i+2+end+2:]
		switch {
		case strings.HasPrefix(key, "#"):
			for _, name := range open {
				if name == key[1:] {
					return fmt.Errorf("optional section {{%s}} must not be nested in itself", key)
				}
			}
			open = append(open, key[1:])
		case strings.HasPrefix(key, "/"):
			if len(open) == 0 || open[len(open)-1] != key[1:] {
				return fmt.Errorf("{{%s}} does not close the innermost open optional section", key)
			}
			open = open[:len(open)-1]
		}
	}
	if len(open) > 0 {
		return fmt.Errorf("optional section {{#%s}} is not closed", open[len(open)-1])
	}
	return nil
}

// render 填写一份模板：先按 values 保留或去掉可选段落（值非空才保留），再替换占位符，最后收起去掉段落后
// 留下的多余空行。values 按 key、value 成对传入，key 不含花括号；段落和占位符可以同名，例如
// {{#blocked}}成果「{{blocked}}」…{{/blocked}}。
func render(text string, values ...string) string {
	given := map[string]string{}
	pairs := make([]string, 0, len(values))
	for i := 0; i+1 < len(values); i += 2 {
		given[values[i]] = values[i+1]
		pairs = append(pairs, "{{"+values[i]+"}}", values[i+1])
	}
	result := strings.NewReplacer(pairs...).Replace(keepSections(text, given))
	for strings.Contains(result, "\n\n\n") {
		result = strings.ReplaceAll(result, "\n\n\n", "\n\n")
	}
	return result
}

// keepSections 保留有值的可选段落（去掉标记）、删掉没值的；段落里可以再套段落。
func keepSections(text string, given map[string]string) string {
	var out strings.Builder
	for {
		start := strings.Index(text, "{{#")
		if start < 0 {
			out.WriteString(text)
			break
		}
		nameEnd := strings.Index(text[start:], "}}")
		if nameEnd < 0 {
			out.WriteString(text)
			break
		}
		name := text[start+3 : start+nameEnd]
		closing := "{{/" + name + "}}"
		bodyStart := start + nameEnd + 2
		bodyEnd := strings.Index(text[bodyStart:], closing)
		if bodyEnd < 0 {
			out.WriteString(text)
			break
		}
		out.WriteString(text[:start])
		if given[name] != "" {
			out.WriteString(keepSections(text[bodyStart:bodyStart+bodyEnd], given))
		}
		text = text[bodyStart+bodyEnd+len(closing):]
	}
	return out.String()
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
	// 文件只存改过的 Prompt，叠加在当前内置版本上；内置里已没有的键忽略。
	var saved PromptCatalog
	if err = json.Unmarshal(b, &saved); err != nil {
		return nil, fmt.Errorf("load prompts.json: %w", err)
	}
	if saved.Revision > 0 {
		p.catalog.Revision = saved.Revision
	}
	for key, text := range saved.Prompts {
		if _, ok := p.catalog.Prompts[key]; ok {
			p.catalog.Prompts[key] = text
		}
	}
	return p, nil
}

// Text 取当前生效的 Prompt（Debug 覆盖优先，否则内置），填写可选段落和占位符（见 render）并去掉首尾空白。
func Text(store *PromptStore, key string, values ...string) string {
	text, ok := store.Snapshot().Prompts[key]
	if !ok {
		panic("unknown prompt: " + key)
	}
	return strings.TrimSpace(render(text, values...))
}

func (p *PromptStore) Snapshot() PromptCatalog {
	if p == nil {
		return DefaultPromptCatalog()
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return cloneCatalog(p.catalog)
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
	// 只存和内置版本不同的 Prompt，没改过的随 Milo 升级自动用上新的内置版本。
	defaults := DefaultPromptCatalog()
	overrides := PromptCatalog{Revision: c.Revision, Prompts: map[string]string{}}
	for key, text := range c.Prompts {
		if text != defaults.Prompts[key] {
			overrides.Prompts[key] = text
		}
	}
	b, err := json.MarshalIndent(overrides, "", "  ")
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
