package prompt

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultCatalogValidates(t *testing.T) {
	if err := ValidatePromptCatalog(DefaultPromptCatalog()); err != nil {
		t.Fatal(err)
	}
}

// remoteEnvEdit 是对一个这几个版本都没改过的 Prompt 的修改，升级时应当保留。
func remoteEnvEdit() string {
	return strings.Replace(DefaultPromptCatalog().Prompts["agent_remote_env"], "## 执行环境", "## 运行环境", 1)
}

func TestTextUsesOverrideAndPlaceholders(t *testing.T) {
	store, err := NewPromptStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := Text(nil, "turn_notes", "count", "3"); got != "（系统说明：待发送的图片超出单轮输入上限，较早的 3 张未随本轮发送；需要时请用户重新上传。）" {
		t.Fatalf("default: %q", got)
	}
	c := store.Snapshot()
	c.Prompts["turn_notes"] = strings.Replace(c.Prompts["turn_notes"], "（系统说明：待发送的图片超出单轮输入上限，较早的 {{count}} 张未随本轮发送；需要时请用户重新上传。）", "省略 {{count}} 张", 1)
	if _, err = store.Save(c); err != nil {
		t.Fatal(err)
	}
	if got := Text(store, "turn_notes", "count", "2"); got != "省略 2 张" {
		t.Fatalf("override: %q", got)
	}
}

func TestRenderOptionalSections(t *testing.T) {
	text := "开头{{#a}}\n\n甲：{{a}}{{/a}}{{#b}}\n\n乙{{/b}}\n\n\n结尾 {{c}}"
	if got := render(text, "a", "一", "c", "丙"); got != "开头\n\n甲：一\n\n结尾 丙" {
		t.Fatalf("a only: %q", got)
	}
	if got := render(text, "b", "true", "c", ""); got != "开头\n\n乙\n\n结尾 " {
		t.Fatalf("b only: %q", got)
	}
	if got := render(text); got != "开头\n\n结尾 {{c}}" {
		t.Fatalf("no values: %q", got)
	}
	// 段落里可以再套段落：外层没值时里层一起去掉，外层有值时里层照常按值保留。
	nested := "{{#run}}运行{{#late}}（补跑）{{/late}}。{{/run}}{{#files}}附件{{/files}}"
	if got := render(nested, "run", "1", "late", "1"); got != "运行（补跑）。" {
		t.Fatalf("nested kept: %q", got)
	}
	if got := render(nested, "run", "1"); got != "运行。" {
		t.Fatalf("inner dropped: %q", got)
	}
	if got := render(nested, "late", "1", "files", "x"); got != "附件" {
		t.Fatalf("outer dropped: %q", got)
	}
}

func TestValidateSections(t *testing.T) {
	if err := checkSections("{{#a}}{{#b}}x{{/b}}{{/a}}"); err != nil {
		t.Fatalf("nested sections are allowed: %v", err)
	}
	for name, text := range map[string]string{
		"unclosed": "{{#a}}x",
		"stray":    "x{{/a}}",
		"crossed":  "{{#a}}{{#b}}x{{/a}}{{/b}}",
		"itself":   "{{#a}}{{#a}}x{{/a}}{{/a}}",
	} {
		if checkSections(text) == nil {
			t.Fatalf("%s sections should be rejected", name)
		}
	}
	c := DefaultPromptCatalog()
	c.Prompts["turn_notes"] = strings.Replace(c.Prompts["turn_notes"], "{{/missed}}", "", 1) + "{{/missed}}"
	if ValidatePromptCatalog(c) == nil {
		t.Fatal("changing optional section markers should be rejected")
	}
}

func TestSavedPromptsKeepOnlyOverrides(t *testing.T) {
	dir := t.TempDir()
	store, err := NewPromptStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := store.Snapshot()
	c.Prompts["session_rules"] = strings.Replace(c.Prompts["session_rules"], "# Milo 会话规则", "# 会话规则", 1)
	if _, err = store.Save(c); err != nil {
		t.Fatal(err)
	}
	// 文件只存改过的那一项，其余随内置版本更新。
	var saved PromptCatalog
	data, _ := os.ReadFile(filepath.Join(dir, "prompts.json"))
	if err = json.Unmarshal(data, &saved); err != nil || len(saved.Prompts) != 1 || saved.Revision != 2 {
		t.Fatalf("saved file = %s, %v", data, err)
	}
	reloaded, err := NewPromptStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Snapshot()
	if !strings.HasPrefix(got.Prompts["session_rules"], "# 会话规则") || got.Prompts["turn_notes"] != DefaultPromptCatalog().Prompts["turn_notes"] || got.Revision != 2 {
		t.Fatal("reload should apply the override on top of the built-in prompts")
	}
}
