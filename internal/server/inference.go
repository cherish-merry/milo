package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
)

// 推理服务的连接配置和模型目录。模型目录由本机后端代为读取，令牌不经过浏览器。
func (s *Service) registerInference(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/inference", s.getInference)
	mux.HandleFunc("PUT /api/inference", s.putInference)
	mux.HandleFunc("GET /api/inference/auth", s.inferenceAuth)
	mux.HandleFunc("GET /api/inference/models", s.inferenceModels)
	mux.HandleFunc("GET /api/inference/usage", s.inferenceUsage)
	mux.HandleFunc("GET /api/inference/billing", s.inferenceBilling)
	mux.HandleFunc("POST /api/inference/billing/topup", s.inferenceTopup)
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
	// default_url 是还没连接时预先填好的地址（打包时内置的默认推理服务）。
	writeJSON(w, http.StatusOK, struct {
		runner.InferenceService
		DefaultURL string `json:"default_url,omitempty"`
	}{value, defaultServiceURL()})
}

// inferenceAuth 代为读取推理服务接受的认证方式：要不要登录、用 Google 还是令牌由服务端决定。
// 不会告诉认证方式的旧版服务按两种都可能处理（legacy），由界面都显示出来。
func (s *Service) inferenceAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	target := strings.TrimSuffix(strings.TrimSpace(r.URL.Query().Get("url")), "/")
	if !runner.ValidInferenceServiceURL(target) {
		writeError(w, http.StatusBadRequest, errors.New("请填写有效的推理服务地址"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	methods, err := remoteturn.FetchAuthMethods(ctx, target)
	if errors.Is(err, remoteturn.ErrAuthMethodsUnsupported) {
		writeJSON(w, http.StatusOK, map[string]any{"google": true, "token": true, "legacy": true})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, methods)
}

func (s *Service) putInference(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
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
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "url": service.URL, "account": service.Account, "models": catalog.Models, "default_model": catalog.DefaultModel})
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

// inferenceBilling 代为读取当前用户在推理服务上的余额、流水和充值订单。
func (s *Service) inferenceBilling(w http.ResponseWriter, r *http.Request) {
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
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	billing, err := remoteturn.FetchBilling(ctx, service.URL, service.Token)
	if errors.Is(err, remoteturn.ErrBillingUnsupported) {
		writeJSON(w, http.StatusOK, map[string]any{"configured": true, "billing": map[string]any{"enabled": false}})
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, serviceError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "billing": billing})
}

// inferenceTopup 代为创建充值订单，返回收银台链接，由界面用系统浏览器打开。
func (s *Service) inferenceTopup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Amount string `json:"amount"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.Amount) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择充值金额"))
		return
	}
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if service.URL == "" || service.Token == "" {
		writeError(w, http.StatusConflict, errors.New("请先连接推理服务并登录"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	order, err := remoteturn.CreateTopup(ctx, service.URL, service.Token, strings.TrimSpace(input.Amount))
	if err != nil {
		writeError(w, http.StatusBadGateway, serviceError(err))
		return
	}
	writeJSON(w, http.StatusOK, order)
}

func serviceError(err error) error {
	if errors.Is(err, remoteturn.ErrTokenRejected) {
		return errors.New("推理服务拒绝了令牌（登录可能已过期），请重新登录或填写令牌")
	}
	return err
}
