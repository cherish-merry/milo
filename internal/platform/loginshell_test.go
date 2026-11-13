package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLoginShellVariable(t *testing.T) {
	if runtime.GOOS == "windows" {
		if _, ok := LoginShellVariable(context.Background(), "PATH"); ok {
			t.Fatal("Windows has no login shell to read")
		}
		return
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	// 临时 HOME 里的 .profile 先打印一段欢迎语，再导出变量：只应读到变量值。
	home := t.TempDir()
	profile := "echo 'welcome back'\nexport MILO_LOGIN_TEST='value with spaces'\nexport MILO_LOGIN_EMPTY=''\n"
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", bash)
	t.Setenv("ENV", "")
	t.Setenv("MILO_LOGIN_TEST", "")
	os.Unsetenv("MILO_LOGIN_TEST")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if value, ok := LoginShellVariable(ctx, "MILO_LOGIN_TEST"); !ok || value != "value with spaces" {
		t.Fatalf("exported variable = %q, %v", value, ok)
	}
	for _, name := range []string{"MILO_LOGIN_EMPTY", "MILO_LOGIN_MISSING", "NOT A NAME", "$(id)"} {
		if value, ok := LoginShellVariable(ctx, name); ok {
			t.Fatalf("%q = %q, want not found", name, value)
		}
	}
}
