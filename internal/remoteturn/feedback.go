package remoteturn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const feedbackPath = "/api/feedback"

// 问题反馈的限制，和 Milo Cloud 一侧一致。
const (
	FeedbackMaxText       = 2000
	FeedbackMaxImages     = 3
	FeedbackMaxImageBytes = 2 << 20
)

// Feedback 是用户在 Milo 里提交的问题；Images 是图片内容。
type Feedback struct {
	Content  string   `json:"content"`
	Contact  string   `json:"contact,omitempty"`
	Version  string   `json:"version,omitempty"`
	Platform string   `json:"platform,omitempty"`
	Images   [][]byte `json:"images,omitempty"`
}

// SendFeedback 把问题反馈交给 Milo Cloud。没登录（token 为空）也能提交。
func SendFeedback(ctx context.Context, serviceURL, token string, feedback Feedback) error {
	body, err := json.Marshal(feedback)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, serviceURL+feedbackPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	// 图片上传可能比普通接口久，时限由 ctx 决定，不用 authClient 的短超时。
	client := *authClient
	client.Timeout = 0
	response, err := client.Do(request)
	if err != nil {
		return errors.New("没有提交成功，请检查网络后重试")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusCreated {
		return nil
	}
	payload, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if message := errorMessage(payload); message != "" && len(message) < 500 {
		return errors.New(message)
	}
	return fmt.Errorf("没有提交成功，请稍后再试（%d）", response.StatusCode)
}
