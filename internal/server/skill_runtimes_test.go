package server

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func writeTestSkill(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: x\ndescription: d\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSkillRuntimesAndShare(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		// Windows 上用户目录读的是 USERPROFILE，不认 HOME。
		t.Setenv("USERPROFILE", home)
	}
	s := &Service{DataDir: t.TempDir()}
	writeTestSkill(t, filepath.Join(home, ".claude", "skills", "only-claude"))
	writeTestSkill(t, filepath.Join(home, ".dsh", "skills", "only-dsh"))
	external := filepath.Join(home, "repo", "skills", "linked")
	writeTestSkill(t, external)
	if err := os.MkdirAll(filepath.Join(home, ".grok", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(home, ".grok", "skills", "linked")); err != nil {
		// Windows 普通用户默认不能建软链，这项能力没法验证。
		t.Skipf("symlinks unavailable: %v", err)
	}

	if got := skillRuntimes("only-claude"); !slices.Equal(got, []string{"claude-code", "grok"}) {
		t.Fatalf("claude dir is also read by grok: %v", got)
	}
	if got := skillRuntimes("only-dsh"); !slices.Equal(got, []string{"deepseek"}) {
		t.Fatalf("only-dsh = %v", got)
	}
	if got := s.unsharedSkillIDs(); !slices.Equal(got, []string{"linked", "only-claude", "only-dsh"}) {
		t.Fatalf("unshared = %v", got)
	}
	for _, id := range []string{"only-claude", "only-dsh", "linked"} {
		if err := s.shareSkillWithAllRuntimes(id, true); err != nil {
			t.Fatal(id, err)
		}
		if got := skillRuntimes(id); len(got) != 4 {
			t.Fatalf("%s runtimes after share = %v", id, got)
		}
	}
	// 指向仓库的软链：原件不动，共享目录同样指向它。
	if _, err := os.Stat(filepath.Join(external, "SKILL.md")); err != nil {
		t.Fatal("external original must stay")
	}
	if target, _ := filepath.EvalSymlinks(filepath.Join(home, ".agents", "skills", "linked")); target != mustEval(t, external) {
		t.Fatalf("shared link -> %s", target)
	}
	// Claude 的目录现在是指向共享目录的软链，原来的实体目录已经搬走。
	if info, _ := os.Lstat(filepath.Join(home, ".claude", "skills", "only-claude")); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("claude copy must become a link")
	}
	if len(s.unsharedSkillIDs()) != 0 {
		t.Fatalf("still unshared: %v", s.unsharedSkillIDs())
	}
}

func mustEval(t *testing.T, path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}
