package runner

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type modelRoutingRunner struct {
	args []string
	env  modelProcessEnvironment
}

func (r *modelRoutingRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r *modelRoutingRunner) RunDuplex(ctx context.Context, _ string, args []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	r.args = append([]string(nil), args...)
	if env, ok := ctx.Value(modelProcessEnvironmentKey{}).(modelProcessEnvironment); ok {
		r.env = env
	}
	send := func(any) error { return nil }
	for _, line := range [][]byte{
		nil,
		[]byte(`{"id":1,"result":{}}`),
		[]byte(`{"id":2,"result":{"data":[{"model":"gpt-5.6-sol","displayName":"GPT-5.6-Sol","hidden":false,"isDefault":true}]}}`),
	} {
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

func configuredCodexAgent(t *testing.T, runner ProcessRunner) CodexAgent {
	t.Helper()
	store := &ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.Save("codex", ModelSettingsUpdate{
		Provider: "openai-responses",
		BaseURL:  "https://gateway.example.com",
		Model:    "ark/gpt-6-astra",
		APIKey:   "secret",
	}); err != nil {
		t.Fatal(err)
	}
	return CodexAgent{Settings: store, Runner: runner}
}

func TestCodexConfiguredRunnerOnlyAppliesToConfiguredModel(t *testing.T) {
	base := &modelRoutingRunner{}
	agent := configuredCodexAgent(t, base)

	model, selected, err := agent.configuredRunner("ark/gpt-6-astra", base)
	if err != nil {
		t.Fatal(err)
	}
	if model != "ark/gpt-6-astra" {
		t.Fatalf("configured model = %q", model)
	}
	if _, ok := selected.(modelConfiguredRunner); !ok {
		t.Fatalf("configured model runner = %T, want modelConfiguredRunner", selected)
	}

	_, selected, err = agent.configuredRunner("gpt-5.6-sol", base)
	if err != nil {
		t.Fatal(err)
	}
	if selected != base {
		t.Fatalf("discovered model runner = %T, want native runner", selected)
	}
}

func TestCodexDiscoveryDoesNotUseCustomConnection(t *testing.T) {
	base := &modelRoutingRunner{}
	agent := configuredCodexAgent(t, base)

	models, err := agent.DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(base.args, []string{"app-server", "--stdio"}) {
		t.Fatalf("discovery args = %#v", base.args)
	}
	if base.env != nil {
		t.Fatalf("discovery received custom environment: %#v", base.env)
	}
	if models.DefaultModel != "ark/gpt-6-astra" {
		t.Fatalf("default model = %q", models.DefaultModel)
	}
	want := []RuntimeModel{
		{Value: "gpt-5.6-sol", DisplayName: "GPT-5.6-Sol"},
		{Value: "ark/gpt-6-astra", DisplayName: "ark/gpt-6-astra"},
	}
	if !reflect.DeepEqual(models.Models, want) {
		t.Fatalf("models = %#v, want %#v", models.Models, want)
	}
}
