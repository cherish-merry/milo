package server

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/milo-dev/milo/internal/executor"
)

// 目录操作只允许本机页面直连；不信任代理头，避免远程调用、DNS 重绑定和跨站请求。
func localWorkspaceRequest(r *http.Request) bool {
	// 经手机访问白名单进来的请求（见 mobile_access.go）：不是本机请求，但来自用户自己登录并放行的手机页面。
	if trustedMobileRequest(r) {
		return true
	}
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
			_, native = folderPickerCommand(info.OS, info.Home)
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
	command, ok := folderPickerCommand(info.OS, info.Home)
	if !ok {
		writeError(w, 501, errors.New("工作目录所在的系统没有原生目录选择器，请输入绝对目录路径"))
		return
	}
	// 固定脚本，不拼接用户输入；只有用户确认的目录才注册，不接受浏览器上传文件名作为绝对路径。
	// 在工作目录所在的设备上弹出：本地模式是本机，远程模式是用户的电脑。
	result, err := ex.Run(ctx, command)
	if err == nil {
		err = result.Err()
	}
	var picked string
	if err == nil {
		picked, err = folderPickerPath(info.OS, result.Stdout)
	}
	if err != nil {
		if folderPickerCancelled(info.OS, result) {
			writeJSON(w, 200, map[string]bool{"cancelled": true})
		} else {
			writeError(w, 503, errors.New("无法打开原生目录选择器；请检查图形会话和系统权限，或输入已有目录的绝对路径"))
		}
		return
	}
	item, err := s.Store.RegisterTaskWorkspace(input.Device, "", picked, false)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	writeJSON(w, 200, item)
}

// windowsFolderPicker 用 Windows 自带的 PowerShell 弹出目录选择框。对话框挂在一个置顶窗体下，
// 否则会被浏览器窗口挡住；路径按 UTF-8 再 Base64 输出，不受控制台代码页影响；取消时退出码为 2。
const windowsFolderPicker = `Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form -Property @{TopMost = $true; ShowInTaskbar = $false}
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = '选择 Milo 工作空间'
$dialog.ShowNewFolderButton = $true
$picked = $dialog.ShowDialog($owner)
$owner.Dispose()
if ($picked -ne [System.Windows.Forms.DialogResult]::OK) { exit 2 }
[Console]::Out.Write([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($dialog.SelectedPath)))`

// powershellEncoded 把脚本编码成 -EncodedCommand 需要的 UTF-16LE Base64，免得引号和换行被命令行再解析一遍。
func powershellEncoded(script string) string {
	units := utf16.Encode([]rune(script))
	encoded := make([]byte, 2*len(units))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(encoded[2*i:], unit)
	}
	return base64.StdEncoding.EncodeToString(encoded)
}

// folderPickerCommand 返回在工作目录所在系统上弹出原生目录选择器的命令；没有可用的选择器时 ok 为假。
func folderPickerCommand(goos, home string) (executor.Command, bool) {
	return folderPickerCommandTitled(goos, home, "选择 Milo 工作空间")
}

// folderPickerCommandTitled 同 folderPickerCommand，对话框标题由调用方给出（固定文案，不含用户输入）。
func folderPickerCommandTitled(goos, home, title string) (executor.Command, bool) {
	switch goos {
	case "darwin":
		return executor.Command{Name: "/usr/bin/osascript", Args: []string{"-e", `POSIX path of (choose folder with prompt "` + title + `")`}, Dir: home}, true
	case "windows":
		script := strings.Replace(windowsFolderPicker, "'选择 Milo 工作空间'", "'"+title+"'", 1)
		return executor.Command{Name: "powershell.exe", Args: []string{"-NoProfile", "-NonInteractive", "-STA", "-EncodedCommand", powershellEncoded(script)}, Dir: home}, true
	}
	return executor.Command{}, false
}

// folderPickerCancelled 判断选择器是否由用户取消（而不是启动失败）。
func folderPickerCancelled(goos string, result executor.Result) bool {
	if goos == "windows" {
		return result.ExitCode == 2
	}
	return strings.Contains(string(result.Stderr), "(-128)")
}

// folderPickerPath 从选择器输出里取出用户选中的目录。
func folderPickerPath(goos string, stdout []byte) (string, error) {
	text := strings.TrimSpace(string(stdout))
	if goos == "windows" {
		decoded, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			return "", err
		}
		text = strings.TrimSpace(string(decoded))
	}
	if text == "" {
		return "", errors.New("folder picker returned no directory")
	}
	return text, nil
}
