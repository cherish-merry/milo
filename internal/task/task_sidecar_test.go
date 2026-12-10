package task

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

func TestProgressUpdateCreatesItems(t *testing.T) {
	doc := []byte(`{"task_id":"t","goal":"g","plan":[],"outputs":[]}`)
	if _, _, err := applyProgressUpdate(doc, progressUpdate{ID: "snake", Status: "in_progress"}); err == nil || !strings.Contains(err.Error(), "name") {
		t.Fatalf("creating without a name must explain what is missing: %v", err)
	}
	next, summary, err := applyProgressUpdate(doc, progressUpdate{ID: "snake", Name: "交付可玩的贪吃蛇", Acceptance: TextList{"方向键能控制"}, Status: "in_progress"})
	if err != nil || !strings.Contains(summary, "新建") {
		t.Fatal(err, summary)
	}
	checked, limits := "桌面和手机各试玩一局，计分正常", "没试 Safari"
	next, _, err = applyProgressUpdate(next, progressUpdate{ID: "snake", Status: "completed", Checked: &checked, Limits: &limits})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Plan []struct {
			ID, Name, Status, Origin string
			Acceptance               []string
			DependsOn                []string `json:"depends_on"`
			Result                   map[string]string
		}
	}
	if err = json.Unmarshal(next, &got); err != nil || len(got.Plan) != 1 {
		t.Fatal(err, string(next))
	}
	item := got.Plan[0]
	if item.Name != "交付可玩的贪吃蛇" || item.Status != "completed" || item.Origin != "user" || len(item.Acceptance) != 1 || item.DependsOn == nil {
		t.Fatalf("item = %+v", item)
	}
	if item.Result["checked"] != checked || item.Result["limits"] != limits {
		t.Fatalf("result = %+v", item.Result)
	}
	// 文档里还没有 plan 字段时也能建。
	if _, _, err = applyProgressUpdate([]byte(`{"task_id":"t"}`), progressUpdate{ID: "a", Name: "写报告"}); err != nil {
		t.Fatal(err)
	}
}

func TestSidecarOutputs(t *testing.T) {
	fields := map[string]json.RawMessage{"outputs": json.RawMessage(`[{"id":"report","type":"file","path":"deliverables/报告.md"}]`)}
	seen := map[string]bool{}
	files := []string{"/data/tasks/x/work/deliverables/报告.md", "/data/tasks/x/work/deliverables/贪吃蛇.html"}
	if !addSidecarOutputs(fields, files, "snake", seen) {
		t.Fatal("the unregistered file must be added")
	}
	var outputs []TaskOutput
	if err := json.Unmarshal(fields["outputs"], &outputs); err != nil || len(outputs) != 2 {
		t.Fatal(err, string(fields["outputs"]))
	}
	added := outputs[1]
	if added.Title != "贪吃蛇" || added.NodeID != "snake" || added.Type != OutputFile || added.Path != files[1] || added.ID == "" {
		t.Fatalf("added = %+v", added)
	}
	// 同一轮里不重复登记；被删掉的那条也不再加回来。
	fields["outputs"] = json.RawMessage(`[]`)
	if addSidecarOutputs(fields, files, "snake", seen) {
		t.Fatal("files already handled this turn must be left alone")
	}
}

func TestSidecarEvidence(t *testing.T) {
	progress := func(kind, tool, id, summary, detail string, failed bool) AutonomousEvent {
		return AutonomousEvent{Kind: "progress", Progress: &runner.AgentProgress{Kind: kind, Tool: tool, ToolUseID: id, Summary: summary, Detail: detail, IsError: failed}}
	}
	events := []AutonomousEvent{
		{Kind: "user", Text: "上一轮"},
		progress("tool_result", "command_execution", "old", "/bin/zsh -lc 'echo old'", "old", false),
		{Kind: "user", Text: "实现贪吃蛇"},
		// Codex：结果事件自带命令。
		progress("tool_result", "command_execution", "c1", "/bin/zsh -lc 'node /tmp/verify.cjs'", "桌面、手机试玩均通过，截图 /tmp/v/desktop.png /tmp/v/gone.png", false),
		// Claude：命令在 tool_progress，输出在 tool_result。
		progress("tool_use", "Bash", "c2", "Bash", "", false),
		progress("tool_progress", "Bash", "c2", "Bash go test ./...", `{"command":"go test ./..."}`, false),
		progress("tool_result", "Bash", "c2", "", "FAIL", true),
		progress("tool_result", "command_execution", "c3", "/bin/zsh -lc 'cat task.json'", "{}", false),
	}
	// 验收脚本旁边这一轮生成的截图优先；命令输出里提到的图片要是这一轮的才算，旧的和不存在的不算。
	files := evidenceFiles{
		fresh: func(path string) bool { return path != "/tmp/v/gone.png" && path != "/tmp/old.png" },
		images: func(dir string) []string {
			if dir == "/tmp/run" {
				return []string{"/tmp/run/phone.png", "/tmp/old.png"}
			}
			return nil
		},
	}
	events[3].Progress.Summary = "/bin/zsh -lc 'node /tmp/run/verify.cjs'"
	evidence := collectSidecarEvidence(events, "", files)
	if len(evidence) != 3 || evidence[0].Kind != "command" || evidence[0].Ref != "node /tmp/run/verify.cjs" || !strings.Contains(evidence[0].Summary, "通过") {
		t.Fatalf("evidence = %+v", evidence)
	}
	if evidence[1].Kind != "screenshot" || evidence[1].Ref != "/tmp/run/phone.png" || evidence[2].Ref != "/tmp/v/desktop.png" {
		t.Fatalf("screenshots = %+v", evidence[1:])
	}
	fields := map[string]json.RawMessage{"plan": json.RawMessage(`[
		{"id":"a","status":"completed","result":{"checked":"试玩通过","delivered":"可玩"}},
		{"id":"b","status":"completed","result":{"evidence":[{"kind":"file","ref":"x","summary":"自己写的"}]}},
		{"id":"c","status":"in_progress"}]`)}
	if !addSidecarEvidence(fields, []string{"a", "b", "c"}, events, files) {
		t.Fatal("item a must get evidence")
	}
	var plan []struct {
		ID     string
		Result struct {
			Delivered string
			Evidence  []sidecarEvidence
		}
	}
	if err := json.Unmarshal(fields["plan"], &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan[0].Result.Evidence) != 3 || plan[0].Result.Evidence[0].Summary != "试玩通过" || plan[0].Result.Delivered != "可玩" {
		t.Fatalf("a = %+v", plan[0])
	}
	if len(plan[1].Result.Evidence) != 1 || plan[1].Result.Evidence[0].Summary != "自己写的" || len(plan[2].Result.Evidence) != 0 {
		t.Fatalf("the agent's own evidence wins and unfinished items are left alone: %+v", plan)
	}
}
