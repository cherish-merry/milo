package executor

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// 允许目录之外的访问交给 OutsideAccess：放行时照常执行，拒绝时把它的错误带回调用方，读写分得清。
func TestServeGuardedAsksOutsideRoots(t *testing.T) {
	root, other := tempRoot(t), tempRoot(t)
	outsideFile := filepath.Join(other, "notes.txt")
	if err := os.WriteFile(outsideFile, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy, err := RootsPolicy([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	type call struct {
		path  string
		write bool
	}
	calls := make(chan call, 8)
	denied := errors.New("用户没有批准")
	outside := func(_ context.Context, path string, write bool) error {
		calls <- call{path, write}
		if write {
			return denied
		}
		return nil
	}
	server, agent := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = ServeGuarded(ctx, agent, agent, Local{}, policy, outside)
	}()
	remote := newRemote("test-device", server, server, server, newKeyedMutex())
	defer func() { remote.Close(); cancel(); agent.Close(); <-done }()

	if data, err := remote.ReadFile(ctx, outsideFile, 0); err != nil || string(data) != "hi" {
		t.Fatalf("approved outside read: %q %v", data, err)
	}
	if got := <-calls; got.path != outsideFile || got.write {
		t.Fatalf("outside read reported as %+v", got)
	}
	if err := remote.WriteFile(ctx, filepath.Join(other, "new.txt"), []byte("x"), 0o600); err == nil || err.Error() != denied.Error() {
		t.Fatalf("denied outside write should fail with the guard's reason, got %v", err)
	}
	if got := <-calls; !got.write {
		t.Fatal("write_file must be reported as a write")
	}
	// 允许目录之内不经过 OutsideAccess。
	if err := remote.WriteFile(ctx, filepath.Join(root, "in.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-calls:
		t.Fatalf("inside access should not be guarded: %+v", got)
	default:
	}
}
