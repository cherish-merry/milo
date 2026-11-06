package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
)

// 推理服务的连接配置和模型目录。模型目录由本机后端代为读取，令牌不经过浏览器。
func (s *Service) registerInference(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/inference", s.getInference)
	mux.HandleFunc("PUT /api/inference", s.putInference)
	mux.HandleFunc("GET /api/inference/models", s.inferenceModels)
	mux.HandleFunc("GET /api/inference/usage", s.inferenceUsage)
	mux.HandleFunc("GET /api/inference/sync", s.skillSyncStatus)
	mux.HandleFunc("POST /api/inference/sync", s.syncSkillsNow)
	mux.HandleFunc("PUT /api/inference/sync/excluded", s.excludeSkill)
}

// skillSyncStatus 返回技能同步状态：本机的每个技能、是否同步、推理服务上的同步时间。
func (s *Service) skillSyncStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.skillSync.Status())
}

// syncSkillsNow 立即把本机的变化推给推理服务，完成后返回最新状态。
func (s *Service) syncSkillsNow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := s.skillSync.Sync(ctx, true); errors.Is(err, skillsync.ErrNotConfigured) {
		writeError(w, http.StatusConflict, err)
		return
	}
	// 其他失败记录在状态里逐项显示。
	writeJSON(w, http.StatusOK, s.skillSync.Status())
}

func (s *Service) excludeSkill(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Key      string `json:"key"`
		Excluded bool   `json:"excluded"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Key == "" {
		writeError(w, http.StatusBadRequest, errors.New("invalid skill sync request"))
		return
	}
	if err := s.skillSync.SetExcluded(input.Key, input.Excluded); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.skillSync.Status())
}

func (s *Service) getInference(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	value, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	// managed：推理服务由登录的 Milo 账号决定，设置里只显示、不能修改。
	writeJSON(w, http.StatusOK, struct {
		runner.InferenceService
		Managed bool `json:"managed"`
	}{value, accountRequired()})
}

func (s *Service) putInference(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if accountRequired() {
		writeError(w, http.StatusConflict, errors.New("推理服务由登录的 Milo 账号决定；要换账号请先退出登录"))
		return
	}
	var input runner.InferenceServiceUpdate
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid inference service request"))
		return
	}
	store := runner.ModelSettingsStore{Root: s.DataDir}
	old, _ := store.LoadInferenceService()
	value, err := store.SaveInferenceService(input)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, runner.ErrModelSettingsValidation) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err)
		return
	}
	// 断开或换成填写的令牌后，原来登录签发的令牌不再使用，请推理服务收回。
	if value.Token != old.Token {
		revokeInferenceLogin(old)
	}
	// 换了推理服务或令牌：立即按新的服务同步技能。
	s.skillSync.Wake()
	writeJSON(w, http.StatusOK, value)
}

func (s *Service) inferenceModels(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if service.URL == "" || service.Token == "" {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false, "models": []runner.ServiceModel{}})
		return
	}
	catalog, err := runner.FetchServiceCatalog(r.Context(), service, r.URL.Query().Get("refresh") == "1")
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "url": service.URL, "account": service.Account, "managed": accountRequired(), "models": catalog.Models, "default_model": catalog.DefaultModel})
}

// inferenceUsage 代为读取当前用户在推理服务上的用量：用量由调度服务记账，令牌不经过浏览器。
func (s *Service) inferenceUsage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if service.URL == "" || service.Token == "" {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false})
		return
	}
	query := url.Values{}
	for _, key := range []string{"from", "to", "days"} {
		if value := r.URL.Query().Get(key); value != "" {
			query.Set(key, value)
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	report, err := remoteturn.FetchUsage(ctx, service.URL, service.Token, query)
	if err != nil {
		if errors.Is(err, remoteturn.ErrTokenRejected) {
			err = errors.New("推理服务拒绝了令牌（登录可能已过期），请重新登录或填写令牌")
		}
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "account": service.Account, "usage": report})
}
