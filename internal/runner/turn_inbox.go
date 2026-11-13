package runner

import (
	"errors"
	"sync"
)

// TurnInbox 把用户在执行中追加的消息送进正在进行的这一轮：Codex 用 turn/steer，Claude Code 经 stream-json 输入，
// 两者都在下一次工具调用结束后让 Agent 看到。运行器在这一轮能接收时挂上投递函数，这一轮结束时摘下；
// 没挂上时 Send 返回 ErrTurnNotSteerable，由调用方等这一轮结束后再发。
type TurnInbox struct {
	mu      sync.Mutex
	deliver func(TurnInput) error
	// OnRead 非空时，运行器确认 Agent 读到某条追加消息后以它的 ID 调用；调用方不能在里面等待运行器。
	OnRead func(id string)
}

// TurnInput 是追加给正在执行的这一轮的用户消息。ID 由调用方生成，运行器据此报告哪些消息这一轮没有读到。
type TurnInput struct {
	ID     string
	Text   string
	Images []ChatImage
}

var ErrTurnNotSteerable = errors.New("the running turn cannot take new input")

func (b *TurnInbox) Send(input TurnInput) error {
	if b == nil {
		return ErrTurnNotSteerable
	}
	b.mu.Lock()
	deliver := b.deliver
	b.mu.Unlock()
	if deliver == nil {
		return ErrTurnNotSteerable
	}
	return deliver(input)
}

// Open 由运行器在这一轮开始接收追加消息时调用；Close 在这一轮不再接收时调用。
func (b *TurnInbox) Open(deliver func(TurnInput) error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.deliver = deliver
	b.mu.Unlock()
}

func (b *TurnInbox) Close() { b.Open(nil) }

// Read 由运行器在 Agent 读到追加消息时调用，不能在持有运行器自己的锁时调用。
func (b *TurnInbox) Read(id string) {
	if b != nil && b.OnRead != nil {
		b.OnRead(id)
	}
}
