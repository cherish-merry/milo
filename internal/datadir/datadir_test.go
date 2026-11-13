package datadir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveFollowsSavedChoice(t *testing.T) {
	base, custom := t.TempDir(), filepath.Join(t.TempDir(), "data")
	if dir, warning := Resolve(base); dir != base || warning != "" {
		t.Fatalf("no choice: %s %q", dir, warning)
	}
	prepared, err := Prepare(custom)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(base, prepared); err != nil {
		t.Fatal(err)
	}
	if dir, warning := Resolve(base); dir != prepared || warning != "" {
		t.Fatalf("custom: %s %q", dir, warning)
	}
	// 目录不见了：退回默认并提示，不新建空目录。
	if err := os.Rename(prepared, prepared+"-gone"); err != nil {
		t.Fatal(err)
	}
	if dir, warning := Resolve(base); dir != base || warning == "" {
		t.Fatalf("missing: %s %q", dir, warning)
	}
	if _, err := os.Stat(prepared); !os.IsNotExist(err) {
		t.Fatal("resolve must not recreate a missing directory")
	}
	// 选回默认目录等于清除设置。
	if err := Save(base, base); err != nil {
		t.Fatal(err)
	}
	if chosen, err := Chosen(base); chosen != "" || err != nil {
		t.Fatalf("reset: %q %v", chosen, err)
	}
	if err := Save(base, ""); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareRejectsRelative(t *testing.T) {
	if _, err := Prepare("relative"); err == nil {
		t.Fatal("relative path should be rejected")
	}
}
