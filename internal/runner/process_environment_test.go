package runner

import (
	"context"
	"slices"
	"testing"
)

func TestProcessEnvironmentMerges(t *testing.T) {
	ctx := withProcessEnvironment(context.Background(), modelProcessEnvironment{"A": "1", "B": "1"})
	ctx = withProcessEnvironment(ctx, modelProcessEnvironment{"B": "2", "C": ""})
	env := modelCommandEnvironment(ctx)
	if !slices.Contains(env, "A=1") || !slices.Contains(env, "B=2") || slices.Contains(env, "B=1") {
		t.Fatalf("merged environment = %v", env)
	}
	// 自定义连接的覆盖叠加在缓存设置之上，两者都要传给子进程。
	configured := modelConfiguredRunner{env: modelProcessEnvironment{"ANTHROPIC_API_KEY": "k"}}
	env = modelCommandEnvironment(configured.context(withProcessEnvironment(context.Background(), claudeCacheEnvironment())))
	if !slices.Contains(env, "ANTHROPIC_API_KEY=k") || !slices.Contains(env, "CLAUDE_CODE_PROMPT_CACHE_TTL=1h") {
		t.Fatalf("custom connection lost the cache setting: %v", env)
	}
}

func TestClaudeCacheEnvironmentRespectsUserSettings(t *testing.T) {
	for _, key := range []string{"CLAUDE_CODE_PROMPT_CACHE_TTL", "FORCE_PROMPT_CACHING_5M", "ENABLE_PROMPT_CACHING_1H", "DISABLE_PROMPT_CACHING"} {
		t.Setenv(key, "")
	}
	if got := claudeCacheEnvironment(); got["CLAUDE_CODE_PROMPT_CACHE_TTL"] != "1h" {
		t.Fatalf("default = %v", got)
	}
	t.Setenv("FORCE_PROMPT_CACHING_5M", "1")
	if got := claudeCacheEnvironment(); got != nil {
		t.Fatalf("user setting overridden: %v", got)
	}
}
