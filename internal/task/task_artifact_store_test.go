package task

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func readArtifact(t *testing.T, store *Store, taskID, id string) []byte {
	t.Helper()
	_, body, _, err := store.OpenTaskArtifact(taskID, id)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestArtifactContentStoredOutsideTaskRecord(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("写报告", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	content := bytes.Repeat([]byte("周报内容"), 1000)
	current, _ := store.LoadTask(created.ID)
	current.Artifacts = append(current.Artifacts, TaskArtifact{ID: "copy", Name: "周报.md", SHA256: digestOf(content), Size: len(content), Content: content})
	if err = store.TaskEvent(current, AutonomousEvent{Kind: "message", Text: "done"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "tasks", created.ID, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("captured_content")) {
		t.Fatal("task.json still embeds artifact content")
	}
	if blob, err := os.ReadFile(filepath.Join(root, "tasks", created.ID, "artifacts", digestOf(content))); err != nil || !bytes.Equal(blob, content) {
		t.Fatalf("artifact blob = %d bytes, %v", len(blob), err)
	}
	if got := readArtifact(t, store, created.ID, "copy"); !bytes.Equal(got, content) {
		t.Fatal("artifact content mismatch")
	}
	// 后续事件不再重写或丢失副本。
	reloaded, _ := store.LoadTask(created.ID)
	if err = store.TaskEvent(reloaded, AutonomousEvent{Kind: "message", Text: "again"}); err != nil {
		t.Fatal(err)
	}
	if got := readArtifact(t, store, created.ID, "copy"); !bytes.Equal(got, content) {
		t.Fatal("artifact content lost after another event")
	}
	if storedArtifactBytes(reloaded) != len(content) {
		t.Fatalf("stored bytes = %d", storedArtifactBytes(reloaded))
	}
}

func TestMigrateTaskArtifactsKeepsLegacyReadable(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("旧任务", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.TaskEvent(created, AutonomousEvent{Kind: "message", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	// 伪造旧版本写下的 task.json：副本内嵌在 captured_content 里。
	path := filepath.Join(root, "tasks", created.ID, "task.json")
	raw, _ := os.ReadFile(path)
	var record map[string]any
	if err = json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	content := []byte("legacy artifact body")
	record["artifacts"] = []map[string]any{{"id": "old", "name": "a.md", "sha256": digestOf(content), "size": len(content), "captured_content": content, "created_at": created.CreatedAt}}
	legacy, _ := json.Marshal(record)
	if err = os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	// 迁移前照样能读。
	if got := readArtifact(t, store, created.ID, "old"); !bytes.Equal(got, content) {
		t.Fatal("legacy artifact unreadable")
	}
	migrated, err := store.MigrateTaskArtifacts()
	if err != nil || migrated != 1 {
		t.Fatalf("migrated = %d, %v", migrated, err)
	}
	if backup, err := os.ReadFile(path + ".pre-artifacts"); err != nil || !bytes.Equal(backup, legacy) {
		t.Fatalf("backup missing or changed: %v", err)
	}
	raw, _ = os.ReadFile(path)
	if bytes.Contains(raw, []byte("captured_content")) {
		t.Fatal("migration left inline content")
	}
	if got := readArtifact(t, store, created.ID, "old"); !bytes.Equal(got, content) {
		t.Fatal("migrated artifact unreadable")
	}
	loaded, err := store.LoadTask(created.ID)
	if err != nil || len(loaded.Events) != 1 {
		t.Fatalf("events after migration = %v, %v", loaded, err)
	}
	if migrated, _ = store.MigrateTaskArtifacts(); migrated != 0 {
		t.Fatalf("second migration = %d", migrated)
	}
}

func TestTaskEventSeesExternalMetadataChange(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("缓存", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	stale, _ := store.LoadTask(created.ID)
	if err = store.TaskEvent(created, AutonomousEvent{Kind: "message", Text: "one"}); err != nil {
		t.Fatal(err)
	}
	// 另一副本切换了运行时：缓存不能掩盖磁盘上的变化。
	switched, _ := store.LoadTask(created.ID)
	switched.Runtime, switched.runtimeSwitch = "codex", true
	if err = store.SaveTask(switched); err != nil {
		t.Fatal(err)
	}
	if err = store.TaskEvent(stale, AutonomousEvent{Kind: "message", Text: "stale"}); err == nil {
		t.Fatal("stale copy changed runtime without error")
	}
}
