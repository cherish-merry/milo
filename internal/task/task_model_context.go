package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/milo-dev/milo/internal/runner"
)

// 只确认成功调用的输入边界；进程中断和失败轮次保持待发送。
// 哈希将边界绑定到具体历史，不能把旧会话的确认移植给新会话。
type TaskContextDelivery struct {
	// Sent 记录本会话已下发的内容及其版本：contract（任务规则）、reference（参考 Flow）、connectors（已连接平台）、
	// automation（自动化规则）随会话级说明给出，中途变化时补发；plan 是 Agent 上一轮结束时看到的计划摘要。会话换了就全部重发。
	Sent    map[string]string `json:"sent,omitempty"`
	Session string            `json:"session"`
	Runtime string            `json:"runtime"`
	Events  int               `json:"events"`
	Prefix  string            `json:"prefix"`
	State   map[string]string `json:"state"`
}

// TaskContextUsage 是最近一次模型调用的上下文大小和模型的上下文窗口（未知时为 0），单位 token。
type TaskContextUsage struct {
	Used   int `json:"used"`
	Window int `json:"window,omitempty"`
}

type taskModelContext struct {
	Data     []byte
	Images   []runner.ChatImage
	Delivery TaskContextDelivery
}

func contextHash(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (rt TaskRuntime) acknowledgeContext(t *Task, input taskModelContext) error {
	delivery := input.Delivery
	delivery.Session = t.Session
	old := t.ContextDelivery
	t.ContextDelivery = &delivery
	if err := rt.Store.SaveTask(t); err != nil {
		t.ContextDelivery = old
		return err
	}
	return nil
}
