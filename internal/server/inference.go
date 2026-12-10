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
	mux.HandleFunc("POST /api/inference/billing/subscribe", s.inferenceSubscribe)
	mux.HandleFunc("GET /api/inference/sync", s.skillSyncStatus)
	mux.HandleFunc("POST /api/feedback", s.sendFeedback)
	mux.HandleFunc("POST /api/inference/sync", s.syncSkillsNow)
	mux.HandleFunc("PUT /api/inference/sync/included", s.includeSkill)
	mux.HandleFunc("POST /api/inference/sync/privacy", s.acceptSyncPrivacy)
}

// skillSyncStatus 返回技能同步状态：本机的每个技能、是否选了同步、Milo Cloud 上的同步时间。
func (s *Service) skillSyncStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.skillSync.Status())
}

// writeSyncResult 返回最新状态；没设置 Milo Cloud、没同意隐私说明时返回错误，其他失败记录在状态里逐项显示。
func (s *Service) writeSyncResult(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, skillsync.ErrNotConfigured):
		writeError(w, http.StatusConflict, err)
	case errors.Is(err, skillsync.ErrPrivacyRequired):
		writeError(w, http.StatusPreconditionRequired, err)
	default:
		writeJSON(w, http.StatusOK, s.skillSync.Status())
	}
}

// syncSkillsNow 用户点「同步」时把选了同步的技能的本机最新内容推给 Milo Cloud，完成后返回最新状态。
func (s *Service) syncSkillsNow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	s.writeSyncResult(w, s.skillSync.Sync(ctx, nil))
}

// includeSkill 打开（立即上传这一个）或关闭（从 Milo Cloud 移除）一个技能的同步。
func (s *Service) includeSkill(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Key      string `json:"key"`
		Included bool   `json:"included"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Key == "" {
		writeError(w, http.StatusBadRequest, errors.New("invalid skill sync request"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	s.writeSyncResult(w, s.skillSync.SetIncluded(ctx, input.Key, input.Included))
}

// acceptSyncPrivacy 记下用户看过并同意了技能同步的隐私说明。
func (s *Service) acceptSyncPrivacy(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := s.skillSync.AcceptPrivacy(); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.skillSync.Status())
}

// getInference 返回连接状态，不返回地址：推理服务的地址由打包内置，不展示给用户。
// available 表示这个版本内置了推理服务入口；connected 表示已经登录（或填了令牌）。
func (s *Service) getInference(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	value, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available": serviceURL() != "",
		"connected": value.URL != "" && value.HasToken,
		"has_token": value.HasToken,
		"account":   accountLabel(value),
	})
}

// inferenceAuth 代为读取推理服务接受的认证方式：要不要登录、用 Google 还是令牌由服务端决定。
// 不会告诉认证方式的旧版服务按两种都可能处理（legacy），由界面都显示出来。
func (s *Service) inferenceAuth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	target := serviceURL()
	if target == "" {
		writeError(w, http.StatusConflict, errNoService)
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
		// 不把内部地址带给界面。
		writeError(w, http.StatusBadGateway, errors.New("暂时连不上 Milo Cloud，请检查网络后重试"))
		return
	}
	writeJSON(w, http.StatusOK, methods)
}

// putInference 用管理员分配的令牌连接（token），或断开（disconnect）。地址总是内置的入口，界面不能指定。
func (s *Service) putInference(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Token      string `json:"token"`
		Disconnect bool   `json:"disconnect"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid Milo Cloud request"))
		return
	}
	update := runner.InferenceServiceUpdate{}
	if !input.Disconnect {
		target := serviceURL()
		if target == "" {
			writeError(w, http.StatusConflict, errNoService)
			return
		}
		update = runner.InferenceServiceUpdate{URL: target, Token: strings.TrimSpace(input.Token)}
	}
	store := runner.ModelSettingsStore{Root: s.DataDir}
	old, _ := store.LoadInferenceService()
	value, err := store.SaveInferenceService(update)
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
	// 换了令牌：立即按新的身份同步技能。
	s.skillSync.Wake()
	writeJSON(w, http.StatusOK, map[string]any{"available": true, "connected": value.URL != "" && value.HasToken, "has_token": value.HasToken, "account": accountLabel(value)})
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
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "account": accountLabel(service), "models": catalog.Models, "default_model": catalog.DefaultModel})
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
			err = errors.New("Milo Cloud 拒绝了令牌（登录可能已过期），请重新登录或填写令牌")
		}
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true, "account": accountLabel(service), "usage": report})
}

// inferenceBilling 代为读取当前用户在 Milo Cloud 上的订阅状态、套餐、订阅记录和订单。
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

// inferenceSubscribe 代为按套餐创建订阅订单，返回收银台链接，由界面用系统浏览器打开。
func (s *Service) inferenceSubscribe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Plan string `json:"plan"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.Plan) == "" {
		writeError(w, http.StatusBadRequest, errors.New("请选择订阅套餐"))
		return
	}
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if service.URL == "" || service.Token == "" {
		writeError(w, http.StatusConflict, errors.New("请先连接 Milo Cloud 并登录"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	order, err := remoteturn.CreateSubscription(ctx, service.URL, service.Token, strings.TrimSpace(input.Plan))
	if err != nil {
		writeError(w, http.StatusBadGateway, serviceError(err))
		return
	}
	writeJSON(w, http.StatusOK, order)
}

func serviceError(err error) error {
	if errors.Is(err, remoteturn.ErrTokenRejected) {
		return errors.New("Milo Cloud 拒绝了令牌（登录可能已过期），请重新登录或填写令牌")
	}
	return err
}

// accountLabel 是界面上显示的账号：Google 登录是邮箱；微信账号没有邮箱，显示微信昵称。
func accountLabel(service runner.InferenceService) string {
	if service.AccountProvider == remoteturn.ProviderWeChat && service.AccountName != "" {
		return service.AccountName
	}
	return service.Account
}
