package task

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestApplyProgressUpdate(t *testing.T) {
	doc := []byte(`{"task_id":"t","goal":"g","plan":[{"id":"a","name":"A","status":"pending","result":{"decided":"x"}},{"id":"b","name":"B","status":"pending","steps":{"total":3,"done":1}}],"outputs":[{"id":"o"}]}`)
	two := 2
	next, _, err := applyProgressUpdate(doc, progressUpdate{ID: "a", Status: "in_progress", StepsDone: &two, StepsTotal: new(int)})
	if err == nil || !strings.Contains(err.Error(), "steps_total") {
		t.Fatalf("zero total must be rejected: %v", err)
	}
	total := 4
	next, summary, err := applyProgressUpdate(doc, progressUpdate{ID: "a", Status: "in_progress", StepsDone: &two, StepsTotal: &total})
	if err != nil || !strings.Contains(summary, "in_progress") {
		t.Fatal(err, summary)
	}
	delivered := "交付了报告"
	next, _, err = applyProgressUpdate(next, progressUpdate{ID: "b", Status: "completed", Delivered: &delivered})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Plan []struct {
			ID, Status string
			Steps      struct{ Total, Done int }
			Result     map[string]string
		}
		Outputs []map[string]string
	}
	if err = json.Unmarshal(next, &got); err != nil {
		t.Fatal(err)
	}
	a, b := got.Plan[0], got.Plan[1]
	if a.Status != "in_progress" || a.Steps.Done != 2 || a.Steps.Total != 4 || a.Result["decided"] != "x" {
		t.Fatalf("a = %+v", a)
	}
	if b.Status != "completed" || b.Steps.Done != 3 || b.Result["delivered"] != delivered {
		t.Fatalf("completing fills steps and keeps delivered: %+v", b)
	}
	if len(got.Outputs) != 1 {
		t.Fatalf("other fields must be kept: %s", next)
	}
	if _, _, err = applyProgressUpdate(next, progressUpdate{ID: "zz", Status: "completed"}); err == nil || !strings.Contains(err.Error(), "a、b") {
		t.Fatalf("unknown id lists existing ids: %v", err)
	}
	if _, _, err = applyProgressUpdate([]byte(`{"plan":`), progressUpdate{ID: "a"}); err == nil {
		t.Fatal("broken JSON must be reported")
	}
}
