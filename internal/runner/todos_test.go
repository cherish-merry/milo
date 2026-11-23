package runner

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// todoUpdates 只留下待办进度和执行步骤，便于核对：写待办的调用不出现在步骤里，只变成待办进度。
func todoUpdates(progress []AgentProgress) (todos []AgentProgress, tools []string) {
	for _, p := range progress {
		switch p.Kind {
		case "todos":
			todos = append(todos, AgentProgress{Kind: p.Kind, Todos: p.Todos, TodoMerge: p.TodoMerge})
		case "tool_use", "tool_progress", "tool_result":
			tools = append(tools, p.Kind+":"+p.Tool)
		}
	}
	return todos, tools
}

// Claude 的任务工具：建立时从结果里取编号，修改时按编号改状态；这些调用不作为执行步骤。子 Agent 的照常是它自己的步骤。
func TestClaudeTaskToolsBecomeTodos(t *testing.T) {
	var progress []AgentProgress
	decoder := newClaudeStreamDecoder(func(p AgentProgress) { progress = append(progress, p) })
	for _, line := range []string{
		`{"type":"stream_event","event":{"type":"content_block_start","content_block":{"type":"tool_use","id":"c1","name":"TaskCreate","input":{}}}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"c1","name":"TaskCreate","input":{"subject":"[report] 读三月数据","description":"x"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"c1","content":"Task #1 created successfully: [report] 读三月数据"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"u1","name":"TaskUpdate","input":{"taskId":"1","status":"in_progress"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"u1","content":"Updated task #1 status"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"r1","name":"Read","input":{"file_path":"/w/a.csv"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"r1","content":"a,b"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"l1","name":"TaskList","input":{}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"l1","content":"#1 [in_progress] 读三月数据"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"u2","name":"TaskUpdate","input":{"taskId":"1","status":"completed"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"u2","content":"Updated task #1 status"}]}}`,
		// 出错的修改不算数。
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"u3","name":"TaskUpdate","input":{"taskId":"9","status":"completed"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"u3","is_error":true,"content":"Task not found"}]}}`,
		`{"type":"assistant","parent_tool_use_id":"agent-1","message":{"content":[{"type":"tool_use","id":"s1","name":"TaskCreate","input":{"subject":"子任务"}}]}}`,
	} {
		decoder.consume([]byte(line))
	}
	todos, tools := todoUpdates(progress)
	want := []AgentProgress{
		{Kind: "todos", TodoMerge: true, Todos: []TodoItem{{ID: "1", Text: "[report] 读三月数据", Status: "pending"}}},
		{Kind: "todos", TodoMerge: true, Todos: []TodoItem{{ID: "1", Status: "in_progress"}}},
		{Kind: "todos", TodoMerge: true, Todos: []TodoItem{{ID: "1", Status: "completed"}}},
	}
	if !reflect.DeepEqual(todos, want) {
		t.Fatalf("todos = %+v", todos)
	}
	if want := []string{"tool_use:Read", "tool_result:Read", "tool_use:TaskCreate"}; !reflect.DeepEqual(tools, want) {
		t.Fatalf("tools = %v", tools)
	}
}

// 有清单的任务给 Claude 开放任务工具并预先放行；没有清单（对话）时不开放。
func TestClaudeTaskToolsOfferedWithProgress(t *testing.T) {
	args, _, err := claudeToolArgs(AgentRequest{Workspace: t.TempDir(), Progress: func(context.Context, json.RawMessage) (string, error) { return "", nil }}, "http://127.0.0.1:1/mcp")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "Edit,Skill,Agent,TaskCreate,TaskUpdate,TaskList,TaskGet") || !strings.Contains(joined, "TaskUpdate,TaskList,TaskGet") {
		t.Fatalf("args = %v", args)
	}
	args, _, _ = claudeToolArgs(AgentRequest{Workspace: t.TempDir()})
	if strings.Contains(strings.Join(args, " "), "TaskCreate") {
		t.Fatalf("task tools offered without a checklist: %v", args)
	}
}

// ACP：标准的计划更新（Grok）是整份清单；DeepSeek 的 todo_write 带整份清单，也直接用；
// Grok 只改状态的 todo_write 不处理，等随后的计划更新。写待办的调用都不作为执行步骤，结果也不显示。
func TestACPPlanAndTodoWriteBecomeTodos(t *testing.T) {
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		return []string{
			grokUpdate(`{"sessionUpdate":"tool_call","toolCallId":"t1","title":"todo_write","kind":"plan","rawInput":{"todos":[{"id":"a","content":"[A] 读 a.go","status":"in_progress"},{"id":"b","content":"[B] 写结论","status":"pending"}]}}`),
			grokUpdate(`{"sessionUpdate":"plan","entries":[{"content":"[A] 读 a.go","priority":"medium","status":"in_progress"},{"content":"[B] 写结论","priority":"medium","status":"pending"}]}`),
			grokUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"t1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"ok"}}]}`),
			grokUpdate(`{"sessionUpdate":"tool_call","toolCallId":"r1","title":"read_file","rawInput":{"target_file":"a.go"}}`),
			grokUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"r1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"package a"}}]}`),
			grokUpdate(`{"sessionUpdate":"tool_call","toolCallId":"t2","title":"todo_write","kind":"plan","rawInput":{"todos":[{"id":"a","status":"completed"}]}}`),
			grokUpdate(`{"sessionUpdate":"plan","entries":[{"content":"[A] 读 a.go","priority":"medium","status":"completed"},{"content":"[B] 写结论","priority":"medium","status":"in_progress"}]}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"done"}}`),
			reply(message, `{"stopReason":"end_turn"}`),
		}
	}, nil)
	var progress []AgentProgress
	if _, err := (GrokAgent{Runner: fake}).Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi",
		Observe: func(p AgentProgress) { progress = append(progress, p) }}); err != nil {
		t.Fatal(err)
	}
	todos, tools := todoUpdates(progress)
	first := []TodoItem{{ID: "1", Text: "[A] 读 a.go", Status: "in_progress"}, {ID: "2", Text: "[B] 写结论", Status: "pending"}}
	want := []AgentProgress{
		{Kind: "todos", Todos: first},
		{Kind: "todos", Todos: first},
		{Kind: "todos", Todos: []TodoItem{{ID: "1", Text: "[A] 读 a.go", Status: "completed"}, {ID: "2", Text: "[B] 写结论", Status: "in_progress"}}},
	}
	if !reflect.DeepEqual(todos, want) {
		t.Fatalf("todos = %+v", todos)
	}
	for _, tool := range tools {
		if strings.Contains(strings.ToLower(tool), "todo") || strings.HasSuffix(tool, ":Tool") {
			t.Fatalf("todo call shown as a step: %v", tools)
		}
	}
	if len(tools) != 2 {
		t.Fatalf("tools = %v", tools)
	}

	// DeepSeek：没有计划更新，todo_write 每次带整份清单。
	if progress, ok := todoWriteProgress("s", []byte(`{"todos":[{"content":"[A] 读文件","status":"completed"},{"content":"[A,B] 汇总","status":"in_progress"}]}`)); !ok ||
		!reflect.DeepEqual(progress.Todos, []TodoItem{{ID: "1", Text: "[A] 读文件", Status: "completed"}, {ID: "2", Text: "[A,B] 汇总", Status: "in_progress"}}) {
		t.Fatalf("deepseek todo_write = %+v %v", progress, ok)
	}
}

