package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// 派活的固定规则：不配置、不进界面。
const (
	// maxChildren 是一个任务同时在跑的子任务上限，超出的排队，等前面的结束再起。
	maxChildren = 3
	// maxChildDuration 是单个子任务一次连续执行的时长上限，超时按停下交代。
	maxChildDuration = 60 * time.Minute
)

func (s *Service) team() *team.Store {
	s.teamOnce.Do(func() { s.teamStore = team.NewStore(s.DataDir, s.Now, s.NewID) })
	return s.teamStore
}

func (s *Service) registerTeam(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/roles", s.listRoles)
	mux.HandleFunc("POST /api/roles", s.saveRole)
	mux.HandleFunc("PUT /api/roles/{id}", s.saveRole)
	mux.HandleFunc("DELETE /api/roles/{id}", s.deleteRole)
	mux.HandleFunc("GET /api/groups", s.listGroups)
	mux.HandleFunc("POST /api/groups", s.createGroup)
	mux.HandleFunc("PATCH /api/groups/{id}", s.updateGroup)
	mux.HandleFunc("DELETE /api/groups/{id}", s.deleteGroup)
	mux.HandleFunc("POST /api/groups/{id}/tasks", s.openGroupTaskDirect)
	mux.HandleFunc("POST /api/tasks/{id}/relay", s.relayGroupMessage)
}

// roleView 是角色页看到的一张卡：角色本身，加上绑定此刻能不能用、在哪些任务里做事。
type roleView struct {
	team.Role
	Unavailable string        `json:"unavailable,omitempty"`
	Working     []roleWorking `json:"working,omitempty"`
	// Groups 是它在几个群里。
	Groups int `json:"groups"`
}

type roleWorking struct {
	TaskID   string `json:"task_id"`
	ParentID string `json:"parent_id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
}

// bindingProblem 说明一个绑定为什么现在用不了（给人看的一句，带运行时名字）；能用时返回空串。
func (s *Service) bindingProblem(r *http.Request, binding team.Binding) string {
	runtimeID := runner.TaskRuntimeFor(binding.Runtime, binding.Model)
	providers := s.taskProviders(r.Context())
	if _, err := providers.Resolve(runtimeID); err != nil {
		provider, ok := providers[runtimeID]
		if !ok {
			return fmt.Sprintf("没有「%s」这个运行时", runtimeID)
		}
		return provider.Info.Name + " " + runtimeProblemText(provider.Info, filepath.Base(s.runtimeBinary(runtimeID)))
	}
	if err := runner.CheckRuntimeModel(runtimeID, binding.Model); err != nil {
		return err.Error()
	}
	return ""
}

func (s *Service) listRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := s.team().ListRoles()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	working := map[string][]roleWorking{}
	if tasks, err := s.Store.ListTaskSummaries(); err == nil {
		for _, t := range tasks {
			if t.Parent == nil || t.Archived {
				continue
			}
			if t.Status != "running" && t.Status != "queued" || !s.taskActive(t.ID) {
				continue
			}
			status := t.Status
			if s.userQuestions(&t) > 0 || s.permissions != nil && len(s.permissions.list(t.ID)) > 0 {
				status = "waiting_user"
			}
			working[t.Parent.Role] = append(working[t.Parent.Role], roleWorking{TaskID: t.ID, ParentID: t.Parent.TaskID, Name: t.Goal, Status: status})
		}
	}
	inGroups := map[string]int{}
	if groups, err := s.team().ListGroups(); err == nil {
		for _, g := range groups {
			for _, id := range g.Members {
				inGroups[id]++
			}
		}
	}
	views := make([]roleView, len(roles))
	for i, role := range roles {
		views[i] = roleView{Role: role, Unavailable: s.bindingProblem(r, role.Binding), Working: working[role.ID], Groups: inGroups[role.ID]}
	}
	writeJSON(w, 200, map[string]any{"roles": views})
}

func (s *Service) saveRole(w http.ResponseWriter, r *http.Request) {
	var role team.Role
	if err := decodeJSON(r, &role); err != nil {
		writeError(w, 400, err)
		return
	}
	role.ID = r.PathValue("id")
	if role.ID == "" {
		role.Enabled = true
	}
	if !runner.ValidEffort(role.Binding.Effort) {
		writeError(w, 400, errors.New("推理强度不认识"))
		return
	}
	if !runner.ValidTaskModel(strings.TrimSpace(role.Binding.Model)) {
		writeError(w, 400, errors.New("模型名不合法"))
		return
	}
	if err := s.team().SaveRole(&role); err != nil {
		status := 400
		if errors.Is(err, team.ErrRoleNotFound) {
			status = 404
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, 200, map[string]any{"role": roleView{Role: role, Unavailable: s.bindingProblem(r, role.Binding)}})
}

func (s *Service) deleteRole(w http.ResponseWriter, r *http.Request) {
	if err := s.team().DeleteRole(r.PathValue("id")); err != nil {
		writeError(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Service) listGroups(w http.ResponseWriter, _ *http.Request) {
	groups, err := s.team().ListGroups()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"groups": groups})
}

// createGroup 拉一个群：登记工作目录、群主绑定和成员，再建群聊（群主的对话模式任务）。群聊不预先发消息。
func (s *Service) createGroup(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name        string       `json:"name"`
		WorkspaceID string       `json:"workspace_id,omitempty"`
		Owner       team.Binding `json:"owner"`
		// OwnerRole 是当群主的角色：群主也是一个角色，绑定取它的。
		OwnerRole      string   `json:"owner_role,omitempty"`
		Members        []string `json:"members"`
		PermissionMode string   `json:"permission_mode,omitempty"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	g := &team.Group{Name: input.Name, Owner: input.Owner, Members: input.Members}
	if input.OwnerRole != "" {
		role, err := s.team().LoadRole(input.OwnerRole)
		if err != nil || !role.Enabled {
			writeError(w, 400, errors.New("群主要选一个启用中的角色"))
			return
		}
		g.Owner, g.OwnerRole = role.Binding, role.ID
		members := []string{}
		for _, id := range input.Members {
			if id != role.ID {
				members = append(members, id)
			}
		}
		g.Members = members
	}
	g.Owner.Runtime = runner.TaskRuntimeFor(strings.TrimSpace(g.Owner.Runtime), strings.TrimSpace(g.Owner.Model))
	if err := s.team().NormalizeGroup(g); err != nil {
		writeError(w, 400, err)
		return
	}
	if !runner.ValidEffort(g.Owner.Effort) || !runner.ValidTaskModel(g.Owner.Model) {
		writeError(w, 400, errors.New("群主的模型或推理强度不合法"))
		return
	}
	if problem := s.bindingProblem(r, g.Owner); problem != "" {
		who := "群主"
		if input.OwnerRole != "" {
			if role, err := s.team().LoadRole(input.OwnerRole); err == nil {
				who = "群主「" + role.Name + "」"
			}
		}
		writeError(w, 400, fmt.Errorf("%s现在用不了：%s。在「角色」页给它换一个能用的运行时，或到 设置 → 通用 → 运行时 处理", who, problem))
		return
	}
	mode := input.PermissionMode
	if mode == "" {
		mode = task.DefaultTaskPermissionMode
	}
	if !task.ValidTaskPermissionMode(mode) || mode == "full" && !task.SupportsFullAccess(g.Owner.Runtime) {
		writeError(w, 400, errors.New("权限模式不支持"))
		return
	}
	if input.WorkspaceID != "" && !workspaceAllowed(w, r) {
		return
	}
	workspace, err := s.Store.ResolveTaskWorkspace(input.WorkspaceID)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	if workspace != nil {
		if workspace, err = s.Store.RegisterTaskWorkspace(workspace.Device, workspace.Name, workspace.Path, false); err != nil {
			writeError(w, 400, err)
			return
		}
	}
	g.Workspace = workspace
	if err = s.team().SaveGroup(g); err != nil {
		writeError(w, 400, err)
		return
	}
	chat, err := s.Store.CreateTaskInWorkspace(g.Name, g.Owner.Runtime, workspace)
	if err != nil {
		_ = s.team().DeleteGroup(g.ID)
		writeError(w, 500, err)
		return
	}
	chat.Mode, chat.GroupID, chat.Name = task.TaskModeChat, g.ID, g.Name
	chat.Model, chat.Effort, chat.PermissionMode = g.Owner.Model, g.Owner.Effort, mode
	if err = s.Store.SaveTask(chat); err != nil {
		_ = s.team().DeleteGroup(g.ID)
		writeError(w, 500, err)
		return
	}
	g.ChatTask = chat.ID
	if err = s.team().SaveGroup(g); err != nil {
		writeError(w, 500, err)
		return
	}
	s.publishTask(chat.ID)
	writeJSON(w, 201, map[string]any{"group": g})
}

