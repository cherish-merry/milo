package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// 群不绑定工作目录：拉群时不选目录，之后在群里添加、移除多个目录；群聊和群下任务都能读写这些目录，说明里也列出来。
func TestGroupFolders(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: task.TaskProvider{Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: &teamAgent{}}}
	}
	handler := s.Handler()
	rec := teamCall(t, handler, "POST", "/api/groups", `{"name":"官网改版","owner":{"runtime":"claude-code"},"members":[]}`)
	if rec.Code != 201 {
		t.Fatalf("create group: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Group.Workspace != nil || len(created.Group.Folders) != 0 {
		t.Fatalf("new group should have no folder: %+v", created.Group)
	}

	var ids, paths []string
	for _, name := range []string{"site", "docs"} {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		folder, err := s.Store.RegisterTaskWorkspace("", name, dir, false)
		if err != nil {
			t.Fatal(err)
		}
		ids, paths = append(ids, folder.ID), append(paths, folder.Path)
	}
	body, _ := json.Marshal(map[string]any{"folders": append(ids, ids[0])})
	rec = teamCall(t, handler, "PATCH", "/api/groups/"+created.Group.ID, string(body))
	if rec.Code != 200 {
		t.Fatalf("add folders: %d %s", rec.Code, rec.Body)
	}
	var updated struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if len(updated.Group.Folders) != 2 || updated.Group.Folders[0].Path != paths[0] || updated.Group.Folders[1].Path != paths[1] {
		t.Fatalf("folders deduped and kept in order: %+v", updated.Group.Folders)
	}

	chat, err := s.Store.LoadTask(created.Group.ChatTask)
	if err != nil {
		t.Fatal(err)
	}
	roots := s.Store.TaskFileRoots(chat)
	for _, path := range paths {
		if !slices.Contains(roots, path) {
			t.Fatalf("group chat should be allowed to write %s: %v", path, roots)
		}
	}
	// 群下任务（GroupID）和成员子任务（Parent.GroupID）同样放行。
	child := &task.Task{ID: "child", Parent: &task.TaskParent{GroupID: created.Group.ID}}
	if roots := s.Store.TaskFileRoots(child); !slices.Contains(roots, paths[1]) {
		t.Fatalf("member task roots: %v", roots)
	}
	if _, _, text, ok := s.teamBlock(chat, "/tmp/x/"); !ok || !strings.Contains(text, paths[0]) || !strings.Contains(text, paths[1]) {
		t.Fatalf("instructions should list folders: %s", text)
	}

	// 移除一个：只剩 docs；不在工作空间列表里的 id 报错。
	body, _ = json.Marshal(map[string]any{"folders": ids[1:]})
	if rec = teamCall(t, handler, "PATCH", "/api/groups/"+created.Group.ID, string(body)); rec.Code != 200 {
		t.Fatalf("remove folder: %d %s", rec.Code, rec.Body)
	}
	if roots := s.Store.TaskFileRoots(chat); slices.Contains(roots, paths[0]) || !slices.Contains(roots, paths[1]) {
		t.Fatalf("removed folder still allowed: %v", roots)
	}
	if rec = teamCall(t, handler, "PATCH", "/api/groups/"+created.Group.ID, `{"folders":["missing"]}`); rec.Code != 400 {
		t.Fatalf("unknown folder: %d %s", rec.Code, rec.Body)
	}
}
