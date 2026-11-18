package server

import (
	"context"
	"os"
	"strconv"
	"strings"
	"sync"
)

// defaultParallelTasks 是同时执行的任务轮次上限。默认不限（0），和以前一样多个任务可以并行；
// 担心并行太多抢 CPU、内存或模型限流时，用 MILO_MAX_PARALLEL_TASKS=N（N>0）打开上限。
func defaultParallelTasks() int {
	if value, err := strconv.Atoi(strings.TrimSpace(os.Getenv("MILO_MAX_PARALLEL_TASKS"))); err == nil && value > 0 {
		return value
	}
	return 0
}

// workspaceLockEnabled 报告是否让同一工作目录同一时间只执行一个任务。默认关闭，允许同目录并行；
// 代价是并行任务的 git 前后快照可能把对方的改动记到自己名下。MILO_WORKSPACE_LOCK=1 打开。
func workspaceLockEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MILO_WORKSPACE_LOCK"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// runSlots 分配执行名额：limit>0 时全局最多 limit 个轮次同时执行；传入非空 workspace（打开目录锁时）则同一工作目录同一时间只允许一个任务执行，
// 否则两个任务的 git 前后快照会把对方的改动记到自己名下，运行器也会互相改坏文件。
// 排队按先来后到，但被同一目录挡住的任务不挡后面目录空闲的任务。
type runSlots struct {
	mu         sync.Mutex
	limit      int
	running    int
	workspaces map[string]bool
	waiters    []*slotWaiter
}

type slotWaiter struct {
	workspace string
	ready     chan struct{}
	granted   bool
}

// slotBusy 说明排队原因，供界面提示。
type slotBusy int

const (
	slotFree slotBusy = iota
	slotWorkspaceBusy
	slotLimitReached
)

func (r *runSlots) blocked(workspace string) slotBusy {
	if workspace != "" && r.workspaces[workspace] {
		return slotWorkspaceBusy
	}
	if r.limit > 0 && r.running >= r.limit {
		return slotLimitReached
	}
	return slotFree
}

func (r *runSlots) take(workspace string) {
	r.running++
	if workspace != "" {
		r.workspaces[workspace] = true
	}
}

// grant 在名额变化后按排队顺序放行能执行的等待者。调用方持锁。
func (r *runSlots) grant() {
	remaining := r.waiters[:0]
	for _, w := range r.waiters {
		if r.blocked(w.workspace) == slotFree {
			r.take(w.workspace)
			w.granted = true
			close(w.ready)
			continue
		}
		remaining = append(remaining, w)
	}
	r.waiters = remaining
}

// acquire 取得一个执行名额；需要排队时先调用 queued 说明原因再等待。ctx 取消时放弃排队。
func (r *runSlots) acquire(ctx context.Context, workspace string, queued func(slotBusy)) (func(), error) {
	r.mu.Lock()
	if r.workspaces == nil {
		r.workspaces = map[string]bool{}
	}
	release := func() {
		r.mu.Lock()
		r.running--
		if workspace != "" {
			delete(r.workspaces, workspace)
		}
		r.grant()
		r.mu.Unlock()
	}
	// 前面有人在等同一目录时排在它后面，不插队。
	reason := r.blocked(workspace)
	if reason == slotFree && workspace != "" {
		for _, w := range r.waiters {
			if w.workspace == workspace {
				reason = slotWorkspaceBusy
				break
			}
		}
	}
	if reason == slotFree {
		r.take(workspace)
		r.mu.Unlock()
		return release, nil
	}
	waiter := &slotWaiter{workspace: workspace, ready: make(chan struct{})}
	r.waiters = append(r.waiters, waiter)
	r.mu.Unlock()
	if queued != nil {
		queued(reason)
	}
	select {
	case <-waiter.ready:
		return release, nil
	case <-ctx.Done():
		r.mu.Lock()
		if waiter.granted {
			r.mu.Unlock()
			release()
		} else {
			for i, w := range r.waiters {
				if w == waiter {
					r.waiters = append(r.waiters[:i], r.waiters[i+1:]...)
					break
				}
			}
			r.mu.Unlock()
		}
		return nil, context.Cause(ctx)
	}
}

func (s *Service) runSlotsState() *runSlots {
	s.slotsOnce.Do(func() { s.slots = &runSlots{limit: defaultParallelTasks(), workspaces: map[string]bool{}} })
	return s.slots
}

// taskRunQueued 报告任务是否在排队等执行名额。
func (s *Service) taskRunQueued(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.waiting[id]
}

func (s *Service) setTaskRunQueued(id string, queued bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting == nil {
		s.waiting = map[string]bool{}
	}
	if queued {
		s.waiting[id] = true
	} else {
		delete(s.waiting, id)
	}
}
