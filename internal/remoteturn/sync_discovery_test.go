package remoteturn

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/skillsync"
)

// 技能同步地址由推理服务下发：相对路径接在服务地址后面，绝对地址原样使用；服务端关闭或旧版服务没有接口时不同步；
// 连不上或登录过期时是「未连接」，不是同步失败。
func TestSyncEndpointUsesTheAdvertisedAddress(t *testing.T) {
	var answer atomic.Value
	var calls atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/milo"+clientConfigPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body := answer.Load().(string)
		if body == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer service.Close()
	store := &runner.ModelSettingsStore{Root: t.TempDir()}
	endpoint := SyncEndpoint(store)
	if _, _, err := endpoint(); !errors.Is(err, skillsync.ErrNotConfigured) {
		t.Fatalf("not configured: %v", err)
	}
	save := func(url, token string) {
		t.Helper()
		if _, err := store.SaveInferenceService(runner.InferenceServiceUpdate{URL: url, Token: token}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		body, want string
		err        error
	}{
		{`{"skill_sync":{"enabled":true,"url":"/api/sync"}}`, service.URL + "/milo/api/sync", nil},
		{`{"skill_sync":{"enabled":true,"url":"https://sync.example.com/api/sync"}}`, "https://sync.example.com/api/sync", nil},
		{`{"skill_sync":{"enabled":false}}`, "", skillsync.ErrSyncDisabled},
		{"", "", skillsync.ErrSyncDisabled},
	} {
		answer.Store(c.body)
		endpoint = SyncEndpoint(store)
		save(service.URL+"/milo", "good")
		got, token, err := endpoint()
		if got != c.want || !errors.Is(err, c.err) || err == nil && token != "good" {
			t.Fatalf("%s: got %q %v", c.body, got, err)
		}
	}
	// 拿到的地址缓存一段时间，不是每轮都问。
	before := calls.Load()
	_, _, _ = endpoint()
	if calls.Load() != before {
		t.Fatal("the advertised address was fetched again within the cache period")
	}
	var offline *skillsync.OfflineError
	endpoint = SyncEndpoint(store)
	save(service.URL+"/milo", "expired")
	if _, _, err := endpoint(); !errors.As(err, &offline) {
		t.Fatalf("expired login: %v", err)
	}
	save("http://127.0.0.1:1", "good")
	if _, _, err := endpoint(); !errors.As(err, &offline) {
		t.Fatalf("unreachable service: %v", err)
	}
}
