package server

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// startSuggestedTask 按 Agent 的建议把新目标放进新任务：沿用原任务的工作目录、运行器、模型和权限，
// 不继承参考 Flow 与对话，原任务清除建议。
func (s *Service) startSuggestedTask(w http.ResponseWriter, r *http.Request, t *task.Task) {
	if t.NewTask == nil {
		writeError(w, http.StatusConflict, errors.New("这个任务没有待处理的新任务建议"))
		return
	}
	goal := t.NewTask.Goal
	created, err := s.Store.CreateTaskInWorkspace(goal, t.EffectiveRuntime(), t.Workspace)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	created.PermissionMode = t.EffectivePermissionMode()
	created.Model = t.Model
	if err = s.Store.SaveTask(created); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err = s.Store.DismissNewTask(t); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err = s.Store.SaveTask(t); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err = s.startTask(r, created.ID, goal, nil); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	created, err = s.Store.LoadTask(created.ID)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task": task.TaskProjection(created), "active": s.taskActive(created.ID)})
}

// draftTaskFlow 处理「沉淀为 Flow」：把「沉淀为 Flow」Prompt 作为系统说明发进当前会话，由 Agent 结合本次
// 对话从下次使用者的角度起草 Flow；草稿在每轮结束时由运行时校验并存成 Flow（见 task.CollectFlowDraft）。
func (s *Service) draftTaskFlow(w http.ResponseWriter, r *http.Request, id string, update bool) {
	if s.taskActive(id) {
		writeError(w, http.StatusConflict, errors.New("任务正在执行，等这一轮结束后再沉淀为 Flow"))
		return
	}
	title := "沉淀为 Flow"
	if runner.ResolveLocale(r.Header.Get("Accept-Language")) == "en" {
		title = "Save as Flow"
	}
	event := &task.AutonomousEvent{Kind: "user", Origin: &task.EventOrigin{Kind: "system", Title: title}}
	err := s.startTaskRun(r, id, event, func(t *task.Task) error {
		text, err := s.Store.RequestFlowDraft(t, update, s.runtimePrompts())
		event.Text = text
		return err
	})
	if err != nil {
		status := startErrorStatus(err)
		if errors.Is(err, task.ErrNoPlanToDraft) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	s.writeTaskSnapshot(w, id, nil)
}

// saveTaskAsFlow 不经 Agent，直接把任务的成果计划转成环节：Agent 不可用时的兜底，模板由用户在编辑器里继续修改。
func (s *Service) saveTaskAsFlow(w http.ResponseWriter, t *task.Task) {
	if len(t.Plan) == 0 {
		writeError(w, http.StatusConflict, errors.New("任务还没有成果计划，无法沉淀为 Flow"))
		return
	}
	name := ""
	for _, node := range t.Plan {
		if value := strings.TrimSpace(node.Workflow); value != "" {
			name = value
		}
	}
	if name == "" {
		name = firstLine(t.Name)
	}
	if name == "" {
		name = firstLine(t.Goal)
	}
	name = truncateRunes(name, 40)
	goal := truncateRunes(firstLine(t.Goal), 200)
	spec := flow.FlowSpec{APIVersion: flow.APIVersion, Revision: 1, Name: name, Summary: goal, Objective: goal}
	// 每个成果沉淀为一个节点：名称、节点文档（目标 / 交付物 / 完成标准）和先后关系。
	delivered := map[string][]string{}
	for _, output := range task.TaskProjection(t).Outputs {
		if output.Status != "invalid" && output.NodeID != "" && strings.TrimSpace(output.Title) != "" {
			delivered[output.NodeID] = append(delivered[output.NodeID], strings.TrimSpace(output.Title))
		}
	}
	ids := map[string]bool{}
	for _, node := range t.Plan {
		ids[node.ID] = true
	}
	for _, node := range t.Plan {
		title := truncateRunes(strings.TrimSpace(node.Name), 80)
		objective := strings.TrimSpace(node.Outcome)
		if objective == "" {
			objective = title
		}
		var after []string
		for _, dep := range node.DependsOn {
			if ids[dep] {
				after = append(after, dep)
			}
		}
		// 成果的验收标准就是这个环节下次的完成标准。
		var criteria []string
		for _, item := range node.Acceptance {
			if item = strings.TrimSpace(item); item != "" {
				criteria = append(criteria, "- "+item)
			}
		}
		var outputs []string
		for _, item := range delivered[node.ID] {
			outputs = append(outputs, "- "+item)
		}
		doc := nodeDocument(objective, strings.Join(outputs, "\n"), strings.Join(criteria, "\n"))
		spec.Steps = append(spec.Steps, flow.Step{ID: node.ID, Title: title, Objective: doc, DependsOn: after})
	}
	// 交付检查也沉淀为节点，排在所有成果之后，保留执行方和审批设置。
	if len(t.Checks) > 0 {
		depended := map[string]bool{}
		for _, step := range spec.Steps {
			for _, dep := range step.DependsOn {
				depended[dep] = true
			}
		}
		var leaves []string
		for _, step := range spec.Steps {
			if !depended[step.ID] {
				leaves = append(leaves, step.ID)
			}
		}
		for _, check := range t.Checks {
			id := check.ID
			if ids[id] || !validFlowStepID(id) {
				id = "check-" + strconv.Itoa(len(spec.Steps)+1)
			}
			ids[id] = true
			doc := nodeDocument("交付前完成检查："+strings.TrimSpace(check.Title), "", strings.TrimSpace(check.Criteria))
			owner := ""
			if check.Owner == task.CheckOwnerUser {
				owner = flow.StepOwnerUser
			}
			spec.Steps = append(spec.Steps, flow.Step{ID: id, Title: truncateRunes(strings.TrimSpace(check.Title), 80), Objective: doc, Owner: owner, RequiresHumanApproval: owner == "" && check.RequiresApproval, DependsOn: leaves})
		}
	}
	// 用到的技能写进使用说明的“依赖”小节：只是声明，不和技能强绑定。
	titles := map[string]string{}
	for _, step := range spec.Steps {
		titles[step.ID] = step.Title
	}
	if skills := usedSkills(t, ids); len(skills) > 0 {
		lines := []string{"## 依赖", "", "以下技能在沉淀这个 Flow 的任务里用到过，供参考，不是必需："}
		for _, skill := range skills {
			line := "- 技能：`" + skill.ID + "`"
			var used []string
			for _, id := range skill.RequiredBy {
				used = append(used, titles[id])
			}
			if len(used) > 0 {
				line += "，用于" + strings.Join(used, "、")
			}
			lines = append(lines, line)
		}
		spec.Readme = strings.Join(lines, "\n")
	}
	s.saveReceivedFlow(w, spec, name)
}

// nodeDocument 按节点文档模板拼出 Markdown：目标必有，交付物和完成标准有内容才写。
func nodeDocument(goal, deliverables, criteria string) string {
	sections := []string{"## 目标\n\n" + strings.TrimSpace(goal)}
	if deliverables = strings.TrimSpace(deliverables); deliverables != "" {
		sections = append(sections, "## 交付物\n\n"+deliverables)
	}
	if criteria = strings.TrimSpace(criteria); criteria != "" {
		sections = append(sections, "## 完成标准\n\n"+criteria)
	}
	return strings.Join(sections, "\n\n")
}

func validFlowStepID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\\x00") && strings.TrimSpace(id) == id
}

