package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// onboardingSettings 记录首次启动引导（<data>/settings/onboarding.json）：引导期间任一运行时就绪时由界面 PUT 写入
// 完成时间和用的运行时；第一个任务创建成功时服务端补写一次作兜底。放后端不放浏览器：桌面客户端的后端端口每次随机，
// localStorage 按 origin 隔离，跨启动留不住。设置页“重新显示引导”就是删掉这个文件。
type onboardingSettings struct {
	CompletedAt string `json:"completed_at,omitempty"`
	Runtime     string `json:"runtime,omitempty"`
}

type onboardingStore struct {
	mu     sync.Mutex
	path   string
	loaded bool
	value  onboardingSettings
}

func newOnboardingStore(dataDir string) *onboardingStore {
	return &onboardingStore{path: filepath.Join(dataDir, "settings", "onboarding.json")}
}

func (o *onboardingStore) Get() onboardingSettings {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.loaded {
		o.value = onboardingSettings{}
		if b, err := os.ReadFile(o.path); err == nil {
			_ = json.Unmarshal(b, &o.value)
		}
		o.loaded = true
	}
	return o.value
}

func (o *onboardingStore) Set(v onboardingSettings) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(o.path), 0700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := o.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, o.path); err != nil {
		return err
	}
	o.value, o.loaded = v, true
	return nil
}

func (o *onboardingStore) Clear() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.value, o.loaded = onboardingSettings{}, true
	if err := os.Remove(o.path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// completeOnboarding 在第一个任务创建成功时记下引导完成；已经完成的不再改写。
func (s *Service) completeOnboarding(runtime string) {
	if s.onboarding == nil || s.onboarding.Get().CompletedAt != "" {
		return
	}
	_ = s.onboarding.Set(onboardingSettings{CompletedAt: s.Now().UTC().Format(time.RFC3339), Runtime: runtime})
}

func (s *Service) registerOnboardingSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/onboarding", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, s.onboarding.Get())
	})
	mux.HandleFunc("PUT /api/settings/onboarding", func(w http.ResponseWriter, r *http.Request) {
		var input onboardingSettings
		if err := decodeChatJSON(r, &input); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		value := onboardingSettings{CompletedAt: s.Now().UTC().Format(time.RFC3339), Runtime: input.Runtime}
		if err := s.onboarding.Set(value); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	})
	mux.HandleFunc("DELETE /api/settings/onboarding", func(w http.ResponseWriter, _ *http.Request) {
		if err := s.onboarding.Clear(); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
