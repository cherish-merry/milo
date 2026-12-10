package server

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

// team_open_task.go：在群里说一句话，直接开出一件群下任务，由这件任务的负责人拆分、派活、验收，
// 不再先经过群聊里的群主那一轮（用户 12-09：去掉群聊里的群主，一句话直接变成任务）。
// 原来的路是「你 → 群聊里的群主 → 开任务 → 任务里的群主 → 成员」，12-04 那次实测第一个成员 54 秒后才开工，
// 两道群主里前一道基本只是转述。群聊任务本身还留着，只当这个群的记录本：任务卡片、成员的灰字、转达照旧记在里面，
// 任务板、侧方的任务卡片和「等你」提醒都靠它。

// groupTaskNameRunes 是直接开出的任务的短名上限：原话更长时取开头这么多字当名字，全文仍是任务的目标。
const groupTaskNameRunes = 24

func (s *Service) openGroupTaskDirect(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Goal   string             `json:"goal"`
		Images []runner.ChatImage `json:"images,omitempty"`
		Files  []task.ChatFile    `json:"files,omitempty"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	goal := strings.TrimSpace(input.Goal)
	if goal == "" {
		writeError(w, 400, errors.New("要做什么还没写"))
		return
	}
	if err := runner.ValidateChatImages(input.Images); err != nil {
		writeError(w, 400, err)
		return
	}
	if err := s.Store.ValidateChatFiles(input.Files); err != nil {
		writeError(w, 400, err)
		return
	}
	g, err := s.team().LoadGroup(r.PathValue("id"))
	if err != nil {
		writeError(w, 404, err)
		return
	}
	// 负责人用的运行时、模型、权限和工作目录都跟着这个群（记在群聊任务上）。
	chat, err := s.Store.LoadTask(g.ChatTask)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	created, err := s.Store.CreateTaskSharingWorkspace(goal, chat.EffectiveRuntime(), s.sharedWorkspace(chat))
	if err != nil {
		writeError(w, 500, err)
		return
	}
	created.Mode, created.GroupID = "", g.ID
	created.Model, created.Effort, created.PermissionMode = chat.Model, chat.Effort, chat.EffectivePermissionMode()
	if utf8.RuneCountInString(goal) > groupTaskNameRunes {
		created.Name = strings.TrimSpace(string([]rune(singleLineText(goal))[:groupTaskNameRunes])) + "…"
	}
	if err = s.Store.SaveTask(created); err != nil {
		writeError(w, 500, err)
		return
	}
	if err = s.startTaskWithEvent(r, created.ID, goal, input.Images, input.Files, "user", nil); err != nil {
		// 首轮没能启动就撤销刚建的任务，免得重试时留下一串空任务。
		if unlock, lockErr := storage.LockRecord(s.Store.Root, "tasks", created.ID, true); lockErr == nil {
			_ = storage.RemoveOwnedRecord(s.Store.Root, "tasks", created.ID)
			unlock()
		}
		writeError(w, startErrorStatus(err), err)
		return
	}
	// 在群的记录本里记一张任务卡片：任务板点开的侧方卡片、话题里的回复和「等你」都按它归组。
	s.noteGroupChat(chat.ID, task.AutonomousEvent{Kind: "group_task", Text: goal, Origin: &task.EventOrigin{Kind: "task", ID: created.ID, Title: taskTitle(created)}})
	latest, err := s.Store.LoadTask(created.ID)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task": task.TaskProjection(latest), "active": s.taskActive(created.ID)})
}

// singleLineText 把多行文字压成一行，给短名用。
func singleLineText(value string) string {
	return strings.Join(strings.Fields(value), " ")
}
