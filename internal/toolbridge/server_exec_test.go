package toolbridge

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/executor"
)

func TestServerExecQuotaAndNoCommands(t *testing.T) {
	dir, err := NewServerDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir.MaxBytes, dir.MaxFiles = 10, 2
	e := &serverExec{dir: dir}
	ctx := context.Background()
	if err = e.WriteFile(ctx, filepath.Join(dir.Dir, "a"), []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 覆盖同一个文件按新大小算。
	if err = e.WriteFile(ctx, filepath.Join(dir.Dir, "a"), []byte("1234567890"), 0o600); err != nil {
		t.Fatalf("rewriting within quota: %v", err)
	}
	if err = e.AppendFile(ctx, filepath.Join(dir.Dir, "a"), []byte("x")); err == nil || !strings.Contains(err.Error(), "已满") {
		t.Fatalf("append over quota: %v", err)
	}
	dir.MaxBytes = 100
	_ = e.WriteFile(ctx, filepath.Join(dir.Dir, "b"), []byte("x"), 0o600)
	if err = e.CreateFile(ctx, filepath.Join(dir.Dir, "c"), []byte("x"), 0o600); err == nil || !strings.Contains(err.Error(), "文件已达上限") {
		t.Fatalf("file count: %v", err)
	}
	if _, err = e.Run(ctx, executor.Command{Name: "sh", Args: []string{"-c", "echo pwned"}}); err == nil {
		t.Fatal("commands must not run on the server")
	}
	if dir.Rejected() != 3 {
		t.Fatalf("rejected %d", dir.Rejected())
	}
}
