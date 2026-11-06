package task

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/milo-dev/milo/internal/flow"
)

// 环节关卡：参考 Flow 里标为“由用户完成”或“执行前需授权”的环节，
// Milo 在调度前就停下等用户，不依赖 Agent 自觉。
const (
	GateUser     = "user"
	GateApproval = "approval"

	GateApprove = "approve" // 授权并执行
	GateReject  = "reject"  // 不执行
	GateDone    = "done"    // 用户已完成
)

var ErrNoGate = errors.New("这个成果没有在等你处理")

// taskReferenceNode 按环节 ID 找参考环节，优先用固定修订补全后的快照。
func (f *Store) taskReferenceNodes(t *Task) map[string]TaskReferenceNode {
	ref := t.FlowReference
	if resolved := f.ResolveTaskReference(ref); resolved != nil {
		ref = resolved
	}
	nodes := map[string]TaskReferenceNode{}
	if ref != nil {
		for _, node := range ref.Nodes {
			nodes[node.ID] = node
		}
	}
	return nodes
}

// nodeGate 判断一个待执行成果开始前是否要先等用户。
func (t *Task) nodeGate(node MilestoneUpdate, refs map[string]TaskReferenceNode) string {
	ref, ok := refs[node.ReferenceNodeID]
	if !ok {
		return ""
	}
	if ref.Owner == flow.StepOwnerUser {
		return GateUser
	}
	if ref.RequiresApproval && !t.NodeApprovals[node.ID] {
		return GateApproval
	}
	return ""
}

// GateReadyNodes 在调度前检查即将开始的成果：需要用户完成或授权的，标为等待用户并写明原因，
// 返回这些成果的名称。进行中的成果已经过了关卡，不再拦。
func (f *Store) GateReadyNodes(t *Task) ([]string, error) {
	refs := f.taskReferenceNodes(t)
	if len(refs) == 0 {
		return nil, nil
	}
	gates := map[string]string{}
	var names []string
	for _, node := range t.readyNodes(0) {
		if normalizedStatus(node.Status) != NodePending {
			continue
		}
		if gate := t.nodeGate(node, refs); gate != "" {
			gates[node.ID] = gate
			names = append(names, milestoneName(node))
		}
	}
	if len(gates) == 0 {
		return nil, nil
	}
	err := f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		_, err := editDocumentList(fields, "plan", func(entry map[string]json.RawMessage) bool {
			gate := gates[entryString(entry, "id")]
			if gate == "" {
				return false
			}
			needs := "这个环节执行前需要你授权：点「授权并执行」继续，或点「不执行」跳过。"
			if gate == GateUser {
				needs = "这个环节由你来做：完成后点「我已完成」，任务会继续。"
			}
			setEntryString(entry, "status", NodeBlocked)
			setEntryString(entry, "gate", gate)
			result, _ := json.Marshal(map[string]string{"needs_you": needs})
			entry["result"] = result
			return true
		})
		return err
	})
	return names, err
}

// AnswerTaskGate 记录用户对关卡的处理：授权后回到待执行，不执行或已完成则直接收尾。
// 调用方负责持有执行租约并保存任务（授权记录在任务记录上）。
func (f *Store) AnswerTaskGate(t *Task, nodeID, decision string) error {
	var gate string
	for _, node := range t.Plan {
		if node.ID == nodeID {
			gate = node.Gate
		}
	}
	switch {
	case gate == GateApproval && (decision == GateApprove || decision == GateReject):
	case gate == GateUser && decision == GateDone:
	default:
		return ErrNoGate
	}
	if decision == GateApprove {
		if t.NodeApprovals == nil {
			t.NodeApprovals = map[string]bool{}
		}
		t.NodeApprovals[nodeID] = true
	}
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		_, err := editDocumentList(fields, "plan", func(entry map[string]json.RawMessage) bool {
			if entryString(entry, "id") != nodeID {
				return false
			}
			delete(entry, "gate")
			switch decision {
			case GateApprove:
				setEntryString(entry, "status", NodePending)
				delete(entry, "result")
			case GateReject:
				setEntryString(entry, "status", NodeNotApplicable)
				result, _ := json.Marshal(map[string]string{"delivered": "你选择不执行这个环节。"})
				entry["result"] = result
			case GateDone:
				setEntryString(entry, "status", NodeCompleted)
				result, _ := json.Marshal(map[string]string{"delivered": "由你完成并确认。"})
				entry["result"] = result
			}
			return true
		})
		return err
	})
}

// GateNames 用于暂停说明：把成果名用顿号连起来。
func GateNames(names []string) string { return "「" + strings.Join(names, "」「") + "」" }
