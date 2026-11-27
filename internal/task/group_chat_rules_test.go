package task

import (
	"strings"
	"testing"
)

// 群聊的群主不收「直接把事做完」「回复里写路径」，开头写明群规则优先；单聊照旧。
func TestGroupChatOwnerRules(t *testing.T) {
	solo := taskInstructionBlocks(nil, &Task{ID: "a", Mode: TaskModeChat}, "/w", ".milo/", "", "zh-CN")[0].text
	group := taskInstructionBlocks(nil, &Task{ID: "a", Mode: TaskModeChat, GroupID: "g"}, "/w", ".milo/", "", "zh-CN")[0].text
	for _, line := range []string{"直接回答问题或把事情做完", "在回复里写出路径"} {
		if !strings.Contains(solo, line) {
			t.Errorf("single chat lost %q", line)
		}
		if strings.Contains(group, line) {
			t.Errorf("group owner still gets %q", line)
		}
	}
	if !strings.Contains(group, "这个对话就是群聊，你是群主") || strings.Contains(solo, "你是群主") {
		t.Error("group priority line misplaced")
	}
	if strings.Contains(group, "{{") || strings.Contains(solo, "{{") {
		t.Error("unrendered placeholder")
	}
}

func TestGroupChatMarker(t *testing.T) {
	chat := &Task{Mode: TaskModeChat, GroupID: "g", Name: "测试小组"}
	if got := groupChatMarker(chat, AutonomousEvent{Kind: "user", Text: "帮忙写一个贪吃蛇"}); got != "【群「测试小组」】" {
		t.Errorf("got %q", got)
	}
	if got := groupChatMarker(chat, AutonomousEvent{Kind: "user", Text: "【话题「X」】改一下"}); got != "" {
		t.Errorf("topic message got %q", got)
	}
	if got := groupChatMarker(&Task{Mode: TaskModeChat}, AutonomousEvent{Kind: "user", Text: "hi"}); got != "" {
		t.Errorf("single chat got %q", got)
	}
}
