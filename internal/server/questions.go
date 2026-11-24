package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

// questions.go 承接运行器的提问（Claude Code 的 AskUserQuestion、Codex 的 requestUserInput、Milo 的 AskUser 工具）：
// 这一轮还在等待时，用户在问题卡上的回答作为工具结果直接回给运行器，Agent 接着做；
// 这一轮已经结束（正常结束、停止、进程退出、服务退出）还没回答的提问转为离线提问，记在 Milo 自己的任务目录里
// （<数据目录>/tasks/<id>/questions.json，不是 Agent 可写的工作区 task.json），用户之后回答时作为一条用户消息发进新的一轮。
// 用户没回答就开始了新的一轮时，离线提问标为 stale：仍然显示，可以回答或忽略。

// pendingQuestion 是界面看到的一次提问（可能有多道题）；offline 的提问会写盘。
type pendingQuestion struct {
	ID        string                `json:"id"`
	Questions []runner.QuestionItem `json:"questions"`
	CreatedAt time.Time             `json:"created_at"`
	// Offline 表示提出它的那一轮已经结束：回答会作为用户消息开始新的一轮。
	Offline   bool       `json:"offline,omitempty"`
	OfflineAt *time.Time `json:"offline_at,omitempty"`
	// Stale 表示之后已经开始过新的一轮（用户没回答就继续了）：界面可以弱化显示、允许忽略。
	Stale bool `json:"stale,omitempty"`
}

type questionWait struct {
	pendingQuestion
	taskID    string
	requestID string
	done      chan runner.QuestionAnswer
	ctx       context.Context
}

type questionRegistry struct {
	mu    sync.Mutex
	items map[string]*questionWait
	// offline 缓存各任务的离线提问；loaded 标记已从磁盘读过。只有本注册表写这个文件。
	offline map[string][]pendingQuestion
	loaded  map[string]bool
	// dir 返回任务的 Milo 记录目录；为空或目录不存在时离线提问只留在内存里。
	dir func(taskID string) string
	// changed 在某个任务的提问增减后调用（向界面推送）；为空时不通知。
	changed func(taskID string)
	now     func() time.Time
}

var (
	errQuestionNotFound  = errors.New("question not found")
	errDuplicateQuestion = errors.New("duplicate pending question")
)

func newQuestionRegistry(dir func(string) string, changed func(string)) *questionRegistry {
	return &questionRegistry{items: map[string]*questionWait{}, offline: map[string][]pendingQuestion{}, loaded: map[string]bool{}, dir: dir, changed: changed, now: time.Now}
}

func (q *questionRegistry) notify(taskID string) {
	if q.changed != nil {
		q.changed(taskID)
	}
}

func newQuestionID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	return "q" + hex.EncodeToString(raw)
}

// wait 登记一次提问并等待回答。ctx 结束时（这一轮结束、撤回、服务退出）未回答的提问转为离线提问。
// 公开 ID 每次随机生成：运行器的请求 ID 只在一个进程内唯一，离线提问又要跨轮次、跨重启保留。
func (q *questionRegistry) wait(ctx context.Context, taskID string, request runner.ProviderQuestion) (runner.QuestionAnswer, error) {
	if len(request.Questions) == 0 {
		return runner.QuestionAnswer{Skipped: true}, errors.New("question has no items")
	}
	q.mu.Lock()
	if err := ctx.Err(); err != nil {
		q.mu.Unlock()
		return runner.QuestionAnswer{Skipped: true}, err
	}
	for _, pending := range q.items {
		if pending.taskID == taskID && pending.requestID == request.RequestID && pending.ctx.Err() == nil {
			q.mu.Unlock()
			return runner.QuestionAnswer{Skipped: true}, errDuplicateQuestion
		}
	}
	w := &questionWait{pendingQuestion: pendingQuestion{ID: newQuestionID(), Questions: append([]runner.QuestionItem(nil), request.Questions...), CreatedAt: q.now().UTC()}, taskID: taskID, requestID: request.RequestID, done: make(chan runner.QuestionAnswer, 1), ctx: ctx}
	key := taskID + "/" + w.ID
	q.items[key] = w
	q.mu.Unlock()
	q.notify(taskID)
	select {
	case answer := <-w.done:
		q.notify(taskID)
		return answer, nil
	case <-ctx.Done():
		q.mu.Lock()
		if q.items[key] == w {
			delete(q.items, key)
			offline := w.pendingQuestion
			at := q.now().UTC()
			offline.Offline, offline.OfflineAt = true, &at
			q.ensureLoaded(taskID)
			q.offline[taskID] = append(q.offline[taskID], offline)
			q.persist(taskID)
		}
		q.mu.Unlock()
		q.notify(taskID)
		return runner.QuestionAnswer{Skipped: true}, ctx.Err()
	}
}

