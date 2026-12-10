package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/milo-dev/milo/internal/runner"
)

// task_progress_tool.go 处理 Agent 的 UpdateProgress 调用：在工作区 task.json 里改一项的状态、子步骤和交付说明。
// 只改这几个字段，其余内容原样保留；写完后由运行中的轮询（每 100ms）采纳并推给界面，和 Agent 自己写文件走同一条路。

type progressUpdate struct {
	ID         string  `json:"id"`
	Status     string  `json:"status"`
	StepsDone  *int    `json:"steps_done"`
	StepsTotal *int    `json:"steps_total"`
	Delivered  *string `json:"delivered"`
	// 下面几项用来新建清单项：id 不在清单里、又给了 name 时就建一项，不用先读写 task.json。
	Name       string   `json:"name"`
	Outcome    string   `json:"outcome"`
	Acceptance TextList `json:"acceptance"`
	DependsOn  []string `json:"depends_on"`
	Origin     string   `json:"origin"`
	// Event、EventNote、Events 说明清单项属于哪件事，见 task_item_events.go。
	Event     string       `json:"event"`
	EventNote string       `json:"event_note"`
	Events    []itemEvents `json:"events"`
	// Checked 是一句「按验收试了什么、结果怎样」；Limits、Decided 写进这一项的结果。证据的命令和截图由 Milo 自己补（见 task_sidecar.go）。
	Checked *string `json:"checked"`
	Limits  *string `json:"limits"`
	Decided *string `json:"decided"`
}

var progressStatuses = map[string]bool{"pending": true, "in_progress": true, "completed": true, "blocked": true, "not_applicable": true}

// taskProgressHandler 返回这个任务的进度工具处理函数。
func (f *Store) taskProgressHandler(t *Task) runner.ProgressHandler {
	return func(ctx context.Context, arguments json.RawMessage) (string, error) {
		var update progressUpdate
		if err := json.Unmarshal(arguments, &update); err != nil {
			return "", fmt.Errorf("输入不是合法 JSON：%v", err)
		}
		update.ID = strings.TrimSpace(update.ID)
		if update.ID == "" && len(update.Events) == 0 {
			return "", errors.New("缺少 id")
		}
		if update.Status != "" && !progressStatuses[update.Status] {
			return "", fmt.Errorf("status 只能是 pending / in_progress / completed / blocked / not_applicable，收到 %q", update.Status)
		}
		doc, err := f.openTaskDocument(t)
		if err != nil {
			return "", err
		}
		unlock, err := doc.lock(ctx)
		if err != nil {
			return "", err
		}
		defer unlock()
		data, err := doc.read(ctx)
		if err != nil {
			return "", err
		}
		next, summary, err := applyProgressUpdate(data, update)
		if err != nil {
			return "", err
		}
		if err = doc.write(ctx, next); err != nil {
			return "", err
		}
		return summary, nil
	}
}

