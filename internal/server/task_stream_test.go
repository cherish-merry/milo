package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

func TestTaskStreamPushesTaskAndPermissionChanges(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir)
	mux := http.NewServeMux()
	s.registerTaskStream(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/stream", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got := response.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("content type = %q", got)
	}
	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	expect := func(want string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					t.Fatalf("stream closed before %q", want)
				}
				if strings.Contains(line, want) {
					return
				}
			case <-deadline:
				t.Fatalf("no %q on the stream", want)
			}
		}
	}
	expect("event: ready")
	created, err := s.Store.CreateTaskInWorkspace("推送", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	expect("event: task")
	expect(created.ID)
	if err = s.Store.TaskEvent(created, task.AutonomousEvent{Kind: "user", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	expect(created.ID)
	waitCtx, stopWait := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_, _ = s.permissions.wait(waitCtx, created.ID, runner.ProviderPermissionRequest{RequestID: "r1", Tool: "Bash"})
		close(done)
	}()
	expect("event: permissions")
	stopWait()
	<-done
	expect("event: permissions")
}

// 未落盘的流式文字作为 delta 事件实时推送，带任务 ID、基准序号和整段缓冲。
func TestTaskStreamPushesLiveText(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir)
	mux := http.NewServeMux()
	s.registerTaskStream(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/stream", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(response.Body)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	next := func() string {
		t.Helper()
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatal("stream closed")
			}
			return line
		case <-time.After(5 * time.Second):
			t.Fatal("stream stalled")
		}
		return ""
	}
	for next() != "event: ready" {
	}
	s.publishLive("task-1", task.LiveText{Base: 1, Kind: "text_delta", Text: "Hel"})
	s.publishLive("task-1", task.LiveText{Base: 1, Kind: "text_delta", Text: "Hello <b>"})
	for {
		line := next()
		if line != "event: delta" {
			continue
		}
		data := next()
		// 合并窗口内只推最新的整段缓冲。
		if data == `data: {"id":"task-1","base":1,"kind":"text_delta","text":"Hel"}` {
			continue
		}
		if !strings.Contains(data, `"id":"task-1"`) || !strings.Contains(data, `"base":1`) || !strings.Contains(data, `"text":"Hello \u003cb\u003e"`) && !strings.Contains(data, `"text":"Hello <b>"`) {
			t.Fatalf("delta = %s", data)
		}
		return
	}
}
