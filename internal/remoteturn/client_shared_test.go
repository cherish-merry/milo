package remoteturn

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 客户端只依赖服务端的接口约定：这里用一个假服务核对认证方式、令牌核对和用量/计费读取的路径与错误处理。
// 调度服务本身的测试随服务端实现一起维护，不在这个仓库里。
func TestClientServiceContract(t *testing.T) {
	const good = "milo-good"
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+authMethodsPath, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"google":false,"token":true}`))
	})
	authorized := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+good {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}
	mux.HandleFunc("GET "+mePath, authorized(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"name":"alice"}`))
	}))
	mux.HandleFunc("GET "+usagePath, authorized(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"days":[]}`))
	}))
	mux.HandleFunc("GET "+billingPath, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	service := httptest.NewServer(mux)
	defer service.Close()
	ctx := context.Background()

	methods, err := FetchAuthMethods(ctx, service.URL)
	if err != nil || methods.Google || !methods.Token {
		t.Fatalf("auth methods = %+v, %v", methods, err)
	}
	if _, err = CheckToken(ctx, service.URL, good); err != nil {
		t.Fatalf("valid token rejected: %v", err)
	}
	if _, err = CheckToken(ctx, service.URL, "milo-bad"); !errors.Is(err, ErrTokenRejected) {
		t.Fatalf("bad token: want ErrTokenRejected, got %v", err)
	}
	if raw, err := FetchUsage(ctx, service.URL, good, nil); err != nil || string(raw) != `{"days":[]}` {
		t.Fatalf("usage = %s, %v", raw, err)
	}
	// 没开通计费的服务没有 /api/billing：客户端显示「没有开通计费」，而不是报错。
	if _, err = FetchBilling(ctx, service.URL, good); !errors.Is(err, ErrBillingUnsupported) {
		t.Fatalf("billing on a service without billing: want ErrBillingUnsupported, got %v", err)
	}
	if randomToken() == randomToken() {
		t.Fatal("randomToken must not repeat")
	}
}
