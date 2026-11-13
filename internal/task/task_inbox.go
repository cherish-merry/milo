package task

import (
	"sync"

	"github.com/milo-dev/milo/internal/runner"
)

// TaskInbox 是执行中的任务接收用户消息的入口：Execute 在这一轮能接收追加消息时挂上投递函数，结束时摘下。
// Milo 只转达用户真实说的话或在界面上做的决定，送达后记进对话；送不进去时（运行器不支持、这一轮刚好结束）
// 返回 runner.ErrTurnNotSteerable，由调用方等这一轮结束后作为下一轮消息发出。
type TaskInbox struct {
	mu      sync.Mutex
	deliver func(AutonomousEvent, func(*Task)) error
}

// Deliver 把用户消息送进正在执行的这一轮。prepare 非空时在记录消息前修改任务记录（例如记下用户的授权），
// 与执行中的任务在同一把锁下进行，不会被这一轮的保存覆盖。
func (b *TaskInbox) Deliver(event AutonomousEvent, prepare func(*Task)) error {
	if b == nil {
		return runner.ErrTurnNotSteerable
	}
	b.mu.Lock()
	deliver := b.deliver
	b.mu.Unlock()
	if deliver == nil {
		return runner.ErrTurnNotSteerable
	}
	return deliver(event, prepare)
}

func (b *TaskInbox) attach(deliver func(AutonomousEvent, func(*Task)) error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.deliver = deliver
	b.mu.Unlock()
}

// HasUnreadSteeredMessages 判断是否有执行中追加、但那一轮结束前 Agent 没读到的消息；有就要再开一轮发给它。
func HasUnreadSteeredMessages(t *Task) bool {
	d := t.ContextDelivery
	if d == nil || t.Session == "" || d.Session != t.Session || d.Events < 0 || d.Events > len(t.Events) {
		return false
	}
	for _, event := range t.Events[d.Events:] {
		if event.Kind == "user" && event.Steered {
			return true
		}
	}
	return false
}
