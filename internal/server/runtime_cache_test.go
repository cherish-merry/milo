package server

import (
	"testing"

	"github.com/milo-dev/milo/internal/task"
)

func TestKeepLastGoodSurvivesFlakyProbe(t *testing.T) {
	good := task.TaskProvider{Info: task.RuntimeInfo{ID: "codex", Installed: true, Available: true, TaskCapable: true}, Agent: idleAgent{}}
	previous := task.TaskProviders{"codex": good, "grok": {Info: task.RuntimeInfo{ID: "grok", Available: true, TaskCapable: true}}}
	fresh := task.TaskProviders{
		"codex": {Info: task.RuntimeInfo{ID: "codex", Installed: true, Reason: "probe_failed"}},
		"grok":  {Info: task.RuntimeInfo{ID: "grok", Reason: "not_installed"}},
	}
	merged, flaky := keepLastGood(fresh, previous)
	if !flaky {
		t.Fatal("a probe_failed runtime should shorten the cache")
	}
	if _, err := merged.Resolve("codex"); err != nil {
		t.Fatalf("codex should stay usable after a flaky probe: %v", err)
	}
	if merged["grok"].Info.Reason != "not_installed" {
		t.Fatal("a definite result (uninstalled) must not be masked by the previous one")
	}
	if _, flaky = keepLastGood(previous, nil); flaky {
		t.Fatal("no failed probe, no short cache")
	}
}