// Codex app-server 的 turn/plan/updated 是整份计划，状态 inProgress 统一成 in_progress。
func TestCodexPlanUpdatesBecomeTodos(t *testing.T) {
	var progress []AgentProgress
	request := AgentRequest{Task: true, Prompt: "你好", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111",
		Observe: func(p AgentProgress) { progress = append(progress, p) },
		PermissionHandler: func(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
			return PermissionDeny, nil
		},
	}
	runner := codexLinesRunner{lines: []string{
		`{"method":"turn/plan/updated","params":{"threadId":"t","turnId":"u","plan":[{"step":"[A] 读三个文件","status":"inProgress"},{"step":"[B] 选一处拆分","status":"pending"}]}}`,
		`{"method":"turn/plan/updated","params":{"threadId":"t","turnId":"u","plan":[{"step":"[A] 读三个文件","status":"completed"},{"step":"[B] 选一处拆分","status":"inProgress"}]}}`,
		`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"done"}}}`,
	}}
	if _, err := (CodexAgent{Runner: runner}).Invoke(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	todos, _ := todoUpdates(progress)
	want := []AgentProgress{
		{Kind: "todos", Todos: []TodoItem{{ID: "1", Text: "[A] 读三个文件", Status: "in_progress"}, {ID: "2", Text: "[B] 选一处拆分", Status: "pending"}}},
		{Kind: "todos", Todos: []TodoItem{{ID: "1", Text: "[A] 读三个文件", Status: "completed"}, {ID: "2", Text: "[B] 选一处拆分", Status: "in_progress"}}},
	}
	if !reflect.DeepEqual(todos, want) {
		t.Fatalf("todos = %+v", todos)
	}

	// codex exec 的 todo_list 项：不区分进行中，第一条没做完的当作正在做；勾选以 item.updated 送达。
	var exec []AgentProgress
	e := codexEvent{Type: "item.updated"}
	e.Item.Type, e.Item.ID, e.Item.Items = "todo_list", "item_1", []byte(`[{"text":"[A] 读","completed":true},{"text":"[B] 写","completed":false},{"text":"[C] 收尾","completed":false}]`)
	emitCodexProgress(e, func(p AgentProgress) { exec = append(exec, p) })
	if len(exec) != 1 || !reflect.DeepEqual(exec[0].Todos, []TodoItem{{ID: "1", Text: "[A] 读", Status: "completed"}, {ID: "2", Text: "[B] 写", Status: "in_progress"}, {ID: "3", Text: "[C] 收尾", Status: "pending"}}) {
		t.Fatalf("exec todo_list = %+v", exec)
	}
}

func TestNormalizeTodoStatus(t *testing.T) {
	for in, want := range map[string]string{"inProgress": "in_progress", "in-progress": "in_progress", "IN_PROGRESS": "in_progress", "done": "completed", "completed": "completed", "pending": "pending", "deleted": "deleted", "whatever": "pending", "": ""} {
		if got := NormalizeTodoStatus(in); got != want {
			t.Fatalf("%q -> %q, want %q", in, got, want)
		}
	}
}
