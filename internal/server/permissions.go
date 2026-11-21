package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/runner"
)

type pendingPermission struct {
	ID        string          `json:"id"`
	TaskID    string          `json:"-"`
	SessionID string          `json:"-"`
	ToolUseID string          `json:"-"`
	Tool      string          `json:"tool"`
	Input     json.RawMessage `json:"-"`
	Summary   string          `json:"summary"`
	Reason    string          `json:"reason"`
	CreatedAt time.Time       `json:"created_at"`
}
type permissionWait struct {
	pendingPermission
	requestID string
	done      chan runner.PermissionDecision
	ctx       context.Context
}
type permissionRegistry struct {
	mu          sync.Mutex
	items       map[string]*permissionWait
	generations map[string]uint64
	// changed 在某个任务的待审批操作增减后调用（向界面推送）；为空时不通知。
	changed func(taskID string)
}

func (p *permissionRegistry) notify(taskID string) {
	if p.changed != nil {
		p.changed(taskID)
	}
}

func newPermissionRegistry() *permissionRegistry {
	return &permissionRegistry{items: map[string]*permissionWait{}, generations: map[string]uint64{}}
}
func (p *permissionRegistry) wait(ctx context.Context, t string, req runner.ProviderPermissionRequest) (runner.PermissionDecision, error) {
	p.mu.Lock()
	if err := ctx.Err(); err != nil {
		p.mu.Unlock()
		return runner.PermissionDeny, err
	}
	requestKey := t + "/" + req.RequestID
	for _, pending := range p.items {
		if pending.TaskID == t && pending.requestID == req.RequestID {
			p.mu.Unlock()
			return runner.PermissionDeny, errors.New("duplicate pending permission")
		}
	}
	p.generations[requestKey]++
	publicID := req.RequestID
	if p.generations[requestKey] > 1 {
		publicID = fmt.Sprintf("%s-%d", req.RequestID, p.generations[requestKey])
	}
	key := t + "/" + publicID
	w := &permissionWait{pendingPermission: pendingPermission{ID: publicID, TaskID: t, SessionID: req.SessionID, ToolUseID: req.ToolUseID, Tool: req.Tool, Input: append(json.RawMessage(nil), req.Input...), Summary: permissionSummary(req), Reason: req.Reason, CreatedAt: time.Now().UTC()}, requestID: req.RequestID, done: make(chan runner.PermissionDecision, 1), ctx: ctx}
	p.items[key] = w
	p.mu.Unlock()
	p.notify(t)
	defer func() {
		p.mu.Lock()
		if p.items[key] == w {
			delete(p.items, key)
		}
		p.mu.Unlock()
		p.notify(t)
	}()
	select {
	case decision := <-w.done:
		if err := ctx.Err(); err != nil {
			return runner.PermissionDeny, err
		}
		return decision, nil
	case <-ctx.Done():
		return runner.PermissionDeny, ctx.Err()
	}
}
func (p *permissionRegistry) list(t string) []pendingPermission {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []pendingPermission{}
	for _, w := range p.items {
		if w.TaskID == t && w.ctx.Err() == nil {
			out = append(out, w.pendingPermission)
		}
	}
	return out
}
func (p *permissionRegistry) answer(t, id string, decision runner.PermissionDecision) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := t + "/" + id
	w := p.items[key]
	if w == nil || w.TaskID != t {
		return osNotFound
	}
	// 在同一临界区移除并发送，不能以通道容量充当一次性消费标记。
	delete(p.items, key)
	if w.ctx.Err() != nil {
		return osNotFound
	}
	w.done <- decision
	return nil
}

var osNotFound = errors.New("permission request not found")

func (s *Service) permissionHandler(t string) runner.ProviderPermissionHandler {
	return func(ctx context.Context, req runner.ProviderPermissionRequest) (runner.PermissionDecision, error) {
		if s.permissions == nil {
			return runner.PermissionDeny, errors.New("permission registry unavailable")
		}
		return s.permissions.wait(ctx, t, req)
	}
}
func (s *Service) registerPermissionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/permissions", permissionLocalOnly(s.listPermissions))
	mux.HandleFunc("POST /api/tasks/{id}/permissions/{permissionID}/answer", permissionLocalOnly(s.answerPermission))
}
func permissionLocalOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !localWorkspaceRequest(r) {
			writeError(w, http.StatusForbidden, errors.New("工具审批仅允许本机同源请求"))
			return
		}
		next(w, r)
	}
}
func (s *Service) listPermissions(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Store.LoadTask(r.PathValue("id")); err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, 200, s.permissions.list(r.PathValue("id")))
}
func (s *Service) answerPermission(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Decision runner.PermissionDecision `json:"decision"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, 400, err)
		return
	}
	if in.Decision != runner.PermissionAllowOnce && in.Decision != runner.PermissionDeny {
		writeError(w, 400, errors.New("invalid permission decision"))
		return
	}
	summary := ""
	for _, item := range s.permissions.list(r.PathValue("id")) {
		if item.ID == r.PathValue("permissionID") {
			summary = item.Summary
		}
	}
	if err := s.permissions.answer(r.PathValue("id"), r.PathValue("permissionID"), in.Decision); err != nil {
		if errors.Is(err, osNotFound) {
			writeError(w, 404, err)
		} else {
			writeError(w, 409, err)
		}
		return
	}
	// 群里的任务：允许 / 拒绝记进群聊里那个任务的话题。
	if t, err := s.Store.LoadTask(r.PathValue("id")); err == nil {
		verdict := "允许了"
		if in.Decision == runner.PermissionDeny {
			verdict = "拒绝了"
		}
		s.noteGroupAnswer(t, verdict+"："+summary)
	}
	writeJSON(w, 200, map[string]any{"accepted": true, "decision": in.Decision})
}

func permissionSummary(req runner.ProviderPermissionRequest) string {
	var value map[string]any
	if json.Unmarshal(req.Input, &value) == nil {
		for _, key := range []string{"command", "file_path", "path", "url"} {
			if text, ok := value[key].(string); ok && text != "" {
				if len(text) > 500 {
					return text[:500] + "..."
				}
				return text
			}
		}
	}
	return req.Tool
}