var launchedSkill = regexp.MustCompile(`Launching skill: ([^\s]+)`)
var skillName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// usedSkills 从任务记录里找出实际调用过的技能：调用发生在某个成果的调度轮次里时，
// required_by 写那个成果对应的环节；对话轮里用到的技能只记为整个 Flow 的依赖。
func usedSkills(t *task.Task, steps map[string]bool) []flow.FlowSkillDependency {
	var order []string
	requiredBy := map[string][]string{}
	seen := map[string]map[string]bool{}
	node := ""
	for _, event := range t.Events {
		switch event.Kind {
		case "step":
			node = event.NodeID
		case "user", "scheduled":
			node = ""
		}
		if event.Progress == nil || event.Progress.Tool != "Skill" || event.Progress.IsError {
			continue
		}
		match := launchedSkill.FindStringSubmatch(event.Progress.Detail)
		if match == nil {
			continue
		}
		name := match[1]
		if i := strings.LastIndex(name, ":"); i >= 0 {
			name = name[i+1:]
		}
		if !skillName.MatchString(name) {
			continue
		}
		if seen[name] == nil {
			seen[name] = map[string]bool{}
			order = append(order, name)
		}
		if steps[node] && !seen[name][node] {
			seen[name][node] = true
			requiredBy[name] = append(requiredBy[name], node)
		}
	}
	var skills []flow.FlowSkillDependency
	for _, name := range order {
		skills = append(skills, flow.FlowSkillDependency{ID: name, RequiredBy: requiredBy[name]})
	}
	return skills
}

func firstLine(value string) string {
	return strings.TrimSpace(strings.SplitN(strings.TrimSpace(value), "\n", 2)[0])
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}