// applyProgressUpdate 把一次进度更新合并进 task.json 原文，返回新原文和给 Agent 的一句结果。
func applyProgressUpdate(data []byte, update progressUpdate) ([]byte, string, error) {
	fields, err := taskDocumentObject(data)
	if err != nil {
		return nil, "", fmt.Errorf("task.json 现在不是合法 JSON，先修好它：%v", err)
	}
	var plan []map[string]json.RawMessage
	if raw := fields["plan"]; len(raw) > 0 && string(raw) != "null" {
		if err = json.Unmarshal(raw, &plan); err != nil {
			return nil, "", errors.New("task.json 里的清单（plan）格式不对，先修好它再更新进度")
		}
	}
	arranged := ""
	if len(update.Events) > 0 {
		if arranged, err = assignEvents(plan, update.Events); err != nil {
			return nil, "", err
		}
		if update.ID == "" {
			if fields["plan"], err = json.Marshal(plan); err != nil {
				return nil, "", err
			}
			next, err := json.MarshalIndent(fields, "", "  ")
			return next, arranged, err
		}
	}
	index := -1
	ids := make([]string, 0, len(plan))
	for i, item := range plan {
		var id string
		_ = json.Unmarshal(item["id"], &id)
		ids = append(ids, id)
		if id == update.ID {
			index = i
		}
	}
	created := false
	if index < 0 {
		name := strings.TrimSpace(update.Name)
		if name == "" {
			if len(ids) == 0 {
				return nil, "", fmt.Errorf("清单还是空的：新建一项要同时给 name（最好带 acceptance），id 为 %q", update.ID)
			}
			return nil, "", fmt.Errorf("清单里没有 id 为 %q 的项，现有：%s；要新建一项请同时给 name", update.ID, strings.Join(ids, "、"))
		}
		origin := update.Origin
		if origin != "agent" {
			origin = "user"
		}
		depends := update.DependsOn
		if depends == nil {
			depends = []string{}
		}
		fresh := map[string]any{"id": update.ID, "name": name, "depends_on": depends, "origin": origin, "status": "pending"}
		if outcome := strings.TrimSpace(update.Outcome); outcome != "" {
			fresh["outcome"] = outcome
		}
		if len(update.Acceptance) > 0 {
			fresh["acceptance"] = []string(update.Acceptance)
		}
		raw, _ := json.Marshal(fresh)
		item := map[string]json.RawMessage{}
		_ = json.Unmarshal(raw, &item)
		plan = append(plan, item)
		index, created = len(plan)-1, true
	}
	item := plan[index]
	set := func(key string, value any) {
		raw, _ := json.Marshal(value)
		item[key] = raw
	}
	if !created {
		// 已有的项：给了这几样就改写，方便按用户新的意思调整还没做完的项。
		if name := strings.TrimSpace(update.Name); name != "" {
			set("name", name)
		}
		if outcome := strings.TrimSpace(update.Outcome); outcome != "" {
			set("outcome", outcome)
		}
		if len(update.Acceptance) > 0 {
			set("acceptance", []string(update.Acceptance))
		}
		if update.DependsOn != nil {
			set("depends_on", update.DependsOn)
		}
	}
	known := eventNames(plan)
	opened := ""
	if event := strings.TrimSpace(update.Event); event != "" {
		if !slices.Contains(known, event) {
			opened = event
		}
		setEntryString(item, "event", event)
	} else if entryEvent(item) == "" && created {
		// 没说属于哪件：接着最近那件；一件都没有就用这一项的名字起头。
		if event = latestEvent(plan, index); event == "" {
			event = strings.TrimSpace(update.Name)
		}
		setEntryString(item, "event", event)
	}
	if note := strings.TrimSpace(update.EventNote); note != "" && entryEvent(item) != "" {
		setEventNote(plan, index, note)
	}
	if update.Status != "" {
		set("status", update.Status)
	}
	if update.StepsDone != nil || update.StepsTotal != nil {
		var steps struct {
			Total int `json:"total"`
			Done  int `json:"done"`
		}
		_ = json.Unmarshal(item["steps"], &steps)
		if update.StepsTotal != nil {
			steps.Total = *update.StepsTotal
		}
		if update.StepsDone != nil {
			steps.Done = *update.StepsDone
		}
		if steps.Total < 1 {
			return nil, "", errors.New("写子步骤时要给 steps_total（至少 1）")
		}
		if steps.Done < 0 {
			steps.Done = 0
		}
		if steps.Done > steps.Total {
			steps.Done = steps.Total
		}
		set("steps", steps)
	}
	if update.Status == "completed" {
		// 完成时子步骤收满，进度图不会停在 2/3。
		var steps struct {
			Total int `json:"total"`
			Done  int `json:"done"`
		}
		if json.Unmarshal(item["steps"], &steps) == nil && steps.Total > 0 && steps.Done < steps.Total {
			steps.Done = steps.Total
			set("steps", steps)
		}
	}
	notes := map[string]*string{"delivered": update.Delivered, "checked": update.Checked, "limits": update.Limits, "decided": update.Decided}
	var result map[string]json.RawMessage
	for key, value := range notes {
		if value == nil || strings.TrimSpace(*value) == "" {
			continue
		}
		if result == nil {
			_ = json.Unmarshal(item["result"], &result)
			if result == nil {
				result = map[string]json.RawMessage{}
			}
		}
		raw, _ := json.Marshal(strings.TrimSpace(*value))
		result[key] = raw
	}
	if result != nil {
		set("result", result)
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return nil, "", err
	}
	fields["plan"] = raw
	next, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return nil, "", err
	}
	var status string
	_ = json.Unmarshal(item["status"], &status)
	summary := fmt.Sprintf("已更新「%s」：%s。界面上马上可见。", update.ID, status)
	if created {
		summary = fmt.Sprintf("已新建清单项「%s」：%s。界面上马上可见。", update.ID, status)
	}
	if opened != "" && len(known) > 0 {
		summary += fmt.Sprintf("新开了一件事「%s」，已有：%s；如果其实是接着其中一件，用原来的名字再报一次 event。", opened, strings.Join(known, "、"))
	}
	return next, summary + arranged, nil
}
