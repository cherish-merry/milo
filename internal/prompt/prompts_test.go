package prompt

import "testing"

func TestDefaultCatalogValidates(t *testing.T) {
	if err := ValidatePromptCatalog(DefaultPromptCatalog()); err != nil {
		t.Fatal(err)
	}
}

func TestTextUsesOverrideAndPlaceholders(t *testing.T) {
	store, err := NewPromptStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := Text(nil, "images_omitted", "count", "3"); got != "（系统说明：待发送的图片超出单轮输入上限，较早的 3 张未随本轮发送；需要时请用户重新上传。）" {
		t.Fatalf("default: %q", got)
	}
	c := store.Snapshot()
	c.Prompts["images_omitted"] = "省略 {{count}} 张"
	if _, err = store.Save(c); err != nil {
		t.Fatal(err)
	}
	if got := Text(store, "images_omitted", "count", "2"); got != "省略 2 张" {
		t.Fatalf("override: %q", got)
	}
}