// list 返回任务当前的提问：先是这一轮正在等待的，再是离线的，各自按提出时间排序。
func (q *questionRegistry) list(taskID string) []pendingQuestion {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := []pendingQuestion{}
	for _, w := range q.items {
		if w.taskID == taskID && w.ctx.Err() == nil {
			out = append(out, w.pendingQuestion)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	q.ensureLoaded(taskID)
	return append(out, q.offline[taskID]...)
}

// attention 是需要用户处理的提问数：正在等待的和还没过时的离线提问（侧栏据此提示「等你回答」）。
func (q *questionRegistry) attention(taskID string) int {
	count := 0
	for _, item := range q.list(taskID) {
		if !item.Stale {
			count++
		}
	}
	return count
}

// answer 回答一次提问。正在等待的直接交给运行器；离线的从记录中取出返回给调用方，由调用方作为用户消息发出
// （发送失败时用 restore 放回）。skipped 的离线提问直接删除。
func (q *questionRegistry) answer(taskID, id string, answers map[string][]string, skipped bool) (offline *pendingQuestion, err error) {
	q.mu.Lock()
	key := taskID + "/" + id
	if w := q.items[key]; w != nil && w.ctx.Err() == nil {
		clean, err := validateQuestionAnswers(w.Questions, answers, skipped)
		if err != nil {
			q.mu.Unlock()
			return nil, err
		}
		// 在同一临界区移除并发送，保证只回答一次。
		delete(q.items, key)
		w.done <- runner.QuestionAnswer{Answers: clean, Skipped: skipped}
		q.mu.Unlock()
		return nil, nil
	}
	q.ensureLoaded(taskID)
	items := q.offline[taskID]
	for i, item := range items {
		if item.ID != id {
			continue
		}
		clean, err := validateQuestionAnswers(item.Questions, answers, skipped)
		if err != nil {
			q.mu.Unlock()
			return nil, err
		}
		q.offline[taskID] = append(append([]pendingQuestion(nil), items[:i]...), items[i+1:]...)
		q.persist(taskID)
		q.mu.Unlock()
		q.notify(taskID)
		if skipped {
			return nil, nil
		}
		item.Questions = answeredItems(item.Questions, clean)
		return &item, nil
	}
	q.mu.Unlock()
	return nil, errQuestionNotFound
}

// restore 把发送失败的离线提问放回去。
func (q *questionRegistry) restore(taskID string, item pendingQuestion, original []runner.QuestionItem) {
	q.mu.Lock()
	q.ensureLoaded(taskID)
	item.Questions = original
	q.offline[taskID] = append(q.offline[taskID], item)
	sort.Slice(q.offline[taskID], func(i, j int) bool { return q.offline[taskID][i].CreatedAt.Before(q.offline[taskID][j].CreatedAt) })
	q.persist(taskID)
	q.mu.Unlock()
	q.notify(taskID)
}

// markStale 在新的一轮开始时调用：已有的离线提问没回答就继续了，标为 stale。
func (q *questionRegistry) markStale(taskID string) {
	q.mu.Lock()
	q.ensureLoaded(taskID)
	changed := false
	for i := range q.offline[taskID] {
		if !q.offline[taskID][i].Stale {
			q.offline[taskID][i].Stale, changed = true, true
		}
	}
	if changed {
		q.persist(taskID)
	}
	q.mu.Unlock()
	if changed {
		q.notify(taskID)
	}
}

func (q *questionRegistry) file(taskID string) string {
	if q.dir == nil {
		return ""
	}
	dir := q.dir(taskID)
	if dir == "" {
		return ""
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return filepath.Join(dir, "questions.json")
}

// ensureLoaded 在持有锁时调用：第一次访问某个任务时读入它的离线提问。
func (q *questionRegistry) ensureLoaded(taskID string) {
	if q.loaded[taskID] {
		return
	}
	q.loaded[taskID] = true
	path := q.file(taskID)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var items []pendingQuestion
	if json.Unmarshal(data, &items) == nil {
		q.offline[taskID] = items
	}
}

// persist 在持有锁时调用：把任务的离线提问写盘，没有时删除文件。
func (q *questionRegistry) persist(taskID string) {
	path := q.file(taskID)
	if path == "" {
		return
	}
	if len(q.offline[taskID]) == 0 {
		_ = os.Remove(path)
		return
	}
	data, err := json.MarshalIndent(q.offline[taskID], "", "  ")
	if err == nil {
		_ = storage.SyncWrite(path, data, 0o600)
	}
}

// validateQuestionAnswers 检查回答：跳过时不需要答案；否则每道题都要有非空答案，单选最多一个，
// 不允许自定义回答的题只能选给出的选项。返回清理后的答案。
func validateQuestionAnswers(items []runner.QuestionItem, answers map[string][]string, skipped bool) (map[string][]string, error) {
	if skipped {
		return nil, nil
	}
	known := map[string]runner.QuestionItem{}
	for _, item := range items {
		known[item.ID] = item
	}
	for id := range answers {
		if _, ok := known[id]; !ok {
			return nil, fmt.Errorf("unknown question %q", id)
		}
	}
	clean := map[string][]string{}
	for _, item := range items {
		var values []string
		seen := map[string]bool{}
		for _, value := range answers[item.ID] {
			if value = strings.TrimSpace(value); value != "" && !seen[value] {
				seen[value] = true
				values = append(values, value)
			}
		}
		if len(values) == 0 {
			return nil, fmt.Errorf("question %q needs an answer", item.ID)
		}
		if !item.Multi && len(values) > 1 {
			return nil, fmt.Errorf("question %q accepts a single answer", item.ID)
		}
		if !item.AllowOther {
			for _, value := range values {
				if !hasQuestionOption(item, value) {
					return nil, fmt.Errorf("question %q only accepts its options", item.ID)
				}
			}
		}
		clean[item.ID] = values
	}
	return clean, nil
}

func hasQuestionOption(item runner.QuestionItem, label string) bool {
	for _, option := range item.Options {
		if option.Label == label {
			return true
		}
	}
	return false
}

// answeredItems 只用于拼离线回答的消息：把答案放进题目副本（Options 只留选中的），不改原提问。
func answeredItems(items []runner.QuestionItem, answers map[string][]string) []runner.QuestionItem {
	out := make([]runner.QuestionItem, len(items))
	for i, item := range items {
		item.Options = nil
		for _, value := range answers[item.ID] {
			item.Options = append(item.Options, runner.QuestionOption{Label: value})
		}
		out[i] = item
	}
	return out
}

// offlineAnswerMessage 把离线提问的回答写成发给 Agent 的用户消息，每题一行。敏感答案也照原样发出：
// 用户是在回答 Agent 的提问。
func offlineAnswerMessage(items []runner.QuestionItem, zh bool) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		labels := make([]string, 0, len(item.Options))
		for _, option := range item.Options {
			labels = append(labels, option.Label)
		}
		answer := strings.Join(labels, "、")
		if zh {
			lines = append(lines, "关于「"+item.Question+"」，我的回答是："+answer)
		} else {
			lines = append(lines, "About “"+item.Question+"”, my answer is: "+strings.Join(labels, ", "))
		}
	}
	return strings.Join(lines, "\n")
}

// questionState 返回提问注册表；离线提问写在 <数据目录>/tasks/<id>/ 下。
func (s *Service) questionState() *questionRegistry {
	s.questionsOnce.Do(func() {
		if s.questions == nil {
			root := s.DataDir
			if s.Store != nil && s.Store.Root != "" {
				root = s.Store.Root
			}
			s.questions = newQuestionRegistry(func(id string) string {
				if root == "" || id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
					return ""
				}
				return filepath.Join(root, "tasks", id)
			}, func(id string) { s.changeHubState().publish("questions", id) })
		}
	})
	return s.questions
}

