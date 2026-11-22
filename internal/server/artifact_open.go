package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/task"
)

// executableExtensions 是双击即会执行的文件类型。这类产出不交给默认应用，只在访达/资源管理器里选中，
// 由使用者自己决定是否运行。
var executableExtensions = map[string]bool{
	".app": true, ".command": true, ".tool": true, ".terminal": true, ".workflow": true, ".pkg": true, ".mpkg": true, ".dmg": true,
	".sh": true, ".bash": true, ".zsh": true, ".csh": true, ".ksh": true, ".fish": true, ".py": true, ".rb": true, ".pl": true, ".scpt": true, ".applescript": true, ".jar": true,
	".exe": true, ".com": true, ".bat": true, ".cmd": true, ".ps1": true, ".psm1": true, ".vbs": true, ".vbe": true, ".js": true, ".jse": true, ".wsf": true, ".wsh": true,
	".msi": true, ".msp": true, ".scr": true, ".lnk": true, ".hta": true, ".cpl": true, ".reg": true, ".inf": true, ".url": true, ".desktop": true, ".appimage": true,
}

// openFileCommand 返回在设备上用默认应用打开文件（reveal 为真时在文件管理器里选中）的命令。
// 路径作为独立参数传入，不经过 shell。
func openFileCommand(goos, path string, reveal bool) (executor.Command, bool) {
	switch goos {
	case "darwin":
		if reveal {
			return executor.Command{Name: "/usr/bin/open", Args: []string{"-R", path}}, true
		}
		return executor.Command{Name: "/usr/bin/open", Args: []string{path}}, true
	case "windows":
		// 不经过 cmd 的 start（会解析 & 等字符）；可执行类型只打开所在文件夹。
		if reveal {
			return executor.Command{Name: "explorer.exe", Args: []string{filepath.Dir(path)}}, true
		}
		return executor.Command{Name: "rundll32.exe", Args: []string{"url.dll,FileProtocolHandler", path}}, true
	case "linux", "freebsd", "openbsd", "netbsd":
		if reveal {
			// 这里的路径属于目标系统，是 POSIX 路径；用 path 而不是 filepath 取目录，
			// 否则在 Windows 上跑 Milo 时会按反斜杠规则解析出错误的结果。
			path = pathpkg.Dir(path)
		}
		return executor.Command{Name: "xdg-open", Args: []string{path}}, true
	}
	return executor.Command{}, false
}

// openTaskArtifact 在工作目录所在的设备上用系统默认应用打开产出，不经浏览器下载；
// 请求带 reveal 时改为在访达/资源管理器里显示文件所在的文件夹。
func (s *Service) openTaskArtifact(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localWorkspaceRequest(r) || r.Header.Get("X-Milo-Workspace") != "1" {
		writeError(w, http.StatusForbidden, errors.New("打开文件仅支持本机同源访问；请在运行 Milo 的电脑上打开 localhost 地址"))
		return
	}
	var input struct {
		Reveal bool `json:"reveal"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	located, err := s.Store.LocateTaskArtifact(r.PathValue("id"), r.PathValue("artifactID"))
	if errors.Is(err, task.ErrArtifactChanged) {
		writeError(w, http.StatusGone, err)
		return
	}
	if errors.Is(err, os.ErrNotExist) {
		writeLoadError(w, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	s.openLocatedFile(w, r, located, input.Reveal)
}

// openTaskPath 打开对话正文里写的一个本地路径（没登记成产出的文件，用户 11-21：点了应该能正确打开）：
// 文件交给系统默认应用，目录在文件管理器里打开；可以在工作目录之外（用户 11-22），只要求在设备上存在。
func (s *Service) openTaskPath(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localWorkspaceRequest(r) || r.Header.Get("X-Milo-Workspace") != "1" {
		writeError(w, http.StatusForbidden, errors.New("打开文件仅支持本机同源访问；请在运行 Milo 的电脑上打开 localhost 地址"))
		return
	}
	var input struct {
		Path   string `json:"path"`
		Reveal bool   `json:"reveal"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	located, err := s.Store.LocateTaskPath(r.PathValue("id"), input.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, errors.New("这个路径在设备上不存在："+input.Path))
		return
	case err != nil:
		writeLoadError(w, err)
		return
	}
	s.openLocatedFile(w, r, located, input.Reveal)
}

// externalURL 只接受带主机名的 http(s) 链接，避免把 javascript:、file: 等交给系统打开器。
func externalURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 {
		return "", errors.New("链接为空或过长")
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", errors.New("只支持 http 或 https 链接")
	}
	return parsed.String(), nil
}

// openExternalURL 在本机用系统默认浏览器打开 http(s) 链接。桌面壳里 target=_blank
// 在 Windows 上不保证能拉起系统浏览器，任务正文和成果面板里的链接改由这里打开。
func (s *Service) openExternalURL(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !localWorkspaceRequest(r) || r.Header.Get("X-Milo-Workspace") != "1" {
		writeError(w, http.StatusForbidden, errors.New("打开链接仅支持本机同源访问"))
		return
	}
	var input struct {
		URL string `json:"url"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	target, err := externalURL(input.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	command, ok := openFileCommand(runtime.GOOS, target, false)
	if !ok {
		writeError(w, http.StatusNotImplemented, errors.New("当前系统不支持打开链接"))
		return
	}
	command.Timeout = 30 * time.Second
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	result, err := (executor.Local{DataDir: s.DataDir}).Run(ctx, command)
	// rundll32 启动浏览器后立刻返回 0；其他系统用 open/xdg-open 的退出码判断是否成功。
	if err == nil && runtime.GOOS != "windows" {
		err = result.Err()
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New("没能打开链接："+err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"opened": true})
}

// openLocatedFile 在文件所在设备上用默认应用打开它；可执行类型只在文件管理器里选中。
func (s *Service) openLocatedFile(w http.ResponseWriter, r *http.Request, located task.LocatedArtifact, wantReveal bool) {
	reveal := wantReveal || executableExtensions[strings.ToLower(filepath.Ext(located.Path))]
	command, ok := openFileCommand(located.Info.OS, located.Path, reveal)
	if !ok {
		writeError(w, http.StatusNotImplemented, errors.New("工作目录所在的系统不支持用默认应用打开文件"))
		return
	}
	command.Dir, command.Timeout = located.Info.Home, 30*time.Second
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	result, err := located.Executor.Run(ctx, command)
	// explorer.exe 成功时也常返回 1，不据此判失败。
	if err == nil && located.Info.OS != "windows" {
		err = result.Err()
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New("没能打开文件："+err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": located.Path, "revealed": reveal})
}
