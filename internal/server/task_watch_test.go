package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/automation"
)

func TestAgentWatchRequestBecomesABoundAutomation(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	created, err := s.Store.CreateTaskInWorkspace("跑评测，跑完告诉我", "claude-code", nil)
	if err != nil {
		t.Fatal(err)
	}
	request := `{"title":"评测 C1 跑完后汇报","check":"python3 watch.py --batch c1","every_minutes":10}`
	if err := s.Store.EditTaskDocument(created, func(fields map[string]json.RawMessage) error {
		fields["watch"] = json.RawMessage(request)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	current, err := s.Store.LoadTask(created.ID)
	if err != nil || current.Watch == nil || current.Watch.Check != "python3 watch.py --batch c1" {
		t.Fatalf("the watch request should be read from the task document: %+v, %v", current.Watch, err)
	}
	s.createTaskWatch(current, "zh-CN")

	items, err := s.automations().ListAutomations()
	if err != nil || len(items) != 1 {
		t.Fatalf("automations = %+v, %v", items, err)
	}
	a := items[0]
	if !a.Enabled || a.Mode != "agent" || a.Session != "bind" || a.TaskID != created.ID || a.Precheck != "python3 watch.py --batch c1" ||
		a.Cron != "*/10 * * * *" || !a.StopAfterReport || a.ExpiresAt == nil || a.NextRunAt == nil || a.Prompt == "" {
		t.Fatalf("automation = %+v", a)
	}
	after, err := s.Store.LoadTask(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Watch != nil {
		t.Fatal("the request should be cleared so it is not created twice")
	}
	last := after.Events[len(after.Events)-1]
	if last.Kind != "watch_created" || last.Origin == nil || last.Origin.ID != a.ID {
		t.Fatalf("the conversation should note the created check: %+v", last)
	}
}

func TestExpiredAutomationIsTurnedOff(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	past := time.Now().Add(-time.Minute).UTC()
	next := time.Now().Add(-time.Second).UTC()
	a := &automation.Automation{ID: "w1", Title: "过期的检查", Mode: "agent", Prompt: "x", Trigger: "schedule", Cron: "*/5 * * * *",
		Session: "new", Enabled: true, NextRunAt: &next, ExpiresAt: &past, CreatedAt: time.Now().UTC(), Runs: []automation.AutomationRun{}}
	if err := s.automations().SaveAutomation(a); err != nil {
		t.Fatal(err)
	}
	s.reconcileAutomations()
	got, err := s.automations().LoadAutomation("w1")
	if err != nil || got.Enabled || len(got.Runs) != 0 {
		t.Fatalf("an expired automation should be disabled without running: %+v, %v", got, err)
	}
}
