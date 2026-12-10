package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
)

// sendFeedback 把用户写的问题和图片交给 Milo 团队。只带上 Milo 版本和系统类型，不带任务、日志和文件。
// 连着 Milo Cloud 时附上账号（令牌由本机后端带，不经过界面），没连也能提交。
func (s *Service) sendFeedback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Content string   `json:"content"`
		Contact string   `json:"contact"`
		Images  [][]byte `json:"images"`
	}
	limit := int64(remoteturn.FeedbackMaxImages*remoteturn.FeedbackMaxImageBytes*4/3 + 64<<10)
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("图片太大或内容格式不对，请调整后再试"))
		return
	}
	input.Content = strings.TrimSpace(input.Content)
	if input.Content == "" || utf8.RuneCountInString(input.Content) > remoteturn.FeedbackMaxText || len(input.Images) > remoteturn.FeedbackMaxImages {
		writeError(w, http.StatusBadRequest, errors.New("请写一下遇到的问题（2000 字以内，最多 3 张图）"))
		return
	}
	service, err := (runner.ModelSettingsStore{Root: s.DataDir}).LoadInferenceService()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	target, token := service.URL, service.Token
	if target == "" {
		target, token = serviceURL(), ""
	}
	if target == "" {
		writeError(w, http.StatusConflict, errNoService)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	feedback := remoteturn.Feedback{Content: input.Content, Contact: strings.TrimSpace(input.Contact), Version: s.Version, Platform: runtime.GOOS + "/" + runtime.GOARCH, Images: input.Images}
	if err = remoteturn.SendFeedback(ctx, target, token, feedback); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
