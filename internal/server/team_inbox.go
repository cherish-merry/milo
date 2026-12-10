package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// 群聊是收件箱：所有要用户做的事（成员的提问和授权、任务停了、任务做好了等验收）都在群聊输入框的标签页里，
// 按等的时间排；答案和决定直接送到那个任务或成员，不经群聊的群主。
// 任务做好了、停了不唤醒群主：群聊里记一行灰字，群主下一次开口前 Milo 把这期间的变化作为事实给它。

// inboxItem 是等用户做的一件事。
type inboxItem struct {
	// Kind：question 提问、permission 授权、stopped 任务停了、review 做好了等验收。
	Kind string `json:"kind"`
	// 谁在等（成员，或任务里的群主）；review 没有人，是任务本身。
	Role  string `json:"role,omitempty"`
	Name  string `json:"name,omitempty"`
	Glyph string `json:"glyph,omitempty"`
	Color string `json:"color,omitempty"`
	// TaskID 是回答或操作要发给的任务：成员的子任务，或群下任务本身。
	TaskID     string `json:"task_id"`
	ParentID   string `json:"parent_id"`
	ParentName string `json:"parent_name"`
	Node       string `json:"node,omitempty"`
	// Since 是从什么时候开始等的，标签页按它排序、显示等了多久。
	Since time.Time `json:"since"`
	// Revision 是做好了那一刻的清单版本：界面用它记“看过了”，不用 Since（父任务再说一句话 Since 就变，@你 会复活）。
	Revision   string             `json:"revision,omitempty"`
	Question   *pendingQuestion   `json:"question,omitempty"`
	Permission *pendingPermission `json:"permission,omitempty"`
	// Via 是 "owner" 时这个问题正在群主手上（见 team_owner_asks.go），界面不显示成员原话；群主漏答两次才交给用户。
	Via string `json:"via,omitempty"`
	// Reason 是停下的原因（stopped）。
	// 做好了（review）：Limits 是各项“没覆盖什么”、Decided 是“替你定了什么”（群聊卡片展开时挂在对应那一项下面，让用户当场确认），
	// Delivered 是各项“交付了什么”，Results 是登记的产出、Artifacts 是它们归档的文件；Summary 是左栏、任务卡用的一句。群主那段话的全文在任务页。
	Reason    string              `json:"reason,omitempty"`
	Summary   string              `json:"summary,omitempty"`
	Delivered []reviewLine        `json:"delivered,omitempty"`
	Limits    []reviewLine        `json:"limits,omitempty"`
	Decided   []reviewLine        `json:"decided,omitempty"`
	Results   []task.TaskOutput   `json:"results,omitempty"`
	Artifacts []task.TaskArtifact `json:"artifacts,omitempty"`
}

// reviewLine 是交代里的一句；清单不止一项时带项名。
type reviewLine struct {
	Node string `json:"node,omitempty"`
	Text string `json:"text"`
}

// speaker 是对话里一个说话的身份：群主或成员。
type speaker struct {
	Role, Name, Glyph, Color string
}

func (s *Service) ownerSpeaker(g *team.Group) speaker {
	if g.OwnerRole != "" {
		if role, err := s.team().LoadRole(g.OwnerRole); err == nil {
			return speaker{Role: role.ID, Name: role.Name, Glyph: role.Avatar.Glyph, Color: role.Avatar.Color}
		}
	}
	return speaker{Name: "主助手", Glyph: "主", Color: "c1"}
}

// groupTaskSummaries 是一个群下挂着的任务（不含群聊和成员子任务）的摘要。
func (s *Service) groupTaskSummaries(groupID string) []*task.Task {
	var tasks []*task.Task
	all, err := s.Store.ListTaskSummaries()
	if err != nil {
		return nil
	}
	for i := range all {
		if item := &all[i]; item.GroupID == groupID && !item.ChatOnly() && item.Parent == nil && !item.Archived {
			tasks = append(tasks, item)
		}
	}
	return tasks
}

// taskAccepted 判断群下任务此刻这一版清单用户已经验收通过。
func taskAccepted(t *task.Task) bool {
	return t.Accepted != "" && t.Accepted == task.TaskPlanRevision(t)
}

// inbox 收集等用户做的事：群下任务的快照带它自己成员的；群聊的快照带群下所有任务的，包括任务里群主的提问、
// 任务停了、做好了等验收。按开始等的时间排，等得最久的在前。
func (s *Service) inbox(t *task.Task) []inboxItem {
	items := []inboxItem{}
	if t.Parent != nil || t.GroupID == "" {
		return items
	}
	g, err := s.team().LoadGroup(t.GroupID)
	if err != nil {
		return items
	}
	parents := []*task.Task{t}
	if t.ChatOnly() {
		parents = s.groupTaskSummaries(t.GroupID)
	}
	owner := s.ownerSpeaker(g)
	for _, parent := range parents {
		items = append(items, s.taskInbox(parent, owner, t.ChatOnly())...)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Since.Before(items[j].Since) })
	return items
}

