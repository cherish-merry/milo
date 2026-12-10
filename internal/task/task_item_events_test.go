package task

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func eventPlan(t *testing.T, doc []byte) map[string]MilestoneUpdate {
	t.Helper()
	var got struct{ Plan []MilestoneUpdate }
	if err := json.Unmarshal(doc, &got); err != nil {
		t.Fatal(err)
	}
	items := map[string]MilestoneUpdate{}
	for _, item := range got.Plan {
		items[item.ID] = item
	}
	return items
}

func TestItemsFollowTheirEvent(t *testing.T) {
	doc := []byte(`{"plan":[]}`)
	apply := func(update progressUpdate) string {
		t.Helper()
		next, summary, err := applyProgressUpdate(doc, update)
		if err != nil {
			t.Fatal(err)
		}
		doc = next
		return summary
	}
	apply(progressUpdate{ID: "a", Name: "做出首页", Event: "官网改版"})
	apply(progressUpdate{ID: "a", Status: "completed", EventNote: "首页能看了"})
	// 没写属于哪件：接着最近那件。
	apply(progressUpdate{ID: "b", Name: "改首屏文案"})
	apply(progressUpdate{ID: "b", Status: "completed", EventNote: "首屏文案也换了"})
	if summary := apply(progressUpdate{ID: "c", Name: "编安装包", Event: "出安装包"}); !strings.Contains(summary, "已有：官网改版") {
		t.Fatalf("新开一件时要列出已有的：%s", summary)
	}
	items := eventPlan(t, doc)
	if items["b"].Event != "官网改版" || items["c"].Event != "出安装包" || items["a"].EventNote != "" || items["b"].EventNote != "首屏文案也换了" {
		t.Fatalf("items = %+v", items)
	}
	if _, _, err := applyProgressUpdate([]byte(`{"plan":[]}`), progressUpdate{Events: []itemEvents{{Name: "x", Items: []string{"nope"}}}}); err == nil {
		t.Fatal("归一个不存在的项要报错")
	}
	doc = []byte(`{"plan":[{"id":"a","status":"completed"},{"id":"b","status":"completed"},{"id":"c","status":"blocked"}]}`)
	if summary := apply(progressUpdate{Events: []itemEvents{{Name: "旧事", Note: "做完了", Items: []string{"a", "b"}}}}); !strings.Contains(summary, "还没归的项：c") {
		t.Fatal(summary)
	}
	if items = eventPlan(t, doc); items["a"].Event != "旧事" || items["b"].EventNote != "做完了" || items["c"].Event != "" {
		t.Fatalf("items = %+v", items)
	}
}

func TestReopenedItemIsTouchedButDismissingIsNot(t *testing.T) {
	record := &Task{Rounds: 1}
	applyTaskDocument(record, []byte(`{"plan":[{"id":"a","status":"completed"},{"id":"b","status":"blocked"}]}`))
	record.Rounds = 4
	applyTaskDocument(record, []byte(`{"plan":[{"id":"a","status":"in_progress","touched":99},{"id":"b","status":"not_applicable","dismissed":"blocked"}]}`))
	if record.Plan[0].ActiveRound() != 4 || record.Plan[1].ActiveRound() != 1 {
		t.Fatalf("rounds = %d, %d, want 4, 1", record.Plan[0].ActiveRound(), record.Plan[1].ActiveRound())
	}
}

func TestItemTimesFollowStatus(t *testing.T) {
	record := &Task{Rounds: 1}
	apply := func(status string) MilestoneUpdate {
		applyTaskDocument(record, []byte(`{"plan":[{"id":"a","status":"`+status+`","started_at":"2001-01-01T00:00:00Z"}]}`))
		return record.Plan[0]
	}
	if item := apply("pending"); item.StartedAt != nil || item.FinishedAt != nil {
		t.Fatalf("没开始的不该有时间：%+v", item)
	}
	first := apply("in_progress")
	if first.StartedAt == nil || first.StartedAt.Year() == 2001 || first.FinishedAt != nil {
		t.Fatalf("开始时记 Milo 的时间：%+v", first)
	}
	if item := apply("completed"); item.FinishedAt == nil || !item.StartedAt.Equal(*first.StartedAt) {
		t.Fatalf("做完时记停下的时间：%+v", item)
	}
	// 返工：重新开始计，停下的时间清掉。
	if item := apply("in_progress"); item.FinishedAt != nil || item.StartedAt.Before(*first.StartedAt) {
		t.Fatalf("返工要重新计：%+v", item)
	}
}

// 保存时先退回磁盘旧文档再读最新的：时间和轮次不能因此被改写。
func TestSavingKeepsItemRecords(t *testing.T) {
	store := NewStore(t.TempDir())
	record, err := store.CreateTaskInWorkspace("番茄钟", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.PrepareTaskFiles(record); err != nil {
		t.Fatal(err)
	}
	step := func(round int, plan string) {
		t.Helper()
		record.Rounds = round
		time.Sleep(5 * time.Millisecond)
		if err := store.EditTaskDocument(record, func(fields map[string]json.RawMessage) error { fields["plan"] = json.RawMessage(plan); return nil }); err != nil {
			t.Fatal(err)
		}
		if err := store.SaveTask(record); err != nil {
			t.Fatal(err)
		}
	}
	step(1, `[{"id":"a","event":"e","status":"in_progress"}]`)
	step(1, `[{"id":"a","event":"e","event_note":"能用了","status":"completed"}]`)
	step(2, `[{"id":"a","event":"e","status":"completed"},{"id":"b","event":"e","event_note":"说明也好了","status":"completed"}]`)
	a := record.Plan[0]
	if a.ActiveRound() != 1 || a.StartedAt == nil || a.FinishedAt == nil || !a.FinishedAt.After(*a.StartedAt) {
		t.Fatalf("a 没再动过：%d %v %v", a.ActiveRound(), a.StartedAt, a.FinishedAt)
	}
}
