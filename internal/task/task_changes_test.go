package task

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/flow"
)

func TestWorktreeSnapshotsGiveExactTurnDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	store := NewStore(t.TempDir())
	created, err := store.CreateTaskInWorkspace("改代码", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := store.TaskExecutionDirectory(created)
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", workspace, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a.go", "one\ntwo\n")
	git("add", "a.go")
	git("commit", "-q", "-m", "init")
	// 执行前已有的未提交改动和未跟踪文件不算本轮改动。
	write("a.go", "one\ntwo\nthree\n")
	write("old.txt", "keep\n")
	indexBefore, _ := os.ReadFile(filepath.Join(workspace, ".git", "index"))
	objectsBefore := countFiles(t, filepath.Join(workspace, ".git", "objects"))

	ex, _ := store.ExecutorFor(created)
	ctx := context.Background()
	before := captureGitSnapshot(ctx, ex, workspace, created.ID)
	if before == nil || before.tree == "" {
		t.Fatal("expected a worktree tree snapshot")
	}
	write("a.go", "one\nTWO\nthree\n")
	write("new.txt", "hello\n")
	after := captureGitSnapshot(ctx, ex, workspace, created.ID)
	changes := diffGitSnapshots(ctx, ex, before, after, filepath.Join(workspace, ".milo"))
	if changes == nil || changes.FromTree != before.tree || changes.ToTree != after.tree {
		t.Fatalf("changes = %+v", changes)
	}
	got := map[string]TaskFileChange{}
	for _, file := range changes.Files {
		got[file.Path] = file
	}
	if len(got) != 2 || got["a.go"] != (TaskFileChange{Path: "a.go", Status: "modified", Added: 1, Removed: 1}) || got["new.txt"] != (TaskFileChange{Path: "new.txt", Status: "added", Added: 1}) {
		t.Fatalf("files = %+v", changes.Files)
	}
	// 快照用临时 index，不碰仓库的暂存区。
	if indexAfter, _ := os.ReadFile(filepath.Join(workspace, ".git", "index")); string(indexAfter) != string(indexBefore) {
		t.Fatal("snapshot must not modify the repository index")
	}
	// 快照对象写进任务目录，项目的 .git 对象库不新增任何文件。
	if objectsAfter := countFiles(t, filepath.Join(workspace, ".git", "objects")); objectsAfter != objectsBefore {
		t.Fatalf("repository objects changed: %d -> %d", objectsBefore, objectsAfter)
	}
	taskDir, _ := store.TaskDir(created.ID)
	if countFiles(t, filepath.Join(taskDir, "git-snapshots", "objects")) == 0 {
		t.Fatal("snapshot objects should live in the task directory")
	}

	current, _ := store.LoadTask(created.ID)
	if err = store.TaskEvent(current, AutonomousEvent{Kind: "changes", Changes: changes}); err != nil {
		t.Fatal(err)
	}
	diff, err := store.TaskChangeDiff(created.ID, changes.FromTree, changes.ToTree, "a.go")
	if err != nil || !strings.Contains(diff.Diff, "-two\n+TWO\n") || strings.Contains(diff.Diff, "+three") {
		t.Fatalf("diff = %q, %v", diff.Diff, err)
	}
	if _, err = store.TaskChangeDiff(created.ID, changes.FromTree, changes.ToTree, "old.txt"); err != ErrDiffUnavailable {
		t.Fatalf("unrecorded path err = %v", err)
	}
	if _, err = store.TaskChangeDiff(created.ID, "HEAD", changes.ToTree, "a.go"); err != ErrDiffUnavailable {
		t.Fatalf("arbitrary revision err = %v", err)
	}

	// 删除任务后快照不留残余。
	if err = flow.RemoveOwnedRecord(store.Root, "tasks", created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(taskDir, "git-snapshots")); !os.IsNotExist(err) {
		t.Fatalf("snapshots should be removed with the task: %v", err)
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	count := 0
	_ = filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			count++
		}
		return nil
	})
	return count
}