func (s *Service) taskInbox(parent *task.Task, owner speaker, forChat bool) []inboxItem {
	var items []inboxItem
	nodes := map[string]string{}
	for _, node := range parent.Plan {
		nodes[node.ID] = nodeTitle(node)
	}
	asks := func(base inboxItem, taskID string, member bool) {
		for _, question := range s.questionList(taskID) {
			if question.Stale {
				continue
			}
			item := base
			copied := question
			item.Kind, item.Question, item.Since = "question", &copied, question.CreatedAt
			if member && s.ownerHolds(taskID, parent.ID) {
				item.Via = "owner"
			}
			items = append(items, item)
		}
		if s.permissions != nil {
			for _, permission := range s.permissions.list(taskID) {
				item := base
				copied := permission
				item.Kind, item.Permission, item.Since = "permission", &copied, permission.CreatedAt
				items = append(items, item)
			}
		}
	}
	for nodeID, record := range s.readDelegations(parent.ID) {
		if record.TaskID == "" || record.State == "finished" && record.Reported {
			continue
		}
		asks(inboxItem{Role: record.Role, Name: record.Name, Glyph: record.Glyph, Color: record.Color, TaskID: record.TaskID, ParentID: parent.ID, ParentName: taskTitle(parent), Node: nodes[nodeID]}, record.TaskID, true)
	}
	if !forChat {
		return items
	}
	// 任务里群主自己的提问和授权：任务页上它们是普通标签页，群聊里以群主的身份出现。
	asks(inboxItem{Role: owner.Role, Name: owner.Name, Glyph: owner.Glyph, Color: owner.Color, TaskID: parent.ID, ParentID: parent.ID, ParentName: taskTitle(parent)}, parent.ID, false)
	if s.taskActive(parent.ID) {
		return items
	}
	base := inboxItem{TaskID: parent.ID, ParentID: parent.ID, ParentName: taskTitle(parent), Since: parent.UpdatedAt}
	switch {
	case parent.Status == "failed" || parent.Status == "interrupted":
		item := base
		item.Kind = "stopped"
		if last := lastEvent(parent); last != nil {
			item.Reason, item.Since = clipRunes(strings.TrimSpace(last.Text), 160), last.Time
		}
		items = append(items, item)
	case parent.PlanState() == task.PlanBlocked && !hasOwnAsk(items, parent.ID):
		// 群主停在要用户决定的一项上（gate）：群聊里也要能看到；回答在任务页，这里给入口。
		item := base
		item.Kind, item.Role, item.Name, item.Glyph, item.Color = "stopped", owner.Role, owner.Name, owner.Glyph, owner.Color
		for _, node := range parent.WaitingNodes() {
			if node.Status == task.NodeBlocked {
				item.Node = nodeTitle(node)
				item.Reason = needsYou(node)
				break
			}
		}
		items = append(items, item)
	case parent.PlanState() == task.PlanDone && !taskAccepted(parent):
		item := base
		item.Kind = "review"
		item.Revision = task.TaskPlanRevision(parent)
		if last := lastEvent(parent); last != nil && last.Kind == "proposal" {
			item.Since = last.Time
		}
		reviewDetail(parent, &item)
		items = append(items, item)
	}
	return items
}

// reviewDetail 把验收要看的东西放进验收项：每项交代里“交付了什么”和“没覆盖什么”、登记的产出和它们归档的文件。
// Summary 取第一句交付，给左栏和任务卡。
func reviewDetail(parent *task.Task, item *inboxItem) {
	projected := task.TaskProjection(parent)
	item.Results = projected.Outputs
	wanted := map[string]bool{}
	for _, output := range projected.Outputs {
		wanted[output.ArtifactID] = true
		for _, version := range output.Versions {
			wanted[version.ArtifactID] = true
		}
	}
	for _, artifact := range projected.Artifacts {
		if wanted[artifact.ID] {
			item.Artifacts = append(item.Artifacts, artifact)
		}
	}
	many := len(projected.Plan) > 1
	for _, node := range projected.Plan {
		if len(node.Result) == 0 || !task.NodeFinished(node.Status) {
			continue
		}
		result := task.ParseNodeResult(node.Result)
		line := reviewLine{}
		if many {
			line.Node = nodeTitle(node)
		}
		if result.Delivered != "" {
			line.Text = result.Delivered
			item.Delivered = append(item.Delivered, line)
		}
		if result.Limits != "" {
			line.Text = result.Limits
			item.Limits = append(item.Limits, line)
		}
		if result.Decided != "" {
			line.Text = result.Decided
			item.Decided = append(item.Decided, line)
		}
	}
	if len(item.Delivered) > 0 {
		item.Summary = clipRunes(item.Delivered[0].Text, 80)
	}
}

func hasOwnAsk(items []inboxItem, taskID string) bool {
	for _, item := range items {
		if item.TaskID == taskID && (item.Kind == "question" || item.Kind == "permission") {
			return true
		}
	}
	return false
}

// lastEvent 是摘要里带正文的最后一条记录（摘要只保留这一条）。
func lastEvent(t *task.Task) *task.AutonomousEvent {
	for i := len(t.Events) - 1; i >= 0; i-- {
		if strings.TrimSpace(t.Events[i].Text) != "" {
			return &t.Events[i]
		}
	}
	return nil
}

// needsYou 读一项结果里写给用户的那句（result.needs_you）。
func needsYou(node task.MilestoneUpdate) string {
	var result struct {
		NeedsYou string `json:"needs_you"`
	}
	if len(node.Result) > 0 {
		_ = json.Unmarshal(node.Result, &result)
	}
	return strings.TrimSpace(result.NeedsYou)
}

// ---- 成员在任务里的状态（任务列表带着，左栏、任务板、成员列表共用） ----

