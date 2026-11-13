package task

import (
	"errors"

	"github.com/milo-dev/milo/internal/flow"
)

// 环节关卡：参考 Flow 里标为“由用户完成”或“执行前需授权”的环节。Agent 按规则在这类成果前停下、标为等待用户；
// Milo 只在界面上给出处理按钮，记下用户的授权（存在任务记录里，Agent 改不了），并把用户的决定作为用户消息转达给 Agent。
const (
	GateUser     = "user"
	GateApproval = "approval"

	GateApprove = "approve" // 授权并执行
	GateReject  = "reject"  // 不执行
	GateDone    = "done"    // 用户已完成
)

var ErrNoGate = errors.New("这个成果没有在等你处理")

// taskReferenceNodes 按环节 ID 找参考环节，优先用固定修订补全后的快照。
func (f *Store) taskReferenceNodes(t *Task) map[string]TaskReferenceNode {
	ref := t.FlowReference
	if resolved := f.ResolveTaskReference(ref); resolved != nil {
		ref = resolved
	}
	return referenceNodesOf(ref)
}

func referenceNodesOf(ref *TaskFlowReference) map[string]TaskReferenceNode {
	nodes := map[string]TaskReferenceNode{}
	if ref != nil {
		for _, node := range ref.Nodes {
			nodes[node.ID] = node
		}
	}
	return nodes
}

// nodeGate 判断一个成果是否要等用户：由用户完成的环节，或执行前需授权、用户还没授权的环节。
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

// projectGates 为界面标出关卡：等待用户的成果给出处理按钮；需要授权却没授权就开始或完成的成果标为未经授权，
// 只提示，不干预执行。
func (t *Task) projectGates(plan []MilestoneUpdate) {
	refs := referenceNodesOf(t.FlowReference)
	for i := range plan {
		node := &plan[i]
		gate := t.nodeGate(*node, refs)
		node.Gate, node.Unapproved = "", false
		switch normalizedStatus(node.Status) {
		case NodeBlocked:
			node.Gate = gate
		case NodeInProgress, NodeCompleted:
			node.Unapproved = gate == GateApproval
		}
	}
}

// AnswerTaskGate 校验用户对关卡的处理，授权时记下授权，返回转达给 Agent 的话。
// 成果状态由 Agent 收到消息后自己更新。调用方负责在执行租约或执行中的这一轮里保存任务记录。
func (f *Store) AnswerTaskGate(t *Task, nodeID, decision string, zh bool) (string, error) {
	refs := f.taskReferenceNodes(t)
	var name, gate string
	for _, node := range t.Plan {
		if node.ID == nodeID && !NodeFinished(node.Status) {
			name, gate = milestoneName(node), t.nodeGate(node, refs)
		}
	}
	switch {
	case gate == GateApproval && (decision == GateApprove || decision == GateReject):
	case gate == GateUser && decision == GateDone:
	default:
		return "", ErrNoGate
	}
	if decision == GateApprove {
		if t.NodeApprovals == nil {
			t.NodeApprovals = map[string]bool{}
		}
		t.NodeApprovals[nodeID] = true
	}
	return GateDecisionMessage(name, decision, zh), nil
}

// GateDecisionMessage 是用户在关卡上做的决定，以用户的口吻转达给 Agent。
func GateDecisionMessage(name, decision string, zh bool) string {
	switch {
	case decision == GateApprove && zh:
		return "我授权执行「" + name + "」。"
	case decision == GateApprove:
		return "I authorize \u201c" + name + "\u201d. Go ahead."
	case decision == GateReject && zh:
		return "「" + name + "」不执行，跳过这个环节。"
	case decision == GateReject:
		return "Skip \u201c" + name + "\u201d; do not run it."
	case zh:
		return "「" + name + "」我已经完成了。"
	}
	return "I have completed \u201c" + name + "\u201d myself."
}
