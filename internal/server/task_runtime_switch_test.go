package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

type idleAgent struct{}

func (idleAgent) Invoke(context.Context, runner.AgentRequest) (runner.AgentResponse, error) {
	return runner.AgentResponse{}, nil
}

func manageCall(t *testing.T, handler http.Handler, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("POST", "/api/tasks/"+id+"/manage", strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestSetModelSwitchesRuntimeBetweenTurns(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		providers := task.TaskProviders{}
		for _, id := range []string{task.LegacyTaskRuntime, runner.DeepSeekRuntime, runner.GrokRuntime} {
			providers[id] = task.TaskProvider{Info: task.RuntimeInfo{ID: id, Installed: true, Available: true, TaskCapable: true}, Agent: idleAgent{}}
		}
		return providers
	}
	mux := http.NewServeMux()
	s.registerTasks(mux)
	created, err := s.Store.CreateTaskInWorkspace("你好", runner.DeepSeekRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	created.PermissionMode, created.Session, created.SessionRuntime = "full", "11111111-1111-4111-8111-111111111111", runner.DeepSeekRuntime
	if err = s.Store.SaveTask(created); err != nil {
		t.Fatal(err)
	}

	rec := manageCall(t, mux, created.ID, `{"action":"set_model","model":"grok-4.7","runtime":"grok","effort":"high"}`)
	if rec.Code != 200 {
		t.Fatalf("switch failed: %d %s", rec.Code, rec.Body)
	}
	var view struct {
		Task task.Task `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &view)
	if view.Task.Runtime != runner.GrokRuntime || view.Task.Model != "grok-4.7" || view.Task.Effort != "high" || view.Task.Session != "" || view.Task.PermissionMode != "full" {
		t.Fatalf("unexpected task after switch: %+v", view.Task)
	}
	if view.Task.RuntimeSessions[runner.DeepSeekRuntime].Session != created.Session {
		t.Fatalf("deepseek session should be parked: %+v", view.Task.RuntimeSessions)
	}
	if last := view.Task.Events[len(view.Task.Events)-1]; last.Kind != "runtime_switched" || last.PreviousRuntime != runner.DeepSeekRuntime {
		t.Fatalf("switch should be visible in the conversation: %+v", last)
	}
	// 只换模型不换运行时：照旧。
	if rec = manageCall(t, mux, created.ID, `{"action":"set_model","model":"grok-4.6","runtime":"grok"}`); rec.Code != 200 {
		t.Fatalf("model change failed: %d %s", rec.Code, rec.Body)
	}
	// 未发现的运行时被拒绝；切到 Claude Code 时完全访问回落为自动。
	if rec = manageCall(t, mux, created.ID, `{"action":"set_model","model":"","runtime":"nope"}`); rec.Code != 400 {
		t.Fatalf("unknown runtime should be rejected: %d %s", rec.Code, rec.Body)
	}
	if rec = manageCall(t, mux, created.ID, `{"action":"set_model","model":"","runtime":"claude-code"}`); rec.Code != 200 {
		t.Fatalf("switch to claude failed: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &view)
	if view.Task.Runtime != task.LegacyTaskRuntime || view.Task.PermissionMode != task.DefaultTaskPermissionMode {
		t.Fatalf("claude task should fall back from full access: %+v", view.Task)
	}
	// 执行中（拿不到任务锁）不能切换。
	unlock, err := storage.LockRecord(s.Store.Root, "tasks", created.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if rec = manageCall(t, mux, created.ID, `{"action":"set_model","model":"","runtime":"grok"}`); rec.Code != http.StatusConflict {
		t.Fatalf("switching during a turn should conflict: %d %s", rec.Code, rec.Body)
	}
}

// 已有任务的模型菜单要能列出其他运行时的模型（中途切换用）：带 task_id 读其他运行时的模型目录不能被拒绝。
func TestModelDiscoveryForOtherRuntimeInsideTask(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerModelSettings(mux)
	created, err := s.Store.CreateTaskInWorkspace("hello", "codex", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 没有任何 CLI 可用：探测本身失败（502），但不能因为运行时和任务不同而直接 400。
	t.Setenv("PATH", t.TempDir())
	for _, runtime := range []string{runner.DeepSeekRuntime, runner.GrokRuntime, task.LegacyTaskRuntime} {
		request := httptest.NewRequest("GET", "/api/model-settings/"+runtime+"/models?task_id="+created.ID, nil)
		request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
		request.Header.Set("Sec-Fetch-Site", "same-origin")
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		if recorder.Code == http.StatusBadRequest {
			t.Fatalf("%s discovery inside a codex task was rejected: %s", runtime, recorder.Body)
		}
	}
}