// memberState 是一个群下任务里派出去的一项此刻的样子：谁、到第几步、在做哪一步。
type memberState struct {
	Role   string             `json:"role"`
	Name   string             `json:"name"`
	Glyph  string             `json:"glyph,omitempty"`
	Color  string             `json:"color,omitempty"`
	TaskID string             `json:"task_id"`
	Node   string             `json:"node"`
	State  string             `json:"state"`
	Steps  *task.StepProgress `json:"steps,omitempty"`
	Step   string             `json:"step,omitempty"`
	Reason string             `json:"reason,omitempty"`
}

// memberStates 按派活记录和子任务摘要算每个成员的状态；byID 是本次列表里所有任务的摘要，不再逐个读盘。
func (s *Service) memberStates(parent *task.Task, byID map[string]*task.Task) []memberState {
	nodes := map[string]string{}
	for _, node := range parent.Plan {
		nodes[node.ID] = nodeTitle(node)
	}
	var states []memberState
	for nodeID, record := range s.readDelegations(parent.ID) {
		state := memberState{Role: record.Role, Name: record.Name, Glyph: record.Glyph, Color: record.Color, TaskID: record.TaskID, Node: nodes[nodeID], State: record.State, Reason: record.Reason}
		// 子任务被同一成员的下一件活复用后，旧项不再跟着它的状态走。
		if child := byID[record.TaskID]; child != nil && (child.Parent == nil || child.Parent.NodeID == nodeID) {
			state.State = s.childState(child, record)
			state.Steps = planSteps(child.Plan)
			for _, node := range child.Plan {
				if node.Status == task.NodeInProgress {
					state.Step = nodeTitle(node)
					break
				}
			}
		}
		moved := byID[record.TaskID] != nil && byID[record.TaskID].Parent != nil && byID[record.TaskID].Parent.NodeID != nodeID
		for _, node := range parent.Plan {
			if node.ID == nodeID && task.NodeFinished(node.Status) && (moved || !s.taskActive(record.TaskID)) {
				state.State = "finished"
			}
		}
		states = append(states, state)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].Node < states[j].Node })
	return states
}

// ---- 群聊里的灰字 ----

