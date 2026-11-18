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

// 默认不限并行数、不锁目录；两个开关都要显式打开。
func TestParallelDefaultsAreUnlimited(t *testing.T) {
	t.Setenv("MILO_MAX_PARALLEL_TASKS", "")
	t.Setenv("MILO_WORKSPACE_LOCK", "")
	if got := defaultParallelTasks(); got != 0 {
		t.Fatalf("default limit = %d, want unlimited", got)
	}
	if workspaceLockEnabled() {
		t.Fatal("workspace lock should be off by default")
	}
	for value, want := range map[string]int{"3": 3, "0": 0, "-1": 0, "x": 0} {
		t.Setenv("MILO_MAX_PARALLEL_TASKS", value)
		if got := defaultParallelTasks(); got != want {
			t.Fatalf("MILO_MAX_PARALLEL_TASKS=%q -> %d, want %d", value, got, want)
		}
	}
	t.Setenv("MILO_WORKSPACE_LOCK", "1")
	if !workspaceLockEnabled() {
		t.Fatal("MILO_WORKSPACE_LOCK=1 should enable the lock")
	}
	// 不限时、不传目录时，多少个都直接拿到名额。
	slots := &runSlots{}
	var releases []func()
	for i := 0; i < 8; i++ {
		release, err := slots.acquire(context.Background(), "", func(slotBusy) { t.Fatal("unlimited slots must not queue") })
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	for _, release := range releases {
		release()
	}
}

// 默认同一目录里的两个任务并行执行，不排队。
func TestParallelTasksInSameWorkspaceRunConcurrentlyByDefault(t *testing.T) {
	t.Setenv("MILO_MAX_PARALLEL_TASKS", "")
	t.Setenv("MILO_WORKSPACE_LOCK", "")
	runSameWorkspacePair(t, false)
}

// 打开目录锁时，同一目录里同时发起的两个任务依次执行，代码变更不会记到对方名下。
func TestParallelTasksInSameWorkspaceKeepChangesApart(t *testing.T) {
	t.Setenv("MILO_MAX_PARALLEL_TASKS", "")
	t.Setenv("MILO_WORKSPACE_LOCK", "1")
	runSameWorkspacePair(t, true)
}

func runSameWorkspacePair(t *testing.T, locked bool) {
	t.Helper()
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
					if locked && !strings.HasPrefix(field, own) {
						t.Fatalf("task %s was credited with %s", id, field)
					}
					seen = true
				}
			}
		}
		if locked && !seen {
			t.Fatalf("task %s lost its own change", id)
		}
	}
	want := 0
	if locked {
		want = 1
	}
	if queued != want {
		t.Fatalf("expected %d queued task(s), got %d", want, queued)
	}
}
