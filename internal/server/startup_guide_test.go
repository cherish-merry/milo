package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// guideProviders 模拟同事那台机器：Claude Code 版本太旧、Codex 检测不到，DeepSeek 和 Grok 能用。
func guideProviders(context.Context) task.TaskProviders {
	info := func(id, name string, installed, available bool, reason string) task.TaskProvider {
		return task.TaskProvider{Info: task.RuntimeInfo{ID: id, Name: name, Installed: installed, Available: available, TaskCapable: true, Reason: reason}, Agent: runner.ClaudeCodeAgent{}}
	}
	return task.TaskProviders{
		task.LegacyTaskRuntime: info(task.LegacyTaskRuntime, "Claude Code", true, false, "missing_capabilities"),
		"codex":                info("codex", "Codex", false, false, "not_installed"),
		runner.DeepSeekRuntime: info(runner.DeepSeekRuntime, "DeepSeek", true, true, ""),
		runner.GrokRuntime:     info(runner.GrokRuntime, "Grok", true, true, ""),
	}
}

func ownerRole(t *testing.T, s *Service) (runtime, unavailable string) {
	t.Helper()
	rec := teamCall(t, s.Handler(), "GET", "/api/roles", "")
	var body struct {
		Roles []struct {
			Name    string `json:"name"`
			Binding struct {
				Runtime string `json:"runtime"`
			} `json:"binding"`
			Unavailable string `json:"unavailable"`
		} `json:"roles"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Roles) != 1 || body.Roles[0].Name != "主助手" {
		t.Fatalf("roles = %d %s", rec.Code, rec.Body)
	}
	return body.Roles[0].Binding.Runtime, body.Roles[0].Unavailable
}

// 自动建的群主不再写死 Claude Code：Claude、Codex 都用不了时取能用的 DeepSeek（按名称顺序），
// 用户在引导里选过的优先。
func TestDefaultOwnerUsesAnAvailableRuntime(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	s.DiscoverRuntimes = guideProviders
	if runtimeID, problem := ownerRole(t, s); runtimeID != runner.DeepSeekRuntime || problem != "" {
		t.Fatalf("default owner = %q (%q), want deepseek", runtimeID, problem)
	}

	base = t.TempDir()
	s = New(base, base)
	s.DiscoverRuntimes = guideProviders
	if err := s.onboarding.Set(onboardingSettings{Runtime: runner.GrokRuntime}); err != nil {
		t.Fatal(err)
	}
	if runtimeID, _ := ownerRole(t, s); runtimeID != runner.GrokRuntime {
		t.Fatalf("owner with grok chosen = %q", runtimeID)
	}
}

// 群主绑在用不了的运行时上时，建群的报错说清是谁、哪个运行时、为什么、去哪改；角色列表里的原因也是这句。
func TestCreateGroupExplainsUnavailableOwner(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	s.DiscoverRuntimes = guideProviders
	handler := s.Handler()
	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"老助手","job":"接话","binding":{"runtime":"claude-code"},"avatar":{"glyph":"","color":"c1"}}`)
	var created struct {
		Role struct {
			ID string `json:"id"`
		} `json:"role"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &created) != nil {
		t.Fatalf("create role = %d %s", rec.Code, rec.Body)
	}
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"周会","owner_role":"`+created.Role.ID+`","members":[]}`)
	body := rec.Body.String()
	for _, want := range []string{"群主「老助手」现在用不了", "Claude Code 版本太旧", "「角色」页"} {
		if rec.Code != 400 || !strings.Contains(body, want) {
			t.Fatalf("create group = %d %s, want %q", rec.Code, body, want)
		}
	}
}

// PATH 里没有命令时去常见位置找：运行时列表带上命令名、找到的位置、加入 PATH 的命令和查找目录；
// 「加入路径」把它链接进 ~/.local/bin，之后 PATH 里就有了，不覆盖已有文件。
func TestRuntimeListExplainsPathAndLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上建的是 .cmd 包装脚本，另测")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	searchDir := t.TempDir()
	t.Setenv("PATH", searchDir)
	grok := filepath.Join(home, ".grok", "bin", "grok")
	if err := os.MkdirAll(filepath.Dir(grok), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(grok, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{
			runner.GrokRuntime: {Info: task.RuntimeInfo{ID: runner.GrokRuntime, Name: "Grok", Reason: "not_installed"}},
			// dsh 在假的用户目录里没有，常见位置都找不到（codex 不适合当这个例子：真机的 /Applications 里可能就有一份）。
			runner.DeepSeekRuntime: {Info: task.RuntimeInfo{ID: runner.DeepSeekRuntime, Name: "DeepSeek", Reason: "not_installed"}},
		}
	}
	handler := s.Handler()
	rec := teamCall(t, handler, "GET", "/api/runtimes", "")
	var list struct {
		Runtimes []struct {
			ID          string `json:"id"`
			Binary      string `json:"binary"`
			FoundAt     string `json:"found_at"`
			LinkCommand string `json:"link_command"`
		} `json:"runtimes"`
		SearchDirs []string `json:"search_dirs"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil || !slices.Contains(list.SearchDirs, searchDir) {
		t.Fatalf("runtimes = %d %s", rec.Code, rec.Body)
	}
	views := map[string]int{}
	for i, view := range list.Runtimes {
		views[view.ID] = i
	}
	if view := list.Runtimes[views["grok"]]; view.Binary != "grok" || view.FoundAt != filepath.Join("~", ".grok", "bin", "grok") || !strings.Contains(view.LinkCommand, `ln -s "`+grok+`" "$HOME/.local/bin/grok"`) {
		t.Fatalf("grok view = %+v", view)
	}
	if view := list.Runtimes[views["deepseek"]]; view.Binary != "dsh" || view.FoundAt != "" || view.LinkCommand != "" {
		t.Fatalf("deepseek view = %+v", view)
	}

	if rec = teamCall(t, handler, "POST", "/api/runtimes/deepseek/link", ""); rec.Code != 404 || !strings.Contains(rec.Body.String(), "没有在常见位置找到 dsh") {
		t.Fatalf("link deepseek = %d %s", rec.Code, rec.Body)
	}
	if rec = teamCall(t, handler, "POST", "/api/runtimes/grok/link", ""); rec.Code != 200 {
		t.Fatalf("link grok = %d %s", rec.Code, rec.Body)
	}
	link := filepath.Join(home, ".local", "bin", "grok")
	if target, err := os.Readlink(link); err != nil || target != grok {
		t.Fatalf("link = %q, %v", target, err)
	}
	if !pathHasDir(os.Getenv("PATH"), filepath.Join(home, ".local", "bin")) {
		t.Fatalf("PATH not extended: %s", os.Getenv("PATH"))
	}
	// 第二次：PATH 里已经能找到了。
	if rec = teamCall(t, handler, "POST", "/api/runtimes/grok/link", ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "已经有 grok") {
		t.Fatalf("link again = %d %s", rec.Code, rec.Body)
	}
	// 目标文件已存在时不覆盖。
	t.Setenv("PATH", t.TempDir())
	if rec = teamCall(t, handler, "POST", "/api/runtimes/grok/link", ""); rec.Code != 409 || !strings.Contains(rec.Body.String(), "没有覆盖") {
		t.Fatalf("link over existing = %d %s", rec.Code, rec.Body)
	}
}
