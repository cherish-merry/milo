package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
		if update.ID == "" {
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
	if err = json.Unmarshal(fields["plan"], &plan); err != nil {
		return nil, "", errors.New("task.json 里还没有清单（plan），先写好清单再更新进度")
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
	if index < 0 {
		return nil, "", fmt.Errorf("清单里没有 id 为 %q 的项，现有：%s", update.ID, strings.Join(ids, "、"))
	}
	item := plan[index]
	set := func(key string, value any) {
		raw, _ := json.Marshal(value)
		item[key] = raw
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
	if update.Delivered != nil && strings.TrimSpace(*update.Delivered) != "" {
		result := map[string]json.RawMessage{}
		_ = json.Unmarshal(item["result"], &result)
		if result == nil {
			result = map[string]json.RawMessage{}
		}
		raw, _ := json.Marshal(strings.TrimSpace(*update.Delivered))
		result["delivered"] = raw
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
	return next, fmt.Sprintf("已更新「%s」：%s。界面上马上可见。", update.ID, status), nil
}
