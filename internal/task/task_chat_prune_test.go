package task

import "testing"

func TestPruneTopicEvents(t *testing.T) {
	origin := func(kind, id, topic string) *EventOrigin { return &EventOrigin{Kind: kind, ID: id, Topic: topic} }
	events := []AutonomousEvent{
		{Kind: "user", Text: "先聊两句"},
		{Kind: "started"},
		{Kind: "proposal", Text: "好的"},
		{Kind: "paused"},
		{Kind: "user", Text: "出一个动画短片"},
		{Kind: "started"},
		{Kind: "proposal", Text: "我开了任务"},
		{Kind: "paused"},
		{Kind: "group_task", Origin: origin("task", "A", "")},
		{Kind: "group_note", Text: "接了", Origin: origin("member", "r1", "A")},
		{Kind: "user", Text: "再做个海报"},
		{Kind: "started"},
		{Kind: "steer_read", Ref: 11},
		{Kind: "proposal", Text: "我开了海报任务"},
		{Kind: "group_task", Origin: origin("task", "B", "")},
		{Kind: "user", Text: "【话题】短片改成竖屏", Origin: origin("task", "A", "A")},
		{Kind: "started"},
		{Kind: "proposal", Text: "已转给开发"},
		{Kind: "owner_relay", Origin: origin("task", "A", "A")},
		{Kind: "group_note", Text: "做好了", Origin: origin("task", "B", "B")},
		{Kind: "relay", Text: "允许了", Origin: origin("member", "r1", "")},
	}
	for i := range events {
		events[i].Seq = i + 1
	}
	kept, keep := pruneTopicEvents(events, "A")
	var texts []string
	for i, e := range kept {
		if e.Seq != i+1 {
			t.Fatalf("seq must be renumbered: %+v", kept)
		}
		texts = append(texts, e.Kind+":"+e.Text)
	}
	want := []string{"user:先聊两句", "started:", "proposal:好的", "paused:", "user:再做个海报", "started:", "steer_read:", "proposal:我开了海报任务", "group_task:", "group_note:做好了", "relay:允许了"}
	if len(texts) != len(want) {
		t.Fatalf("kept = %v", texts)
	}
	for i := range want {
		if texts[i] != want[i] {
			t.Fatalf("kept[%d] = %q, want %q (%v)", i, texts[i], want[i], texts)
		}
	}
	if kept[6].Ref != 5 {
		t.Fatalf("ref must follow the renumbered message: %+v", kept[6])
	}
	if keep[4] || keep[8] || keep[15] || keep[17] || !keep[10] || !keep[14] {
		t.Fatalf("keep = %v", keep)
	}
	// 同一轮里还开了别的任务：这一轮留着，只删话题下的记录。
	shared := []AutonomousEvent{
		{Seq: 1, Kind: "user", Text: "做短片和海报"},
		{Seq: 2, Kind: "proposal", Text: "开了两个任务"},
		{Seq: 3, Kind: "group_task", Origin: origin("task", "B", "")},
		{Seq: 4, Kind: "group_task", Origin: origin("task", "A", "")},
	}
	if kept, _ = pruneTopicEvents(shared, "A"); len(kept) != 3 || kept[0].Kind != "user" || kept[2].Origin.ID != "B" {
		t.Fatalf("a round shared with another task must stay: %+v", kept)
	}
	if kept, _ = pruneTopicEvents(shared, "B"); len(kept) != 3 || kept[0].Kind != "user" || kept[2].Origin.ID != "A" {
		t.Fatalf("a round that later opened another task must stay: %+v", kept)
	}
	if kept, _ = pruneTopicEvents(events, "none"); len(kept) != len(events) {
		t.Fatal("an unknown topic removes nothing")
	}
}
