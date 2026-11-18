package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withoutConnectionIDs 去掉随机生成的连接 id，方便和固定的期望比较；自定义连接的行必须带 id。
func withoutConnectionIDs(t *testing.T, models []RuntimeModel) []RuntimeModel {
	t.Helper()
	out := append([]RuntimeModel(nil), models...)
	for index := range out {
		if out[index].Connection == ConnectionCustom && out[index].ConnectionID == "" {
			t.Fatalf("custom model %q has no connection id", out[index].Value)
		}
		out[index].ConnectionID = ""
	}
	return out
}

func writeLegacySettings(t *testing.T, root, runtime string, disk map[string]string) {
	t.Helper()
	dir := filepath.Join(root, "model-settings")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(disk)
	if err := os.WriteFile(filepath.Join(dir, runtime+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// 旧格式的唯一连接读取时迁移成 id 固定的一条连接；之后新增连接按新格式写回，旧连接（含密钥）原样保留。
func TestModelSettingsMigratesLegacyConnection(t *testing.T) {
	root := t.TempDir()
	writeLegacySettings(t, root, "codex", map[string]string{"provider": "openai-responses", "base_url": "https://ark.example.com", "model": "ark/gpt-6-astra", "secret": "legacy-key"})
	store := ModelSettingsStore{Root: root}
	settings, err := store.Load("codex")
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Connections) != 1 || settings.Connections[0].ID != legacyConnectionID || settings.Connections[0].Model != "ark/gpt-6-astra" || settings.Connections[0].APIKey != "legacy-key" {
		t.Fatalf("migrated = %+v", settings.Connections)
	}
	// 只认一条连接的旧调用方仍看到这条连接。
	if settings.Provider != "openai-responses" || settings.Model != "ark/gpt-6-astra" || !settings.HasAPIKey {
		t.Fatalf("legacy view = %+v", settings)
	}
	// 公共 JSON 不含密钥。
	public, _ := json.Marshal(settings)
	if strings.Contains(string(public), "legacy-key") {
		t.Fatalf("public settings leak the key: %s", public)
	}
	if _, _, err := store.AddModelConnection("codex", ModelConnectionInput{BaseURL: "https://other.example.com", Model: "gpt-x", APIKey: "second-key"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "model-settings", "codex.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk modelSettingsDisk
	if err := json.Unmarshal(raw, &disk); err != nil || disk.Provider != "native" || len(disk.Connections) != 2 || disk.Connections[0].ID != legacyConnectionID || disk.Connections[0].Secret != "legacy-key" {
		t.Fatalf("written = %+v, err = %v", disk, err)
	}
	settings, err = store.Load("codex")
	if err != nil || len(settings.Connections) != 2 {
		t.Fatalf("reloaded = %+v, err = %v", settings, err)
	}
}

// 同一运行时可以有多条连接，同名模型在不同地址上也能分开；改一条不影响另一条。
func TestModelSettingsMultipleConnections(t *testing.T) {
	store := ModelSettingsStore{Root: t.TempDir()}
	_, first, err := store.AddModelConnection("codex", ModelConnectionInput{BaseURL: "https://a.example.com", Model: "ark/gpt-6-astra", APIKey: "key-a"})
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := store.AddModelConnection("codex", ModelConnectionInput{BaseURL: "https://b.example.com", Model: "ark/gpt-6-astra", APIKey: "key-b"})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID {
		t.Fatal("connection ids must differ")
	}
	// 只改第二条：密钥留空且主机不变时沿用。
	settings, updated, err := store.UpdateModelConnection("codex", second.ID, ModelConnectionInput{BaseURL: "https://b.example.com/v2", Model: "ark/gpt-6-astra-pro"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.APIKey != "key-b" || settings.Connections[0] != first || settings.Connections[1].Model != "ark/gpt-6-astra-pro" {
		t.Fatalf("after update = %+v", settings.Connections)
	}
	// 换了主机不填密钥：拒绝，不把旧密钥发给新地址。
	if _, _, err := store.UpdateModelConnection("codex", second.ID, ModelConnectionInput{BaseURL: "https://evil.example.com", Model: "x"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("host change without key: %v", err)
	}
	if _, _, err := store.UpdateModelConnection("codex", "missing", ModelConnectionInput{BaseURL: "https://a.example.com", Model: "x", APIKey: "k"}); !errors.Is(err, ErrModelConnectionNotFound) {
		t.Fatalf("missing id: %v", err)
	}
	if _, _, err := store.AddModelConnection("codex", ModelConnectionInput{BaseURL: "https://c.example.com", Model: "y"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("new connection without key: %v", err)
	}
	if _, _, err := store.AddModelConnection("deepseek", ModelConnectionInput{BaseURL: "https://c.example.com", Model: "y", APIKey: "k"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("deepseek has a single key-only connection: %v", err)
	}
	settings, err = store.DeleteModelConnection("codex", first.ID)
	if err != nil || len(settings.Connections) != 1 || settings.Connections[0].ID != second.ID {
		t.Fatalf("after delete = %+v, err = %v", settings, err)
	}
	settings, err = store.DeleteModelConnection("codex", second.ID)
	if err != nil || len(settings.Connections) != 0 || settings.Provider != "native" {
		t.Fatalf("after deleting all = %+v, err = %v", settings, err)
	}
}

// 所选模型解析到正确的连接：milo-custom:<id> 指定某一条；模型名走第一条配置了它的连接；其他模型走原生连接。
func TestModelSettingsResolveConnection(t *testing.T) {
	store := ModelSettingsStore{Root: t.TempDir()}
	_, a, _ := store.AddModelConnection("codex", ModelConnectionInput{BaseURL: "https://a.example.com", Model: "ark/gpt-6-astra", APIKey: "key-a"})
	_, b, _ := store.AddModelConnection("codex", ModelConnectionInput{BaseURL: "https://b.example.com", Model: "ark/gpt-6-astra", APIKey: "key-b"})
	settings, err := store.Load("codex")
	if err != nil {
		t.Fatal(err)
	}
	for model, want := range map[string]string{"ark/gpt-6-astra": a.ID, "": a.ID, CustomModelValue(b.ID): b.ID, CustomModelValue(a.ID): a.ID} {
		got, ok, err := settings.ResolveConnection(model, "")
		if err != nil || !ok || got.ID != want {
			t.Fatalf("resolve %q = %+v %v %v, want %s", model, got, ok, err, want)
		}
	}
	if _, ok, err := settings.ResolveConnection("gpt-5.6-sol", ""); ok || err != nil {
		t.Fatalf("catalog model resolved to a custom connection")
	}
	if _, _, err := settings.ResolveConnection(CustomModelValue("gone"), ""); !errors.Is(err, ErrModelConnectionNotFound) {
		t.Fatalf("deleted connection: %v", err)
	}
	values := connectionValues(settings.Connections, "")
	if values[0] != "ark/gpt-6-astra" || values[1] != CustomModelValue(b.ID) {
		t.Fatalf("values = %v", values)
	}

	// 运行时把所选连接的地址和密钥交给子进程，模型用连接配置的模型。
	base := &modelRoutingRunner{}
	agent := CodexAgent{Settings: &store, Runner: base}
	for model, want := range map[string]ModelConnection{"ark/gpt-6-astra": a, CustomModelValue(b.ID): b} {
		connection, err := agent.connection(context.Background(), model, base)
		if err != nil {
			t.Fatal(err)
		}
		configured, ok := connection.runner.(modelConfiguredRunner)
		if !ok || !connection.custom || connection.model != "ark/gpt-6-astra" || configured.env["MILO_MODEL_API_KEY"] != want.APIKey || !strings.Contains(strings.Join(configured.prefix, " "), want.BaseURL) {
			t.Fatalf("model %q connection = %+v", model, connection)
		}
	}

	// 目录里两条都列出：第一条用模型名（旧任务照常选中），第二条用 milo-custom:<id>，各带主机。
	models, err := agent.DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var custom []RuntimeModel
	for _, model := range models.Models {
		if model.Connection == ConnectionCustom {
			custom = append(custom, model)
		}
	}
	if len(custom) != 2 || custom[0].Value != "ark/gpt-6-astra" || custom[0].ConnectionHost != "a.example.com" || custom[1].Value != CustomModelValue(b.ID) || custom[1].ConnectionHost != "b.example.com" || custom[1].DisplayName != "ark/gpt-6-astra" {
		t.Fatalf("custom models = %+v", custom)
	}

	// Claude Code 同样按连接解析。
	claudeStore := ModelSettingsStore{Root: t.TempDir()}
	_, ca, _ := claudeStore.AddModelConnection("claude-code", ModelConnectionInput{BaseURL: "https://a.example.com", Model: "glm-5", APIKey: "key-a"})
	_, cb, _ := claudeStore.AddModelConnection("claude-code", ModelConnectionInput{BaseURL: "https://b.example.com", Model: "glm-5", APIKey: "key-b"})
	claude := ClaudeCodeAgent{Settings: &claudeStore}
	for model, want := range map[string]ModelConnection{"glm-5": ca, CustomModelValue(cb.ID): cb} {
		connection, err := claude.connection(model, base)
		if err != nil {
			t.Fatal(err)
		}
		configured, ok := connection.runner.(modelConfiguredRunner)
		if !ok || connection.model != "glm-5" || configured.env["ANTHROPIC_BASE_URL"] != want.BaseURL || configured.env["ANTHROPIC_API_KEY"] != want.APIKey {
			t.Fatalf("claude model %q connection = %+v", model, connection)
		}
	}
}
