package runner

import (
	"context"
	"io"
	"strings"
	"testing"
)

// codexExecRunner 记下 codex exec 的参数和 stdin 里的消息，并回放一轮成功的输出。
type codexExecRunner struct {
	args   []string
	prompt string
}

func (r *codexExecRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r *codexExecRunner) RunStreamInput(_ context.Context, _ string, args []string, _ string, input io.Reader, receive func([]byte)) ([]byte, error) {
	r.args = append([]string(nil), args...)
	data, _ := io.ReadAll(input)
	r.prompt = string(data)
	receive([]byte(`{"type":"thread.started","thread_id":"11111111-1111-4111-8111-111111111111"}`))
	receive([]byte(`{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}`))
	receive([]byte(`{"type":"turn.completed"}`))
	return nil, nil
}

func TestSessionInstructionsGoToCodexDeveloperInstructions(t *testing.T) {
	for _, resume := range []bool{false, true} {
		runner := &codexExecRunner{}
		request := AgentRequest{Task: true, Locale: "zh-CN", Instructions: "# 任务流程\n规则 \"甲\"", Prompt: "你好", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111", Resume: resume}
		if _, err := (CodexAgent{Runner: runner}).Invoke(context.Background(), request); err != nil {
			t.Fatal(err)
		}
		if runner.prompt != "你好" {
			t.Fatalf("resume=%v: the message must carry only the request, got %q", resume, runner.prompt)
		}
		if len(runner.args) < 2 || runner.args[0] != "-c" || !strings.HasPrefix(runner.args[1], "developer_instructions=\"") {
			t.Fatalf("resume=%v: developer instructions missing: %q", resume, runner.args)
		}
		value := runner.args[1]
		if !strings.Contains(value, `# 任务流程\n规则 \"甲\"`) {
			t.Fatalf("developer instructions are not a valid TOML string with the rules: %s", value)
		}
	}
}

func TestTaskGuidanceIsTheSessionInstructions(t *testing.T) {
	// 会话规则（语言、边界、任务流程等）由任务运行时拼好，运行器原样放进系统提示或开发者说明。
	if guidance := taskGuidance(AgentRequest{Task: true, Locale: "en", Instructions: "# 会话规则"}); guidance != "\n# 会话规则\n" {
		t.Fatalf("guidance = %q", guidance)
	}
	if plain := taskGuidance(AgentRequest{}); plain != "" {
		t.Fatalf("requests without instructions add nothing: %q", plain)
	}
}
