package runner

import (
	"context"
	"strings"
	"testing"
)

func TestSkillsOffArgs(t *testing.T) {
	names := []string{"radii-design", " modao ", "radii-design", `bad"name`, "", "lark:doc"}
	codex := codexSkillsOffArgs(names)
	want := `skills.config=[{name="radii-design",enabled=false},{name="modao",enabled=false},{name="lark:doc",enabled=false}]`
	if len(codex) != 2 || codex[0] != "-c" || codex[1] != want {
		t.Fatalf("codex args = %q", codex)
	}
	claude := claudeSkillsOffArgs(names)
	if len(claude) != 2 || claude[0] != "--settings" || !strings.Contains(claude[1], `"radii-design":"off"`) || !strings.Contains(claude[1], `"lark:doc":"off"`) || strings.Contains(claude[1], "bad") {
		t.Fatalf("claude args = %q", claude)
	}
	if codexSkillsOffArgs(nil) != nil || claudeSkillsOffArgs([]string{" "}) != nil {
		t.Fatal("nothing to turn off means no extra arguments")
	}
	ctx := withSkillsOff(context.Background(), []string{"a"})
	if got := skillsOffFrom(ctx); len(got) != 1 || got[0] != "a" || skillsOffFrom(context.Background()) != nil {
		t.Fatalf("context carries the names: %q", got)
	}
}
