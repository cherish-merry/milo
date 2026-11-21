package task

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenTaskFilePreviewsFilesInsideWorkspace(t *testing.T) {
	store := NewStore(t.TempDir())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(dir, "shots"), 0o755); err != nil {
		t.Fatal(err)
	}
	png := []byte("\x89PNG\r\n\x1a\nfake image bytes")
	if err = os.WriteFile(filepath.Join(dir, "shots", "a.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateTaskInWorkspace("看图", LegacyTaskRuntime, &TaskWorkspace{ID: "w", Name: "w", Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	// 相对路径和工作目录内的绝对路径都能读到同一份内容。
	for _, name := range []string{"shots/a.png", filepath.Join(dir, "shots", "a.png")} {
		body, size, err := store.OpenTaskFile(created.ID, name, 1<<20)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		data, err := io.ReadAll(body)
		_ = body.Close()
		if err != nil || size != int64(len(png)) || string(data) != string(png) {
			t.Fatalf("%s: size %d data %q err %v", name, size, data, err)
		}
	}
	// 跳出工作目录、工作目录本身、空路径一律拒绝。
	for _, name := range []string{"../a.png", "shots/../../a.png", "/etc/hosts", dir, "", "  "} {
		if _, _, err := store.OpenTaskFile(created.ID, name, 1<<20); !errors.Is(err, ErrFileOutsideWorkspace) {
			t.Fatalf("%q should be refused, got %v", name, err)
		}
	}
	if _, _, err := store.OpenTaskFile(created.ID, "shots/a.png", 4); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("oversized file should be refused, got %v", err)
	}
	if _, _, err := store.OpenTaskFile(created.ID, "shots/missing.png", 1<<20); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file should report not found, got %v", err)
	}
}
