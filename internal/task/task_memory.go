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

// memoryInstructionBlock 是会话级的记忆说明：工具用法加当前索引；索引一变 key 就变，续聊时随下一条消息补发。
func memoryInstructionBlock(store *prompt.PromptStore, mem *memory.Store) (instructionBlock, bool) {
	index, err := mem.Index()
	if err != nil {
		return instructionBlock{}, false
	}
	empty := ""
	if index == "" {
		empty = "true"
	}
	text := prompt.Text(store, "memory_brief", "index", index, "empty", empty)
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
