package server

// 服务端性能基准（scripts/bench/run.sh 统一运行，结果写进 docs/perf/）。只走 HTTP 接口和各版本都有的入口，
// 同一份基准能在优化前后的代码上各跑一遍。全部使用临时数据目录，不碰用户的任务数据。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/automation"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

func perfRequest(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("X-Milo-Workspace", "1")
	request.Header.Set("Content-Type", "application/json")
	return request
}

func perfServe(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, perfRequest(method, path, body))
	return recorder
}

func perfDir(b *testing.B) string {
	b.Helper()
	dir, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	return dir
}

func perfGitRepo(b *testing.B) string {
	b.Helper()
	dir := perfDir(b)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=b@b", "-c", "user.name=b", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			b.Fatal(err, string(out))
		}
	}
	return dir
}

// writerAgent 在工作目录里写一个以任务区分的文件，再"思考" hold 这么久，模拟真实运行器改代码。
type writerAgent struct{ hold time.Duration }

func (a writerAgent) Invoke(ctx context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	name := "agent-" + strings.ReplaceAll(r.SessionID, "-", "")[:12] + ".txt"
	if err := os.WriteFile(filepath.Join(r.Workspace, name), []byte(r.SessionID), 0600); err != nil {
		return runner.AgentResponse{}, err
	}
	select {
	case <-time.After(a.hold):
	case <-ctx.Done():
		return runner.AgentResponse{}, ctx.Err()
	}
	return runner.AgentResponse{Result: "done", SessionID: r.SessionID}, nil
}

func perfService(b *testing.B, agent runner.Agent) (*Service, http.Handler) {
	b.Helper()
	base := perfDir(b)
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: {Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: agent}}
	}
	mux := http.NewServeMux()
	s.registerTasks(mux)
	return s, mux
}

func waitInactive(b *testing.B, s *Service, ids ...string) {
	b.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for _, id := range ids {
		for s.taskActive(id) {
			if time.Now().After(deadline) {
				b.Fatalf("task %s did not finish", id)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// BenchmarkPerfParallelSameWorkspace 两个任务同时在同一个 git 目录里执行，各自写一个文件。
// 报告：被记到别的任务名下的文件数（正确时为 0）和两个任务全部完成的耗时。
func BenchmarkPerfParallelSameWorkspace(b *testing.B) {
	misattributed, total := 0, time.Duration(0)
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		s, handler := perfService(b, writerAgent{hold: 300 * time.Millisecond})
		repo := perfGitRepo(b)
		var ids []string
		for j := 0; j < 2; j++ {
			t, err := s.Store.CreateTaskInWorkspace(fmt.Sprintf("parallel %d", j), task.LegacyTaskRuntime, &task.TaskWorkspace{ID: "w", Name: "w", Path: repo})
			if err != nil {
				b.Fatal(err)
			}
			ids = append(ids, t.ID)
		}
		b.StartTimer()
		started := time.Now()
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				if rec := perfServe(handler, "POST", "/api/tasks/"+id+"/messages", `{"message":"go"}`); rec.Code >= 300 {
					b.Errorf("start %s: %d %s", id, rec.Code, rec.Body)
				}
			}(id)
		}
		wg.Wait()
		waitInactive(b, s, ids...)
		total += time.Since(started)
		b.StopTimer()
		for _, id := range ids {
			t, err := s.Store.LoadTask(id)
			if err != nil {
				b.Fatal(err)
			}
			own := "agent-" + strings.ReplaceAll(t.Session, "-", "")[:12]
			for _, event := range t.Events {
				if event.Kind != "changes" || event.Changes == nil {
					continue
				}
				data, _ := json.Marshal(event.Changes)
				for _, field := range strings.Split(string(data), "\"") {
					if strings.HasPrefix(field, "agent-") && strings.HasSuffix(field, ".txt") && !strings.HasPrefix(field, own) {
						misattributed++
					}
				}
			}
		}
		b.StartTimer()
	}
	b.ReportMetric(float64(misattributed)/float64(b.N), "misattributed-files/op")
	b.ReportMetric(float64(total.Milliseconds())/float64(b.N), "wall-ms/op")
}

// BenchmarkPerfParallelThroughput 8 个任务在 8 个不同目录里同时执行（每轮运行器耗时 300ms）。
func BenchmarkPerfParallelThroughput(b *testing.B) {
	var total time.Duration
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		s, handler := perfService(b, writerAgent{hold: 300 * time.Millisecond})
		var ids []string
		for j := 0; j < 8; j++ {
			t, err := s.Store.CreateTaskInWorkspace(fmt.Sprintf("throughput %d", j), task.LegacyTaskRuntime, &task.TaskWorkspace{ID: "w", Name: "w", Path: perfGitRepo(b)})
			if err != nil {
				b.Fatal(err)
			}
			ids = append(ids, t.ID)
		}
		b.StartTimer()
		started := time.Now()
		for _, id := range ids {
			if rec := perfServe(handler, "POST", "/api/tasks/"+id+"/messages", `{"message":"go"}`); rec.Code >= 300 {
				b.Fatalf("start: %d %s", rec.Code, rec.Body)
			}
		}
		waitInactive(b, s, ids...)
		total += time.Since(started)
	}
	b.ReportMetric(float64(total.Milliseconds())/float64(b.N), "wall-ms/op")
}

