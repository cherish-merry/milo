package task

import (
	"testing"
	"time"
)

// 短记忆：会话过了 MaxTurns 轮或上下文超过 MaxShare 才换；新会话只带最近 KeepTurns 轮。
func TestShortMemory(t *testing.T) {
	user := AutonomousEvent{Kind: "user", Text: "u"}
	reply := AutonomousEvent{Kind: "proposal", Text: "r"}
	var events []AutonomousEvent
	for i := 0; i < 6; i++ {
		events = append(events, user, reply)
	}
	policy := &ShortMemoryPolicy{KeepTurns: 2, MaxTurns: 8, MaxShare: 0.3}
	if shouldRotateSession(&Task{Events: events}, policy) {
		t.Fatalf("6 turns should not rotate with MaxTurns 8")
	}
	for i := 0; i < 3; i++ {
		events = append(events, user, reply)
	}
	if !shouldRotateSession(&Task{Events: events}, policy) {
		t.Fatalf("9 turns should rotate")
	}
	rotated := append(append([]AutonomousEvent{}, events...), AutonomousEvent{Kind: "session_rotated"}, user, reply)
	if shouldRotateSession(&Task{Events: rotated}, policy) {
		t.Fatalf("turns after session_rotated restart the count")
	}
	if !shouldRotateSession(&Task{Events: events[:4], Context: &TaskContextUsage{Used: 80, Window: 200}}, policy) {
		t.Fatalf("40%% of the window should rotate")
	}
	// 最近 2 轮从倒数第二条用户消息开始。
	if start := recentTurnsStart(events, 0, 2); start != len(events)-4 || events[start].Kind != "user" {
		t.Fatalf("recentTurnsStart = %d, want %d", start, len(events)-4)
	}
	if start := recentTurnsStart(events[:2], 0, 5); start != 0 {
		t.Fatalf("fewer turns than keep should start at from, got %d", start)
	}
	md := chatHistoryMarkdown([]AutonomousEvent{{Kind: "user", Text: "你好", Time: time.Now()}, {Kind: "proposal", Text: "开了任务", Time: time.Now()}})
	if !contains(md, "用户") || !contains(md, "群主") || !contains(md, "开了任务") {
		t.Fatalf("history markdown missing speakers: %s", md)
	}
}

func contains(text, part string) bool {
	return len(part) == 0 || (len(text) >= len(part) && indexOf(text, part) >= 0)
}
func indexOf(text, part string) int {
	for i := 0; i+len(part) <= len(text); i++ {
		if text[i:i+len(part)] == part {
			return i
		}
	}
	return -1
}