// noteGroupChat 往群聊里记一行不唤醒群主的灰字（任务做好了、停了、用户对任务说的话）。
// 群主正在说话时这一轮的记录由它持有，先攒着，这一轮结束时写进去。
func (s *Service) noteGroupChat(chatID string, event task.AutonomousEvent) {
	for attempt := 0; attempt < 30; attempt++ {
		s.mu.Lock()
		if s.active["task:"+chatID] && !s.closing[chatID] {
			if s.notes == nil {
				s.notes = map[string][]task.AutonomousEvent{}
			}
			s.notes[chatID] = append(s.notes[chatID], event)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		unlock, err := storage.LockRecord(s.Store.Root, "tasks", chatID, true)
		if err == nil {
			if t, loadErr := s.Store.LoadTask(chatID); loadErr == nil {
				_ = s.Store.TaskEvent(t, event)
			}
			unlock()
			s.publishTask(chatID)
			return
		}
		if !errors.Is(err, storage.ErrBusy) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (s *Service) takeNotes(id string) []task.AutonomousEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	notes := s.notes[id]
	delete(s.notes, id)
	return notes
}

// noteGroupTask 在群下任务一轮结束时记它的状态：清单全部做完写“做好了 · 结果 N · 等你验收”，
// 出错停下写“停了：原因”，停在要用户决定的一项上写“停在「X」：……”。同一条不重复记。
func (s *Service) noteGroupTask(t *task.Task) func() {
	var text, key string
	switch {
	case t.PlanState() == task.PlanDone:
		key = "done:" + task.TaskPlanRevision(t)
		text = "做好了"
		if n := len(task.TaskProjection(t).Outputs); n > 0 {
			text += fmt.Sprintf(" · 结果 %d", n)
		}
	case t.Status == "failed" || t.Status == "interrupted":
		key = fmt.Sprintf("stopped:%d", len(t.Events))
		text = "停了"
		if last := lastEvent(t); last != nil && (last.Kind == "failed" || last.Kind == "interrupted") {
			text += "：" + clipRunes(strings.TrimSpace(runner.SafeToolEvidence(last.Text)), 120)
		}
	case t.PlanState() == task.PlanBlocked:
		key = fmt.Sprintf("blocked:%d", len(t.Events))
		for _, node := range t.WaitingNodes() {
			if node.Status == task.NodeBlocked {
				text = "停在「" + nodeTitle(node) + "」"
				if ask := needsYou(node); ask != "" {
					text += "：" + clipRunes(ask, 120)
				}
				break
			}
		}
	}
	if text == "" || t.GroupReported == key {
		return nil
	}
	t.GroupReported = key
	if err := s.Store.SaveTask(t); err != nil {
		return nil
	}
	g, err := s.team().LoadGroup(t.GroupID)
	if err != nil || g.ChatTask == "" {
		return nil
	}
	event := task.AutonomousEvent{Kind: "group_note", Text: text, Origin: &task.EventOrigin{Kind: "task", ID: t.ID, Title: taskTitle(t), Topic: t.ID}}
	chatID := g.ChatTask
	return func() { s.noteGroupChat(chatID, event) }
}

// groupOf 是一个任务所在的群：成员的子任务记在父信息里。
func groupOf(t *task.Task) string {
	if t.Parent != nil && t.Parent.GroupID != "" {
		return t.Parent.GroupID
	}
	return t.GroupID
}

// noteTopic 往群聊里记一条挂在某个任务话题下的记录：成员接了 / 做完了哪一项、用户的回答和授权、验收通过。
func (s *Service) noteTopic(groupID string, event task.AutonomousEvent) {
	if groupID == "" {
		return
	}
	g, err := s.team().LoadGroup(groupID)
	if err != nil || g.ChatTask == "" {
		return
	}
	s.noteGroupChat(g.ChatTask, event)
}

// noteGroupAnswer 用户回答了成员的提问或授权：记进群聊里那个任务的话题（以成员为去向），群主下次开口前也能看到。
func (s *Service) noteGroupAnswer(t *task.Task, text string) {
	if groupOf(t) == "" || t.ChatOnly() || strings.TrimSpace(text) == "" {
		return
	}
	origin := &task.EventOrigin{Kind: "task", ID: t.ID, Title: taskTitle(t), Topic: t.ID}
	if t.Parent != nil {
		origin = &task.EventOrigin{Kind: "member", ID: t.Parent.Role, Title: t.Parent.Role, Topic: t.Parent.TaskID}
		if role, err := s.team().LoadRole(t.Parent.Role); err == nil {
			origin.Title = role.Name
		}
	}
	go s.noteTopic(groupOf(t), task.AutonomousEvent{Kind: "relay", Text: text, Origin: origin})
}

// answerRecord 把一次提问和回答记成「问题：…」「你的回答：…」，每题两行（用户 11-30：原先「问题」跳过了这个问题挤在一句里不好读）。
// 多选用顿号连；跳过写「已跳过」。
func answerRecord(items []runner.QuestionItem, answers map[string][]string, skipped bool) string {
	reply := func(values []string) string {
		if skipped {
			return "已跳过"
		}
		if text := strings.TrimSpace(strings.Join(values, "、")); text != "" {
			return text
		}
		return "（没有填）"
	}
	if len(items) == 0 {
		var all []string
		for _, values := range answers {
			all = append(all, values...)
		}
		return "你的回答：" + reply(all)
	}
	lines := make([]string, 0, len(items)*2)
	for _, item := range items {
		values := answers[item.ID]
		if len(values) == 0 && len(items) == 1 {
			for _, other := range answers {
				values = append(values, other...)
			}
		}
		if question := strings.TrimSpace(item.Question); question != "" {
			lines = append(lines, "问题："+clipRunes(question, 120))
		}
		lines = append(lines, "你的回答："+reply(values))
	}
	return strings.Join(lines, "\n")
}

// ---- 验收与转发 ----

// acceptGroupTask 是用户在群里点「通过」：记下这一版清单已验收，任务从任务板和标签页里消失。
func (s *Service) acceptGroupTask(t *task.Task) error {
	if t.GroupID == "" || t.ChatOnly() || t.Parent != nil {
		return errors.New("只有群下的任务要验收")
	}
	if t.PlanState() != task.PlanDone {
		return errors.New("任务还没做完")
	}
	now := s.Now().UTC()
	t.Accepted, t.AcceptedAt = task.TaskPlanRevision(t), &now
	return nil
}

// relayGroupMessage 是用户在群里对某个任务或成员说话：话直接送进那个任务（群下任务的群主或成员的子任务），
// 不经群聊的群主；群聊里记一条带去向的消息。
func (s *Service) relayGroupMessage(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Target  string `json:"target"`
		Message string `json:"message"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	input.Message = strings.TrimSpace(input.Message)
	if input.Message == "" {
		writeError(w, 400, errors.New("消息是空的"))
		return
	}
	chat, err := s.Store.LoadTask(r.PathValue("id"))
	if err != nil {
		writeLoadError(w, err)
		return
	}
	if !chat.ChatOnly() || chat.GroupID == "" {
		writeError(w, 400, errors.New("只能在群聊里转发"))
		return
	}
	g, err := s.team().LoadGroup(chat.GroupID)
	if err != nil {
		writeError(w, 404, err)
		return
	}
	target, err := s.Store.LoadTask(input.Target)
	if err != nil || target.GroupID != chat.GroupID || target.ChatOnly() {
		// 不是任务就当成员标识（@ 候选里成员给的是角色 id）：成员正在做的子任务送进去；
		// 没在做任务就不报错，群里记一条 @ 它的话，交给群主处理——知道就替它答，要干活就开任务给它。
		role, roleErr := s.team().LoadRole(input.Target)
		if roleErr != nil || !groupHasMember(g, role.ID) {
			writeError(w, 404, errors.New("群里没有这个任务或成员"))
			return
		}
		child := s.memberActiveChild(chat.GroupID, role.ID)
		if child == nil {
			s.noteGroupChat(chat.ID, task.AutonomousEvent{Kind: "relay", Text: input.Message, Origin: &task.EventOrigin{Kind: "member", ID: role.ID, Title: role.Name}})
			note := fmt.Sprintf("【Milo】用户 @%s 说：%s\n%s 现在没有在做任务，这句话由你处理：知道就替它答；要干活就开任务交给它。", role.Name, input.Message, role.Name)
			go s.deliverTeamMessage(chat.ID, note, miloOrigin())
			writeJSON(w, 202, map[string]any{"delivered": true, "target": chat.ID})
			return
		}
		target = child
	}
	// 去向：群下任务记任务，成员的子任务记成员（名字从角色取，界面按角色画头像）。
	origin := &task.EventOrigin{Kind: "task", ID: target.ID, Title: taskTitle(target), Topic: target.ID}
	if target.Parent != nil {
		origin = &task.EventOrigin{Kind: "member", ID: target.Parent.Role, Title: target.Parent.Role, Topic: target.Parent.TaskID}
		if role, err := s.team().LoadRole(target.Parent.Role); err == nil {
			origin.Title = role.Name
		}
		// 成员的子任务已经结束时话送不进它的会话：回到派它的任务，由群主处理。
		if !s.taskActive(target.ID) {
			parent, loadErr := s.Store.LoadTask(target.Parent.TaskID)
			if loadErr != nil {
				writeError(w, 409, errors.New("这个成员已经做完了，没法再对它说"))
				return
			}
			input.Message = fmt.Sprintf("用户对%s（它已经交回「%s」）说：%s", origin.Title, target.Name, input.Message)
			target = parent
		}
	}
	s.noteGroupChat(chat.ID, task.AutonomousEvent{Kind: "relay", Text: input.Message, Origin: origin})
	if origin.Kind == "task" {
		// 对任务说的话先到群聊里的群主：问进度、问结果它按事实答一句（Milo 把回答放回话题），要改、要补才 forward 进任务。
		// 不直接唤醒任务里那个会话——它上下文大、容易顺手干起活来，用户等不到一句回话。
		text := fmt.Sprintf("【话题「%s」】%s", origin.Title, input.Message)
		go s.deliverTeamMessage(chat.ID, text, &task.EventOrigin{Kind: "topic", ID: target.ID, Title: origin.Title, Topic: target.ID})
		writeJSON(w, 202, map[string]any{"delivered": true, "target": chat.ID})
		return
	}
	go s.deliverTeamMessage(target.ID, input.Message, &task.EventOrigin{Kind: "group", ID: chat.ID, Title: g.Name})
	writeJSON(w, 202, map[string]any{"delivered": true, "target": target.ID})
}

// ---- 群主开口前的事实 ----

// teamNote 是群聊的群主每轮开始前看到的事实：上次它说话之后群下任务的变化（做好了、停了、用户验收了、
// 用户对任务或成员说了什么），以及此刻每个任务的状态。不进对话记录。
func (s *Service) teamNote(t *task.Task) string {
	if t.GroupID == "" || !t.ChatOnly() {
		return ""
	}
	tasks := s.groupTaskSummaries(t.GroupID)
	if len(tasks) == 0 {
		return ""
	}
	var since time.Time
	for i := len(t.Events) - 1; i >= 0; i-- {
		if t.Events[i].Kind == "proposal" {
			since = t.Events[i].Time
			break
		}
	}
	var changed []string
	for _, event := range t.Events {
		if !event.Time.After(since) || event.Origin == nil {
			continue
		}
		switch event.Kind {
		case "group_note":
			// 成员接了 / 做完了的灰字群主自己知道（交代直接发给它），不重复。
			if event.Origin.Kind == "member" {
				continue
			}
			changed = append(changed, "「"+event.Origin.Title+"」"+event.Text)
		case "relay":
			who := "任务「" + event.Origin.Title + "」"
			if event.Origin.Kind == "member" {
				who = "成员 " + event.Origin.Title
			}
			changed = append(changed, "用户对"+who+"说："+clipRunes(event.Text, 300))
		}
	}
	for _, item := range tasks {
		if item.AcceptedAt != nil && item.AcceptedAt.After(since) && taskAccepted(item) {
			changed = append(changed, "用户验收通过了「"+taskTitle(item)+"」")
		}
	}
	// 看哪些任务由用户决定：收起（归档）的任务不在 tasks 里（用户 11-21：用收起代替 7 天时效）；
	// 做好了、没人再提的折成一行，只留名字和 id（要转进去时用）；在做的、等用户的、停了的才逐个写。
	var now, done []string
	for _, item := range tasks {
		waiting := s.inbox(item)
		if item.PlanState() == task.PlanDone && len(waiting) <= 1 {
			done = append(done, "「"+taskTitle(item)+"」（id "+shortTaskID(item.ID)+"）")
			continue
		}
		line := s.taskStatusLine(item)
		if line != "" {
			now = append(now, line)
		}
	}
	if len(done) > 0 {
		now = append(now, "做好了的："+strings.Join(done, "、"))
	}
	if len(changed) == 0 && len(now) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("（Milo 给你的事实，用户看不到）\n")
	if len(changed) > 0 {
		b.WriteString("## 群里任务的变化（上次你说话之后）\n- " + strings.Join(changed, "\n- ") + "\n")
	}
	if len(now) > 0 {
		b.WriteString("## 群下任务现在的状态\n- " + strings.Join(now, "\n- ") + "\n")
	}
	b.WriteString("用户问起才说，不主动复述；用户对做好了的有意见会在话题里说。")
	return b.String()
}

// taskStatusLine 一句话写一个群下任务此刻的样子；验收通过的不写。
func (s *Service) taskStatusLine(t *task.Task) string {
	// 带上 id 的前 8 位：群主要把用户的后续意见转进这个任务（forward）时用它指。
	name := "「" + taskTitle(t) + "」（id " + shortTaskID(t.ID) + "）"
	if taskAccepted(t) {
		return ""
	}
	var waiting []string
	for _, item := range s.inbox(t) {
		switch {
		case item.Question != nil && len(item.Question.Questions) > 0 && item.Via != "owner":
			waiting = append(waiting, item.Name+"问用户「"+clipRunes(item.Question.Questions[0].Question, 80)+"」")
		case item.Permission != nil:
			waiting = append(waiting, item.Name+"要用户允许「"+clipRunes(item.Permission.Summary, 80)+"」")
		}
	}
	if len(waiting) > 0 {
		return name + "等用户：" + strings.Join(waiting, "；")
	}
	if t.Status == "failed" || t.Status == "interrupted" {
		line := name + "停了"
		if last := lastEvent(t); last != nil {
			line += "：" + clipRunes(strings.TrimSpace(runner.SafeToolEvidence(last.Text)), 100)
		}
		return line
	}
	var working []string
	for _, member := range s.memberStates(t, s.summariesByID()) {
		if member.State == "running" || member.State == "starting" {
			part := member.Name
			if member.Steps != nil {
				part += fmt.Sprintf(" %d/%d", member.Steps.Done, member.Steps.Total)
			}
			working = append(working, part+"在做「"+member.Node+"」")
		}
	}
	switch {
	case len(working) > 0:
		return name + "在做：" + strings.Join(working, "，")
	case s.taskActive(t.ID):
		return name + "你在任务里做着"
	case t.PlanState() == task.PlanDone:
		return name + "做好了，等用户验收"
	case t.PlanState() == task.PlanBlocked:
		return name + "停在要用户决定的一项上"
	}
	if steps := planSteps(t.Plan); steps != nil {
		return name + fmt.Sprintf("停在 %d/%d，没人在做", steps.Done, steps.Total)
	}
	return name + "还没开始"
}

// groupTaskNote 是任务列表里一个群下任务的那一句补充（左栏、任务板、任务卡用）：谁在问什么、停下的原因、
// 停在哪一项等用户定、做好时的最后一句。没有要说的返回空。
func (s *Service) groupTaskNote(t *task.Task, owner speaker) string {
	for _, item := range s.taskInbox(t, owner, true) {
		switch {
		case item.Question != nil && len(item.Question.Questions) > 0:
			if item.Via == "owner" {
				return item.Name + "在等群主答复"
			}
			return item.Name + "问：" + clipRunes(item.Question.Questions[0].Question, 80)
		case item.Permission != nil:
			return item.Name + "要允许：" + permissionHeadline(item.Permission.Tool, item.Permission.Summary)
		case item.Kind == "stopped" && item.Reason != "":
			return clipRunes(item.Reason, 80)
		case item.Kind == "review" && item.Summary != "":
			return item.Summary
		}
	}
	return ""
}

// summariesByID 把一次列表里的任务按 id 索引，供成员状态查子任务。
func (s *Service) summariesByID() map[string]*task.Task {
	byID := map[string]*task.Task{}
	if all, err := s.Store.ListTaskSummaries(); err == nil {
		for i := range all {
			byID[all[i].ID] = &all[i]
		}
	}
	return byID
}

// ---- 话题的聊天记录 ----

// topicMessage 是群聊话题里的一条消息：群主在任务里说的、你在任务页说的、成员答你的。
// 做好了那条带产出当附件。群里转进去的话（relay）、提问和授权已经在群聊事件和收件箱里，这里不重复；
// 成员交代、派活没成这类 Milo 转的消息和执行过程都不进话题，去任务页看。
type topicMessage struct {
	Key string    `json:"key"`
	At  time.Time `json:"at"`
	// Who：owner 群主、member 成员、you 用户。
	Who       string              `json:"who"`
	Role      string              `json:"role,omitempty"`
	Name      string              `json:"name,omitempty"`
	Glyph     string              `json:"glyph,omitempty"`
	Color     string              `json:"color,omitempty"`
	TaskID    string              `json:"task_id"`
	Text      string              `json:"text"`
	Results   []task.TaskOutput   `json:"results,omitempty"`
	Artifacts []task.TaskArtifact `json:"artifacts,omitempty"`
}

type topicCacheEntry struct {
	key      string
	messages []topicMessage
}

// topics 给群聊的快照：群下每个任务一条消息流，键是任务 id。按父任务和子任务的 updated_at 缓存，群聊每秒轮询也不用反复解析事件日志。
func (s *Service) topics(t *task.Task) map[string][]topicMessage {
	if t.Parent != nil || t.GroupID == "" || !t.ChatOnly() {
		return nil
	}
	g, err := s.team().LoadGroup(t.GroupID)
	if err != nil {
		return nil
	}
	all, err := s.Store.ListTaskSummaries()
	if err != nil {
		return nil
	}
	byID := map[string]*task.Task{}
	for i := range all {
		byID[all[i].ID] = &all[i]
	}
	owner := s.ownerSpeaker(g)
	out := map[string][]topicMessage{}
	for i := range all {
		parent := &all[i]
		if parent.GroupID != t.GroupID || parent.ChatOnly() || parent.Parent != nil || parent.Archived {
			continue
		}
		records := s.readDelegations(parent.ID)
		children := make([]string, 0, len(records))
		for _, record := range records {
			if record.TaskID != "" {
				children = append(children, record.TaskID)
			}
		}
		sort.Strings(children)
		key := parent.UpdatedAt.Format(time.RFC3339Nano)
		for _, id := range children {
			if child := byID[id]; child != nil {
				key += "|" + id + "@" + child.UpdatedAt.Format(time.RFC3339Nano)
			}
		}
		if cached, ok := s.topicCache.Load(parent.ID); ok && cached.(topicCacheEntry).key == key {
			out[parent.ID] = cached.(topicCacheEntry).messages
			continue
		}
		messages := s.topicMessages(parent.ID, owner, records)
		s.topicCache.Store(parent.ID, topicCacheEntry{key: key, messages: messages})
		out[parent.ID] = messages
	}
	return out
}

func outputHasArtifact(output task.TaskOutput, artifactID string) bool {
	if output.ArtifactID == artifactID {
		return true
	}
	for _, version := range output.Versions {
		if version.ArtifactID == artifactID {
			return true
		}
	}
	return false
}

// topicMessages 从任务和它子任务的事件里挑出要进话题的：父任务里群主每一轮的回复、用户在任务页亲手说的；
// 子任务里成员对用户的回答（紧跟在群里 @ 它那句之后的那条回复）。产出挂在发布它的那一轮的回复上（按 paused 事件切轮次）。
func (s *Service) topicMessages(parentID string, owner speaker, records map[string]task.TaskDelegation) []topicMessage {
	full, err := s.Store.LoadTask(parentID)
	if err != nil {
		return nil
	}
	messages := []topicMessage{}
	say := func(taskID string, e task.AutonomousEvent, who string, sp speaker) int {
		messages = append(messages, topicMessage{Key: fmt.Sprintf("m:%s:%d", taskID, e.Seq), At: e.Time, Who: who, Role: sp.Role, Name: sp.Name, Glyph: sp.Glyph, Color: sp.Color, TaskID: taskID, Text: strings.TrimSpace(e.Text)})
		return len(messages) - 1
	}
	projected := task.TaskProjection(full)
	attached := map[string]bool{}
	place := func(index int, artifact task.TaskArtifact) {
		if index < 0 || attached[artifact.ID] {
			return
		}
		attached[artifact.ID] = true
		messages[index].Artifacts = append(messages[index].Artifacts, artifact)
		for _, output := range projected.Outputs {
			if !outputHasArtifact(output, artifact.ID) {
				continue
			}
			dup := false
			for _, have := range messages[index].Results {
				dup = dup || have.ID == output.ID
			}
			if !dup {
				messages[index].Results = append(messages[index].Results, output)
			}
		}
	}
	type turn struct {
		start, end time.Time
		reply      int
	}
	var turns []turn
	seenUser, turnStart, lastReply := false, time.Time{}, -1
	// 这一轮是谁叫醒的：成员交代、成员提问、系统提醒叫醒的那几轮，群主说的多是“还在成员手里”这类过程话，不进话题
	// （用户 11-30：群里输出了大量无效信息）；任务做完或停下等你时，最后一条照常显示。
	quiet, lastProposal := false, -1
	quietAt := map[int]bool{}
	for i, e := range full.Events {
		if e.Kind == "proposal" && strings.TrimSpace(e.Text) != "" {
			lastProposal = i
		}
	}
	settled := full.PlanState() == task.PlanDone || full.PlanState() == task.PlanBlocked
	for i, e := range full.Events {
		switch e.Kind {
		case "user":
			quiet = e.Origin != nil && (e.Origin.Kind == "member" || e.Origin.Kind == "system")
			// 第一条是群聊来的需求，话题根已经有了；群里转进来的话是群聊里的 relay 事件；带别的来源的是 Milo 转的过程消息。
			if !seenUser {
				seenUser = true
				continue
			}
			if e.Origin == nil && strings.TrimSpace(e.Text) != "" {
				say(parentID, e, "you", speaker{})
			}
		case "proposal":
			if strings.TrimSpace(e.Text) != "" {
				lastReply = say(parentID, e, "owner", owner)
				if quiet && !(i == lastProposal && settled) {
					quietAt[lastReply] = true
				}
			}
		case "paused":
			turns = append(turns, turn{turnStart, e.Time, lastReply})
			turnStart, lastReply = e.Time, -1
		}
	}
	// 产出挂到哪条回复：归档发生在某一轮结束时，但成员趁群主忙别的那一轮写完的文件会在那一轮末被归档，群主真正说起它
	// 是在下一轮（多任务实跑 11-21：案例清单第二版挂到了“番茄钟验过了”下面）。所以从归档那一轮起往后看三轮，
	// 第一条提到这个产出标题的群主回复才是它的归宿；都没提到就留在归档那一轮（或之后第一条有回复的轮）。
	titleOf := func(artifact task.TaskArtifact) string {
		for _, output := range projected.Outputs {
			if outputHasArtifact(output, artifact.ID) {
				if title := strings.TrimSpace(output.Title); title != "" {
					return title
				}
				return strings.TrimSuffix(filepath.Base(output.Path), filepath.Ext(output.Path))
			}
		}
		return strings.TrimSuffix(artifact.Name, filepath.Ext(artifact.Name))
	}
	for _, artifact := range projected.Artifacts {
		k := -1
		for i, item := range turns {
			if !artifact.CreatedAt.Before(item.start) && !artifact.CreatedAt.After(item.end) {
				k = i
				break
			}
		}
		if k < 0 {
			continue
		}
		title, index := titleOf(artifact), -1
		for i := k; i < len(turns) && i < k+3; i++ {
			if turns[i].reply >= 0 && title != "" && strings.Contains(messages[turns[i].reply].Text, title) {
				index = turns[i].reply
				break
			}
		}
		for i := k; index < 0 && i < len(turns); i++ {
			if turns[i].reply >= 0 {
				index = turns[i].reply
			}
		}
		place(index, artifact)
	}
	// 还没归到哪一轮的产出（发布后没有回复、这一轮还没结束、或者是没有归档文件的链接 / 文字）挂在最后一条群主的话上。
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Who != "owner" || quietAt[i] {
			continue
		}
		for _, artifact := range projected.Artifacts {
			place(i, artifact)
		}
		for _, output := range projected.Outputs {
			if output.Status == "missing" {
				continue
			}
			placed, target := false, i
			for j, message := range messages {
				for _, have := range message.Results {
					placed = placed || have.ID == output.ID
					if output.NodeID != "" && have.NodeID == output.NodeID {
						target = j
					}
				}
			}
			if !placed {
				messages[target].Results = append(messages[target].Results, output)
			}
		}
		break
	}
	// 过程轮次里没带成果的回复（“还在成员手里”这类）不进话题。
	kept := messages[:0]
	for i, message := range messages {
		if !quietAt[i] || len(message.Results) > 0 || len(message.Artifacts) > 0 {
			kept = append(kept, message)
		}
	}
	messages = kept
	for _, record := range records {
		if record.TaskID == "" {
			continue
		}
		child, err := s.Store.LoadTask(record.TaskID)
		if err != nil {
			continue
		}
		member := speaker{Role: record.Role, Name: record.Name, Glyph: record.Glyph, Color: record.Color}
		asked := false
		for _, e := range child.Events {
			switch e.Kind {
			case "user":
				asked = e.Origin != nil && e.Origin.Kind == "group"
			case "proposal":
				if asked && strings.TrimSpace(e.Text) != "" {
					say(record.TaskID, e, "member", member)
					asked = false
				}
			}
		}
	}
	sort.SliceStable(messages, func(i, j int) bool { return messages[i].At.Before(messages[j].At) })
	return messages
}

func groupHasMember(g *team.Group, roleID string) bool {
	for _, id := range g.Members {
		if id == roleID {
			return true
		}
	}
	return false
}

// memberActiveChild 找成员在这个群里正在做（或等用户答）的子任务；没有就返回 nil。
func (s *Service) memberActiveChild(groupID, roleID string) *task.Task {
	for _, parent := range s.groupTaskSummaries(groupID) {
		for _, record := range s.readDelegations(parent.ID) {
			if record.Role != roleID || record.TaskID == "" {
				continue
			}
			if record.State == "running" || record.State == "starting" || record.State == "waiting_user" || s.taskActive(record.TaskID) {
				if child, err := s.Store.LoadTask(record.TaskID); err == nil {
					return child
				}
			}
		}
	}
	return nil
}

// permissionHeadline 把一次授权请求说成一句人话给卡片状态行和通知用：写哪个文件、跑哪种命令、涉及哪个目录；
// 命令原文很长（heredoc、整段脚本）时不摊开（用户 11-21：D 要求授权时不友好）。
func permissionHeadline(tool, summary string) string {
	raw := strings.TrimSpace(summary)
	oneLine := strings.Join(strings.Fields(raw), " ")
	where := ""
	if m := permissionPathRe.FindString(raw); m != "" {
		where = shortHomePath(m)
	}
	switch strings.ToLower(tool) {
	case "write":
		return "写文件 " + firstNonEmpty(where, clipRunes(oneLine, 60))
	case "edit", "multiedit":
		return "改文件 " + firstNonEmpty(where, clipRunes(oneLine, 60))
	case "read":
		return "读文件 " + firstNonEmpty(where, clipRunes(oneLine, 60))
	case "bash", "shell", "command_execution":
		if !strings.Contains(raw, "\n") && len([]rune(raw)) <= 72 && !strings.Contains(raw, "<<") && !strings.Contains(raw, "$(") {
			return "运行命令 " + raw
		}
		program := ""
		if fields := strings.Fields(strings.TrimPrefix(oneLine, "sudo ")); len(fields) > 0 {
			program = fields[0]
		}
		verb := "运行一段 " + firstNonEmpty(program, "命令")
		switch program {
		case "mkdir":
			verb = "新建目录"
		case "rm":
			verb = "删除"
		case "cp", "mv":
			verb = "复制或移动文件"
		}
		if where != "" {
			return verb + "，涉及 " + where
		}
		return verb
	}
	return clipRunes(oneLine, 72)
}

var permissionPathRe = regexp.MustCompile("(?:~|/)[^\\s\"'`;|&)<>]+")

func shortHomePath(path string) string {
	clean := strings.Trim(path, "\"'`")
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(clean, home) {
		clean = "~" + strings.TrimPrefix(clean, home)
	}
	if len([]rune(clean)) <= 48 {
		return clean
	}
	parts := strings.Split(clean, "/")
	if len(parts) < 4 {
		return clipRunes(clean, 48)
	}
	return strings.Join(parts[:2], "/") + "/…/" + parts[len(parts)-1]
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