func perfHTTPList(b *testing.B, path func(s *Service, ids []string) string) {
	s, handler := perfService(b, writerAgent{})
	var ids []string
	for i := 0; i < 15; i++ {
		t, err := s.Store.CreateTaskInWorkspace("list bench", task.LegacyTaskRuntime, nil)
		if err != nil {
			b.Fatal(err)
		}
		for j := 0; j < 200; j++ {
			_ = s.Store.TaskEvent(t, task.AutonomousEvent{Kind: "progress", Progress: &runner.AgentProgress{Kind: "text_delta", Summary: "hello world"}})
		}
		ids = append(ids, t.ID)
	}
	target := path(s, ids)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if rec := perfServe(handler, "GET", target, ""); rec.Code != 200 {
			b.Fatalf("%s: %d %s", target, rec.Code, rec.Body)
		}
	}
}

func BenchmarkPerfHTTPTaskListSummary(b *testing.B) {
	perfHTTPList(b, func(*Service, []string) string { return "/api/tasks?view=summary" })
}

func BenchmarkPerfHTTPTaskIncremental(b *testing.B) {
	perfHTTPList(b, func(s *Service, ids []string) string {
		t, _ := s.Store.LoadTask(ids[0])
		return "/api/tasks/" + ids[0] + "?since_seq=" + strconv.Itoa(len(t.Events)-3) + "&plan_revision=" + task.TaskPlanRevision(t)
	})
}

// 调度扫描：N 个合成任务（每个 50 条事件，十分之一带未到期的定时计划）和 N/10 个自动化。
var perfScanFixtures sync.Map

func perfScanFixture(b *testing.B, n int) string {
	if dir, ok := perfScanFixtures.Load(n); ok {
		return dir.(string)
	}
	dir, err := os.MkdirTemp("", fmt.Sprintf("milo-perf-scan-%d-", n))
	if err != nil {
		b.Fatal(err)
	}
	dir, _ = filepath.EvalSymlinks(dir)
	now := time.Now().UTC()
	line, _ := json.Marshal(task.AutonomousEvent{Seq: 1, Time: now, Kind: "progress", Progress: &runner.AgentProgress{Kind: "text_delta", Summary: strings.Repeat("streamed text ", 10)}})
	events := strings.Repeat(string(line)+"\n", 50)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%08d-0000-4000-8000-%012d", i, i)
		t := task.Task{ID: id, Goal: "synthetic", Status: "paused", Runtime: task.LegacyTaskRuntime, CreatedAt: now, UpdatedAt: now, Plan: []task.MilestoneUpdate{}}
		if i%10 == 0 {
			t.Schedules = []task.TaskSchedule{{ID: "s" + id, NodeID: "n", NodeTitle: "n", IntervalMin: 60, DurationMin: 600, StartedAt: now, NextRunAt: now.Add(time.Hour), EndsAt: now.Add(10 * time.Hour), State: "active"}}
		}
		data, _ := json.Marshal(t)
		taskDir := filepath.Join(dir, "tasks", id)
		if err = os.MkdirAll(taskDir, 0700); err != nil {
			b.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(taskDir, "task.json"), data, 0600)
		_ = os.WriteFile(filepath.Join(taskDir, "events.jsonl"), []byte(events), 0600)
	}
	_ = os.MkdirAll(filepath.Join(dir, "automations"), 0700)
	for i := 0; i < n/10+1; i++ {
		next := now.Add(time.Hour)
		finished := now
		a := automation.Automation{ID: fmt.Sprintf("a%07d-0000-4000-8000-%012d", i, i), Title: "synthetic", Mode: "agent", Prompt: "check", Trigger: "schedule", Cron: "0 * * * *", Session: "new", Enabled: true, NextRunAt: &next, CreatedAt: now, UpdatedAt: now}
		for r := 0; r < 20; r++ {
			a.Runs = append(a.Runs, automation.AutomationRun{ID: fmt.Sprintf("r%d", r), Trigger: "schedule", Status: "succeeded", StartedAt: now, FinishedAt: &finished})
		}
		data, _ := json.Marshal(a)
		_ = os.WriteFile(filepath.Join(dir, "automations", a.ID+".json"), data, 0600)
	}
	perfScanFixtures.Store(n, dir)
	return dir
}

