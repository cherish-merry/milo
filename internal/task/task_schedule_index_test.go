package task

import "testing"

func TestListTaskSchedulesFollowsDiskChanges(t *testing.T) {
	store := NewStore(t.TempDir())
	plain, err := store.CreateTaskInWorkspace("无计划", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	scheduled, err := store.CreateTaskInWorkspace("有计划", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	scheduled.Schedules = []TaskSchedule{{ID: "s1", NodeTitle: "巡检", IntervalMin: 5, State: "active"}}
	if err = store.SaveTask(scheduled); err != nil {
		t.Fatal(err)
	}
	find := func() map[string]TaskScheduleEntry {
		entries, err := store.ListTaskSchedules()
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]TaskScheduleEntry{}
		for _, entry := range entries {
			out[entry.ID] = entry
		}
		return out
	}
	entries := find()
	if len(entries) != 2 || len(entries[plain.ID].Schedules) != 0 || len(entries[scheduled.ID].Schedules) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	// 修改返回的副本不影响缓存。
	entries[scheduled.ID].Schedules[0].State = "mutated"
	if find()[scheduled.ID].Schedules[0].State != "active" {
		t.Fatal("cached schedules were mutated through a returned entry")
	}
	current, _ := store.LoadTask(scheduled.ID)
	current.Schedules[0].State, current.Archived = "completed", true
	if err = store.SaveTask(current); err != nil {
		t.Fatal(err)
	}
	if entry := find()[scheduled.ID]; !entry.Archived || entry.Schedules[0].State != "completed" {
		t.Fatalf("stale schedule entry = %+v", entry)
	}
}
