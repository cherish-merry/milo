package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

var sampleQuestion = runner.ProviderQuestion{RequestID: "r1", SessionID: "s", ToolUseID: "tu", Questions: []runner.QuestionItem{
	{ID: "q1", Header: "数据库", Question: "用哪个数据库？", Options: []runner.QuestionOption{{Label: "Postgres", Description: "推荐"}, {Label: "SQLite"}}, AllowOther: true},
	{ID: "q2", Question: "要哪些功能？", Options: []runner.QuestionOption{{Label: "导出"}, {Label: "搜索"}}, Multi: true},
}}

func waitForQuestions(t *testing.T, list func() []pendingQuestion, count int) []pendingQuestion {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		items := list()
		if len(items) == count {
			return items
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d question(s), got %+v", count, items)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestQuestionRegistryDeliversValidatedAnswers(t *testing.T) {
	var mu sync.Mutex
	notified := 0
	registry := newQuestionRegistry(nil, func(string) { mu.Lock(); notified++; mu.Unlock() })
	type result struct {
		answer runner.QuestionAnswer
		err    error
	}
	results := make(chan result, 1)
	go func() {
		answer, err := registry.wait(context.Background(), "t1", sampleQuestion)
		results <- result{answer, err}
	}()
	items := waitForQuestions(t, func() []pendingQuestion { return registry.list("t1") }, 1)
	if items[0].Offline || len(items[0].Questions) != 2 || items[0].ID == "r1" || registry.attention("t1") != 1 || len(registry.list("t2")) != 0 {
		t.Fatalf("pending = %+v", items)
	}
	// 同一请求不能重复登记。
	if _, err := registry.wait(context.Background(), "t1", sampleQuestion); !errors.Is(err, errDuplicateQuestion) {
		t.Fatalf("duplicate = %v", err)
	}
	for name, answers := range map[string]map[string][]string{
		"missing answer": {"q1": {"Postgres"}},
		"single choice":  {"q1": {"Postgres", "SQLite"}, "q2": {"导出"}},
		"not an option":  {"q1": {"Postgres"}, "q2": {"别的"}},
		"unknown":        {"q1": {"Postgres"}, "q2": {"导出"}, "q9": {"x"}},
		"blank only":     {"q1": {"  "}, "q2": {"导出"}},
	} {
		if _, err := registry.answer("t1", items[0].ID, answers, false); err == nil {
			t.Fatalf("%s: invalid answer accepted", name)
		}
	}
	if _, err := registry.answer("t2", items[0].ID, map[string][]string{"q1": {"x"}, "q2": {"导出"}}, false); !errors.Is(err, errQuestionNotFound) {
		t.Fatalf("another task's question was answered: %v", err)
	}
	if offline, err := registry.answer("t1", items[0].ID, map[string][]string{"q1": {" 自己写的 "}, "q2": {"导出", "搜索", "导出"}}, false); err != nil || offline != nil {
		t.Fatalf("answer = %v %v", offline, err)
	}
	got := <-results
	if got.err != nil || got.answer.Skipped || got.answer.Answers["q1"][0] != "自己写的" || len(got.answer.Answers["q2"]) != 2 {
		t.Fatalf("delivered = %+v", got)
	}
	if _, err := registry.answer("t1", items[0].ID, map[string][]string{"q1": {"x"}, "q2": {"导出"}}, false); !errors.Is(err, errQuestionNotFound) {
		t.Fatalf("a question was answered twice: %v", err)
	}
	if len(registry.list("t1")) != 0 {
		t.Fatal("an answered question is still listed")
	}
	mu.Lock()
	defer mu.Unlock()
	if notified < 2 {
		t.Fatalf("changes were not published: %d", notified)
	}
}

func TestQuestionRegistrySkipsLiveQuestions(t *testing.T) {
	registry := newQuestionRegistry(nil, nil)
	results := make(chan runner.QuestionAnswer, 1)
	go func() { answer, _ := registry.wait(context.Background(), "t1", sampleQuestion); results <- answer }()
	items := waitForQuestions(t, func() []pendingQuestion { return registry.list("t1") }, 1)
	if _, err := registry.answer("t1", items[0].ID, nil, true); err != nil {
		t.Fatal(err)
	}
	if answer := <-results; !answer.Skipped {
		t.Fatalf("answer = %+v", answer)
	}
}

func TestUnansweredQuestionsBecomeOfflineAndSurviveRestart(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "t1"), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := func(id string) string { return filepath.Join(root, id) }
	registry := newQuestionRegistry(dir, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := registry.wait(ctx, "t1", sampleQuestion); done <- err }()
	waitForQuestions(t, func() []pendingQuestion { return registry.list("t1") }, 1)
	// 这一轮结束：等待被取消，提问转为离线并写进 Milo 自己的任务目录。
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("wait = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "t1", "questions.json")); err != nil {
		t.Fatalf("offline question was not persisted: %v", err)
	}
	// 服务重启后仍在。
	restarted := newQuestionRegistry(dir, nil)
	items := restarted.list("t1")
	if len(items) != 1 || !items[0].Offline || items[0].OfflineAt == nil || items[0].Stale || restarted.attention("t1") != 1 {
		t.Fatalf("after restart = %+v", items)
	}
	// 新的一轮开始而没回答：标为过时，不再提醒，但仍然列出。
	restarted.markStale("t1")
	if items = restarted.list("t1"); len(items) != 1 || !items[0].Stale || restarted.attention("t1") != 0 {
		t.Fatalf("after a new turn = %+v", items)
	}
	// 回答离线提问：取出交给调用方发消息；发送失败放回；忽略（skipped）直接删除。
	original := items[0].Questions
	offline, err := restarted.answer("t1", items[0].ID, map[string][]string{"q1": {"SQLite"}, "q2": {"导出", "搜索"}}, false)
	if err != nil || offline == nil || len(restarted.list("t1")) != 0 {
		t.Fatalf("offline answer = %+v, %v", offline, err)
	}
	if message := offlineAnswerMessage(offline.Questions, true); message != "关于「用哪个数据库？」，我的回答是：SQLite\n关于「要哪些功能？」，我的回答是：导出、搜索" {
		t.Fatalf("message = %q", message)
	}
	restarted.restore("t1", *offline, original)
	if items = restarted.list("t1"); len(items) != 1 || len(items[0].Questions[0].Options) != 2 {
		t.Fatalf("restored = %+v", items)
	}
	if offline, err = restarted.answer("t1", items[0].ID, nil, true); err != nil || offline != nil {
		t.Fatalf("dismiss = %+v, %v", offline, err)
	}
	if _, err := os.Stat(filepath.Join(root, "t1", "questions.json")); !os.IsNotExist(err) {
		t.Fatalf("the questions file should be removed once empty: %v", err)
	}
}

