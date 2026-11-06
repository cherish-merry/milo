package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/executor"
)

// 目录操作只允许本机页面直连；不信任代理头，避免远程调用、DNS 重绑定和跨站请求。
func localWorkspaceRequest(r *http.Request) bool {
	if !loopbackRequest(r) {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		if err != nil || u.Scheme != scheme || u.Host != r.Host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
	}
	return true
}

// loopbackRequest 要求对端和 Host 都是回环地址（防 DNS 重绑定），并且没有经过转发。
func loopbackRequest(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || net.ParseIP(peer) == nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host != "localhost" && (net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback()) {
		return false
	}
	return r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Forwarded-Host") == ""
}

func (s *Service) registerWorkspaces(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/workspaces", s.workspaceList)
	mux.HandleFunc("POST /api/workspaces", s.workspaceCreate)
	mux.HandleFunc("POST /api/workspaces/pick", s.workspacePick)
}
func workspaceAllowed(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if !localWorkspaceRequest(r) || r.Method != "GET" && r.Header.Get("X-Milo-Workspace") != "1" {
		writeError(w, http.StatusForbidden, errors.New("工作空间目录操作仅支持本机同源访问；请在运行 Milo 的电脑上打开 localhost 地址"))
		return false
	}
	return true
}
func (s *Service) workspaceList(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	device := r.URL.Query().Get("device")
	items, err := s.Store.ListTaskWorkspaces(device)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	// 目录选择器在工作目录所在的设备上弹出；设备离线时只列出已登记的目录。
	native := false
	if ex, err := s.Store.WorkspaceExecutor(device); err == nil {
		if info, err := ex.Info(r.Context()); err == nil {
			native = info.OS == "darwin"
		}
	}
	writeJSON(w, 200, map[string]any{"workspaces": items, "native_picker": native})
}
func (s *Service) workspaceCreate(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	var input struct {
		Device string `json:"device"`
		Name   string `json:"name"`
		Path   string `json:"path"`
		Create bool   `json:"create"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	item, err := s.Store.RegisterTaskWorkspace(input.Device, input.Name, input.Path, input.Create)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	writeJSON(w, 201, item)
}
func (s *Service) workspacePick(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	var input struct {
		Device string `json:"device"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	ex, err := s.Store.WorkspaceExecutor(input.Device)
	if err != nil {
		writeError(w, 503, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	info, err := ex.Info(ctx)
	if err != nil {
		writeError(w, 503, err)
		return
	}
	if info.OS != "darwin" {
		writeError(w, 501, errors.New("工作目录所在的系统没有原生目录选择器，请输入绝对目录路径"))
		return
	}
	// 固定脚本，不拼接用户输入；只有用户确认的目录才注册，不接受浏览器上传文件名作为绝对路径。
	// 在工作目录所在的设备上弹出：本地模式是本机，远程模式是用户的电脑。
	result, err := ex.Run(ctx, executor.Command{Name: "/usr/bin/osascript", Args: []string{"-e", `POSIX path of (choose folder with prompt "选择 Milo 工作空间")`}, Dir: info.Home})
	if err == nil {
		err = result.Err()
	}
	if err != nil {
		if strings.Contains(string(result.Stderr), "(-128)") {
			writeJSON(w, 200, map[string]bool{"cancelled": true})
		} else {
			writeError(w, 503, errors.New("无法打开原生目录选择器；请检查图形会话和系统权限，或输入已有目录的绝对路径"))
		}
		return
	}
	item, err := s.Store.RegisterTaskWorkspace(input.Device, "", strings.TrimSpace(string(result.Stdout)), false)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	writeJSON(w, 200, item)
}
