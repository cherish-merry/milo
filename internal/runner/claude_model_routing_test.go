package runner

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

// claudeCatalogRunner 回放 Claude Code 对 initialize 的响应，并记下收到的参数和环境。
type claudeCatalogRunner struct {
	args []string
	env  modelProcessEnvironment
	fail bool
}

func (r *claudeCatalogRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, errors.New("unexpected process invocation")
}

func (r *claudeCatalogRunner) RunDuplex(ctx context.Context, _ string, args []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	r.args = append([]string(nil), args...)
	if env, ok := ctx.Value(modelProcessEnvironmentKey{}).(modelProcessEnvironment); ok {
		r.env = env
	}
	if r.fail {
		return nil, errors.New("claude not signed in")
	}
	send := func(any) error { return nil }
	for _, line := range [][]byte{nil, []byte(`{"type":"control_response","response":{"request_id":"milo-model-discovery","subtype":"success","response":{"models":[{"value":"default","displayName":"Default"},{"value":"opus","displayName":"Opus","resolvedModel":"claude-opus-5-5"}]}}}`)} {
		err := receive(ctx, send, line)
		if errors.Is(err, errClaudeTurnComplete) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func customClaudeAgent(t *testing.T, runner ProcessRunner, model string) ClaudeCodeAgent {
	t.Helper()
	store := &ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.Save("claude-code", ModelSettingsUpdate{Provider: "anthropic", BaseURL: "https://gateway.example.com", Model: model, APIKey: "secret"}); err != nil {
		t.Fatal(err)
	}
	return ClaudeCodeAgent{Settings: store, Runner: runner}
}

func TestClaudeCustomConnectionOnlyAppliesToConfiguredModel(t *testing.T) {
	base := &claudeCatalogRunner{}
	agent := customClaudeAgent(t, base, "glm-5")
	for _, requested := range []string{"", "glm-5"} {
		connection, err := agent.connection(requested, base)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := connection.runner.(modelConfiguredRunner); !ok || !connection.custom || connection.model != "glm-5" {
			t.Fatalf("model %q connection = %+v", requested, connection)
		}
	}
	connection, err := agent.connection("opus", base)
	if err != nil {
		t.Fatal(err)
	}
	if connection.runner != base || connection.custom || connection.model != "opus" {
		t.Fatalf("catalog model connection = %+v, want native runner", connection)
	}

	// 自定义连接没配模型时属于默认模型，不传 --model。
	agent = customClaudeAgent(t, base, "")
	connection, err = agent.connection(claudeDefaultModel, base)
	if err != nil {
		t.Fatal(err)
	}
	if !connection.custom || connection.model != "" {
		t.Fatalf("default model connection = %+v", connection)
	}
	if connection, _ = agent.connection("opus", base); connection.custom {
		t.Fatalf("opus used custom connection without a configured model")
	}
}

func TestClaudeDiscoveryMarksConnections(t *testing.T) {
	base := &claudeCatalogRunner{}
	models, err := customClaudeAgent(t, base, "glm-5").DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if base.env != nil {
		t.Fatalf("discovery received custom environment: %#v", base.env)
	}
	want := []RuntimeModel{
		{Value: "default", DisplayName: "Default", Connection: ConnectionNative},
		{Value: "opus", DisplayName: "Opus", ResolvedModel: "claude-opus-5-5", Connection: ConnectionNative},
		{Value: "glm-5", DisplayName: "glm-5", Connection: ConnectionCustom, ConnectionHost: "gateway.example.com"},
	}
	if models.DefaultModel != "glm-5" || !reflect.DeepEqual(withoutConnectionIDs(t, models.Models), want) {
		t.Fatalf("catalog = %+v", models)
	}

	models, err = customClaudeAgent(t, base, "").DiscoverModels(context.Background(), t.TempDir())
	if err != nil || models.DefaultModel != claudeDefaultModel || models.Models[0].Connection != ConnectionCustom || models.Models[1].Connection != ConnectionNative {
		t.Fatalf("catalog without custom model = %+v, error = %v", models, err)
	}

	models, err = ClaudeCodeAgent{Runner: base}.DiscoverModels(context.Background(), t.TempDir())
	if err != nil || len(models.Models) != 2 || models.Models[0].Connection != ConnectionNative {
		t.Fatalf("native catalog = %+v, error = %v", models, err)
	}
}

func TestClaudeDiscoveryKeepsCustomModelWhenNativeFails(t *testing.T) {
	failing := &claudeCatalogRunner{fail: true}
	models, err := customClaudeAgent(t, failing, "glm-5").DiscoverModels(context.Background(), t.TempDir())
	if err != nil || !reflect.DeepEqual(withoutConnectionIDs(t, models.Models), []RuntimeModel{{Value: "glm-5", DisplayName: "glm-5", Connection: ConnectionCustom, ConnectionHost: "gateway.example.com"}}) {
		t.Fatalf("catalog = %+v, error = %v", models, err)
	}
	if _, err := (ClaudeCodeAgent{Runner: failing}).DiscoverModels(context.Background(), t.TempDir()); !errors.Is(err, ErrModelDiscovery) {
		t.Fatalf("native failure error = %v", err)
	}
}