// askingAgent 按顺序执行 steps：每一轮取下一步，参数是这一轮的请求。
type askingAgent struct {
	mu    sync.Mutex
	steps []func(context.Context, runner.AgentRequest) string
	seen  []runner.AgentRequest
}

func (a *askingAgent) Invoke(ctx context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	a.mu.Lock()
	step := a.steps[len(a.seen)]
	a.seen = append(a.seen, r)
	a.mu.Unlock()
	return runner.AgentResponse{Result: step(ctx, r), SessionID: r.SessionID}, nil
}

func questionCall(handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("X-Milo-Workspace", "1")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestQuestionsAPIAnswersLiveAndOfflineQuestions(t *testing.T) {
	base := t.TempDir()
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	ask := func(ctx context.Context, r runner.AgentRequest) (runner.QuestionAnswer, error) {
		if r.QuestionHandler == nil {
			return runner.QuestionAnswer{}, errors.New("no question handler")
		}
		return r.QuestionHandler(ctx, sampleQuestion)
	}
	agent := &askingAgent{steps: []func(context.Context, runner.AgentRequest) string{
		// 第一轮：提问并等到回答。
		func(ctx context.Context, r runner.AgentRequest) string {
			answer, err := ask(ctx, r)
			if err != nil {
				return "error: " + err.Error()
			}
			return "选了 " + answer.Answers["q1"][0]
		},
		// 第二轮：提问后这一轮就结束了（等待被撤回），提问转为离线。
		func(ctx context.Context, r runner.AgentRequest) string {
			short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			defer cancel()
			_, _ = ask(short, r)
			return "先这样"
		},
		// 第三轮：离线回答作为用户消息开始的新一轮。
		func(context.Context, runner.AgentRequest) string { return "收到" },
	}}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: {Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: agent}}
	}
	mux := http.NewServeMux()
	s.registerTasks(mux)
	s.registerQuestionRoutes(mux)
	created, err := s.Store.CreateTaskInWorkspace("选数据库", task.LegacyTaskRuntime, &task.TaskWorkspace{ID: "w", Name: "w", Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	list := func() []pendingQuestion {
		rec := questionCall(mux, "GET", "/api/tasks/"+id+"/questions", "")
		if rec.Code != 200 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		var items []pendingQuestion
		_ = json.Unmarshal(rec.Body.Bytes(), &items)
		return items
	}
	waitIdle := func() {
		deadline := time.Now().Add(20 * time.Second)
		for s.taskActive(id) {
			if time.Now().After(deadline) {
				t.Fatal("task did not finish")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if rec := questionCall(mux, "POST", "/api/tasks/"+id+"/messages", `{"message":"开始"}`); rec.Code >= 300 {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	live := waitForQuestions(t, list, 1)
	if live[0].Offline {
		t.Fatalf("live question = %+v", live[0])
	}
	// 快照和侧栏也带上提问。
	if rec := questionCall(mux, "GET", "/api/tasks/"+id, ""); !strings.Contains(rec.Body.String(), `"questions":[{"id":"`+live[0].ID) {
		t.Fatalf("snapshot lacks the question: %s", rec.Body)
	}
	if rec := questionCall(mux, "GET", "/api/tasks?view=summary", ""); !strings.Contains(rec.Body.String(), `"pending_questions":1`) {
		t.Fatalf("summary lacks the question count: %s", rec.Body)
	}
	if rec := questionCall(mux, "POST", "/api/tasks/"+id+"/questions/"+live[0].ID+"/answer", `{"answers":{"q1":["Postgres","SQLite"],"q2":["导出"]}}`); rec.Code != 400 {
		t.Fatalf("a second choice on a single-choice question was accepted: %d %s", rec.Code, rec.Body)
	}
	if rec := questionCall(mux, "POST", "/api/tasks/"+id+"/questions/"+live[0].ID+"/answer", `{"answers":{"q1":["SQLite"],"q2":["导出"]}}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accepted":true`) {
		t.Fatalf("answer: %d %s", rec.Code, rec.Body)
	}
	waitIdle()
	if current, _ := s.Store.LoadTask(id); !strings.Contains(lastAgentText(current), "选了 SQLite") {
		t.Fatalf("the agent did not get the answer: %+v", current.Events)
	}

	if rec := questionCall(mux, "POST", "/api/tasks/"+id+"/messages", `{"message":"再来"}`); rec.Code >= 300 {
		t.Fatalf("second turn: %d %s", rec.Code, rec.Body)
	}
	waitIdle()
	offline := list()
	if len(offline) != 1 || !offline[0].Offline || offline[0].Stale {
		t.Fatalf("offline = %+v", offline)
	}
	if _, err := os.Stat(filepath.Join(base, "tasks", id, "questions.json")); err != nil {
		t.Fatalf("the offline question is not on Milo's task record: %v", err)
	}
	if rec := questionCall(mux, "POST", "/api/tasks/"+id+"/questions/"+offline[0].ID+"/answer", `{"answers":{"q1":["Postgres"],"q2":["搜索"]}}`); rec.Code != 200 {
		t.Fatalf("offline answer: %d %s", rec.Code, rec.Body)
	}
	waitIdle()
	agent.mu.Lock()
	third := agent.seen[len(agent.seen)-1]
	agent.mu.Unlock()
	if len(agent.seen) != 3 || !strings.Contains(third.Prompt, "关于「用哪个数据库？」，我的回答是：Postgres") || !strings.Contains(third.Prompt, "关于「要哪些功能？」，我的回答是：搜索") {
		t.Fatalf("the offline answer was not sent as a user message: %q", third.Prompt)
	}
	if items := list(); len(items) != 0 {
		t.Fatalf("an answered offline question is still listed: %+v", items)
	}
	if rec := questionCall(mux, "POST", "/api/tasks/"+id+"/questions/"+offline[0].ID+"/answer", `{"skipped":true}`); rec.Code != 404 {
		t.Fatalf("an answered question was found again: %d %s", rec.Code, rec.Body)
	}
}

func lastAgentText(t *task.Task) string {
	if t == nil {
		return ""
	}
	var texts []string
	for _, event := range t.Events {
		texts = append(texts, event.Kind+":"+event.Text)
	}
	return strings.Join(texts, "\n")
}

func TestScheduledRunsCannotAskQuestions(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	if s.turnQuestionHandler("t1", &task.AutonomousEvent{Kind: "scheduled"}) != nil {
		t.Fatal("an unattended run got a question handler")
	}
	if s.turnQuestionHandler("t1", &task.AutonomousEvent{Kind: "user"}) == nil {
		t.Fatal("a user turn has no question handler")
	}
}
