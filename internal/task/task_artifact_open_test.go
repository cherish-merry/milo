package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func digestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestLocateTaskArtifact(t *testing.T) {
	root := t.TempDir()
	store := NewStore(root)
	created, err := store.CreateTaskInWorkspace("写报告", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := store.TaskExecutionDirectory(created)
	if err != nil {
		t.Fatal(err)
	}
	big := []byte("large report body")
	if err = os.WriteFile(filepath.Join(workspace, "big.pdf"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	small := []byte("# 周报\n")
	current, _ := store.LoadTask(created.ID)
	current.Artifacts = append(current.Artifacts,
		TaskArtifact{ID: "copy", Name: "周报.md", SHA256: digestOf(small), Size: len(small), Content: small},
		TaskArtifact{ID: "linked", Linked: true, Path: "big.pdf", Name: "big.pdf", SHA256: digestOf(big), Size: len(big)},
	)
	if err = store.SaveTask(current); err != nil {
		t.Fatal(err)
	}

	// 只登记路径的大文件内容没变：直接用工作目录里的原文件。
	located, err := store.LocateTaskArtifact(created.ID, "linked")
	if err != nil || located.Path != filepath.Join(workspace, "big.pdf") {
		t.Fatalf("linked artifact = %q, %v", located.Path, err)
	}

	// 工作目录里没有对应原文件的副本版本：写到任务目录下的只读副本再打开，重复打开复用同一份。
	for range 2 {
		located, err = store.LocateTaskArtifact(created.ID, "copy")
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(root, "tasks", created.ID, "opened", "copy", "周报.md"); located.Path != want {
			t.Fatalf("copy path = %q, want %q", located.Path, want)
		}
		if data, err := os.ReadFile(located.Path); err != nil || string(data) != string(small) {
			t.Fatalf("copy content = %q, %v", data, err)
		}
	}

	// 大文件被改写后没有副本可还原。
	if err = os.WriteFile(filepath.Join(workspace, "big.pdf"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = store.LocateTaskArtifact(created.ID, "linked"); !errors.Is(err, ErrArtifactChanged) {
		t.Fatalf("changed linked artifact err = %v", err)
	}
	if _, err = store.LocateTaskArtifact(created.ID, "missing"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing artifact err = %v", err)
	}
}
