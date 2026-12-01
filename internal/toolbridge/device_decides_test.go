package toolbridge

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/executor"
)

// Milo Cloud 的整条路径：推理服务器上的工具桥不再拦工作目录外的读取，交给客户端执行器按权限模式决定。
func TestDeviceDecidesOutsideReads(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	plain, secret := filepath.Join(other, "Service.java"), filepath.Join(other, "secret.pem")
	for _, path := range []string{plain, secret} {
		if err := os.WriteFile(path, []byte("class Service {}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	policy, err := executor.RootsPolicy([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	// 客户端：普通文件放行，.pem 拒绝（代表用户在卡片上点了拒绝）。
	outside := func(_ context.Context, path string, _ bool) error {
		if strings.HasSuffix(path, ".pem") {
			return os.ErrPermission
		}
		return nil
	}
	serverEnd, clientEnd := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = executor.ServeGuarded(ctx, clientEnd, clientEnd, executor.Local{}, policy, outside) }()
	remote := executor.NewRemote("client", serverEnd, serverEnd, serverEnd)
	t.Cleanup(func() { remote.Close(); cancel(); clientEnd.Close() })

	for _, decides := range []bool{false, true} {
		bridge := New()
		token, release := bridge.Open(&Session{Exec: remote, Root: root, DeviceDecides: decides})
		mux := http.NewServeMux()
		mux.Handle("/api/mcp/{token}", bridge)
		server := httptest.NewServer(mux)
		url := server.URL + "/api/mcp/" + token
		got, isErr := callToolContent(t, url, "Read", map[string]any{"file_path": plain})
		if decides && (isErr || !strings.Contains(got.Text, "class Service")) {
			t.Errorf("device decides: ordinary outside file should be readable, got %+v", got)
		}
		if !decides && !isErr {
			t.Errorf("old clients keep the workspace-only rule, got %+v", got)
		}
		if decides {
			if _, isErr = callToolContent(t, url, "Read", map[string]any{"file_path": secret}); !isErr {
				t.Error("a read the client refused must fail")
			}
		}
		server.Close()
		release()
	}
}
