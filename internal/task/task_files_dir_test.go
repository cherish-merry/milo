package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newProjectTask(t *testing.T, store *Store) (*Task, string) {
	t.Helper()
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTaskInWorkspace("整理周报", LegacyTaskRuntime, &TaskWorkspace{Path: project})
	if err != nil {
		t.Fatal(err)
	}
	return task, project
}

// 新任务的 task.json 和交付物都在数据目录 tasks/<id>/work/ 下，项目里不生成 .milo；交付物按两种写法都能归档。
func TestTaskFilesLiveInDataDir(t *testing.T) {
	store := NewStore(t.TempDir())
	task, project := newProjectTask(t, store)
	if err := store.PrepareTaskFiles(task); err != nil {
		t.Fatal(err)
	}
	dir, err := store.TaskFilesDir(task)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(store.Root, "tasks", task.ID, "work"); dir != want {
		t.Fatalf("files dir = %s, want %s", dir, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "task.json")); err != nil {
		t.Fatalf("task.json not created in data dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, ".milo")); !os.IsNotExist(err) {
		t.Fatalf("project should not get a .milo directory: %v", err)
	}
	if roots := store.TaskFileRoots(task); len(roots) != 1 || roots[0] != dir {
		t.Fatalf("roots = %v", roots)
	}

	deliverables := filepath.Join(dir, "deliverables")
	if err := os.MkdirAll(deliverables, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"a.md": "甲", "b.md": "乙"} {
		if err := os.WriteFile(filepath.Join(deliverables, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "c.md"), []byte("丙"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 路径里有 Windows 的反斜杠，拼进 JSON 前要转义，否则文档不是合法 JSON。
	bPath := strings.ReplaceAll(filepath.Join(deliverables, "b.md"), `\`, `\\`)
	doc := `{"task_id":"` + task.ID + `","plan":[],"outputs":[` +
		`{"id":"a","type":"file","path":"deliverables/a.md"},` +
		`{"id":"b","type":"file","path":"` + bPath + `"},` +
		`{"id":"c","type":"file","path":"c.md"},` +
		`{"id":"d","type":"file","path":"/etc/hosts"}]}`
	if err := os.WriteFile(filepath.Join(dir, "task.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if !store.refreshTaskDocument(task) {
		t.Fatal("document not adopted")
	}
	store.publishTaskOutputs(task, project)
	for _, id := range []string{"a", "b", "c"} {
		if len(task.outputVersions(id)) != 1 || task.OutputIssues[id] != "" {
			t.Fatalf("output %s not archived: %v", id, task.OutputIssues)
		}
	}
	if task.OutputIssues["d"] == "" {
		t.Fatal("files outside the workspace and task files dir must be rejected")
	}
	if err := store.SaveTask(task); err != nil {
		t.Fatal(err)
	}
	for _, artifact := range task.Artifacts {
		_, reader, _, err := store.OpenTaskArtifact(task.ID, artifact.ID)
		if err != nil {
			t.Fatalf("open %s: %v", artifact.OutputID, err)
		}
		reader.Close()
	}
}

// 大文件只登记路径：在任务文件目录里时按绝对路径记，下载时照样能读到。
func TestLinkedOutputInTaskFilesDir(t *testing.T) {
	store := NewStore(t.TempDir())
	task, project := newProjectTask(t, store)
	if err := store.PrepareTaskFiles(task); err != nil {
		t.Fatal(err)
	}
	dir, _ := store.TaskFilesDir(task)
	big := filepath.Join(dir, "deliverables", "big.bin")
	if err := os.MkdirAll(filepath.Dir(big), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, make([]byte, taskArtifactLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	doc := `{"task_id":"` + task.ID + `","plan":[],"outputs":[{"id":"big","type":"file","path":"deliverables/big.bin"}]}`
	if err := os.WriteFile(filepath.Join(dir, "task.json"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	store.refreshTaskDocument(task)
	store.publishTaskOutputs(task, project)
	versions := task.outputVersions("big")
	if len(versions) != 1 || !versions[0].Linked || versions[0].Path != big {
		t.Fatalf("linked version = %+v, issues %v", versions, task.OutputIssues)
	}
	if err := store.SaveTask(task); err != nil {
		t.Fatal(err)
	}
	_, reader, size, err := store.OpenTaskArtifact(task.ID, versions[0].ID)
	if err != nil || size != int64(taskArtifactLimit+1) {
		t.Fatalf("open linked: size %d, %v", size, err)
	}
	reader.Close()
}

// 旧任务的 task.json 已经在项目的 .milo 里：继续用原位置，已登记的产出路径不变。
func TestLegacyTaskFilesStayInProject(t *testing.T) {
	store := NewStore(t.TempDir())
	task, project := newProjectTask(t, store)
	legacy := filepath.Join(project, ".milo", "tasks", task.ID)
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "task.json"), []byte(`{"task_id":"`+task.ID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 升级前就有的任务：Milo 启动后第一次问位置时旧文件已经在了（建任务时已问过一次，清掉缓存模拟重启）。
	filesDirs.Delete(store.Root + "\x00" + task.Device() + "\x00" + task.ID)
	dir, err := store.TaskFilesDir(task)
	if err != nil || dir != legacy {
		t.Fatalf("legacy files dir = %s, %v", dir, err)
	}
	if got := store.taskDirectory(task); got != legacy+string(filepath.Separator) {
		t.Fatalf("task_dir = %s", got)
	}
}

// 每轮开始前交付目录已经建好（自己的和群主的），成员不用再跑建目录命令去问用户（用户 12-04）。
func TestEnsureDeliverables(t *testing.T) {
	store := NewStore(t.TempDir())
	parent, _ := newProjectTask(t, store)
	child, _ := newProjectTask(t, store)
	child.Parent = &TaskParent{TaskID: parent.ID}
	store.ensureDeliverables(child)
	for _, item := range []*Task{child, parent} {
		dir, err := store.TaskFilesDir(item)
		if err != nil {
			t.Fatal(err)
		}
		if info, err := os.Stat(filepath.Join(dir, "deliverables")); err != nil || !info.IsDir() {
			t.Fatalf("deliverables for %s not created: %v", item.ID, err)
		}
	}
}
