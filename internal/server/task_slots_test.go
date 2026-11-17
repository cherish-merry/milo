package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/task"
)

func TestRunSlotsSerializeWorkspaceAndLimit(t *testing.T) {
	slots := &runSlots{limit: 2}
	releaseA, err := slots.acquire(context.Background(), "ws-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	// 同一目录：排队，原因是目录忙。
	reasons := make(chan slotBusy, 4)
	got := make(chan func(), 1)
	go func() {
		release, _ := slots.acquire(context.Background(), "ws-a", func(r slotBusy) { reasons <- r })
		got <- release
	}()
	if reason := <-reasons; reason != slotWorkspaceBusy {
		t.Fatalf("expected workspace busy, got %v", reason)
	}
	// 另一个目录不受影响，直接拿到名额（共 2 个）。
	releaseB, err := slots.acquire(context.Background(), "ws-b", func(slotBusy) { t.Fatal("ws-b should not queue") })
	if err != nil {
		t.Fatal(err)
	}
	// 名额用完：第三个目录排队，原因是达到上限；取消排队不占名额。
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := slots.acquire(ctx, "ws-c", func(r slotBusy) { reasons <- r })
		done <- err
	}()
	if reason := <-reasons; reason != slotLimitReached {
		t.Fatalf("expected limit reached, got %v", reason)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("cancelled wait should fail")
	}
	select {
	case <-got:
		t.Fatal("ws-a waiter must wait for the first run")
	case <-time.After(50 * time.Millisecond):
	}
	releaseA()
	select {
	case release := <-got:
		release()
	case <-time.After(time.Second):
		t.Fatal("ws-a waiter was not granted after release")
	}
	releaseB()
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if slots.running != 0 || len(slots.workspaces) != 0 || len(slots.waiters) != 0 {
		t.Fatalf("slots leaked: %+v", slots)
	}
}

// 同一目录里同时发起的两个任务依次执行，代码变更不会记到对方名下。
func TestParallelTasksInSameWorkspaceKeepChangesApart(t *testing.T) {
	base := t.TempDir()
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: {Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: writerAgent{hold: 150 * time.Millisecond}}}
	}
	mux := http.NewServeMux()
	s.registerTasks(mux)
	var ids []string
	for i := 0; i < 2; i++ {
		created, err := s.Store.CreateTaskInWorkspace("parallel", task.LegacyTaskRuntime, &task.TaskWorkspace{ID: "w", Name: "w", Path: repo})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.ID)
	}
	for _, id := range ids {
		if rec := perfServe(mux, "POST", "/api/tasks/"+id+"/messages", `{"message":"go"}`); rec.Code >= 300 {
			t.Fatalf("start: %d %s", rec.Code, rec.Body)
		}
	}
	deadline := time.Now().Add(30 * time.Second)
	for _, id := range ids {
		for s.taskActive(id) {
			if time.Now().After(deadline) {
				t.Fatal("tasks did not finish")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	queued := 0
	for _, id := range ids {
		current, err := s.Store.LoadTask(id)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status != "paused" {
			t.Fatalf("task %s ended as %s", id, current.Status)
		}
		own := "agent-" + strings.ReplaceAll(current.Session, "-", "")[:12]
		seen := false
		for _, event := range current.Events {
			if event.Kind == "queued" {
				queued++
			}
			if event.Kind != "changes" || event.Changes == nil {
				continue
			}
			data, _ := json.Marshal(event.Changes)
			for _, field := range strings.Split(string(data), "\"") {
				if strings.HasPrefix(field, "agent-") && strings.HasSuffix(field, ".txt") {
					if !strings.HasPrefix(field, own) {
						t.Fatalf("task %s was credited with %s", id, field)
					}
					seen = true
				}
			}
		}
		if !seen {
			t.Fatalf("task %s lost its own change", id)
		}
	}
	if queued != 1 {
		t.Fatalf("exactly one task should have queued, got %d", queued)
	}
}
