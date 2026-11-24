package server

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/milo-dev/milo/internal/task"
)

// Milo 按命令名在 PATH 里找运行时（claude、codex、grok、dsh），PATH 里没有就检测不到。界面要把这一点说清楚：
// 检测不到不一定是没装，可能只是命令不在 PATH 里。这里给运行时列表补三样（只对本机请求）：
//   - binary：要找的命令名；
//   - found_at：PATH 外常见位置里找到的那个命令（见 task.FindOffPath），没找到为空；
//   - link_command：把它加进 PATH 的命令原文（链接到 ~/.local/bin），用户想自己做时复制到终端。
// 以及 search_dirs：Milo 现在查找命令的目录，说明机制时给用户看。

// homeShort 把用户目录写成 ~，界面上不露完整的本机路径。
func homeShort(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return path
}

// searchDirs 是 Milo 后端现在的 PATH（去重、去空、用户目录写成 ~）。
func searchDirs() []string {
	seen := map[string]bool{}
	var dirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, homeShort(dir))
	}
	return dirs
}

// linkName 是放进 ~/.local/bin 的文件名：Windows 上用一个 .cmd 包装脚本转调（普通用户建不了符号链接）。
func linkName(goos, binary string) string {
	if goos == "windows" {
		return binary + ".cmd"
	}
	return binary
}

// linkCommand 是把 target 加进 PATH 的命令原文，和「加入路径」按钮做的事一样。
func linkCommand(goos, target, binary string) string {
	if goos == "windows" {
		return fmt.Sprintf(`New-Item -ItemType Directory -Force "$env:USERPROFILE\.local\bin" | Out-Null; Set-Content "$env:USERPROFILE\.local\bin\%s" '@"%s" %%*'`, linkName(goos, binary), target)
	}
	return fmt.Sprintf(`mkdir -p "$HOME/.local/bin" && ln -s "%s" "$HOME/.local/bin/%s"`, target, binary)
}

// fillPathHelp 给检测不到的运行时补上 found_at 和 link_command。
func (s *Service) fillPathHelp(view *runtimeView) {
	if view.Binary == "" || view.Reason != "not_installed" {
		return
	}
	if target := task.FindOffPath(view.Binary); target != "" {
		view.FoundAt = homeShort(target)
		view.LinkCommand = linkCommand(runtime.GOOS, target, filepath.Base(view.Binary))
	}
}

// linkRuntime 把 PATH 外找到的命令链接进 ~/.local/bin：只链接后端自己找到的那个文件，不接受界面传路径；
// 目标已存在时不覆盖。链接后把 ~/.local/bin 并进本进程的 PATH，重新检测就能找到。
func (s *Service) linkRuntime(w http.ResponseWriter, r *http.Request) {
	if !localWorkspaceRequest(r) {
		writeError(w, http.StatusForbidden, errors.New("只能在运行 Milo 的这台电脑上操作"))
		return
	}
	binary := filepath.Base(s.runtimeBinary(r.PathValue("id")))
	if binary == "" || binary == "." {
		writeError(w, http.StatusNotFound, errors.New("unknown runtime"))
		return
	}
	if path, err := exec.LookPath(binary); err == nil {
		writeError(w, http.StatusConflict, fmt.Errorf("PATH 里已经有 %s 了（%s），点「重新检测」就行", binary, homeShort(path)))
		return
	}
	target := task.FindOffPath(binary)
	if target == "" {
		writeError(w, http.StatusNotFound, fmt.Errorf("没有在常见位置找到 %s；装好后让终端里能直接运行它，再点「重新检测」", binary))
		return
	}
	dir, err := task.LinkDir()
	if err == nil {
		err = os.MkdirAll(dir, 0o755)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	dest := filepath.Join(dir, linkName(runtime.GOOS, binary))
	if _, err := os.Lstat(dest); err == nil {
		writeError(w, http.StatusConflict, fmt.Errorf("%s 已经存在，Milo 没有覆盖它；请自己检查这个文件", homeShort(dest)))
		return
	}
	if runtime.GOOS == "windows" {
		err = os.WriteFile(dest, []byte("@\""+target+"\" %*\r\n"), 0o644)
	} else {
		err = os.Symlink(target, dest)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !pathHasDir(os.Getenv("PATH"), dir) {
		os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	s.invalidateRuntimes()
	writeJSON(w, http.StatusOK, map[string]string{"linked": homeShort(dest), "target": homeShort(target)})
}

func pathHasDir(path, dir string) bool {
	for _, entry := range filepath.SplitList(path) {
		if filepath.Clean(entry) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

// runtimeProblemText 是一个运行时用不了的原因，给人看的一句（建群、角色列表里用）。
func runtimeProblemText(info task.RuntimeInfo, binary string) string {
	switch info.Reason {
	case "not_installed":
		if binary != "" {
			return fmt.Sprintf("PATH 里没有 %s 命令，所以检测不到", binary)
		}
		return "检测不到"
	case "missing_capabilities", "incompatible", "tool_free_boundaries_unsupported":
		return "版本太旧，缺少 Milo 需要的能力"
	case "probe_failed":
		return "检测没有完成，请重新检测"
	case "adapter_unavailable":
		return "适配器不可用"
	case "not_configured":
		return "还没有连接"
	}
	if info.Auth == task.AuthLoginRequired {
		return "还没登录"
	}
	return "现在用不了"
}
