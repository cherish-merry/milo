package task

// 性能基准（scripts/bench/run.sh 统一运行，结果写进 docs/perf/）。只用各版本都有的公开入口，
// 这样同一份基准可以在优化前后的代码上各跑一遍，对比每项优化的贡献。全部使用临时数据目录。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
)

func benchStore(b *testing.B) *Store {
	b.Helper()
	root, err := filepath.EvalSymlinks(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	return NewStore(root)
}

func benchTask(b *testing.B, store *Store, events int) *Task {
	b.Helper()
	t, err := store.CreateTaskInWorkspace("bench goal", LegacyTaskRuntime, nil)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < events; i++ {
		if err = store.TaskEvent(t, AutonomousEvent{Kind: "progress", Progress: &runner.AgentProgress{Kind: "text_delta", Summary: "warm-up event"}}); err != nil {
			b.Fatal(err)
		}
	}
	return t
}

// withLargeArtifacts 给任务加两份已捕获的产物（约 1.3 MB + 0.9 MB 原始字节，和用户数据里最大的任务相当）。
func withLargeArtifacts(b *testing.B, store *Store, t *Task) {
	b.Helper()
	rng := rand.New(rand.NewSource(1))
	for i, size := range []int{1300 << 10, 900 << 10} {
		content := make([]byte, size)
		rng.Read(content)
		digest := sha256.Sum256(content)
		t.Artifacts = append(t.Artifacts, TaskArtifact{ID: fmt.Sprintf("artifact-%d", i), Name: fmt.Sprintf("report-%d.bin", i), SHA256: hex.EncodeToString(digest[:]), Size: size, EvidenceID: "bench", CreatedAt: time.Now().UTC(), Content: content})
	}
	if err := store.SaveTask(t); err != nil {
		b.Fatal(err)
	}
}

func benchTaskEvent(b *testing.B, large bool, kind string) {
	store := benchStore(b)
	t := benchTask(b, store, 20)
	if large {
		withLargeArtifacts(b, store, t)
		// 重新载入，模拟执行中的任务从磁盘读出的状态。
		var err error
		if t, err = store.LoadTask(t.ID); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		event := AutonomousEvent{Kind: kind, Progress: &runner.AgentProgress{Kind: "text_delta", Summary: "streamed text " + strconv.Itoa(i)}}
		if kind != "progress" {
			event.Progress = &runner.AgentProgress{Kind: "tool_use", Tool: "Bash", Summary: "Bash ls"}
		}
		if err := store.TaskEvent(t, event); err != nil {
			b.Fatal(err)
		}
	}
}

// TaskEvent 的整个调用都持有任务存储锁，所以 ns/op 同时就是存储锁的持有时间。
func BenchmarkPerfTaskEventSmall(b *testing.B)         { benchTaskEvent(b, false, "progress") }
func BenchmarkPerfTaskEventSmallDurable(b *testing.B)  { benchTaskEvent(b, false, "tool") }
func BenchmarkPerfTaskEventLargeArtifact(b *testing.B) { benchTaskEvent(b, true, "progress") }
func BenchmarkPerfTaskEventLargeDurable(b *testing.B)  { benchTaskEvent(b, true, "tool") }

func BenchmarkPerfLoadTaskIncremental(b *testing.B) {
	store := benchStore(b)
	t := benchTask(b, store, 1000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := store.LoadTaskFrom(t.ID, len(t.Events)-5); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerfLoadTaskFullLarge(b *testing.B) {
	store := benchStore(b)
	t := benchTask(b, store, 200)
	withLargeArtifacts(b, store, t)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.LoadTask(t.ID); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerfListTaskSummaries(b *testing.B) {
	store := benchStore(b)
	for i := 0; i < 15; i++ {
		t := benchTask(b, store, 50)
		if i == 0 {
			withLargeArtifacts(b, store, t)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := store.ListTaskSummaries(); err != nil {
			b.Fatal(err)
		}
	}
}

// remoteExecutor 模拟远程设备：每次读文件和执行命令多一次往返延迟（默认 10ms，BENCH_REMOTE_MS 可改）。
type remoteExecutor struct {
	executor.Executor
	delay time.Duration
}

func (r remoteExecutor) ReadFile(ctx context.Context, path string, limit int64) ([]byte, error) {
	time.Sleep(r.delay)
	return r.Executor.ReadFile(ctx, path, limit)
}

func (r remoteExecutor) Run(ctx context.Context, cmd executor.Command) (executor.Result, error) {
	time.Sleep(r.delay)
	return r.Executor.Run(ctx, cmd)
}

type remoteResolver struct{ ex executor.Executor }

func (r remoteResolver) For(string) (executor.Executor, error) { return r.ex, nil }

type latencies struct {
	mu     sync.Mutex
	values []time.Duration
}

func (l *latencies) add(d time.Duration) {
	l.mu.Lock()
	l.values = append(l.values, d)
	l.mu.Unlock()
}

func (l *latencies) quantile(q float64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.values) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), l.values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	index := int(q * float64(len(sorted)-1))
	return sorted[index]
}

// streamAgent 模拟一轮流式输出：每隔 gap 一段正文增量，每 20 段一次工具调用；每 100 段把一个成果标成完成，
// 触发按成果切分的 git 归属。记录运行器线程里每次 Observe 被阻塞的时长（观察者锁等待 + 持有）。
type streamAgent struct {
	deltas int
	gap    time.Duration
	lat    *latencies
	doc    string
	busy   *time.Duration
}

func (a streamAgent) Invoke(ctx context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	started := time.Now()
	var blocked time.Duration
	observe := func(p runner.AgentProgress) {
		t0 := time.Now()
		r.Observe(p)
		d := time.Since(t0)
		blocked += d
		a.lat.add(d)
	}
	for i := 0; i < a.deltas; i++ {
		observe(runner.AgentProgress{Kind: "text_delta", Summary: "some streamed words "})
		if i%20 == 19 {
			id := "toolu_" + strconv.Itoa(i)
			observe(runner.AgentProgress{Kind: "tool_use", Tool: "Bash", ToolUseID: id, Summary: "Bash ls"})
			observe(runner.AgentProgress{Kind: "tool_result", Tool: "Bash", ToolUseID: id, Detail: "ok"})
		}
		if i%100 == 99 && a.doc != "" {
			node := i / 100
			_ = os.WriteFile(filepath.Join(r.Workspace, fmt.Sprintf("file-%d.txt", node)), []byte("change"), 0600)
			plan := ""
			for n := 0; n <= node+1; n++ {
				status := "done"
				if n == node+1 {
					status = "in_progress"
				}
				if plan != "" {
					plan += ","
				}
				plan += fmt.Sprintf(`{"id":"m%d","title":"Milestone %d","status":"%s"}`, n, n, status)
			}
			_ = os.WriteFile(a.doc, []byte(`{"task_id":"`+filepath.Base(filepath.Dir(a.doc))+`","plan":[`+plan+`]}`), 0600)
		}
		time.Sleep(a.gap)
	}
	*a.busy = time.Since(started) - blocked
	return runner.AgentResponse{Result: "done", SessionID: r.SessionID}, nil
}

// BenchmarkPerfTurnRemoteObserve 一轮 600 段流式输出，工作目录在模拟的远程设备上（git 仓库）。
// 报告：Observe 阻塞的 p50/p99/max（观察者锁），以及一轮里 Milo 自己的额外耗时（总时长减去运行器自身用时）。
func BenchmarkPerfTurnRemoteObserve(b *testing.B) {
	delay := 10 * time.Millisecond
	if v, err := strconv.Atoi(os.Getenv("BENCH_REMOTE_MS")); err == nil {
		delay = time.Duration(v) * time.Millisecond
	}
	all := &latencies{}
	var overhead time.Duration
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		store := benchStore(b)
		workspace, err := filepath.EvalSymlinks(b.TempDir())
		if err != nil {
			b.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=b@b", "-c", "user.name=b", "commit", "-q", "--allow-empty", "-m", "init"}} {
			if out, err := exec.Command("git", append([]string{"-C", workspace}, args...)...).CombinedOutput(); err != nil {
				b.Fatal(err, string(out))
			}
		}
		t, err := store.CreateTaskInWorkspace("bench", LegacyTaskRuntime, &TaskWorkspace{ID: "w", Name: "w", Path: workspace})
		if err != nil {
			b.Fatal(err)
		}
		store.Exec = remoteResolver{remoteExecutor{Executor: executor.Local{DataDir: store.Root}, delay: delay}}
		doc, _ := store.taskDocumentPath(t)
		var busy time.Duration
		agent := streamAgent{deltas: 600, gap: 2 * time.Millisecond, lat: all, doc: doc, busy: &busy}
		// 和服务端一样把未落盘的流式文字实时交出去（服务端只是记下最新一段、通知推送协程）。
		var liveMu sync.Mutex
		live := map[string]LiveText{}
		rt := TaskRuntime{Store: store, Agent: agent, Live: func(id string, text LiveText) { liveMu.Lock(); live[id] = text; liveMu.Unlock() }}
		b.StartTimer()
		started := time.Now()
		if err = rt.Execute(context.Background(), t.ID); err != nil {
			b.Fatal(err)
		}
		overhead += time.Since(started) - busy
	}
	b.ReportMetric(float64(all.quantile(0.5).Microseconds()), "observe-p50-us")
	b.ReportMetric(float64(all.quantile(0.99).Microseconds()), "observe-p99-us")
	b.ReportMetric(float64(all.quantile(1).Microseconds()), "observe-max-us")
	b.ReportMetric(float64(overhead.Milliseconds())/float64(b.N), "milo-overhead-ms/turn")
}
