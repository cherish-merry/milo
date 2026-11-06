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
	ContractVersion string            `json:"contract_version,omitempty"`
	Session         string            `json:"session"`
	Runtime         string            `json:"runtime"`
	Events          int               `json:"events"`
	Prefix          string            `json:"prefix"`
	State           map[string]string `json:"state"`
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
