package runner

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

type catalogProcessRunner struct {
	duplexCalls int
	methods     []string
	args        []string
}

func (runner *catalogProcessRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, errors.New("unexpected process invocation")
}

func (runner *catalogProcessRunner) RunDuplex(ctx context.Context, _ string, args []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	runner.duplexCalls++
	runner.args = args
	send := func(value any) error {
		message := value.(map[string]any)
		runner.methods = append(runner.methods, message["method"].(string))
		return nil
	}
	for _, line := range [][]byte{nil, []byte(`{"id":1,"result":{}}`), []byte(`{"id":2,"result":{"data":[{"model":"gpt-5.6-sol","displayName":"GPT-5.6-Sol","isDefault":true},{"model":"hidden","hidden":true}]}}`)} {
		if err := receive(ctx, send, line); err != nil {
			if errors.Is(err, errClaudeTurnComplete) {
				return nil, nil
			}
			return nil, err
		}
	}
	return nil, nil
}

func TestCodexNativeModelCatalog(t *testing.T) {
	for _, configured := range []bool{false, true} {
		runner := &catalogProcessRunner{}
		agent := CodexAgent{Runner: runner}
		if configured {
			agent.Settings = &ModelSettingsStore{Root: t.TempDir()}
			if _, err := agent.Settings.Save("codex", ModelSettingsUpdate{Provider: "native"}); err != nil {
				t.Fatal(err)
			}
		}
		catalog, err := agent.DiscoverModels(context.Background(), t.TempDir())
		if err != nil || len(catalog.Models) != 1 || catalog.Models[0].Value != "gpt-5.6-sol" || catalog.DefaultModel != "gpt-5.6-sol" {
			t.Fatalf("native catalog = %+v, error = %v", catalog, err)
		}
		if runner.duplexCalls != 1 || !reflect.DeepEqual(runner.methods, []string{"initialize", "initialized", "model/list"}) || !reflect.DeepEqual(runner.args, []string{"app-server", "--stdio"}) {
			t.Fatalf("native discovery protocol changed: %+v", runner)
		}
	}
}