// turnQuestionHandler 在一轮开始时调用，返回这一轮的提问处理；同时把之前没回答的离线提问标为过时。
// 定时自动化的运行无人值守、没有人可问，返回 nil（运行器不开放提问工具）。
func (s *Service) turnQuestionHandler(taskID string, event *task.AutonomousEvent) runner.ProviderQuestionHandler {
	registry := s.questionState()
	registry.markStale(taskID)
	if event != nil && event.Kind == "scheduled" {
		return nil
	}
	return func(ctx context.Context, request runner.ProviderQuestion) (runner.QuestionAnswer, error) {
		// 群里成员的问题先到群主（见 team_direct.go）；群主没答完时界面才交给用户。
		s.askOwner(taskID, request)
		return registry.wait(ctx, taskID, request)
	}
}

// questionList 是任务快照里的 questions 字段。
func (s *Service) questionList(taskID string) []pendingQuestion {
	return s.questionState().list(taskID)
}

func (s *Service) registerQuestionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/tasks/{id}/questions", permissionLocalOnly(s.listQuestions))
	mux.HandleFunc("POST /api/tasks/{id}/questions/{questionID}/answer", permissionLocalOnly(s.answerQuestion))
}

func (s *Service) listQuestions(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Store.LoadTask(r.PathValue("id")); err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.questionList(r.PathValue("id")))
}

