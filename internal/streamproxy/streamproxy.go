// Package streamproxy 是转发 Anthropic 兼容请求的公共部分：过滤逐跳头和凭据、流式回传、错误格式。
// 推理服务（milo-gateway）和 Milo 客户端的本机转发口共用这一份实现。
package streamproxy

import (
	"encoding/json"
	"net/http"
)

// 这些头只描述上一跳，或携带上一跳的凭据，不往下转。
var skippedRequestHeaders = map[string]bool{
	"Authorization": true, "X-Api-Key": true, "Host": true, "Content-Length": true, "Accept-Encoding": true,
	"Connection": true, "Keep-Alive": true, "Proxy-Authorization": true, "Proxy-Connection": true, "Te": true,
	"Trailer": true, "Transfer-Encoding": true, "Upgrade": true, "Cookie": true,
	"Forwarded": true, "X-Forwarded-For": true, "X-Forwarded-Host": true, "X-Forwarded-Proto": true,
}

var skippedResponseHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Te": true, "Trailer": true,
	"Transfer-Encoding": true, "Upgrade": true, "Content-Length": true, "Set-Cookie": true,
}

// CopyRequestHeaders 复制可以往下一跳转发的请求头（anthropic-version、anthropic-beta 等）。
func CopyRequestHeaders(dst, src http.Header) {
	for key, values := range src {
		if !skippedRequestHeaders[http.CanonicalHeaderKey(key)] {
			dst[key] = append([]string(nil), values...)
		}
	}
}

// Stream 边读边写并逐块刷新，流式回复（SSE）能实时到达；observe 旁路接收每块字节，可为 nil。
func Stream(w http.ResponseWriter, response *http.Response, observe func([]byte)) {
	for key, values := range response.Header {
		if !skippedResponseHeaders[http.CanonicalHeaderKey(key)] {
			w.Header()[key] = values
		}
	}
	w.WriteHeader(response.StatusCode)
	flusher, _ := w.(http.Flusher)
	buffer := make([]byte, 32<<10)
	for {
		n, err := response.Body.Read(buffer)
		if n > 0 {
			if observe != nil {
				observe(buffer[:n])
			}
			if _, writeErr := w.Write(buffer[:n]); writeErr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// WriteError 使用 Anthropic 的错误格式，Claude Code 能直接显示原因。
func WriteError(w http.ResponseWriter, status int, kind, message string) {
	WriteJSON(w, status, map[string]any{"type": "error", "error": map[string]string{"type": kind, "message": message}})
}
