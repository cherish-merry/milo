package automation

import "github.com/milo-dev/milo/internal/task"

// Store 在任务存储之上保存自动化定义与运行记录。
type Store struct{ *task.Store }

func NewStore(tasks *task.Store) *Store { return &Store{tasks} }
