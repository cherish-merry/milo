package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// featureSettings 是功能开关（<data>/settings/features.json）。Outcomes 打开时新建任务使用成果模式（Beta）：
// Agent 拆解成果计划、展示成果与交付检查、可挂参考 Flow；关闭（默认）时新建任务只做基础对话。
// 开关只影响之后新建的任务，已有任务保持创建时的模式。
type featureSettings struct {
	Outcomes bool `json:"outcomes"`
}

type featureStore struct {
	mu     sync.Mutex
	path   string
	loaded bool
	value  featureSettings
}

func newFeatureStore(dataDir string) *featureStore {
	return &featureStore{path: filepath.Join(dataDir, "settings", "features.json")}
}

// Get 返回当前设置；文件不存在或损坏时按默认值（全部关闭）处理。
func (f *featureStore) Get() featureSettings {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loaded {
		f.value = featureSettings{}
		if b, err := os.ReadFile(f.path); err == nil {
			_ = json.Unmarshal(b, &f.value)
		}
		f.loaded = true
	}
	return f.value
}

func (f *featureStore) Set(v featureSettings) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(f.path), 0700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, f.path); err != nil {
		return err
	}
	f.value, f.loaded = v, true
	return nil
}

func (s *Service) registerFeatureSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/features", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.features.Get())
	})
	mux.HandleFunc("PUT /api/settings/features", func(w http.ResponseWriter, r *http.Request) {
		var input featureSettings
		if err := decodeChatJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := s.features.Set(input); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, input)
	})
}

// errChatOnlyTask 是对话模式任务收到计划、成果或 Flow 操作时的错误。
var errChatOnlyTask = errors.New("这是基础对话任务，不支持成果计划和 Flow；在设置里打开「成果模式（Beta）」后新建任务再使用")

// chatOnlyAction 列出只属于成果模式的任务操作。
var chatOnlyActions = map[string]bool{"approve_plan": true, "draft_flow": true, "answer_gate": true, "set_flow": true, "skip_step": true, "set_check": true, "save_as_flow": true, "delete_workflow": true}
