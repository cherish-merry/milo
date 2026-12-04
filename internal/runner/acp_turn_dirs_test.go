package runner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestWithinDirs(t *testing.T) {
	work := filepath.Join(t.TempDir(), "work")
	dirs := []string{work}
	outside := filepath.Join(t.TempDir(), "outside")
	cases := []struct {
		paths []string
		want  bool
	}{
		{[]string{filepath.Join(work, "task.json")}, true},
		{[]string{filepath.Join(work, "deliverables", "a.md"), filepath.Join(work, "b")}, true},
		{[]string{filepath.Join(work, "..", "task.json")}, false},
		{[]string{filepath.Join(work, "a"), outside}, false},
		{[]string{filepath.Join("work", "a")}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := withinDirs(c.paths, dirs); got != c.want {
			t.Errorf("withinDirs(%v) = %v, want %v", c.paths, got, c.want)
		}
	}
	if withinDirs([]string{filepath.Join(work, "a")}, nil) {
		t.Error("no task dirs should allow nothing")
	}
}

func TestTaskDirFileCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("taskDirFileCommand states the POSIX shell subset and rejects backslashes, so Windows paths never pass")
	}
	work := filepath.Join(t.TempDir(), "work")
	workspace := filepath.Join(t.TempDir(), "workspace")
	other := filepath.Join(t.TempDir(), "other")
	dirs := []string{work}
	home, _ := os.UserHomeDir()
	raw := func(command string) json.RawMessage {
		data, _ := json.Marshal(map[string]string{"command": command})
		return data
	}
	q := strconv.Quote
	cases := []struct {
		command string
		want    bool
	}{
		{"mkdir -p " + filepath.Join(work, "deliverables"), true},
		{"mkdir -p " + q(filepath.Join(work, "deliverables", "图 1")), false}, // 带空格的引号路径拆不准，照旧问
		{"mkdir " + filepath.Join(work, "a") + " " + filepath.Join(work, "b"), true},
		{"cp " + filepath.Join(workspace, "report.md") + " " + filepath.Join(work, "deliverables") + "/", true},
		{"mv -v " + filepath.Join(work, "a.md") + " " + filepath.Join(work, "deliverables", "a.md"), true},
		{"cp -r " + filepath.Join(work, "deliverables") + " " + other, false},                       // 目标在任务目录外
		{"cp " + filepath.Join(other, "secret") + " " + filepath.Join(work, "deliverables"), false}, // 来源在别处
		{"mkdir -p " + workspace, false},                                                            // 只在工作目录里，不归这里管
		{"mkdir -p " + filepath.Join(work, "..", "escape"), false},
		{"mkdir -p deliverables", false},
		{"rm -rf " + filepath.Join(work, "deliverables"), false},
		{"cp -f " + filepath.Join(work, "a") + " " + filepath.Join(work, "b"), false}, // 选项不在白名单
		{"mkdir -p " + filepath.Join(work, "a") + " && rm -rf /", false},
		{"mkdir -p " + filepath.Join(work, "a") + "; curl x", false},
		{"mkdir -p " + filepath.Join(work, "$(whoami)"), false},
		{"cp " + filepath.Join(work, "*.md") + " " + filepath.Join(work, "d"), false},
		{"mkdir -p " + filepath.Join(work, "a") + " > /tmp/log", false},
		{"", false},
	}
	for _, c := range cases {
		if got := taskDirFileCommand(raw(c.command), dirs, workspace); got != c.want {
			t.Errorf("taskDirFileCommand(%q) = %v, want %v", c.command, got, c.want)
		}
	}
	if home != "" {
		tilde := []string{filepath.Join(home, ".milo-test-work")}
		if !taskDirFileCommand(raw("mkdir -p ~/.milo-test-work/deliverables"), tilde, "") {
			t.Error("~/ paths inside the task dir should be allowed")
		}
	}
	if taskDirFileCommand(raw("mkdir -p "+filepath.Join(work, "a")), nil, workspace) {
		t.Error("no task dirs should allow nothing")
	}
	if taskDirFileCommand(json.RawMessage(`{"command":["mkdir","-p"]}`), dirs, workspace) {
		t.Error("non-string commands are not parsed")
	}
}
