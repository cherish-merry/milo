package task

import (
	"context"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/storage"
)

// Store 保存任务、事件、上传文件和工作目录。
// 任务记录始终在服务端数据目录；任务工作目录里的文件只通过 Exec 访问，它可能在用户的设备上。
type Store struct {
	// Root 是服务端数据目录。
	Root string
	// Now 和 NewID 可在测试里替换。
	Now   func() time.Time
	NewID func() string
	// Exec 按任务工作目录所在的设备取执行器；本地模式只有本机。
	Exec executor.Resolver
	// Prompts 是 Debug 模式下的 Prompt 覆盖；为空时使用内置 Prompt。
	Prompts *prompt.PromptStore
	// Changed 在任务记录或事件写入后调用（服务端据此向界面推送变化）；为空时不通知。不得阻塞。
	Changed func(taskID string)
	// Outcomes 返回成果模式（Beta）是否开启，新建任务据此决定模式；为空时视为开启，保持嵌入方和测试的原有行为。
	Outcomes func() bool
	// GroupFolders 返回群里手动添加的目录；群聊、群下任务和成员子任务把它们当作工作目录之外可读写的目录。为空时没有。
	GroupFolders func(groupID string) []TaskWorkspace
}

// OutcomesEnabled 判断新建任务是否使用成果模式。
func (f *Store) OutcomesEnabled() bool {
	return f.Outcomes == nil || f.Outcomes()
}

func (f *Store) changed(id string) {
	if f.Changed != nil {
		f.Changed(id)
	}
}

func NewStore(root string) *Store {
	return &Store{Root: root, Now: time.Now, NewID: storage.NewUUID, Exec: executor.Static{Local: executor.Local{DataDir: root}}}
}

// workspaceTimeout 限制单次工作目录访问；设备断线由心跳发现，这里只防止调用无限挂起。
const workspaceTimeout = 30 * time.Second

func workspaceContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), workspaceTimeout)
}

// Device 是任务工作目录所在的设备；空值表示 Milo 服务所在的机器。
func (t *Task) Device() string {
	if t.Workspace != nil {
		return t.Workspace.Device
	}
	return ""
}

// ExecutorFor 返回任务工作目录所在设备的执行器。
func (f *Store) ExecutorFor(t *Task) (executor.Executor, error) {
	return f.Exec.For(t.Device())
}
