package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// teamAgent 按会话说明扮演三种身份：群聊的群主开任务、任务里的群主派活和验收、成员做完交代。
type teamAgent struct {
	mu      sync.Mutex
	role    string
	prompts []string
	// memberSkillsOff 记下成员那一轮收到的「不带的技能」。
	memberSkillsOff []string
}

func (a *teamAgent) Invoke(_ context.Context, req runner.AgentRequest) (runner.AgentResponse, error) {
	text := req.Instructions + "\n" + req.Prompt
	a.mu.Lock()
	a.prompts = append(a.prompts, text)
	a.mu.Unlock()
	write := func(value any) {
		data, _ := json.Marshal(value)
		// 任务文件目录由 Milo 随请求给出（第一个是这个任务自己的）。
		dir := req.TaskDirs[0]
		_ = os.MkdirAll(dir, 0700)
		_ = os.WriteFile(filepath.Join(dir, "task.json"), data, 0600)
	}
	evidence := []map[string]string{{"kind": "command", "ref": "test", "summary": "ok"}}
	switch {
	case strings.Contains(text, "群主交给你的说明"):
		// 群主后面几轮转述的对话里也会带着这句说明，所以只记带了名单的那一次（成员那一轮）。
		if len(req.SkillsOff) > 0 {
			a.mu.Lock()
			a.memberSkillsOff = append([]string{}, req.SkillsOff...)
			a.mu.Unlock()
		}
		write(map[string]any{"plan": []any{map[string]any{"id": "s1", "name": "写页面", "status": "completed", "depends_on": []string{}, "result": map[string]any{"delivered": "页面写好了", "evidence": evidence}}}})
		return runner.AgentResponse{Result: "页面写好了，改了 index.html"}, nil
	case strings.Contains(text, "【成员交代】"):
		write(map[string]any{"plan": []any{map[string]any{"id": "page", "name": "写页面", "status": "completed", "depends_on": []string{}, "delegate": map[string]any{"role": a.role, "brief": "写一个页面"}, "result": map[string]any{"delivered": "验收了", "evidence": evidence}}}})
		return runner.AgentResponse{Result: "验收完成"}, nil
	case strings.Contains(text, "这个任务挂在群下"):
		write(map[string]any{"plan": []any{map[string]any{"id": "page", "name": "写页面", "status": "in_progress", "depends_on": []string{}, "delegate": map[string]any{"role": a.role, "brief": "写一个页面"}}}})
		return runner.AgentResponse{Result: "交给成员了"}, nil
	case strings.Contains(text, "【任务做好了】"):
		return runner.AgentResponse{Result: "网页做好了，去任务页看。"}, nil
	case strings.Contains(text, "【话题「做一个网页」】"):
		// 用户在话题里说的话先到群聊的群主：它把话 forward 进那个任务（事实里有任务 id 的前 8 位）。
		id := regexp.MustCompile(`（id ([0-9a-f]{8})）`).FindStringSubmatch(text)
		if len(id) == 2 {
			write(map[string]any{"forward": map[string]any{"task": id[1], "text": "标题改成周会记录"}})
		}
		return runner.AgentResponse{Result: "转给「做一个网页」去改了"}, nil
	case strings.Contains(text, "你是这个群的群主"):
		write(map[string]any{"task": map[string]any{"goal": "做一个网页", "context": "用户要一个页面"}})
		return runner.AgentResponse{Result: "开了任务「做一个网页」"}, nil
	}
	return runner.AgentResponse{Result: "?"}, nil
}

