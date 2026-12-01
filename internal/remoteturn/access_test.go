package remoteturn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

func guardWith(t *testing.T, mode string, decision runner.PermissionDecision) (*accessGuard, *atomic.Int32, *runner.ProviderPermissionRequest) {
	t.Helper()
	cards := &atomic.Int32{}
	last := &runner.ProviderPermissionRequest{}
	g := newAccessGuard("zh-CN", mode, "s1", func(_ context.Context, req runner.ProviderPermissionRequest) (runner.PermissionDecision, error) {
		cards.Add(1)
		*last = req
		return decision, nil
	}, filepath.Join(t.TempDir(), "milo-data"))
	g.home = t.TempDir()
	return g, cards, last
}

func TestReviewModeOnlyAsksForSensitivePaths(t *testing.T) {
	g, cards, last := guardWith(t, "auto", runner.PermissionDeny)
	ctx := context.Background()
	project := filepath.Join(filepath.Dir(g.home), "project", "dsp-lpm")
	if err := g.check(ctx, project, false); err != nil || cards.Load() != 0 {
		t.Fatalf("ordinary outside read should pass without a card: %v cards=%d", err, cards.Load())
	}
	if err := g.check(ctx, filepath.Join(project, "out.txt"), true); err != nil || cards.Load() != 0 {
		t.Fatalf("writes were already reviewed by the runner: %v cards=%d", err, cards.Load())
	}
	key := filepath.Join(g.home, ".ssh", "id_rsa")
	if err := g.check(ctx, key, false); err == nil || cards.Load() != 1 {
		t.Fatalf("ssh key needs a card and a denial blocks it: %v cards=%d", err, cards.Load())
	}
	var input map[string]string
	_ = json.Unmarshal(last.Input, &input)
	if last.Tool != "Read" || input["file_path"] != key || last.Reason == "" || !strings.HasPrefix(last.RequestID, "access-") {
		t.Fatalf("card request = %+v", last)
	}
	if err := g.check(ctx, key, false); err == nil || cards.Load() != 1 {
		t.Fatal("a denied path must not ask again in the same turn")
	}
	for _, path := range []string{g.home, filepath.Join(project, ".env"), filepath.Join(project, "cert.pem"), g.private[0]} {
		before := cards.Load()
		if err := g.check(ctx, path, false); err == nil || cards.Load() != before+1 {
			t.Errorf("%s should be treated as sensitive", path)
		}
	}
	if err := g.check(ctx, filepath.Join(project, ".env.example"), false); err != nil {
		t.Errorf(".env.example is a template, not a secret: %v", err)
	}
}

func TestReviewModeRemembersApproval(t *testing.T) {
	g, cards, _ := guardWith(t, "auto", runner.PermissionAllowOnce)
	ctx := context.Background()
	dir := filepath.Join(g.home, ".aws")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := g.check(ctx, dir, false); err != nil {
		t.Fatal(err)
	}
	if err := g.check(ctx, filepath.Join(dir, "config"), false); err != nil || cards.Load() != 1 {
		t.Fatalf("files under an approved directory should not ask again: %v cards=%d", err, cards.Load())
	}
}

func TestAskModeAndFullAccess(t *testing.T) {
	ctx := context.Background()
	outside := filepath.Join(os.TempDir(), "elsewhere", "a.go")
	ask, cards, _ := guardWith(t, "ask", runner.PermissionAllowOnce)
	if err := ask.check(ctx, outside, false); err != nil || cards.Load() != 1 {
		t.Fatalf("ask mode asks before reading outside: %v cards=%d", err, cards.Load())
	}
	full, cards, _ := guardWith(t, "full", runner.PermissionDeny)
	if err := full.check(ctx, filepath.Join(full.home, ".ssh", "id_rsa"), false); err != nil || cards.Load() != 0 {
		t.Fatalf("full access never asks: %v cards=%d", err, cards.Load())
	}
}

func TestCardReasonFollowsLocale(t *testing.T) {
	var reason string
	g := newAccessGuard("en", "auto", "s1", func(_ context.Context, req runner.ProviderPermissionRequest) (runner.PermissionDecision, error) {
		reason = req.Reason
		return runner.PermissionDeny, nil
	})
	g.home = t.TempDir()
	err := g.check(context.Background(), filepath.Join(g.home, ".ssh", "id_rsa"), false)
	if reason != "A location that stores keys or sign-in credentials" || err == nil || !strings.HasPrefix(err.Error(), "The user did not approve") {
		t.Fatalf("english card reason = %q, err = %v", reason, err)
	}
}
