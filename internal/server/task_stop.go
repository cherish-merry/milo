package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/task"
)

var errServiceShutdown = errors.New("Milo 服务正在退出，本轮已停止；重新启动后可继续发送消息")

type turnRegistry struct {
	mu   sync.Mutex
	jobs map[string]context.CancelCauseFunc
}

// StopActiveTurns 取消全部进行中的回合，并在 timeout 内等待它们结束进程组、写完终态；返回仍未结束的数量。
func (s *Service) StopActiveTurns(timeout time.Duration) int {
	s.turns.mu.Lock()
	for _, cancel := range s.turns.jobs {
		cancel(errServiceShutdown)
	}
	s.turns.mu.Unlock()
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if s.ActiveTaskCount() == 0 {
			return 0
		}
	}
	return s.ActiveTaskCount()
}

func (s *Service) stopConversation(w http.ResponseWriter, r *http.Request) {
	key := filepath.Join(s.DataDir, r.PathValue("id"))
	s.turns.mu.Lock()
	cancel := s.turns.jobs[key]
	if cancel != nil {
		cancel(task.ErrTaskStoppedByUser)
	}
	s.turns.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]bool{"stopping": cancel != nil})
}