func teamCall(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Milo-Workspace", "1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func waitFor(t *testing.T, what string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestGroupOpensTaskDelegatesAndReportsBack(t *testing.T) {
	base := t.TempDir()
	agent := &teamAgent{}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		providers := task.TaskProviders{}
		for _, id := range []string{task.LegacyTaskRuntime, "codex"} {
			providers[id] = task.TaskProvider{Info: task.RuntimeInfo{ID: id, Installed: true, Available: true, TaskCapable: true}, Agent: agent}
		}
		return providers
	}
	handler := s.Handler()
	// 收尾前等所有任务这一轮结束，临时目录才能删干净。
	t.Cleanup(func() {
		waitFor(t, "all turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
		time.Sleep(400 * time.Millisecond)
	})

	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"","color":"c2"}}`)
	if rec.Code != 200 {
		t.Fatalf("create role: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	if created.Role.Avatar.Glyph != "代" || !created.Role.Enabled {
		t.Fatalf("role defaults: %+v", created.Role)
	}

	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"周会小网页","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	if rec.Code != 201 {
		t.Fatalf("create group: %d %s", rec.Code, rec.Body)
	}
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	chatID := group.Group.ChatTask
	chat, err := s.Store.LoadTask(chatID)
	if err != nil || !chat.ChatOnly() || chat.GroupID != group.Group.ID {
		t.Fatalf("group chat task: %v %+v", err, chat)
	}

	// 群聊里说话：群主开一个挂在群下的任务。
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+chatID+"/messages", `{"message":"帮我做个网页"}`); rec.Code >= 300 {
		t.Fatalf("message: %d %s", rec.Code, rec.Body)
	}
	var groupTask string
	defer func() {
		if t.Failed() {
			current, _ := s.Store.LoadTask(chatID)
			for _, e := range current.Events {
				t.Logf("chat event %s %q", e.Kind, e.Text)
			}
			all, _ := s.Store.ListTasks()
			for _, item := range all {
				t.Logf("task %s mode=%q status=%s parent=%v ws=%v", item.Goal, item.Mode, item.Status, item.Parent, item.Workspace)
				for _, e := range item.Events {
					if e.Kind != "progress" {
						t.Logf("   %s %q", e.Kind, clipRunes(e.Text, 160))
					}
				}
			}
		}
	}()
	waitFor(t, "group task card", func() bool {
		current, _ := s.Store.LoadTask(chatID)
		for _, event := range current.Events {
			if event.Kind == "group_task" && event.Origin != nil {
				groupTask = event.Origin.ID
				return true
			}
		}
		return false
	})
	// 任务里的群主派活，成员做完交代，群主验收完成；群聊里记一行灰字“做好了”，不唤醒群主。
	waitFor(t, "group chat noted the task is done", func() bool {
		current, _ := s.Store.LoadTask(chatID)
		for _, event := range current.Events {
			if event.Kind == "group_note" && event.Origin != nil && event.Origin.Kind == "task" && event.Origin.ID == groupTask && strings.Contains(event.Text, "做好了") {
				return true
			}
		}
		return false
	})
	parent, _ := s.Store.LoadTask(groupTask)
	if parent.GroupID != group.Group.ID || parent.ChatOnly() || parent.PlanState() != task.PlanDone {
		t.Fatalf("group task: %+v", parent)
	}
	reported := false
	for _, event := range parent.Events {
		reported = reported || event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "member" && strings.Contains(event.Text, "页面写好了")
	}
	if !reported {
		t.Fatalf("member report missing from parent conversation: %+v", parent.Events)
	}
	projected := s.projectDelegations(task.TaskProjection(parent))
	d := projected.Plan[0].Delegation
	if d == nil || d.Role != created.Role.ID || d.Runtime != "codex" || d.State != "finished" || d.Steps == nil || d.Steps.Done != 1 {
		t.Fatalf("delegation projection: %+v", d)
	}
	child, _ := s.Store.LoadTask(d.TaskID)
	chatDir, _ := s.Store.TaskDir(chatID)
	chatDir, _ = filepath.EvalSymlinks(chatDir)
	if child.Workspace == nil || parent.Workspace == nil || child.Workspace.Path != filepath.Join(chatDir, "workspace") || parent.Workspace.Path != child.Workspace.Path {
		t.Fatalf("group task and member should share the group chat's folder: %+v %+v", parent.Workspace, child.Workspace)
	}
	if child.Parent == nil || child.Parent.NodeID != "page" || child.EffectiveRuntime() != "codex" {
		t.Fatalf("child task: %+v", child.Parent)
	}
	// 会话说明：成员拿到自己的身份，群主拿到成员目录。
	agent.mu.Lock()
	all := strings.Join(agent.prompts, "\n---\n")
	agent.mu.Unlock()
	if !strings.Contains(all, "里的「代码助手」") || !strings.Contains(all, "`"+created.Role.ID+"` · 代码助手：写代码") {
		t.Fatalf("team instructions missing:\n%s", all)
	}
	// 子任务不重复派：验收后 delegate 还在，但不会再起一个子任务。
	tasks, _ := s.Store.ListTaskSummaries()
	children := 0
	for _, item := range tasks {
		if item.Parent != nil {
			children++
		}
	}
	if children != 1 {
		t.Fatalf("expected one child task, got %d", children)
	}

	// 群聊是收件箱：群聊的快照里有这个任务的验收项；群主没有因为做好了被唤醒。
	waitFor(t, "group task turn to finish", func() bool { return !s.taskActive(groupTask) })
	var snap struct {
		Inbox []inboxItem `json:"inbox"`
	}
	rec = teamCall(t, handler, "GET", "/api/tasks/"+chatID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	review := false
	for _, item := range snap.Inbox {
		if item.Kind != "review" || item.TaskID != groupTask || item.ParentName != taskTitle(parent) {
			continue
		}
		// 验收项给用户看的是交代，不是群主的原话。
		if len(item.Delivered) != 1 || item.Delivered[0].Text != "验收了" || item.Summary != "验收了" {
			t.Fatalf("review item should carry the handover: %+v", item)
		}
		review = true
	}
	if !review {
		t.Fatalf("review item missing from the group chat inbox: %+v", snap.Inbox)
	}
	chat, _ = s.Store.LoadTask(chatID)
	memberNote := false
	for _, event := range chat.Events {
		if event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "task" {
			t.Fatalf("owner was woken for a finished task: %+v", event)
		}
		// 成员做完了记在群聊里这个任务的话题下。
		memberNote = memberNote || event.Kind == "group_note" && event.Origin != nil && event.Origin.Kind == "member" && event.Origin.Topic == groupTask && strings.Contains(event.Text, "做完了")
	}
	if !memberNote {
		t.Fatalf("member note missing from the chat topic: %+v", chat.Events)
	}
	// 通过：任务记下这一版已验收，收件箱里没有它了。
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+groupTask+"/manage", `{"action":"accept"}`); rec.Code != 200 {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body)
	}
	accepted, _ := s.Store.LoadTask(groupTask)
	if !taskAccepted(accepted) {
		t.Fatalf("task not accepted: %q %q", accepted.Accepted, task.TaskPlanRevision(accepted))
	}
	snap.Inbox = nil
	rec = teamCall(t, handler, "GET", "/api/tasks/"+chatID, "")
	_ = json.Unmarshal(rec.Body.Bytes(), &snap)
	if len(snap.Inbox) != 0 {
		t.Fatalf("inbox after accept: %+v", snap.Inbox)
	}
	// 验收通过记在话题下：你 通过。
	waitFor(t, "accept note in the chat topic", func() bool {
		current, _ := s.Store.LoadTask(chatID)
		for _, event := range current.Events {
			if event.Kind == "accept" && event.Origin != nil && event.Origin.Topic == groupTask {
				return true
			}
		}
		return false
	})
	chat, _ = s.Store.LoadTask(chatID)
	// 群主下次开口前拿到的事实里有这期间的变化：做好了、验收通过了；成员的灰字不在里面。
	if note := s.teamNote(chat); !strings.Contains(note, "做好了") || !strings.Contains(note, "验收通过") || strings.Contains(note, "做完了「") {
		t.Fatalf("team note after accept: %q", note)
	}
	// 在群里对任务说话：群聊记一条带去向的消息；话先到群聊的群主（用户消息带 origin topic），它 forward 进那个任务，
	// 任务收到的是来自群的用户消息；话题下记的是群主对用户那句回复（owner_relay），不是转达原文。
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+chatID+"/relay", `{"target":"`+groupTask+`","message":"标题改成周会记录"}`); rec.Code != 202 {
		t.Fatalf("relay: %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "relay delivered to the task", func() bool {
		current, _ := s.Store.LoadTask(groupTask)
		for _, event := range current.Events {
			if event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "group" && event.Text == "标题改成周会记录" {
				return true
			}
		}
		return false
	})
	chat, _ = s.Store.LoadTask(chatID)
	relayed, viaOwner, mirrored := false, false, false
	for _, event := range chat.Events {
		relayed = relayed || event.Kind == "relay" && event.Origin != nil && event.Origin.ID == groupTask && event.Text == "标题改成周会记录"
		viaOwner = viaOwner || event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "topic" && event.Origin.Topic == groupTask
		mirrored = mirrored || event.Kind == "owner_relay" && event.Origin != nil && event.Origin.Topic == groupTask && event.Text == "转给「做一个网页」去改了"
	}
	if !relayed || !viaOwner || !mirrored {
		t.Fatalf("relay=%v viaOwner=%v mirrored=%v in the group chat: %+v", relayed, viaOwner, mirrored, chat.Events)
	}
	// 这句话是群主自己转进去的，已经答过，不再出现在“上次你说话之后的变化”里；任务因此又跑起来，验收作废，事实里它不再算“验收通过”。
	if note := s.teamNote(chat); strings.Contains(note, "验收通过") || !strings.Contains(note, "「做一个网页」") {
		t.Fatalf("team note after relay: %q", note)
	}

	// 群主指挥成员：成员在等提问的答案时，群主写在 messages 里的话就是答案。
	waitFor(t, "group task idle", func() bool { return !s.taskActive(groupTask) })
	parentTask, _, err := s.Store.LoadTaskFrom(groupTask, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	registry := s.questionState()
	answered := make(chan runner.QuestionAnswer, 1)
	go func() {
		answer, _ := registry.wait(context.Background(), child.ID, runner.ProviderQuestion{RequestID: "q1", Questions: []runner.QuestionItem{{ID: "size", Question: "半小时还是一小时？", Options: []runner.QuestionOption{{Label: "半小时"}, {Label: "一小时"}}}}})
		answered <- answer
	}()
	waitFor(t, "member question registered", func() bool { return len(registry.list(child.ID)) > 0 })
	if !s.answerMemberQuestion(child.ID, "半小时", parentTask) {
		t.Fatal("owner's answer was not delivered to the member's question")
	}
	select {
	case answer := <-answered:
		if answer.Skipped || len(answer.Answers["size"]) != 1 || answer.Answers["size"][0] != "半小时" {
			t.Fatalf("member got the wrong answer: %+v", answer)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("member question still waiting after the owner answered")
	}
	// 成员已经交回也送得到：话进它原来的会话，它接着改、改完再交一次（用户 11-21：G 和 C 多轮对话续做）；话题里记一笔；送完 messages 从文档里清掉。
	if err := s.Store.EditTaskDocument(parentTask, func(fields map[string]json.RawMessage) error {
		fields["messages"] = json.RawMessage(`[{"node": "page", "text": "空状态文案也改一下"}]`)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	parentTask, _, _ = s.Store.LoadTaskFrom(groupTask, 1<<30)
	s.reconcileDelegations(parentTask)
	waitFor(t, "owner message noted in the chat topic", func() bool {
		current, _ := s.Store.LoadTask(chatID)
		for _, event := range current.Events {
			if event.Kind == "owner_relay" && event.Origin != nil && event.Origin.Topic == groupTask && strings.Contains(event.Text, "空状态文案也改一下") && !strings.Contains(event.Text, "没送到") {
				return true
			}
		}
		return false
	})
	parentTask, _, _ = s.Store.LoadTaskFrom(groupTask, 1<<30)
	if strings.Contains(string(parentTask.Document), "空状态文案也改一下") {
		t.Fatalf("messages not cleared from the document: %s", parentTask.Document)
	}
	// 交回过的成员收到话会接着改，改完再交一次：子任务里有群主这句话，群主又收到一次交代。
	waitFor(t, "finished member resumed and reported again", func() bool {
		current, err := s.Store.LoadTask(child.ID)
		if err != nil {
			return false
		}
		got := false
		for _, event := range current.Events {
			got = got || event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "owner" && event.Text == "空状态文案也改一下"
		}
		if !got {
			return false
		}
		parentNow, err := s.Store.LoadTask(groupTask)
		if err != nil {
			return false
		}
		reports := 0
		for _, event := range parentNow.Events {
			if event.Kind == "user" && strings.Contains(event.Text, "【成员交代】") && strings.Contains(event.Text, "你中途对它说：空状态文案也改一下") {
				reports++
			}
		}
		return reports >= 1
	})
}

// 解散群 = 删数据：群聊、群下任务、成员子任务的记录和目录全部删掉，群也没了。
func TestDeleteGroupRemovesTasks(t *testing.T) {
	base := t.TempDir()
	agent := &teamAgent{}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		providers := task.TaskProviders{}
		for _, id := range []string{task.LegacyTaskRuntime, "codex"} {
			providers[id] = task.TaskProvider{Info: task.RuntimeInfo{ID: id, Installed: true, Available: true, TaskCapable: true}, Agent: agent}
		}
		return providers
	}
	handler := s.Handler()
	t.Cleanup(func() {
		waitFor(t, "all turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
		time.Sleep(400 * time.Millisecond)
	})

	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"","color":"c2"}}`)
	if rec.Code != 200 {
		t.Fatalf("create role: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"要解散的群","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	if rec.Code != 201 {
		t.Fatalf("create group: %d %s", rec.Code, rec.Body)
	}
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	chatID := group.Group.ChatTask
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+chatID+"/messages", `{"message":"帮我做个网页"}`); rec.Code >= 300 {
		t.Fatalf("message: %d %s", rec.Code, rec.Body)
	}
	// 等群主开出任务、成员的子任务也建好，再等这一轮全部结束。
	var ids []string
	waitFor(t, "group task and member child", func() bool {
		all, _ := s.Store.ListTaskSummaries()
		ids = ids[:0]
		child := false
		for i := range all {
			if all[i].GroupID == group.Group.ID || all[i].Parent != nil {
				ids = append(ids, all[i].ID)
			}
			child = child || all[i].Parent != nil
		}
		return child
	})
	waitFor(t, "turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
	if len(ids) < 3 {
		t.Fatalf("expected chat, group task and child, got %d", len(ids))
	}

	if rec = teamCall(t, handler, "DELETE", "/api/groups/"+group.Group.ID, ""); rec.Code != 200 {
		t.Fatalf("delete group: %d %s", rec.Code, rec.Body)
	}
	rec = teamCall(t, handler, "GET", "/api/groups", "")
	var listed struct {
		Groups []team.Group `json:"groups"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &listed)
	if len(listed.Groups) != 0 {
		t.Fatalf("group still listed: %+v", listed.Groups)
	}
	if all, _ := s.Store.ListTaskSummaries(); len(all) != 0 {
		t.Fatalf("tasks left after dissolve: %d", len(all))
	}
	for _, id := range ids {
		dir, err := s.Store.TaskDir(id)
		if err != nil {
			continue
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("task dir still exists: %s (%v)", dir, err)
		}
	}
}

// 群聊只商量：读写 task.json 不算；写别的文件一次、或查资料跑命令两次就算干活。Milo 提醒开的那一轮、中途已插过提醒的不再提醒。
func TestChatTurnWork(t *testing.T) {
	call := func(id, tool, detail string) []task.AutonomousEvent {
		return []task.AutonomousEvent{
			{Kind: "progress", Progress: &runner.AgentProgress{Kind: "tool_use", Tool: tool, ToolUseID: id}},
			{Kind: "progress", Progress: &runner.AgentProgress{Kind: "tool_progress", Tool: tool, ToolUseID: id, Summary: tool + " " + detail, Detail: detail}},
		}
	}
	join := func(parts ...[]task.AutonomousEvent) []task.AutonomousEvent {
		var out []task.AutonomousEvent
		for _, p := range parts {
			out = append(out, p...)
		}
		return out
	}
	user := []task.AutonomousEvent{{Kind: "user", Text: "帮忙写一个贪吃蛇"}}
	started := []task.AutonomousEvent{{Kind: "started"}}
	nudge := []task.AutonomousEvent{{Kind: "user", Text: chatNudgeMid, Origin: miloOrigin()}}
	readTask := call("r", "Read", `{"file_path": "/w/.milo/task.json"}`)
	writeTask := call("w", "Write", `{"file_path": "/w/.milo/task.json"}`)
	writeSnake := call("s", "Write", `{"file_path": "/w/.milo/deliverables/snake.html"}`)
	bash := call("b", "Bash", `{"command": "node --check /tmp/snake.js"}`)
	bash2 := call("b2", "Bash", `{"command": "lark-cli docs search"}`)
	cases := []struct {
		name   string
		events []task.AutonomousEvent
		nudge  bool
		nudged bool
	}{
		{"没用工具", join(user, started, []task.AutonomousEvent{{Kind: "proposal", Text: "好"}}), false, false},
		{"只开任务", join(user, started, readTask, writeTask), false, false},
		{"开任务前查一次", join(user, started, bash, readTask, writeTask), false, false},
		{"写贪吃蛇再检查（实机 2 次）", join(user, started, writeSnake, bash), true, false},
		{"只写了别的文件", join(user, started, writeSnake), true, false},
		{"查了两次", join(user, started, bash, bash2), true, false},
		{"只数这一轮", join(user, started, writeSnake, []task.AutonomousEvent{{Kind: "paused"}}, user, started, bash), false, false},
		{"提醒开的轮", join(user, started, bash, bash2, []task.AutonomousEvent{{Kind: "paused"}}, nudge, started, bash, bash2), true, true},
		{"中途插过", join(user, started, writeSnake, nudge, bash), true, true},
		{"没有参数的调用按干活算", join(user, started, []task.AutonomousEvent{{Kind: "progress", Progress: &runner.AgentProgress{Kind: "tool_use", Tool: "shell"}}, {Kind: "progress", Progress: &runner.AgentProgress{Kind: "tool_use", Tool: "shell"}}}), true, false},
	}
	for _, c := range cases {
		work, nudged := chatTurnWork(&task.Task{Events: c.events})
		if work.needsNudge() != c.nudge || nudged != c.nudged {
			t.Errorf("%s: got work=%+v nudged=%v, want nudge=%v nudged=%v", c.name, work, nudged, c.nudge, c.nudged)
		}
	}
}

// 中途提醒只在刚越线时插一次；Write 的参数还没到时不算（可能是写 task.json）。
func TestClassifyChatToolsMidTurn(t *testing.T) {
	use := runner.AgentProgress{Kind: "tool_use", Tool: "Write", ToolUseID: "w"}
	if classifyChatTools([]runner.AgentProgress{use}, false).needsNudge() {
		t.Fatal("Write without its input should not count yet")
	}
	toTask := runner.AgentProgress{Kind: "tool_progress", Tool: "Write", ToolUseID: "w", Detail: `{"file_path": "/w/.milo/tasks/x/task.json"}`}
	if classifyChatTools([]runner.AgentProgress{use, toTask}, false).needsNudge() {
		t.Fatal("writing task.json is not work")
	}
	toSnake := runner.AgentProgress{Kind: "tool_progress", Tool: "Write", ToolUseID: "w", Detail: `{"file_path": "/w/snake.html"}`}
	if !classifyChatTools([]runner.AgentProgress{use, toSnake}, false).needsNudge() {
		t.Fatal("writing another file is work")
	}
}

// 群主改了 brief 再派给同一个成员：原来的子任务还在就接着做（新说明作为群主的话送进去），不另起一个从头来。
func testRedelegateSameMemberResumesChild(t *testing.T, state string) {
	base := t.TempDir()
	agent := &teamAgent{}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		providers := task.TaskProviders{}
		for _, id := range []string{task.LegacyTaskRuntime, "codex"} {
			providers[id] = task.TaskProvider{Info: task.RuntimeInfo{ID: id, Installed: true, Available: true, TaskCapable: true}, Agent: agent}
		}
		return providers
	}
	handler := s.Handler()
	t.Cleanup(func() {
		waitFor(t, "all turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
		time.Sleep(400 * time.Millisecond)
	})
	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"","color":"c2"}}`)
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"续做","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+group.Group.ChatTask+"/messages", `{"message":"帮我做个网页"}`); rec.Code >= 300 {
		t.Fatalf("message: %d %s", rec.Code, rec.Body)
	}
	var parentID, childID string
	waitFor(t, "group task and member child", func() bool {
		all, _ := s.Store.ListTaskSummaries()
		for i := range all {
			if all[i].Parent != nil {
				parentID, childID = all[i].Parent.TaskID, all[i].ID
			}
		}
		return childID != ""
	})
	waitFor(t, "turns to finish", func() bool { return s.ActiveTaskCount() == 0 })

	// 成员停了（比如被打断），群主改了说明再派给它。
	_ = s.editDelegations(parentID, func(items map[string]task.TaskDelegation) bool {
		for key, record := range items {
			record.State, record.Reported = state, true
			items[key] = record
		}
		return true
	})
	parent, err := s.Store.LoadTask(parentID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.EditTaskDocument(parent, func(fields map[string]json.RawMessage) error {
		var plan []map[string]any
		_ = json.Unmarshal(fields["plan"], &plan)
		for _, node := range plan {
			if delegate, ok := node["delegate"].(map[string]any); ok {
				delegate["brief"] = "写一个页面，标题改成周会记录"
				node["status"] = "in_progress"
			}
		}
		data, _ := json.Marshal(plan)
		fields["plan"] = data
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	parent, _ = s.Store.LoadTask(parentID)
	s.reconcileDelegations(parent)
	waitFor(t, "resumed child to get the new brief", func() bool {
		child, err := s.Store.LoadTask(childID)
		if err != nil {
			return false
		}
		for _, event := range child.Events {
			if event.Kind == "user" && strings.Contains(event.Text, "接着做") && strings.Contains(event.Text, "标题改成周会记录") {
				return true
			}
		}
		return false
	})
	all, _ := s.Store.ListTaskSummaries()
	children := 0
	for i := range all {
		if all[i].Parent != nil && all[i].Parent.TaskID == parentID {
			children++
		}
	}
	record := s.readDelegations(parentID)
	var kept task.TaskDelegation
	for _, item := range record {
		kept = item
	}
	if children != 1 || kept.TaskID != childID || kept.Brief != "写一个页面，标题改成周会记录" || kept.Reported {
		t.Fatalf("children=%d record=%+v", children, kept)
	}
}

// 同一成员改 brief 再派：停了的接着做，交回了的也接着改（用户 11-21：G 和 C 多轮对话续做，不另起子任务）。
func TestRedelegateSameMemberResumesChild(t *testing.T) {
	for _, state := range []string{"stopped", "finished"} {
		t.Run(state, func(t *testing.T) { testRedelegateSameMemberResumesChild(t, state) })
	}
}

// 群主验收成员交回的项：通过只记在成员的对话里（不叫醒它）；没通过就把意见送进它的会话让它接着改。
func TestOwnerReviewsMember(t *testing.T) {
	base := t.TempDir()
	agent := &teamAgent{}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		providers := task.TaskProviders{}
		for _, id := range []string{task.LegacyTaskRuntime, "codex"} {
			providers[id] = task.TaskProvider{Info: task.RuntimeInfo{ID: id, Installed: true, Available: true, TaskCapable: true}, Agent: agent}
		}
		return providers
	}
	handler := s.Handler()
	t.Cleanup(func() {
		waitFor(t, "all turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
		time.Sleep(400 * time.Millisecond)
	})
	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"","color":"c2"}}`)
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"验收","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+group.Group.ChatTask+"/messages", `{"message":"帮我做个网页"}`); rec.Code >= 300 {
		t.Fatalf("message: %d %s", rec.Code, rec.Body)
	}
	var parentID, childID string
	waitFor(t, "group task and member child", func() bool {
		all, _ := s.Store.ListTaskSummaries()
		for i := range all {
			if all[i].Parent != nil {
				parentID, childID = all[i].Parent.TaskID, all[i].ID
			}
		}
		return childID != ""
	})
	// 等群主把成员的交代验收完（它那一轮会整份重写文档），再往文档里写 reviews，不然会被盖掉。
	waitFor(t, "owner verified the member's report", func() bool {
		parent, err := s.Store.LoadTask(parentID)
		if err != nil {
			return false
		}
		for _, event := range parent.Events {
			if event.Kind == "proposal" && strings.Contains(event.Text, "验收完成") {
				return s.ActiveTaskCount() == 0 && s.readDelegations(parentID)["page"].State == "finished"
			}
		}
		return false
	})

	review := func(body string) {
		parent, err := s.Store.LoadTask(parentID)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Store.EditTaskDocument(parent, func(fields map[string]json.RawMessage) error {
			fields["reviews"] = json.RawMessage(body)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		parent, _ = s.Store.LoadTask(parentID)
		s.reconcileDelegations(parent)
	}
	// 通过：成员对话里多一条 origin review 的话，没有新的一轮，记录仍是 finished。
	review(`[{"node": "page", "pass": true, "text": "标题和表格都对，下次把数据来源写上。"}]`)
	waitFor(t, "pass review recorded on the member", func() bool {
		child, err := s.Store.LoadTask(childID)
		if err != nil {
			return false
		}
		for _, event := range child.Events {
			if event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "review" && strings.Contains(event.Text, "通过") && strings.Contains(event.Text, "数据来源") {
				return true
			}
		}
		return false
	})
	time.Sleep(300 * time.Millisecond)
	child, _ := s.Store.LoadTask(childID)
	starts := 0
	for _, event := range child.Events {
		if event.Kind == "started" {
			starts++
		}
	}
	if starts != 1 || s.readDelegations(parentID)["page"].State != "finished" {
		t.Fatalf("pass review must not wake the member: starts=%d state=%s", starts, s.readDelegations(parentID)["page"].State)
	}
	parent, _ := s.Store.LoadTask(parentID)
	if compact := strings.ReplaceAll(strings.ReplaceAll(string(parent.Document), " ", ""), "\n", ""); !strings.Contains(compact, "数据来源") || !strings.Contains(compact, `"sent":true`) {
		t.Fatalf("delivered review should stay in the document marked sent: %s", parent.Document)
	}
	// 没通过：意见作为群主的话送进成员会话，它接着做（新的一轮），改完再交一次。
	review(`[{"node": "page", "pass": false, "text": "标题改成周会记录。"}]`)
	waitFor(t, "failed review resumes the member", func() bool {
		child, err := s.Store.LoadTask(childID)
		if err != nil {
			return false
		}
		got, starts := false, 0
		for _, event := range child.Events {
			got = got || event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "owner" && strings.Contains(event.Text, "没通过") && strings.Contains(event.Text, "周会记录")
			if event.Kind == "started" {
				starts++
			}
		}
		return got && starts >= 2
	})
}