func BenchmarkPerfSchedulerScan(b *testing.B) {
	for _, n := range []int{15, 500, 2000} {
		b.Run(fmt.Sprintf("tasks=%d", n), func(b *testing.B) {
			dir := perfScanFixture(b, n)
			s := New(dir, dir)
			s.reconcileTaskSchedules() // 首次扫描（冷缓存）不计时
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.reconcileTaskSchedules()
			}
		})
	}
}

func BenchmarkPerfAutomationScan(b *testing.B) {
	for _, n := range []int{15, 500, 2000} {
		b.Run(fmt.Sprintf("tasks=%d", n), func(b *testing.B) {
			dir := perfScanFixture(b, n)
			s := New(dir, dir)
			s.reconcileAutomations()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				s.reconcileAutomations()
			}
		})
	}
}

// stubPath 把 scripts/bench/stubs 里的假 CLI 放在 PATH 最前面；探测耗时按实测的真实 CLI 设置。
func stubPath(b *testing.B) {
	b.Helper()
	_, file, _, _ := runtime.Caller(0)
	stubs, _ := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "scripts", "bench", "stubs"))
	if _, err := os.Stat(filepath.Join(stubs, "grok")); err != nil {
		b.Skip("bench stubs missing")
	}
	b.Setenv("PATH", stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	for key, value := range map[string]string{"STUB_HELP_MS_CLAUDE": "70", "STUB_HELP_MS_CODEX": "20", "STUB_HELP_MS_GROK": "20", "STUB_HELP_MS_DSH": "820", "STUB_STARTUP_MS": "1000", "STUB_CHUNKS": "3", "STUB_CHUNK_MS": "20"} {
		if os.Getenv(key) == "" {
			b.Setenv(key, value)
		}
	}
}

// BenchmarkPerfTaskStartStub 真实发现流程（PATH 里是假 CLI）下发一条消息：
// start-ms 是 HTTP 返回耗时（持有任务租约做探测的那段），turn-ms 是一轮跑完（ACP 运行器启动 1s）。
// 同一任务连续 4 轮：第 2 轮起能复用运行器进程时 turn-ms 明显下降。
func BenchmarkPerfTaskStartStub(b *testing.B) {
	stubPath(b)
	base := perfDir(b)
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerTasks(mux)
	workspace := perfDir(b)
	var start, turn, firstTurn, laterTurns time.Duration
	later := 0
	for i := 0; i < b.N; i++ {
		t, err := s.Store.CreateTaskInWorkspace("stub turn", runner.GrokRuntime, &task.TaskWorkspace{ID: "w", Name: "w", Path: workspace})
		if err != nil {
			b.Fatal(err)
		}
		for round := 0; round < 4; round++ {
			began := time.Now()
			rec := perfServe(mux, "POST", "/api/tasks/"+t.ID+"/messages", `{"message":"hello"}`)
			if rec.Code >= 300 {
				b.Fatalf("start: %d %s", rec.Code, rec.Body)
			}
			start += time.Since(began)
			waitInactive(b, s, t.ID)
			elapsed := time.Since(began)
			turn += elapsed
			if round == 0 {
				firstTurn += elapsed
			} else {
				laterTurns += elapsed
				later++
			}
			latest, _ := s.Store.LoadTask(t.ID)
			if latest.Status != "paused" {
				b.Fatalf("turn did not complete: %s %+v", latest.Status, latest.Events[len(latest.Events)-1])
			}
		}
	}
	rounds := float64(b.N * 4)
	b.ReportMetric(float64(start.Milliseconds())/rounds, "start-ms")
	b.ReportMetric(float64(turn.Milliseconds())/rounds, "turn-ms")
	b.ReportMetric(float64(firstTurn.Milliseconds())/float64(b.N), "first-turn-ms")
	b.ReportMetric(float64(laterTurns.Milliseconds())/float64(later), "next-turn-ms")
}

// BenchmarkPerfRuntimesStub 是 /api/runtimes 在假 CLI 下的耗时（探测按真实 CLI 的耗时设置）。
func BenchmarkPerfRuntimesStub(b *testing.B) {
	stubPath(b)
	base := perfDir(b)
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerTasks(mux)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if rec := perfServe(mux, "GET", "/api/runtimes", ""); rec.Code != 200 {
			b.Fatal(rec.Code)
		}
	}
}