// groupFolders 把工作空间 id 换成目录记录：已在群里的照旧，新的从工作空间列表里查；去掉重复的路径。
func (s *Service) groupFolders(ids []string, current []task.TaskWorkspace) ([]task.TaskWorkspace, error) {
	if len(ids) > team.MaxFolders {
		return nil, fmt.Errorf("一个群最多添加 %d 个目录", team.MaxFolders)
	}
	known := map[string]task.TaskWorkspace{}
	for _, folder := range current {
		known[folder.ID] = folder
	}
	seen := map[string]bool{}
	list := make([]task.TaskWorkspace, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		folder, ok := known[id]
		if !ok {
			found, err := s.Store.ResolveTaskWorkspace(id)
			if err != nil {
				return nil, err
			}
			if found == nil || found.Managed {
				return nil, errors.New("目录不存在或已移除，请重新选择")
			}
			folder = *found
		}
		key := folder.Device + "\x00" + folder.Path
		if seen[key] {
			continue
		}
		seen[key] = true
		list = append(list, folder)
	}
	return list, nil
}

func (s *Service) updateGroup(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name    *string   `json:"name,omitempty"`
		Members *[]string `json:"members,omitempty"`
		// Folders 是群里添加的目录（工作空间列表里的 id）：整份替换，顺序即显示顺序。
		Folders *[]string `json:"folders,omitempty"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	g, err := s.team().LoadGroup(r.PathValue("id"))
	if err != nil {
		writeError(w, 404, err)
		return
	}
	if input.Name != nil {
		g.Name = *input.Name
	}
	if input.Members != nil {
		g.Members = *input.Members
	}
	if input.Folders != nil {
		if !workspaceAllowed(w, r) {
			return
		}
		if g.Folders, err = s.groupFolders(*input.Folders, g.Folders); err != nil {
			writeError(w, 400, err)
			return
		}
	}
	if err = s.team().NormalizeGroup(g); err != nil {
		writeError(w, 400, err)
		return
	}
	if err = s.team().SaveGroup(g); err != nil {
		writeError(w, 400, err)
		return
	}
	if input.Name != nil && g.ChatTask != "" {
		if chat, err := s.Store.LoadTask(g.ChatTask); err == nil && !s.taskActive(chat.ID) {
			chat.Name = g.Name
			_ = s.Store.SaveTask(chat)
		}
	}
	writeJSON(w, 200, map[string]any{"group": g})
}

// deleteGroup 解散群 = 删数据：群聊、群下任务、成员子任务连同记录、产出和托管工作目录一起删掉，不可恢复
// （用户 2026-11-20：解散群聊直接删除所有数据）；用户自选的工作目录不在任务目录里，不动。在跑的先停下再删，
// 子任务先于父任务、群聊最后，群本身最后从 groups.json 去掉。
func (s *Service) deleteGroup(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.team().LoadGroup(id); err != nil {
		writeError(w, 404, err)
		return
	}
	ids, err := s.groupTaskIDs(id)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	for _, taskID := range ids {
		s.cancelTask(taskID)
	}
	for _, taskID := range ids {
		for i := 0; i < 50 && s.taskActive(taskID); i++ {
			time.Sleep(100 * time.Millisecond)
		}
		// 刚结束的那一轮可能还有收尾的 goroutine 在往目录里写（交代、灰字），删目录会撞上“directory not empty”：隔一会儿再试几次。
		var removeErr error
		for attempt := 0; attempt < 10; attempt++ {
			removeErr = storage.RemoveOwnedRecord(s.Store.Root, "tasks", taskID)
			if removeErr == nil || errors.Is(removeErr, os.ErrNotExist) {
				removeErr = nil
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if removeErr != nil {
			writeError(w, 500, removeErr)
			return
		}
	}
	if err := s.team().DeleteGroup(id); err != nil {
		writeError(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": true, "tasks": len(ids)})
}

// groupTaskIDs 列出解散时要一起删的任务：成员子任务在前（它们挂在父任务的 delegations.json 里），再是群下任务，群聊最后。
func (s *Service) groupTaskIDs(groupID string) ([]string, error) {
	all, err := s.Store.ListTaskSummaries()
	if err != nil {
		return nil, err
	}
	owned := map[string]bool{}
	var children, tasks, chats []string
	for i := range all {
		t := &all[i]
		if t.GroupID != groupID {
			continue
		}
		owned[t.ID] = true
		if t.ChatOnly() {
			chats = append(chats, t.ID)
		} else {
			tasks = append(tasks, t.ID)
		}
	}
	for i := range all {
		t := &all[i]
		if t.Parent != nil && (t.Parent.GroupID == groupID || owned[t.Parent.TaskID]) {
			children = append(children, t.ID)
		}
	}
	return append(append(children, tasks...), chats...), nil
}

// ---- 会话级说明 ----

func shortHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:12]
}

// memberDirectory 写给群主看的成员目录；withID 时带上派活要写的标识。每人带运行时和模型（群主据此分工），派不了的成员写明原因。
func (s *Service) memberDirectory(g *team.Group, withID bool) string {
	roles, _ := s.team().ListRoles()
	var lines []string
	for _, id := range g.Members {
		role := team.RoleByID(roles, id)
		if role == nil || id == g.OwnerRole {
			continue
		}
		line := "- " + role.Name
		if withID {
			line = "- `" + role.ID + "` · " + role.Name
		}
		job := role.Job
		if job == "" {
			job = "（没写职责）"
		}
		line += "：" + job
		if binding := strings.TrimSpace(role.Binding.Runtime); binding != "" {
			if model := strings.TrimSpace(role.Binding.Model); model != "" {
				binding += " · " + model
			}
			line += "（" + binding + "）"
		}
		if !role.Enabled {
			line += "（已停用，暂时派不了）"
		} else if _, err := s.taskProviders(context.Background()).Resolve(runner.TaskRuntimeFor(role.Binding.Runtime, role.Binding.Model)); err != nil {
			line += "（运行时不可用，暂时派不了）"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "（还没有成员，所有事你自己做）"
	}
	return strings.Join(lines, "\n")
}

// groupFolderNote 告诉 Agent 群里另外添加了哪些目录：可以直接读写，路径写完整的。没有就不写。
func (s *Service) groupFolderNote(t *task.Task) string {
	folders := s.Store.GroupFolderList(t)
	if len(folders) == 0 {
		return ""
	}
	lines := make([]string, 0, len(folders))
	for _, folder := range folders {
		lines = append(lines, "- "+folder.Name+"：`"+folder.Path+"`")
	}
	return "\n\n用户在群里添加了这些目录，可以直接读写（写完整路径）：\n" + strings.Join(lines, "\n")
}

// teamBlock 是 task.TaskRuntime.TeamBlock：群聊的群主、群下任务的群主、成员子任务各一段说明。
func (s *Service) teamBlock(t *task.Task, taskDir string) (string, string, string, bool) {
	prompts := s.runtimePrompts()
	if t.Parent != nil {
		roles, _ := s.team().ListRoles()
		roleName, job := t.Parent.Role, ""
		if role := team.RoleByID(roles, t.Parent.Role); role != nil {
			roleName, job = role.Name, role.Job
		}
		groupName := ""
		if g, err := s.team().LoadGroup(t.Parent.GroupID); err == nil {
			groupName = g.Name
		}
		parentName, nodeName, deliverables := t.Parent.TaskID, t.Parent.NodeID, ""
		if parent, _, err := s.Store.LoadTaskFrom(t.Parent.TaskID, 1<<30); err == nil {
			parentName = taskTitle(parent)
			deliverables = s.taskDeliverables(parent)
			for _, node := range parent.Plan {
				if node.ID == t.Parent.NodeID {
					nodeName = nodeTitle(node)
				}
			}
		}
		// 交付目录给的是完整路径，免得按 ~/.milo 去拼（实机 deepseek 拼错后撞沙盒要授权）。
		workspace := "（你自己的 task.json 在 `" + taskDir + "` 下；`~/.milo/tasks/` 里其他文件是 Milo 自己的记录，不要读写）"
		text := prompt.Text(prompts, "member_rules", "group", groupName, "role", roleName, "job", job, "parent", parentName, "node", nodeName, "deliverables", deliverables, "workspace", workspace, "skills", s.memberSkillsNote(t))
		text += s.groupFolderNote(t)
		return "team", shortHash(text), text, true
	}
	if t.GroupID == "" {
		return "", "", "", false
	}
	g, err := s.team().LoadGroup(t.GroupID)
	if err != nil {
		return "", "", "", false
	}
	if t.ChatOnly() {
		// 群聊里开任务时可以直接把项派给成员，所以目录带上派活要写的标识。
		text := prompt.Text(prompts, "group_chat_rules", "group", g.Name, "members", s.memberDirectory(g, true), "task_dir", taskDir, "where", deliverableNote(t))
		text += s.groupFolderNote(t)
		return "team", shortHash(text), text, true
	}
	text := prompt.Text(prompts, "group_task_rules", "group", g.Name, "members", s.memberDirectory(g, true), "max", fmt.Sprint(maxChildren), "deliverables", s.taskDeliverables(t), "where", deliverableNote(t))
	text += s.groupFolderNote(t)
	return "team", shortHash(text), text, true
}

// taskDeliverables 是任务的交付目录（完整路径，以分隔符结尾），和会话规则里的 {{task_dir}}deliverables/ 一致；成员的交付物也放这里。
func (s *Service) taskDeliverables(t *task.Task) string {
	dir, err := s.Store.TaskFilesDir(t)
	if err != nil {
		if t.Workspace != nil {
			return ".milo/tasks/" + t.ID + "/deliverables/"
		}
		return ".milo/deliverables/"
	}
	if clientpath.IsWindows(dir) {
		return clientpath.Join(dir, "deliverables") + `\`
	}
	return clientpath.Join(dir, "deliverables") + "/"
}

// managedWorkspace 判断任务是不是在 Milo 自己管的默认目录里做：那里的路径用户看不到，产出只能从界面上的「结果」打开。
func managedWorkspace(t *task.Task) bool {
	return t.Workspace == nil || t.Workspace.Managed
}

// deliverableNote 告诉群主回复里怎么指路：用户自己选的目录可以写相对路径；默认工作空间里只说“在结果里”。
func deliverableNote(t *task.Task) string {
	if managedWorkspace(t) {
		return "这个群用的是 Milo 的默认工作空间，用户看不到里面的路径：产出登记进 `outputs` 后用户从任务卡和进度上的「结果」打开，回复里写“在结果里”，不写路径。"
	}
	return "产出写相对工作目录的路径，用户能直接打开。"
}

func taskTitle(t *task.Task) string {
	if strings.TrimSpace(t.Name) != "" {
		return t.Name
	}
	return clipRunes(strings.TrimSpace(t.Goal), 40)
}

func nodeTitle(node task.MilestoneUpdate) string {
	for _, value := range []string{node.Name, node.Title, node.ID} {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return node.ID
}

// ---- 派活记录 ----

// delegationsFile 是父任务目录里的 delegations.json：每一项派出去的子任务。
// 父任务执行时它的记录由那一轮持有，派活的记录因此单独存放，不和那一轮抢着写。
type delegationsFile struct {
	Items map[string]task.TaskDelegation `json:"items"`
}

func (s *Service) delegationsPath(taskID string) (string, error) {
	dir, err := s.Store.TaskDir(taskID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "delegations.json"), nil
}

func (s *Service) readDelegations(taskID string) map[string]task.TaskDelegation {
	path, err := s.delegationsPath(taskID)
	if err != nil {
		return map[string]task.TaskDelegation{}
	}
	data, err := os.ReadFile(path)
	var file delegationsFile
	if err == nil {
		_ = json.Unmarshal(data, &file)
	}
	if file.Items == nil {
		file.Items = map[string]task.TaskDelegation{}
	}
	return file.Items
}

// editDelegations 串行读改写一个任务的派活记录。
func (s *Service) editDelegations(taskID string, edit func(items map[string]task.TaskDelegation) bool) error {
	s.delegationMu.Lock()
	defer s.delegationMu.Unlock()
	items := s.readDelegations(taskID)
	if !edit(items) {
		return nil
	}
	path, err := s.delegationsPath(taskID)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(delegationsFile{Items: items}, "", "  ")
	if err != nil {
		return err
	}
	return storage.SyncWrite(path, data, 0600)
}

// childState 从子任务的状态推算派活状态。
func (s *Service) childState(child *task.Task, record task.TaskDelegation) string {
	if s.taskActive(child.ID) {
		if s.userQuestions(child) > 0 || s.permissions != nil && len(s.permissions.list(child.ID)) > 0 {
			return "waiting_user"
		}
		if child.Status == "queued" {
			return "starting"
		}
		return "running"
	}
	switch child.Status {
	case "failed", "interrupted":
		return "failed"
	case "cancelled", "stopped":
		return "stopped"
	case "idle":
		return "starting"
	}
	if record.State == "stopped" {
		return "stopped"
	}
	if child.PlanState() == task.PlanBlocked {
		return "waiting_user"
	}
	return "finished"
}

// childFinalState 按子任务一轮结束时的状态记派活状态：出错、被停、停在等用户的项上，否则算做完了。
func childFinalState(child *task.Task) string {
	switch child.Status {
	case "failed", "interrupted":
		return "failed"
	case "cancelled", "stopped":
		return "stopped"
	}
	if child.PlanState() == task.PlanBlocked {
		return "waiting_user"
	}
	return "finished"
}

func planSteps(plan []task.MilestoneUpdate) *task.StepProgress {
	if len(plan) == 0 {
		return nil
	}
	steps := &task.StepProgress{Total: len(plan)}
	for _, node := range plan {
		if task.NodeFinished(node.Status) {
			steps.Done++
		}
	}
	return steps
}

// projectDelegations 把派活记录挂到投影里的清单项上，界面据此画角色行和子进度。
func (s *Service) projectDelegations(t task.Task) task.Task {
	if t.GroupID == "" || t.ChatOnly() || t.Parent != nil || len(t.Plan) == 0 {
		return t
	}
	items := s.readDelegations(t.ID)
	plan := make([]task.MilestoneUpdate, len(t.Plan))
	copy(plan, t.Plan)
	for i := range plan {
		plan[i].Delegation = nil
		record, ok := items[plan[i].ID]
		if !ok {
			continue
		}
		if record.TaskID != "" {
			if child, _, err := s.Store.LoadTaskFrom(record.TaskID, 1<<30); err == nil && (child.Parent == nil || child.Parent.NodeID == plan[i].ID) {
				record.State = s.childState(child, record)
				record.Steps = planSteps(child.Plan)
			}
		}
		if task.NodeFinished(plan[i].Status) && !s.taskActive(record.TaskID) {
			// 群主已经验收了这一项：成员那边停在哪都算做好了。
			record.State = "finished"
		}
		plan[i].Delegation = &record
	}
	t.Plan = plan
	return t
}

// ---- 观察：派活和子任务进度 ----

type teamWatch struct {
	mu      sync.Mutex
	pending map[string]bool
}

var teamWatchState = &teamWatch{pending: map[string]bool{}}

// taskChanged 是任务存储的变化回调：照常通知界面，并在稍后检查群任务有没有新的派活请求、子任务有没有进展。
func (s *Service) taskChanged(id string) {
	s.publishTask(id)
	teamWatchState.mu.Lock()
	if teamWatchState.pending[id] {
		teamWatchState.mu.Unlock()
		return
	}
	teamWatchState.pending[id] = true
	teamWatchState.mu.Unlock()
	time.AfterFunc(300*time.Millisecond, func() {
		teamWatchState.mu.Lock()
		delete(teamWatchState.pending, id)
		teamWatchState.mu.Unlock()
		s.observeTeamTask(id)
	})
}

func (s *Service) observeTeamTask(id string) {
	t, _, err := s.Store.LoadTaskFrom(id, 1<<30)
	if err != nil {
		return
	}
	if t.Parent != nil {
		// 子任务有进展：父任务的进度图跟着变。
		s.publishTask(t.Parent.TaskID)
		return
	}
	if t.GroupID != "" && !t.ChatOnly() {
		s.reconcileDelegations(t)
	}
}

var startMu sync.Mutex

// reconcileDelegations 按群主写的 delegate 起子任务：每项一次、同时最多 maxChildren 个，超出的等前面结束后再起。
// 群主删掉 delegate 再写新的就是重派：旧的子任务停下，按新说明另起。
func (s *Service) reconcileDelegations(t *task.Task) {
	startMu.Lock()
	defer startMu.Unlock()
	g, err := s.team().LoadGroup(t.GroupID)
	if err != nil {
		return
	}
	items := s.readDelegations(t.ID)
	// 成员交回的产出由 Milo 合并进群主的 outputs，群主验收时不用再登记（实测它为此要读写几次 task.json）。
	for nodeID, record := range items {
		if record.TaskID != "" && record.State == "finished" && !record.OutputsAdopted && s.adoptMemberOutputs(t, nodeID, record) {
			record.OutputsAdopted = true
			items[nodeID] = record
		}
	}
	// 群主写给成员的话先送出去（回答成员的提问、中途改要求）。
	s.deliverOwnerMessages(t, items)
	s.deliverOwnerReviews(t, items)
	running := 0
	for _, record := range items {
		if record.TaskID != "" && s.taskActive(record.TaskID) {
			running++
		}
	}
	for _, node := range t.Plan {
		request := node.Delegate
		record, exists := items[node.ID]
		if request == nil || task.NodeFinished(node.Status) {
			continue
		}
		brief := strings.TrimSpace(request.Brief)
		if exists && record.Brief == brief && record.Role == request.Role {
			continue
		}
		if running >= maxChildren {
			return
		}
		// 同一个成员、原来的子任务还在（停了、出错或在做）：新说明当成群主的话送进去接着做，不另起一个从头来
		// （用户 11-21：G 和 C 应该是多轮对话续做，不是重派）。换了成员才取消旧的、新起一个。
		if exists && record.TaskID != "" && record.Role == request.Role && s.resumeDelegation(t, g, node, record, brief) {
			running++
			continue
		}
		if exists && record.TaskID != "" {
			s.cancelTask(record.TaskID)
		}
		if s.startDelegation(t, g, node, *request) {
			running++
		}
	}
}

// startDelegation 用成员角色的绑定为一项建子任务并启动；派不了时记下原因，把原因作为事实交给父任务的群主。
func (s *Service) startDelegation(parent *task.Task, g *team.Group, node task.MilestoneUpdate, request task.DelegateRequest) bool {
	brief := strings.TrimSpace(request.Brief)
	fail := func(reason string) bool {
		_ = s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
			now := s.Now().UTC()
			items[node.ID] = task.TaskDelegation{Role: request.Role, Name: request.Role, Brief: brief, StartedAt: now, FinishedAt: &now, State: "failed", Reason: reason, Reported: true}
			return true
		})
		s.deliverTeamMessage(parent.ID, fmt.Sprintf("【派活没成】「%s」没能交给 `%s`：%s。改派给别的成员或自己做。", nodeTitle(node), request.Role, reason), &task.EventOrigin{Kind: "member", ID: request.Role, Title: request.Role})
		return false
	}
	isMember := false
	for _, id := range g.Members {
		isMember = isMember || id == request.Role
	}
	role, err := s.team().LoadRole(request.Role)
	if err != nil || !isMember {
		return fail("群里没有这个成员")
	}
	if !role.Enabled {
		return fail("这个成员已停用")
	}
	if brief == "" {
		return fail("brief 是空的")
	}
	runtimeID := runner.TaskRuntimeFor(role.Binding.Runtime, role.Binding.Model)
	if _, err = s.taskProviders(context.Background()).Resolve(runtimeID); err != nil {
		return fail("它的运行时现在用不了（" + task.LocalizeError(err, "zh-CN").Error() + "）")
	}
	// 同一个成员在这件任务里已经交回过一件、现在空着：新活接着交给它原来那段对话（用户 12-10：
	// 同一个「开发」每接一件就新开对话，看着像新加的角色，也记不得上一件做过什么）。同时在做的不复用，各开各的。
	if s.reuseMemberSession(parent, g, node, role, runtimeID, brief, request.Inputs) {
		return true
	}
	child, err := s.Store.CreateTaskSharingWorkspace(nodeTitle(node), runtimeID, s.sharedWorkspace(parent))
	if err != nil {
		return fail(err.Error())
	}
	child.Mode = ""
	child.GroupID = g.ID
	child.Parent = &task.TaskParent{GroupID: g.ID, TaskID: parent.ID, NodeID: node.ID, Role: role.ID}
	child.Name = nodeTitle(node)
	child.Model, child.Effort = role.Binding.Model, role.Binding.Effort
	// 权限跟随它所在的任务；运行时没有那一档时退回默认。
	child.PermissionMode = parent.EffectivePermissionMode()
	if child.PermissionMode == "full" && !task.SupportsFullAccess(runtimeID) {
		child.PermissionMode = task.DefaultTaskPermissionMode
	}
	if err = s.Store.SaveTask(child); err != nil {
		return fail(err.Error())
	}
	now := s.Now().UTC()
	_ = s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
		items[node.ID] = task.TaskDelegation{TaskID: child.ID, Role: role.ID, Name: role.Name, Glyph: role.Avatar.Glyph, Color: role.Avatar.Color,
			Runtime: runtimeID, Model: role.Binding.Model, Brief: brief, StartedAt: now, State: "starting"}
		return true
	})
	message := "群主交给你的说明：\n\n" + brief
	if len(request.Inputs) > 0 {
		message += "\n\n要用到的文件（相对工作目录）：\n- " + strings.Join(request.Inputs, "\n- ")
	}
	event := task.AutonomousEvent{Kind: "user", Text: message, Origin: &task.EventOrigin{Kind: "owner", ID: parent.ID, Title: taskTitle(parent)}}
	if err = s.startTaskRun(automationRequest(child.ID, ""), child.ID, &event, nil); err != nil {
		_ = s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
			record := items[node.ID]
			record.State, record.Reason, record.Reported, record.FinishedAt = "failed", err.Error(), true, &now
			items[node.ID] = record
			return true
		})
		s.deliverTeamMessage(parent.ID, fmt.Sprintf("【派活没成】%s 没能开始做「%s」：%s。改派或自己做。", role.Name, nodeTitle(node), runner.SafeToolEvidence(err.Error())), &task.EventOrigin{Kind: "member", ID: role.ID, Title: role.Name})
		return false
	}
	// 群聊里这个任务的话题下记一行灰字：成员接了哪一项；父任务页记一笔“派给谁、交代了什么”。
	go s.noteTopic(g.ID, task.AutonomousEvent{Kind: "group_note", Text: "接了「" + nodeTitle(node) + "」", Origin: &task.EventOrigin{Kind: "member", ID: role.ID, Title: role.Name, Topic: parent.ID}})
	s.noteCoordination(parent.ID, "delegate", role.ID, role.Name, child.ID, "「"+nodeTitle(node)+"」\n"+brief)
	s.publishTask(parent.ID)
	return true
}

// reuseMemberSession 把新的一项交给这个成员在同一件任务里已经交回、现在空着的子任务，接着那段对话做。
// 子任务改挂到新的一项上（成员交代、验收都按新项走）；旧的那项记录不动，界面上仍是「做完了」。
// 找不到可复用的（没做过、还在做、运行时换了）返回 false，由调用方照常新开。
func (s *Service) reuseMemberSession(parent *task.Task, g *team.Group, node task.MilestoneUpdate, role *team.Role, runtimeID, brief string, inputs []string) bool {
	finished := map[string]bool{}
	for _, item := range parent.Plan {
		finished[item.ID] = task.NodeFinished(item.Status)
	}
	var reuse *task.Task
	var reuseAt time.Time
	for nodeID, record := range s.readDelegations(parent.ID) {
		if nodeID == node.ID || record.Role != role.ID || record.TaskID == "" || record.State != "finished" || !finished[nodeID] || s.taskActive(record.TaskID) {
			continue
		}
		child, err := s.Store.LoadTask(record.TaskID)
		// 子任务已经改挂到别的项上（被复用过）时，以它现在挂的那一项为准，别抢。
		if err != nil || child.Parent == nil || child.Parent.NodeID != nodeID || child.EffectiveRuntime() != runtimeID {
			continue
		}
		// 同一个角色有几段空着的对话时，接最近交回的那段（它记得的最新）。
		at := time.Time{}
		if record.FinishedAt != nil {
			at = *record.FinishedAt
		}
		if reuse == nil || at.After(reuseAt) {
			reuse, reuseAt = child, at
		}
	}
	if reuse == nil {
		return false
	}
	unlock, err := storage.LockRecord(s.Store.Root, "tasks", reuse.ID, true)
	if err != nil {
		return false
	}
	child, err := s.Store.LoadTask(reuse.ID)
	if err != nil {
		unlock()
		return false
	}
	child.Parent.NodeID = node.ID
	child.Name = nodeTitle(node)
	err = s.Store.SaveTask(child)
	unlock()
	if err != nil {
		return false
	}
	now := s.Now().UTC()
	_ = s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
		items[node.ID] = task.TaskDelegation{TaskID: child.ID, Role: role.ID, Name: role.Name, Glyph: role.Avatar.Glyph, Color: role.Avatar.Color,
			Runtime: runtimeID, Model: role.Binding.Model, Brief: brief, StartedAt: now, State: "starting"}
		return true
	})
	message := "上一件已经交回了，群主又交给你一件新的：\n\n" + brief
	if len(inputs) > 0 {
		message += "\n\n要用到的文件（相对工作目录）：\n- " + strings.Join(inputs, "\n- ")
	}
	go s.deliverTeamMessage(child.ID, message, &task.EventOrigin{Kind: "owner", ID: parent.ID, Title: taskTitle(parent)})
	go s.noteTopic(g.ID, task.AutonomousEvent{Kind: "group_note", Text: "接了「" + nodeTitle(node) + "」", Origin: &task.EventOrigin{Kind: "member", ID: role.ID, Title: role.Name, Topic: parent.ID}})
	s.noteCoordination(parent.ID, "delegate", role.ID, role.Name, child.ID, "「"+nodeTitle(node)+"」\n"+brief)
	s.publishTask(parent.ID)
	return true
}

// sharedWorkspace 是群下任务和成员子任务要用的目录：和来源任务同一个工作目录；
// 来源没选目录时就是它自己的默认目录（Milo 管理的，不登记到工作空间列表）。
func (s *Service) sharedWorkspace(source *task.Task) *task.TaskWorkspace {
	if source.Workspace != nil {
		copy := *source.Workspace
		return &copy
	}
	dir, err := s.Store.TaskDir(source.ID)
	if err != nil {
		return nil
	}
	path := filepath.Join(dir, "workspace")
	if os.MkdirAll(path, 0700) != nil {
		return nil
	}
	// 执行前会核对目录没有变化，按解析后的真实路径记录（macOS 的 /var 是 /private/var 的链接）。
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return &task.TaskWorkspace{Name: "任务目录", Path: path, Managed: true, UpdatedAt: s.Now().UTC()}
}

// waitingMembers 是一个群下任务里此刻在等用户的成员名字：子任务有提问或待批准，或者停在等用户的项上。
func (s *Service) waitingMembers(taskID string) []string {
	var names []string
	for _, record := range s.readDelegations(taskID) {
		if record.TaskID == "" || record.State == "finished" && record.Reported {
			continue
		}
		waiting := s.questionState().attention(record.TaskID) > 0 && !s.ownerHolds(record.TaskID, taskID) || s.permissions != nil && len(s.permissions.list(record.TaskID)) > 0
		if !waiting && !s.taskActive(record.TaskID) {
			if child, _, err := s.Store.LoadTaskFrom(record.TaskID, 1<<30); err == nil {
				waiting = child.PlanState() == task.PlanBlocked
			}
		}
		if waiting {
			names = append(names, record.Name)
		}
	}
	return names
}

// syncTeamBinding 让群里的任务用角色当前的绑定干活：群聊和群下任务跟群主角色，成员子任务跟成员角色。
// 每轮开始前（持有执行租约时）校正一次：运行时变了就像用户换运行时一样切换（会话各自暂存），只是模型或推理强度变了就直接改。
// 角色的运行时此刻用不了（没装、没登录）时不切，照旧用任务现在的，不让这一轮卡住。
func (s *Service) syncTeamBinding(t *task.Task, providers task.TaskProviders) error {
	if t.GroupID == "" {
		return nil
	}
	var binding team.Binding
	if t.Parent != nil {
		role, err := s.team().LoadRole(t.Parent.Role)
		if err != nil {
			return nil
		}
		binding = role.Binding
	} else {
		g, err := s.team().LoadGroup(t.GroupID)
		if err != nil {
			return nil
		}
		binding = g.Owner
		if g.OwnerRole != "" {
			if role, err := s.team().LoadRole(g.OwnerRole); err == nil {
				binding = role.Binding
			}
		}
	}
	model, effort := strings.TrimSpace(binding.Model), strings.TrimSpace(binding.Effort)
	runtimeID := runner.TaskRuntimeFor(strings.TrimSpace(binding.Runtime), model)
	if runtimeID == "" {
		return nil
	}
	if runtimeID != t.EffectiveRuntime() {
		if _, err := providers.Resolve(runtimeID); err != nil {
			return nil
		}
		if err := s.Store.SwitchTaskRuntime(t, runtimeID, model, effort); err != nil && !errors.Is(err, task.ErrSameRuntime) {
			return err
		}
		return nil
	}
	// 同一个运行时：模型和推理强度随角色走，这一轮开始时随事件一起落盘。
	t.Model, t.Effort = model, effort
	return nil
}

// cancelTask 停下一个任务正在进行的这一轮。
func (s *Service) cancelTask(id string) {
	key := filepath.Join(s.DataDir, "task:"+id)
	s.turns.mu.Lock()
	if cancel := s.turns.jobs[key]; cancel != nil {
		cancel(task.ErrTaskStoppedByUser)
	}
	s.turns.mu.Unlock()
}

// stopChildren 在父任务被停下时连带停下它派出去的子任务。
func (s *Service) stopChildren(parentID string) {
	for _, record := range s.readDelegations(parentID) {
		if record.TaskID != "" {
			s.cancelTask(record.TaskID)
		}
	}
}

// ---- 一轮结束后 ----

// teamTurnFinished 在任务的这一轮结束（仍持有租约）时调用：群聊里群主请求开任务就建任务；
// 子任务停下就把交代发给父任务的群主；群下任务做好了或停了就在群聊里记一行灰字（不唤醒群主）。返回释放租约后要做的事。
func (s *Service) teamTurnFinished(t *task.Task, locale string) func() {
	switch {
	case t.Parent != nil:
		return s.reportChild(t)
	case t.GroupID != "" && t.ChatOnly() && t.OpenTask != nil:
		request := *t.OpenTask
		if err := s.Store.ClearTaskOpenRequest(t); err != nil {
			return nil
		}
		return s.openGroupTask(t, request, locale)
	case t.GroupID != "" && t.ChatOnly() && t.Forward != nil:
		request := *t.Forward
		if err := s.Store.ClearTaskForwardRequest(t); err != nil {
			return nil
		}
		forward, mirror := s.forwardToTopic(t, request), s.topicMirror(t)
		return func() {
			if mirror != nil {
				mirror()
			}
			if forward != nil {
				forward()
			}
		}
	case t.GroupID != "" && t.ChatOnly():
		// 群聊这一轮还没结束（仍持有租约），现在往群聊里写事件会被攒进 notes 等下一轮；要写的都放到租约释放后做。
		var after []func()
		if mirror := s.topicMirror(t); mirror != nil {
			after = append(after, mirror)
		}
		// 群聊只商量：这一轮动手干了活又没开任务（实机：Grok 群主查了 20 次飞书把总结写在群里；Haiku 群主写了贪吃蛇再跑一次检查，
		// 只用了 2 次工具）。等这一轮结束再补一轮 Milo 的提醒，让它把刚才的活开成任务；Milo 自己提醒开的那一轮不再提醒，免得打转。
		if work, nudged := chatTurnWork(t); work.needsNudge() && !nudged {
			text := fmt.Sprintf(chatNudgeAfter, work.String())
			after = append(after, func() { s.deliverTeamMessage(t.ID, text, miloOrigin()) })
		}
		if len(after) == 0 {
			return nil
		}
		return func() {
			for _, step := range after {
				step()
			}
		}
	case t.GroupID != "" && !t.ChatOnly():
		return s.noteGroupTask(t)
	}
	return nil
}

// openGroupTask 按群主的请求建一个挂在群下的成果模式任务（继承群主绑定、工作目录），在群聊里插一张任务卡。
func (s *Service) openGroupTask(chat *task.Task, request task.TaskOpenRequest, locale string) func() {
	g, err := s.team().LoadGroup(chat.GroupID)
	if err != nil {
		return nil
	}
	created, err := s.Store.CreateTaskSharingWorkspace(request.Goal, chat.EffectiveRuntime(), s.sharedWorkspace(chat))
	if err != nil {
		_ = s.Store.TaskEvent(chat, task.AutonomousEvent{Kind: "system", Text: "没能开任务「" + request.Goal + "」：" + err.Error()})
		return nil
	}
	created.Mode, created.GroupID, created.Name = "", g.ID, request.Name
	created.Model, created.Effort, created.PermissionMode = chat.Model, chat.Effort, chat.EffectivePermissionMode()
	// 群聊里已经定好的清单直接写进任务文档：派给成员的项标在做，Milo 观察到文档就起成员。
	if len(request.Items) > 0 {
		err = s.Store.EditTaskDocument(created, func(fields map[string]json.RawMessage) error {
			plan := make([]map[string]any, 0, len(request.Items))
			for _, item := range request.Items {
				depends := item.DependsOn
				if depends == nil {
					depends = []string{}
				}
				entry := map[string]any{"id": item.ID, "name": item.Name, "depends_on": depends, "status": task.NodePending, "origin": "user"}
				if item.Outcome != "" {
					entry["outcome"] = item.Outcome
				}
				if item.Delegate != nil {
					entry["delegate"], entry["status"] = item.Delegate, task.NodeInProgress
				}
				plan = append(plan, entry)
			}
			data, err := json.Marshal(plan)
			fields["plan"] = data
			return err
		})
	}
	if err == nil {
		err = s.Store.SaveTask(created)
	}
	if err != nil {
		_ = s.Store.TaskEvent(chat, task.AutonomousEvent{Kind: "system", Text: "没能开任务「" + request.Goal + "」：" + err.Error()})
		return nil
	}
	_ = s.Store.TaskEvent(chat, task.AutonomousEvent{Kind: "group_task", Text: request.Goal, Origin: &task.EventOrigin{Kind: "task", ID: created.ID, Title: taskTitle(created)}})
	message := request.Goal
	if request.Context != "" {
		message += "\n\n群聊里用户说的和已确认的约束：\n" + request.Context
	}
	event := task.AutonomousEvent{Kind: "user", Text: message, Origin: &task.EventOrigin{Kind: "group", ID: chat.ID, Title: g.Name}}
	// 每一项都派给了成员：群主不必先跑一轮。用户的话记进对话（成员交回来时随它的交代一起发给群主），
	// 文档里的派活请求由观察者接手，马上起成员。
	allDelegated := len(request.Items) > 0
	for _, item := range request.Items {
		allDelegated = allDelegated && item.Delegate != nil
	}
	return func() {
		if allDelegated {
			if latest, loadErr := s.Store.LoadTask(created.ID); loadErr == nil {
				_ = s.Store.TaskEvent(latest, event)
			}
			return
		}
		if err := s.startTaskRun(automationRequest(created.ID, locale), created.ID, &event, nil); err != nil {
			if latest, loadErr := s.Store.LoadTask(created.ID); loadErr == nil {
				_ = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "failed", Text: "任务没能开始：" + runner.SafeToolEvidence(err.Error())})
			}
		}
	}
}

// reportChild 把子任务这一轮的交代发给父任务的群主，并起排队中的派活。
func (s *Service) reportChild(child *task.Task) func() {
	parentID, nodeID := child.Parent.TaskID, child.Parent.NodeID
	var record task.TaskDelegation
	_ = s.editDelegations(parentID, func(items map[string]task.TaskDelegation) bool {
		current, ok := items[nodeID]
		if !ok || current.TaskID != child.ID {
			return false
		}
		now := s.Now().UTC()
		current.FinishedAt = &now
		// 这时子任务的那一轮还在执行表里，不能按“活着”算，按它结束时的状态记。
		current.State = childFinalState(child)
		if child.Status == "cancelled" && current.State == "stopped" && current.Reason == "" {
			current.Reason = "被用户停下"
		}
		current.Reported = true
		items[nodeID] = current
		record = current
		return true
	})
	if record.TaskID == "" {
		return nil
	}
	text := childReport(child, record)
	origin := &task.EventOrigin{Kind: "member", ID: record.Role, Title: record.Name}
	// 群聊里这个任务的话题下记一行灰字：成员做完了 / 停下了哪一项；停在等用户的地方由它的提问本身出现在话题里。
	verdict := map[string]string{"finished": "做完了", "failed": "出错停下了", "stopped": "被停下了"}[record.State]
	item := nodeTitle(task.MilestoneUpdate{ID: nodeID, Name: child.Name})
	return func() {
		if verdict != "" {
			s.noteTopic(groupOf(child), task.AutonomousEvent{Kind: "group_note", Text: verdict + "「" + item + "」", Origin: &task.EventOrigin{Kind: "member", ID: record.Role, Title: record.Name, Topic: parentID}})
		}
		// 用户自己停掉的成员：这是用户的决定，不叫群主来重派（实机：群主一被叫醒就重派、成员又跑起来）。
		// 记一行灰字、记录标停下就够了；用户想接着做会在话题里说，群主再用 messages 唤醒它。
		if child.Status == "cancelled" {
			return
		}
		s.deliverTeamMessage(parentID, text, origin)
		if parent, _, err := s.Store.LoadTaskFrom(parentID, 1<<30); err == nil {
			s.reconcileDelegations(parent)
		}
	}
}

// childReport 是发给群主的成员交代：只有事实——谁、哪一项、结果怎样、清单结果和它最后的回复。
func childReport(child *task.Task, record task.TaskDelegation) string {
	verdict := map[string]string{"finished": "做完了", "failed": "出错停下了", "stopped": "被停下了", "waiting_user": "停在等用户的地方"}[record.State]
	if verdict == "" {
		verdict = "这一轮结束了"
	}
	// 人话优先（用户 11-21：交代太长、实际用户不会看）：第一行是谁做完了什么，紧接着是它自己的话；
	// 各项结果一项一行写成句子，不放 JSON；给群主的提醒只在停了的时候写一句，验收怎么做规则里已有。
	var b strings.Builder
	fmt.Fprintf(&b, "【成员交代】%s（%s）%s「%s」。\n", record.Name, record.Runtime, verdict, nodeTitle(task.MilestoneUpdate{ID: child.Parent.NodeID, Name: child.Name}))
	if record.Reason != "" {
		b.WriteString("原因：" + record.Reason + "\n")
	}
	for i := len(child.Events) - 1; i >= 0; i-- {
		if child.Events[i].Kind == "proposal" && strings.TrimSpace(child.Events[i].Text) != "" {
			b.WriteString(clipRunes(strings.TrimSpace(child.Events[i].Text), 1500) + "\n")
			break
		}
	}
	// 交付了哪些文件：群主按这个清单打开抽查，不用再去找（Milo 已把它们合并进群主的 outputs）。
	if outputs := task.TaskProjection(child).Outputs; len(outputs) > 0 {
		var files []string
		for _, output := range outputs {
			if output.Status == "missing" || output.Status == "invalid" {
				continue
			}
			switch {
			case output.Path != "":
				files = append(files, output.Path)
			case output.URL != "":
				files = append(files, output.URL)
			}
		}
		if len(files) > 0 {
			b.WriteString("交付：" + strings.Join(files, "、") + "（已登记进你的 outputs）\n")
		}
	}
	if len(child.Plan) > 0 {
		b.WriteString("各项：\n")
	}
	for _, node := range child.Plan {
		status := map[string]string{"completed": "做完了", "reported": "做完了", "in_progress": "做了一半", "pending": "没开始", "blocked": "卡住了", "not_applicable": "不用做", "skipped": "没做"}[node.Status]
		if status == "" {
			status = node.Status
		}
		line := nodeTitle(node) + "：" + status
		if node.Result != nil {
			result := task.ParseNodeResult(node.Result)
			parts := []string{}
			if result.Delivered != "" {
				parts = append(parts, "交付 "+clipRunes(result.Delivered, 200))
			}
			if result.Decided != "" {
				parts = append(parts, "替用户定了 "+clipRunes(result.Decided, 200))
			}
			if result.Limits != "" {
				parts = append(parts, "没覆盖 "+clipRunes(result.Limits, 200))
			}
			if result.Skipped != "" {
				parts = append(parts, "没做 "+clipRunes(result.Skipped, 120))
			}
			if result.NeedsYou != "" {
				parts = append(parts, "要用户定 "+clipRunes(result.NeedsYou, 120))
			}
			if len(parts) > 0 {
				line += "。" + strings.Join(parts, "；")
			}
		}
		b.WriteString("- " + line + "\n")
		// 证据摊开给群主：它验收先看这些，对得上就不用自己再跑一遍。
		for _, evidence := range nodeEvidenceLines(node.Result) {
			b.WriteString("  " + evidence + "\n")
		}
	}
	b.WriteString(childSideNotes(child))
	if record.State == "failed" || record.State == "stopped" {
		b.WriteString("你决定：用 messages 让它接着做（它的会话还在）、换个成员重派，或者自己接着做。\n")
	}
	fmt.Fprintf(&b, "子任务：%s", child.ID)
	return b.String()
}

// adoptMemberOutputs 把成员子任务登记的产出合并进父任务的 outputs：路径相同的不重复，新加的挂在派它的那一项下。
// 成员和群主共用一个工作目录，路径不用换算。合并成功后在派活记录上标 OutputsAdopted。
func (s *Service) adoptMemberOutputs(parent *task.Task, nodeID string, record task.TaskDelegation) bool {
	child, err := s.Store.LoadTask(record.TaskID)
	if err != nil {
		return false
	}
	outputs := task.TaskProjection(child).Outputs
	if len(outputs) == 0 {
		return s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
			current, ok := items[nodeID]
			if !ok {
				return false
			}
			current.OutputsAdopted = true
			items[nodeID] = current
			return true
		}) == nil
	}
	err = s.Store.EditTaskDocument(parent, func(fields map[string]json.RawMessage) error {
		var existing []map[string]any
		if raw, ok := fields["outputs"]; ok && len(raw) > 0 {
			_ = json.Unmarshal(raw, &existing)
		}
		have := map[string]bool{}
		for _, item := range existing {
			for _, key := range []string{"path", "url", "id"} {
				if value, _ := item[key].(string); value != "" {
					have[key+":"+value] = true
				}
			}
		}
		for _, output := range outputs {
			if output.Status == "missing" || output.Status == "invalid" {
				continue
			}
			if output.Path != "" && have["path:"+output.Path] || output.URL != "" && have["url:"+output.URL] {
				continue
			}
			id := output.ID
			if id == "" || have["id:"+id] {
				id = nodeID + "-" + shortTaskID(child.ID) + "-" + fmt.Sprint(len(existing)+1)
			}
			entry := map[string]any{"id": id, "type": output.Type, "node_id": nodeID}
			if output.Title != "" {
				entry["title"] = output.Title
			}
			if output.Path != "" {
				entry["path"] = output.Path
				have["path:"+output.Path] = true
			}
			if output.URL != "" {
				entry["url"] = output.URL
				have["url:"+output.URL] = true
			}
			if output.Text != "" {
				entry["text"] = output.Text
			}
			have["id:"+id] = true
			existing = append(existing, entry)
		}
		data, err := json.Marshal(existing)
		if err != nil {
			return err
		}
		fields["outputs"] = data
		return nil
	})
	if err != nil {
		return false
	}
	_ = s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
		current, ok := items[nodeID]
		if !ok {
			return false
		}
		current.OutputsAdopted = true
		items[nodeID] = current
		return true
	})
	s.publishTask(parent.ID)
	return true
}

// noteCoordination 在父任务的对话里记一笔群主怎么指挥成员（派了、说了、验收了），kind 是 delegate / message / review，
// Topic 带成员子任务的 id 方便点进去看过程。不是给模型的消息（kind 不是 user），只给用户看（用户 11-21：B“G 指导不同角色的过程”看不懂）。
func (s *Service) noteCoordination(parentID, kind, roleID, roleName, childID, text string) {
	event := task.AutonomousEvent{Kind: "coordination", Time: s.Now().UTC(), Text: strings.TrimSpace(text), Origin: &task.EventOrigin{Kind: kind, ID: roleID, Title: roleName, Topic: childID}}
	go s.noteGroupChat(parentID, event)
}

// deliverTeamMessage 把 Milo 转达的事实送给一个任务的 Agent：正在跑就插话，插不进就排队，没在跑就开一轮。
func (s *Service) deliverTeamMessage(id, text string, origin *task.EventOrigin) bool {
	event := task.AutonomousEvent{Kind: "user", Text: text, Origin: origin}
	for attempt := 0; attempt < 20; attempt++ {
		if s.taskActive(id) {
			if s.steerTask(id, event, nil) == nil || s.queueTaskMessage(id, text, nil, nil, origin) {
				return true
			}
		} else {
			err := s.startTaskRun(automationRequest(id, ""), id, &event, nil)
			if err == nil || !errors.Is(err, storage.ErrBusy) {
				return err == nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// ---- 群聊只商量：盯着群主别在群里干活 ----

const (
	chatNudgeMid   = "【Milo】你在群聊里自己动手干活了（写了 task.json 以外的文件，或查资料、跑命令不止一次）。群聊只商量，要查、要写的活开任务交给成员：现在就在 task.json 写 task（素材、已经查到的和要查的命令都写进 brief），一句话告诉用户开了什么、交给谁，结束这一轮；别在群聊里继续查或写。"
	chatNudgeAfter = "【Milo】刚才这一轮你在群聊里%s，没有开任务。群聊只商量，活在任务里：把刚才做的事开成任务交给成员（素材、已经查到的东西和要查的命令都写进 brief），只回一句开了什么、交给谁。"
)

func miloOrigin() *task.EventOrigin { return &task.EventOrigin{Kind: "system", Title: "Milo"} }

func isMiloNudge(e task.AutonomousEvent) bool {
	return e.Kind == "user" && e.Origin != nil && e.Origin.Kind == "system" && e.Origin.Title == "Milo"
}

// teamToolUsed 是 TaskRuntime.ToolUsed：群聊的群主刚开始动手干活就插一句进正在进行的这一轮。
// 运行器不支持插话（Grok 这类 ACP 运行时）就算了，这一轮结束后 teamTurnFinished 会补一轮提醒。
func (s *Service) teamToolUsed(t *task.Task, tools []runner.AgentProgress) {
	if t == nil || t.GroupID == "" || !t.ChatOnly() || len(tools) == 0 {
		return
	}
	// 只在刚越线的那一下插一次：前面的调用还没越线、加上这一条才越线。
	if !classifyChatTools(tools, false).needsNudge() || classifyChatTools(tools[:len(tools)-1], false).needsNudge() {
		return
	}
	id := t.ID
	go func() {
		_ = s.steerTask(id, task.AutonomousEvent{Kind: "user", Text: chatNudgeMid, Origin: miloOrigin()}, nil)
	}()
}

// chatWork 是群主在群聊这一轮里自己干的活：writes 是写了 task.json 以外的文件，other 是查资料、看文件、跑命令这类。
type chatWork struct{ writes, other int }

// needsNudge：群聊规则允许除读写 task.json 外再用一次工具（看一眼、查一下）；写别的文件一次就算干活。
func (w chatWork) needsNudge() bool { return w.writes > 0 || w.other >= 2 }

func (w chatWork) String() string {
	var parts []string
	if w.writes > 0 {
		parts = append(parts, fmt.Sprintf("写了 %d 次 task.json 以外的文件", w.writes))
	}
	if w.other > 0 {
		parts = append(parts, fmt.Sprintf("查资料或跑命令 %d 次", w.other))
	}
	return strings.Join(parts, "、")
}

// chatNeutralTools 是不算干活的工具：提问、待办、记忆、进度这些群主本来就该用的。按小写名字比。
var chatNeutralTools = map[string]bool{
	"askuserquestion": true, "request_user_input": true, "askuser": true, "todowrite": true, "todo_write": true, "update_plan": true,
	"taskcreate": true, "taskupdate": true, "tasklist": true, "taskget": true, "toolsearch": true,
}

// classifyChatTools 把这一轮的工具调用（tool_use 和它的参数 tool_progress，按 ToolUseID 归并）分成写文件和其他活；
// 读写 task.json、翻 history.md 和 chatNeutralTools 不算。还没拿到参数的调用：final 为假时先不算（参数马上就到，
// 免得把写 task.json 误判成写文件），final 为真（这一轮已结束、运行器不给参数）时按其他活算。
func classifyChatTools(tools []runner.AgentProgress, final bool) chatWork {
	type call struct{ name, text string }
	var order []string
	calls := map[string]*call{}
	for i, p := range tools {
		id := p.ToolUseID
		if id == "" {
			id = fmt.Sprintf("#%d", i)
		}
		c := calls[id]
		if c == nil {
			c = &call{}
			calls[id] = c
			order = append(order, id)
		}
		if p.Tool != "" {
			c.name = p.Tool
		}
		if p.Kind == "tool_progress" || p.Detail != "" {
			c.text += " " + p.Summary + " " + p.Detail
		}
	}
	var w chatWork
	for _, id := range order {
		c := calls[id]
		name := strings.ToLower(c.name)
		if name == strings.ToLower(runner.QuestionToolName) || chatNeutralTools[name] || strings.Contains(name, "recall") || strings.Contains(name, "remember") || strings.Contains(name, "forget") || strings.Contains(name, "updateprogress") {
			continue
		}
		text := strings.TrimSpace(c.text)
		if text == "" {
			if final {
				w.other++
			}
			continue
		}
		if strings.Contains(text, "task.json") || strings.Contains(text, "history.md") {
			continue
		}
		if strings.Contains(name, "write") || strings.Contains(name, "edit") || strings.Contains(name, "patch") {
			w.writes++
		} else {
			w.other++
		}
	}
	return w
}

// chatTurnWork 看这一轮（最后一个 started 之后）群主自己干了多少活；nudged 为真表示这一轮是 Milo 的提醒开的，或者中途已经插过提醒。
func chatTurnWork(t *task.Task) (work chatWork, nudged bool) {
	start := -1
	for i := len(t.Events) - 1; i >= 0; i-- {
		if t.Events[i].Kind == "started" {
			start = i
			break
		}
	}
	if start < 0 {
		return chatWork{}, false
	}
	for i := start - 1; i >= 0; i-- {
		if t.Events[i].Kind == "user" {
			nudged = isMiloNudge(t.Events[i])
			break
		}
	}
	var tools []runner.AgentProgress
	for _, e := range t.Events[start:] {
		if isMiloNudge(e) {
			nudged = true
		}
		if e.Kind == "progress" && e.Progress != nil && (e.Progress.Kind == "tool_use" || e.Progress.Kind == "tool_progress") {
			tools = append(tools, *e.Progress)
		}
	}
	return classifyChatTools(tools, true), nudged
}

func shortTaskID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// forwardToTopic 把群主在群聊里写的 forward 送进群下那个任务：话题里记一条群主的话（owner_relay，挂在那个任务的话题下），
// 任务收到的是来自群的用户消息，任务里的群主接着改、重新交付。按 id、id 前 8 位或任务名找；找不到就用 Milo 的系统消息告诉群主。
func (s *Service) forwardToTopic(chat *task.Task, request task.TaskForwardRequest) func() {
	g, err := s.team().LoadGroup(chat.GroupID)
	if err != nil {
		return nil
	}
	// 写的是成员（名字或角色 id）：话直接送进它在这个群里正在做（或停了）的那一项，不绕任务里的群主一圈（用户 11-21：这一圈要等两分钟）。
	if role := s.memberByNameOrID(g, strings.Trim(request.Task, "「」@ ")); role != nil {
		if child, parent, nodeID := s.memberLatestChild(chat.GroupID, role.ID); child != nil {
			s.markDelegationResumed(parent.ID, nodeID)
			childID, parentID, parentTitle, groupID := child.ID, parent.ID, taskTitle(parent), g.ID
			return func() {
				s.noteTopic(groupID, task.AutonomousEvent{Kind: "owner_relay", Text: request.Text, Origin: &task.EventOrigin{Kind: "member", ID: role.ID, Title: role.Name, Topic: parentID}})
				s.noteCoordination(parentID, "message", role.ID, role.Name, childID, request.Text)
				s.deliverTeamMessage(childID, request.Text, &task.EventOrigin{Kind: "owner", ID: parentID, Title: parentTitle})
			}
		}
		text := "【Milo】" + role.Name + " 现在没有在做的任务，这句话没转出去。要它做事就开任务派给它。"
		return func() { s.deliverTeamMessage(chat.ID, text, miloOrigin()) }
	}
	var target *task.Task
	for _, item := range s.groupTaskSummaries(chat.GroupID) {
		if item.ID == request.Task || strings.HasPrefix(item.ID, request.Task) && len(request.Task) >= 8 || taskTitle(item) == strings.Trim(request.Task, "「」") {
			target = item
			break
		}
	}
	if target == nil {
		var names []string
		for _, item := range s.groupTaskSummaries(chat.GroupID) {
			names = append(names, "「"+taskTitle(item)+"」（id "+shortTaskID(item.ID)+"）")
		}
		text := "【Milo】没找到任务「" + request.Task + "」，这句话没转出去。群下的任务：" + strings.Join(names, "、") + "。用 id 再写一次 forward。"
		return func() { s.deliverTeamMessage(chat.ID, text, miloOrigin()) }
	}
	// 转达的原文是群主写给任务里的自己看的，不进话题（用户 11-21：G 不该把思考过程给用户看）；话题里只放它对用户那句回复（topicMirror）。
	targetID, groupName, chatID := target.ID, g.Name, chat.ID
	return func() {
		s.deliverTeamMessage(targetID, request.Text, &task.EventOrigin{Kind: "group", ID: chatID, Title: groupName})
	}
}

// teamShortMemory 是 TaskRuntime.ShortMemory：群聊的群主是路由角色，像人在群里一样只记最近几轮——
// 会话过了 8 轮或上下文用了窗口三成就换新会话，开场只带最近 4 轮；更早的在任务目录的 history.md，用户提到以前的事再翻。
func (s *Service) teamShortMemory(t *task.Task) *task.ShortMemoryPolicy {
	if t == nil || t.GroupID == "" || t.Parent != nil {
		return nil
	}
	if t.ChatOnly() {
		return &task.ShortMemoryPolicy{KeepTurns: 4, MaxTurns: 8, MaxShare: 0.3}
	}
	// 群下任务里的群主也是指挥角色：每轮都是“成员交回 → 验收 → 回用户”，验收时读的文件和跑的命令全留在会话里，
	// 三个任务实测每轮 6 万到 12 万 token。清单、各项结果、派活记录都在 task.json，所以同样只带最近几轮。
	return &task.ShortMemoryPolicy{KeepTurns: 3, MaxTurns: 6, MaxShare: 0.3}
}

// topicReply 看这一轮（最后一个 started 之后）是不是由话题里的用户消息（origin topic）触发的：是就返回那个来源和这一轮的回复。
func topicReply(t *task.Task) (*task.EventOrigin, string) {
	start := -1
	for i := len(t.Events) - 1; i >= 0; i-- {
		if t.Events[i].Kind == "started" {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, ""
	}
	var origin *task.EventOrigin
	for i := start - 1; i >= 0; i-- {
		if t.Events[i].Kind == "user" {
			if t.Events[i].Origin != nil && t.Events[i].Origin.Kind == "topic" {
				origin = t.Events[i].Origin
			}
			break
		}
	}
	if origin == nil {
		return nil, ""
	}
	reply := ""
	for _, e := range t.Events[start:] {
		if e.Kind == "proposal" && strings.TrimSpace(e.Text) != "" {
			reply = strings.TrimSpace(e.Text)
		}
	}
	return origin, reply
}

// markDelegationResumed 把停了的派活记录改回“在接”：群主又给它话了，它的会话接着跑；这一轮结束后照常交代。
func (s *Service) markDelegationResumed(parentID, nodeID string) {
	_ = s.editDelegations(parentID, func(items map[string]task.TaskDelegation) bool {
		record, ok := items[nodeID]
		if !ok || record.TaskID == "" {
			return false
		}
		record.State, record.Reason, record.Reported, record.FinishedAt = "starting", "", false, nil
		items[nodeID] = record
		return true
	})
}

// resumeDelegation 让同一个成员在原来的子任务里接着做：群主改了 brief 不算重派，新说明作为群主的话送进它的会话
// （在跑就插话，停了就唤醒），记录里换上新 brief。子任务已经不在了才返回 false，由调用方新起一个。
func (s *Service) resumeDelegation(parent *task.Task, g *team.Group, node task.MilestoneUpdate, record task.TaskDelegation, brief string) bool {
	if brief == "" {
		return false
	}
	if _, err := s.Store.LoadTask(record.TaskID); err != nil {
		return false
	}
	_ = s.editDelegations(parent.ID, func(items map[string]task.TaskDelegation) bool {
		current, ok := items[node.ID]
		if !ok || current.TaskID != record.TaskID {
			return false
		}
		current.Brief, current.State, current.Reason, current.Reported, current.FinishedAt = brief, "starting", "", false, nil
		items[node.ID] = current
		return true
	})
	// 成员记得原来的说明：只送新增或改掉的行，不把整份 brief 再发一遍（用户 11-21：续上的交代是全量的）。
	message := "接着做，之前做的不用重来。"
	if delta := briefDelta(record.Brief, brief); delta != "" {
		message += "\n\n这次补充或改掉的要求：\n" + delta
	}
	go s.deliverTeamMessage(record.TaskID, message, &task.EventOrigin{Kind: "owner", ID: parent.ID, Title: taskTitle(parent)})
	go s.noteTopic(g.ID, task.AutonomousEvent{Kind: "group_note", Text: "接着做「" + nodeTitle(node) + "」", Origin: &task.EventOrigin{Kind: "member", ID: record.Role, Title: record.Name, Topic: parent.ID}})
	s.noteCoordination(parent.ID, "message", record.Role, record.Name, record.TaskID, message)
	s.publishTask(parent.ID)
	return true
}

// topicMirror：这一轮是用户在话题里的话触发的，就把群主对用户的那句回复镜像进那个话题（owner_relay）；
// 群主写给任务的转达原文不在此列。返回 nil 表示这一轮不是话题触发的或没有回复。
func (s *Service) topicMirror(t *task.Task) func() {
	topic, reply := topicReply(t)
	if topic == nil || reply == "" {
		return nil
	}
	mirror := task.AutonomousEvent{Kind: "owner_relay", Text: reply, Origin: &task.EventOrigin{Kind: "task", ID: topic.Topic, Title: topic.Title, Topic: topic.Topic}}
	id := t.ID
	return func() { s.noteGroupChat(id, mirror) }
}

// briefDelta 是新 brief 里旧 brief 没有的行：续做时只把这些发给成员。
func briefDelta(previous, next string) string {
	have := map[string]bool{}
	for _, line := range strings.Split(previous, "\n") {
		have[strings.TrimSpace(line)] = true
	}
	var added []string
	for _, line := range strings.Split(next, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" && !have[trimmed] {
			added = append(added, trimmed)
		}
	}
	return strings.Join(added, "\n")
}

// memberByNameOrID 按名字或角色 id 找群里的成员；找不到返回 nil。
func (s *Service) memberByNameOrID(g *team.Group, key string) *team.Role {
	if key == "" {
		return nil
	}
	for _, id := range g.Members {
		role, err := s.team().LoadRole(id)
		if err != nil {
			continue
		}
		if role.ID == key || strings.EqualFold(role.Name, key) {
			return role
		}
	}
	return nil
}

// memberLatestChild 找成员在这个群里最近接的、还没交回的那一项（在做或停了）：返回子任务、父任务和清单项 id。
func (s *Service) memberLatestChild(groupID, roleID string) (*task.Task, *task.Task, string) {
	var bestChild, bestParent *task.Task
	bestNode := ""
	var bestAt time.Time
	for _, parent := range s.groupTaskSummaries(groupID) {
		for nodeID, record := range s.readDelegations(parent.ID) {
			// 交回了的也算：用户对已交付的东西再提要求，仍回到做过它的那个会话里改（用户 11-21：G 和 C 多轮对话续做）。
			if record.Role != roleID || record.TaskID == "" || !record.StartedAt.After(bestAt) {
				continue
			}
			child, err := s.Store.LoadTask(record.TaskID)
			if err != nil {
				continue
			}
			bestChild, bestParent, bestNode, bestAt = child, parent, nodeID, record.StartedAt
		}
	}
	return bestChild, bestParent, bestNode
}
