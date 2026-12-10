package task

import (
	"github.com/milo-dev/milo/internal/memory"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
)

// usesMiloMemory 判断这一轮用不用 Milo 的共享记忆：本机运行的四个运行时都用；
// 推理服务（远程）的记忆仍由服务端按用户托管、在推理服务器上读写，那里接不到 Milo 本机的工具。
func usesMiloMemory(t *Task) bool {
	return t.EffectiveRuntime() != runner.ServiceRuntime
}

// memoryVisible 是这个任务能看到的记忆级别：全局；用户选了工作目录时加这个目录（Milo 为任务新建的独立目录不算）；
// 在群里（群聊、群下任务、成员子任务）时加这个群。
func memoryVisible(t *Task) memory.Visible {
	var visible memory.Visible
	if w := t.Workspace; w != nil && w.Path != "" && !w.Managed {
		scope := memory.Dir(w.Device, w.Path)
		visible.Dir = &scope
	}
	group := t.GroupID
	if group == "" && t.Parent != nil {
		group = t.Parent.GroupID
	}
	if group != "" {
		scope := memory.Group(group)
		if scope.Valid() {
			visible.Group = &scope
		}
	}
	return visible
}

// memoryInstructionBlock 是会话级的记忆说明：工具用法加这个任务能看到的三级索引；索引一变 key 就变，续聊时随下一条消息补发。
func memoryInstructionBlock(store *prompt.PromptStore, mem *memory.Store, t *Task) (instructionBlock, bool) {
	visible := memoryVisible(t)
	values := []string{"tools", miloToolPrefix(t)}
	add := func(prefix string, scope memory.Scope) bool {
		index, err := mem.Index(scope)
		if err != nil {
			return false
		}
		values = append(values, prefix, index)
		if index == "" {
			values = append(values, prefix+"_empty", "true")
		}
		return true
	}
	if !add("global", memory.Global()) {
		return instructionBlock{}, false
	}
	if visible.Dir != nil {
		// 成员只做说明里的那一件事：项目记忆的整份索引不给（这个目录有 80 条、约 6500 字，每个成员会话都要背），
		// 由派活的人把相关的名字写进说明，成员按名字读。全局和群的记忆照给。
		if t.Parent != nil {
			values = append(values, "dir_hidden", "true")
		} else {
			values = append(values, "dir_on", "true", "dir_path", visible.Dir.Key)
			add("dir", *visible.Dir)
		}
	}
	if visible.Group != nil {
		values = append(values, "group_on", "true")
		add("group", *visible.Group)
	}
	text := prompt.Text(store, "memory_brief", values...)
	return instructionBlock{name: "memory", key: contextHash(text)[:12], text: text}, true
}

// memorySource 是这一轮写下的记忆的来源：任务和运行时，任务名优先用任务名称，没有时取目标。
func memorySource(t *Task) memory.Source {
	return memory.Source{Task: t.ID, TaskTitle: excerpt(singleLine(firstNonBlank(t.Name, t.Goal)), 60), Runtime: t.EffectiveRuntime()}
}

func firstNonBlank(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
