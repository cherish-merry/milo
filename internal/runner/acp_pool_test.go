package runner

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// 用 scripts/bench/stubs 里的假 ACP 运行器（python3）验证进程复用：第二轮不再启动进程和 initialize。
func stubGrok(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// 假运行器是带 python3 shebang 的 POSIX 脚本，Windows 上不能直接 exec。
		t.Skip("bench stubs are POSIX shell scripts, not executable on Windows")
	}
	_, file, _, _ := runtime.Caller(0)
	stub, _ := filepath.Abs(filepath.Join(filepath.Dir(file), "..", "..", "scripts", "bench", "stubs", "grok"))
	if _, err := os.Stat(stub); err != nil {
		t.Skip("bench stub missing")
	}
	return stub
}

func TestACPProcessReusedAcrossTurns(t *testing.T) {
	stub := stubGrok(t)
	t.Setenv("STUB_STARTUP_MS", "400")
	t.Setenv("STUB_CHUNKS", "2")
	t.Setenv("STUB_CHUNK_MS", "5")
	defer CloseACPPool()
	workspace := t.TempDir()
	agent := GrokAgent{Binary: stub}
	var durations []time.Duration
	session := ""
	for turn := 0; turn < 3; turn++ {
		started := time.Now()
		response, err := agent.Invoke(context.Background(), AgentRequest{Task: true, Workspace: workspace, Prompt: "hi", SessionID: session, Resume: session != "", PermissionMode: "auto"})
		if err != nil {
			t.Fatalf("turn %d: %v", turn, err)
		}
		session = response.SessionID
		durations = append(durations, time.Since(started))
		if IdleACPProcesses() != 1 {
			t.Fatalf("turn %d should leave one idle process, got %d", turn, IdleACPProcesses())
		}
	}
	if durations[1] > durations[0]/2 || durations[2] > durations[0]/2 {
		t.Fatalf("later turns should skip process start-up: %v", durations)
	}
}

func TestACPProcessKilledOnCancel(t *testing.T) {
	stub := stubGrok(t)
	t.Setenv("STUB_STARTUP_MS", "0")
	t.Setenv("STUB_CHUNKS", "200")
	t.Setenv("STUB_CHUNK_MS", "50")
	defer CloseACPPool()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	_, err := GrokAgent{Binary: stub}.Invoke(ctx, AgentRequest{Task: true, Workspace: t.TempDir(), Prompt: "hi", PermissionMode: "auto"})
	if err == nil {
		t.Fatal("cancelled turn should fail")
	}
	// session/cancel 后假运行器回 cancelled 并关闭会话：进程本身健康，可以留在池里；不能留下第二个进程。
	if IdleACPProcesses() > 1 {
		t.Fatalf("unexpected idle processes: %d", IdleACPProcesses())
	}
}

func TestACPReuseCanBeDisabled(t *testing.T) {
	stub := stubGrok(t)
	t.Setenv("MILO_ACP_REUSE", "0")
	t.Setenv("STUB_STARTUP_MS", "0")
	t.Setenv("STUB_CHUNKS", "1")
	defer CloseACPPool()
	if _, err := (GrokAgent{Binary: stub}).Invoke(context.Background(), AgentRequest{Task: true, Workspace: t.TempDir(), Prompt: "hi", PermissionMode: "auto"}); err != nil {
		t.Fatal(err)
	}
	if IdleACPProcesses() != 0 {
		t.Fatalf("reuse disabled but %d idle processes", IdleACPProcesses())
	}
}
