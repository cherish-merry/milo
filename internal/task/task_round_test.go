package task

import (
	"testing"
	"time"
)

func TestPlanItemsKeepTheRoundTheyFirstAppearedIn(t *testing.T) {
	record := &Task{ID: "t1", Rounds: 1}
	applyTaskDocument(record, []byte(`{"plan":[{"id":"a","status":"pending","round":9}]}`))
	if record.Plan[0].Round != 1 {
		t.Fatalf("first item round = %d, want 1", record.Plan[0].Round)
	}
	record.Rounds = 2
	applyTaskDocument(record, []byte(`{"plan":[{"id":"a","status":"completed"},{"id":"b","status":"pending"}]}`))
	if record.Plan[0].Round != 1 || record.Plan[1].Round != 2 {
		t.Fatalf("rounds = %d, %d, want 1, 2", record.Plan[0].Round, record.Plan[1].Round)
	}
}

func TestOnlyUserAndScheduledMessagesStartARound(t *testing.T) {
	cases := []struct {
		event AutonomousEvent
		want  bool
	}{
		{AutonomousEvent{Kind: "user"}, true},
		{AutonomousEvent{Kind: "scheduled", Origin: &EventOrigin{Kind: "automation"}}, true},
		{AutonomousEvent{Kind: "user", Origin: &EventOrigin{Kind: "system"}}, false},
		{AutonomousEvent{Kind: "user", Origin: &EventOrigin{Kind: "member"}}, false},
		{AutonomousEvent{Kind: "progress"}, false},
	}
	for _, c := range cases {
		if got := startsRound(c.event); got != c.want {
			t.Errorf("startsRound(%+v) = %v, want %v", c.event, got, c.want)
		}
	}
}

func TestRoundTimelineReadsStartsAndItemRoundsFromTheLog(t *testing.T) {
	line := &roundTimeline{items: map[string]int{}}
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, event := range []AutonomousEvent{
		{Kind: "user"},
		{Kind: "item_started", NodeID: "a"},
		{Kind: "user", Origin: &EventOrigin{Kind: "system"}},
		{Kind: "user"},
		{Kind: "item_started", NodeID: "b"},
		{Kind: "item_started", NodeID: "a"},
	} {
		event.Time = at.Add(time.Duration(i) * time.Minute)
		line.add(event)
	}
	if len(line.starts) != 2 || !line.starts[1].Equal(at.Add(3*time.Minute)) {
		t.Fatalf("starts = %v, want two with the second at +3m", line.starts)
	}
	if line.items["a"] != 1 || line.items["b"] != 2 {
		t.Fatalf("item rounds = %v, want a:1 b:2", line.items)
	}
}