func (s *Service) answerQuestion(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Answers map[string][]string `json:"answers"`
		Skipped bool                `json:"skipped"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	id := r.PathValue("id")
	t, err := s.Store.LoadTask(id)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	registry := s.questionState()
	var original []runner.QuestionItem
	for _, item := range registry.list(id) {
		if item.ID == r.PathValue("questionID") {
			original = item.Questions
		}
	}
	offline, err := registry.answer(id, r.PathValue("questionID"), in.Answers, in.Skipped)
	switch {
	case errors.Is(err, errQuestionNotFound):
		writeError(w, http.StatusNotFound, err)
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// 群里的任务：答案记进群聊里那个任务的话题，带上问的是什么。
	summary := answerSummary(original, in.Answers, in.Skipped)
	if len(original) > 0 {
		summary = "「" + clipRunes(strings.TrimSpace(original[0].Question), 60) + "」" + summary
	}
	if offline == nil {
		s.noteGroupAnswer(t, summary)
		writeJSON(w, http.StatusOK, map[string]any{"accepted": true, "skipped": in.Skipped})
		return
	}
	// 离线提问：回答作为用户消息发出（执行中就送进这一轮，否则开始新的一轮），和回答关卡的做法一致。
	zh := runner.ResolveLocale(r.Header.Get("Accept-Language")) != "en"
	recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
	s.relayUserMessage(recorder, r, id, offlineAnswerMessage(offline.Questions, zh), nil)
	if recorder.status >= 300 {
		registry.restore(id, *offline, original)
	} else {
		s.noteGroupAnswer(t, summary)
	}
}

// statusRecorder 记下已写出的状态码，用来判断转发的用户消息有没有发出去。
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
