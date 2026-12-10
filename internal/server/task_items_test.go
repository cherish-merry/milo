package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

// 用户能关掉不想做的清单项并恢复；做完的关不了；翻篇的「等你」不再让整个任务停在等用户。
func TestDismissAndRestoreItem(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerTasks(mux)
	created, err := s.Store.CreateTaskInWorkspace("发布", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.PrepareTaskFiles(created); err != nil {
		t.Fatal(err)
	}
	write := func(round int, plan string) {
		created.Rounds = round
		if err = s.Store.EditTaskDocument(created, func(fields map[string]json.RawMessage) error { fields["plan"] = json.RawMessage(plan); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	old := `{"id":"post","name":"发帖","status":"blocked"},{"id":"count","name":"看数据","status":"pending","depends_on":["post"]}`
	write(1, "["+old+"]")
	if created.PlanState() != task.PlanBlocked {
		t.Fatalf("这一批就在等用户，得到 %s", created.PlanState())
	}
	write(2, "["+old+`,{"id":"site","name":"改官网","status":"pending","depends_on":["post"]}]`)
	if created.PlanState() != task.PlanBlocked {
		t.Fatalf("新的一批还依赖它，不算翻篇，得到 %s", created.PlanState())
	}
	write(2, "["+old+`,{"id":"site","name":"改官网","status":"completed"}]`)
	if created.PlanState() != task.PlanDone {
		t.Fatalf("翻篇的不再算等用户，得到 %s", created.PlanState())
	}
	if err = s.Store.SaveTask(created); err != nil {
		t.Fatal(err)
	}
	status := func(id string) string {
		loaded, err := s.Store.LoadTask(created.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range loaded.Plan {
			if node.ID == id {
				return node.Status
			}
		}
		return ""
	}
	for _, step := range []struct {
		body string
		code int
		id   string
		want string
	}{
		{`{"action":"dismiss_item","item_id":"post"}`, 200, "post", "not_applicable"},
		{`{"action":"dismiss_item","item_id":"post"}`, 409, "post", "not_applicable"},
		{`{"action":"restore_item","item_id":"post"}`, 200, "post", "blocked"},
		{`{"action":"restore_item","item_id":"post"}`, 409, "post", "blocked"},
		{`{"action":"dismiss_item","item_id":"site"}`, 409, "site", "completed"},
		{`{"action":"dismiss_item","item_id":"nope"}`, 404, "", ""},
	} {
		if rec := manageCall(t, mux, created.ID, step.body); rec.Code != step.code || status(step.id) != step.want {
			t.Fatalf("%s: %d %s, status %q", step.body, rec.Code, rec.Body, status(step.id))
		}
	}

	// 执行中任务记录被占着：只改工作区里的 task.json，由运行中的轮询采纳。
	unlock, err := storage.LockRecord(s.Store.Root, "tasks", created.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	s.mu.Lock()
	s.active["task:"+created.ID] = true
	s.mu.Unlock()
	rec := manageCall(t, mux, created.ID, `{"action":"dismiss_item","item_id":"post"}`)
	var got struct {
		Active bool      `json:"active"`
		Task   task.Task `json:"task"`
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 || !got.Active || got.Task.Plan[0].Status != "not_applicable" {
		t.Fatalf("执行中应能关掉，得到 %d %s", rec.Code, rec.Body)
	}
	if err = s.Store.EditTaskDocument(created, func(fields map[string]json.RawMessage) error { return nil }); err != nil || created.Plan[0].Status != "not_applicable" {
		t.Fatalf("没有写进工作区文档: %v %+v", err, created.Plan[0])
	}
}
