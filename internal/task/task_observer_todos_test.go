package task

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

func todoEvents(t *Task) [][]runner.TodoItem {
	var out [][]runner.TodoItem
	for _, event := range t.Events {
		if event.Kind == "todos" {
			out = append(out, event.Todos)
		}
	}
	return out
}

// 自带待办变成 todos 事件（整份清单）：整份的直接替换，按编号的合并；没变化不重复记；不是执行步骤。
// 下一轮的观察器从上一份接上：没做完的条目接着算，做完的只留文字，供只带编号的修改找回。
func TestObserverRecordsTodoSnapshots(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("todos", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := &taskStageObserver{rt: TaskRuntime{Store: store}, task: created, cancel: cancel}
	o.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "1", Text: "[a] 读数据", Status: "pending"}}})
	o.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "2", Text: "[b] 写结论", Status: "pending"}}})
	o.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "1", Status: "in_progress"}}})
	o.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "1", Status: "in_progress"}}}) // 没变化
	o.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "1", Status: "completed"}}})
	o.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "9", Status: "completed"}}}) // 不认识、没文字
	got := todoEvents(created)
	want := [][]runner.TodoItem{
		{{ID: "1", Text: "[a] 读数据", Status: "pending"}},
		{{ID: "1", Text: "[a] 读数据", Status: "pending"}, {ID: "2", Text: "[b] 写结论", Status: "pending"}},
		{{ID: "1", Text: "[a] 读数据", Status: "in_progress"}, {ID: "2", Text: "[b] 写结论", Status: "pending"}},
		{{ID: "1", Text: "[a] 读数据", Status: "completed"}, {ID: "2", Text: "[b] 写结论", Status: "pending"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("todos events = %+v", got)
	}
	for _, event := range created.Events {
		if event.Kind == "progress" && event.Progress != nil && event.Progress.Kind == "todos" {
			t.Fatalf("todos recorded as a progress step: %+v", event)
		}
	}

	// 下一轮：从上一份接上，只带编号的修改也能找回文字；整份替换不受影响。
	next := &taskStageObserver{rt: TaskRuntime{Store: store}, task: created, cancel: cancel}
	next.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "2", Status: "in_progress"}}})
	next.observe(runner.AgentProgress{Kind: "todos", TodoMerge: true, Todos: []runner.TodoItem{{ID: "1", Status: "deleted"}}})
	next.observe(runner.AgentProgress{Kind: "todos", Todos: []runner.TodoItem{{ID: "1", Text: "[c] 收尾", Status: "inProgress"}, {ID: "2", Text: " ", Status: "pending"}}})
	got = todoEvents(created)[len(want):]
	want = [][]runner.TodoItem{
		{{ID: "2", Text: "[b] 写结论", Status: "in_progress"}},
		{{ID: "1", Text: "[c] 收尾", Status: "in_progress"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("next turn todos events = %+v", got)
	}
}

// 清单项从别的状态变成进行中时记一条 item_started，进度图从这一刻算这一项的用时；一直是进行中的不重复记。
func TestObserverRecordsItemStarts(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("starts", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := &taskStageObserver{rt: TaskRuntime{Store: store}, task: created, cancel: cancel}
	path, err := store.taskDocumentPath(created)
	if err != nil {
		t.Fatal(err)
	}
	// 和真实流程一样：Agent 先写盘，观察器读到后采纳（记事件时也按磁盘上的文档刷新）。
	doc := func(a, b string) []byte {
		data := []byte(`{"task_id":"` + created.ID + `","plan":[{"id":"a","name":"出概况","status":"` + a + `","depends_on":[]},{"id":"b","name":"查原因","status":"` + b + `","depends_on":[]}]}`)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return data
	}
	o.mu.Lock()
	o.adoptDocument(o.beginDocumentRead(), doc("pending", "pending"), true)
	o.adoptDocument(o.beginDocumentRead(), doc("in_progress", "pending"), true)
	o.adoptDocument(o.beginDocumentRead(), doc("in_progress", "pending"), true)
	o.adoptDocument(o.beginDocumentRead(), doc("completed", "in_progress"), true)
	o.mu.Unlock()
	var started []string
	for _, event := range created.Events {
		if event.Kind == "item_started" {
			started = append(started, event.NodeID)
		}
	}
	if !reflect.DeepEqual(started, []string{"a", "b"}) {
		t.Fatalf("item_started = %v", started)
	}
}
