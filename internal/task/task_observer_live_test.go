package task

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

// 流式正文每到一段就整段实时推给界面（Live），不等 300ms 合并落盘；落盘后的事件序号是 Base+1。
func TestObserverPushesLiveTextBeforeFlush(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("live", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var pushed []LiveText
	rt := TaskRuntime{Store: store, Live: func(id string, live LiveText) {
		if id != created.ID {
			t.Errorf("id = %q", id)
		}
		mu.Lock()
		pushed = append(pushed, live)
		mu.Unlock()
	}}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := &taskStageObserver{rt: rt, task: created, cancel: cancel}
	o.flushed = o.flushed.AddDate(3000, 0, 0) // 本测试内不按时间落盘
	base := len(created.Events)
	o.observe(runner.AgentProgress{Kind: "text_delta", Summary: "Hel"})
	o.observe(runner.AgentProgress{Kind: "text_delta", Summary: "lo"})
	want := []LiveText{{Base: base, Kind: "text_delta", Text: "Hel"}, {Base: base, Kind: "text_delta", Text: "Hello"}}
	if len(pushed) != 2 || pushed[0] != want[0] || pushed[1] != want[1] {
		t.Fatalf("pushed = %+v", pushed)
	}
	if len(created.Events) != base {
		t.Fatalf("delta must not be persisted per chunk: %d events", len(created.Events))
	}
	// 换成思考：先落盘正文（序号 base+1），思考的实时缓冲从 base+1 之后开始。
	o.observe(runner.AgentProgress{Kind: "thinking_delta", Summary: "hmm"})
	if len(created.Events) != base+1 || created.Events[base].Seq != base+1 || created.Events[base].Progress.Summary != "Hello" {
		t.Fatalf("events = %+v", created.Events)
	}
	if last := pushed[len(pushed)-1]; last != (LiveText{Base: base + 1, Kind: "thinking_delta", Text: "hmm"}) {
		t.Fatalf("last pushed = %+v", last)
	}
}
