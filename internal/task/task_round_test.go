package task

import "testing"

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
