package runner

import (
	"context"
	"fmt"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// 测试不读开发机上真实的 Codex 配置，也不启动用户的登录 shell。
	home, err := os.MkdirTemp("", "milo-codex-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("CODEX_HOME", home)
	loginShellVariable = func(context.Context, string) (string, bool) { return "", false }
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
