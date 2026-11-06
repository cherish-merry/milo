package task

import (
	"crypto/sha256"
	"encoding/hex"
)

// TaskEvidence 是对任务持久化观察结果的确定性投影，绝不依据模型声明。
// 句柄在会话恢复前后保持稳定。
// 为向后兼容仍接受原始 ID，但报告使用任务范围内的句柄，避免路径或其他任务冒用证据。
type TaskEvidence struct {
	Handle     string `json:"handle"`
	ToolUseID  string `json:"tool_use_id"`
	Tool       string `json:"tool"`
	Successful bool   `json:"successful"`
	Detail     string `json:"detail"`
}

func taskEvidenceHandle(taskID, toolID string) string {
	sum := sha256.Sum256([]byte(taskID + "\x00" + toolID))
	return "ev_" + hex.EncodeToString(sum[:])
}
