package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 任务变化推送（Server-Sent Events）。以前界面在执行中每 500ms 轮询任务列表和当前任务、每 750ms 轮询待审批操作，
// 空闲时也每秒两次请求；现在服务端在任务记录、事件、执行状态或待审批操作变化时推送「哪个任务变了」，
// 界面收到后再用原有的增量接口取数据。推送只带任务 ID，不带内容，断线时界面退回原来的轮询。

const (
	// streamCoalesce 把短时间内的多次变化合成一次推送：流式正文每 300ms 落盘一次，工具事件可能连续出现。
	// 流式正文要逐字显示（目标：运行器产出到上屏 <100ms），合并窗口取 10ms。
	streamCoalesce = 10 * time.Millisecond
	// streamHeartbeat 让代理和浏览器知道连接还活着。
	streamHeartbeat = 20 * time.Second
	// streamBacklog 是单个连接积压的不同变化上限，超过时改发一次 resync，界面整体刷新。
	streamBacklog = 512
)

type streamSubscriber struct {
	mu       sync.Mutex
	dirty    map[string]bool // "task\x00<id>" / "permissions\x00<id>"
	order    []string
	overflow bool
	wake     chan struct{}
	// live 是每个任务最新的未落盘流式文字（只留最新一份：内容是整段缓冲，旧的没必要再发）。
	live map[string]task.LiveText
}

type changeHub struct {
	mu   sync.Mutex
	subs map[*streamSubscriber]struct{}
}

func (h *changeHub) subscribe() *streamSubscriber {
	sub := &streamSubscriber{dirty: map[string]bool{}, wake: make(chan struct{}, 1)}
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[*streamSubscriber]struct{}{}
	}
	h.subs[sub] = struct{}{}
	h.mu.Unlock()
	return sub
}

func (h *changeHub) unsubscribe(sub *streamSubscriber) {
	h.mu.Lock()
	delete(h.subs, sub)
	h.mu.Unlock()
}

func (h *changeHub) subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// publish 不阻塞：只在每个连接上记下变化并唤醒它的发送循环。
func (h *changeHub) publish(kind, id string) {
	if id == "" {
		return
	}
	key := kind + "\x00" + id
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		sub.mu.Lock()
		if !sub.overflow && !sub.dirty[key] {
			if len(sub.order) >= streamBacklog {
				sub.overflow, sub.dirty, sub.order = true, map[string]bool{}, nil
			} else {
				sub.dirty[key] = true
				sub.order = append(sub.order, key)
			}
		}
		sub.mu.Unlock()
		select {
		case sub.wake <- struct{}{}:
		default:
		}
	}
}

// publishLive 不阻塞：记下任务最新的流式文字并唤醒发送循环。
func (h *changeHub) publishLive(id string, live task.LiveText) {
	if id == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.subs {
		sub.mu.Lock()
		if sub.live == nil {
			sub.live = map[string]task.LiveText{}
		}
		sub.live[id] = live
		sub.mu.Unlock()
		select {
		case sub.wake <- struct{}{}:
		default:
		}
	}
}

func (sub *streamSubscriber) take() ([]string, bool, map[string]task.LiveText) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	keys, overflow, live := sub.order, sub.overflow, sub.live
	sub.dirty, sub.order, sub.overflow, sub.live = map[string]bool{}, nil, false, nil
	return keys, overflow, live
}

func (s *Service) changeHubState() *changeHub {
	s.streamOnce.Do(func() {
		if s.changes == nil {
			s.changes = &changeHub{}
		}
	})
	return s.changes
}

// publishTask 通知界面任务有变化（记录、事件、执行或排队状态）。
func (s *Service) publishTask(id string) { s.changeHubState().publish("task", id) }

// publishLive 把还没落盘的流式正文/思考实时推给界面（见 task.LiveText）。
func (s *Service) publishLive(id string, live task.LiveText) {
	s.changeHubState().publishLive(id, live)
}

// publishPermissions 通知界面任务的待审批操作有变化。
func (s *Service) publishPermissions(id string) { s.changeHubState().publish("permissions", id) }

func (s *Service) registerTaskStream(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/stream", s.taskStream)
}

func (s *Service) taskStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusNotImplemented, fmt.Errorf("streaming unsupported"))
		return
	}
	hub := s.changeHubState()
	sub := hub.subscribe()
	defer hub.unsubscribe(sub)
	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-store")
	header.Set("Connection", "keep-alive")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// 连上（含重连）时先发 ready：界面据此整体刷新一次，补上断线期间的变化。
	if _, err := fmt.Fprint(w, "retry: 2000\nevent: ready\ndata: {}\n\n"); err != nil {
		return
	}
	flusher.Flush()
	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case <-sub.wake:
			timer := time.NewTimer(streamCoalesce)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			keys, overflow, live := sub.take()
			if overflow {
				if _, err := fmt.Fprint(w, "event: resync\ndata: {}\n\n"); err != nil {
					return
				}
			}
			for _, key := range keys {
				kind, id := key, ""
				for i := 0; i < len(key); i++ {
					if key[i] == 0 {
						kind, id = key[:i], key[i+1:]
						break
					}
				}
				data, _ := json.Marshal(map[string]string{"id": id})
				if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data); err != nil {
					return
				}
			}
			for id, text := range live {
				// 与落盘时一样脱敏；放在推送协程里做，合并窗口内只做一次，不占运行器线程。
				data, _ := json.Marshal(map[string]any{"id": id, "base": text.Base, "kind": text.Kind, "text": runner.SafeToolEvidence(text.Text)})
				if _, err := fmt.Fprintf(w, "event: delta\ndata: %s\n\n", data); err != nil {
					return
				}
			}
			flusher.Flush()
		}
	}
}
