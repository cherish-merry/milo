package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestMissingBundleShowsBrowsersAPage(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	w := httptest.NewRecorder()
	handlerFor(nil, time.Time{}).ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 so a probing client can tell there is no interface", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("Content-Type = %q, want an HTML page for a browser", ct)
	}
	if body := w.Body.String(); !strings.Contains(body, "没有内置界面") || !strings.Contains(body, "127.0.0.1:1420") {
		t.Fatalf("page should explain the missing bundle and point at the dev server, got:\n%s", body)
	}
}

func TestMissingBundleGivesToolsTheReason(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Accept", "*/*")
	w := httptest.NewRecorder()
	handlerFor(nil, time.Time{}).ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("Content-Type = %q, want plain text for non-browser clients", ct)
	}
	if !strings.Contains(w.Body.String(), "-tags miloui") {
		t.Fatalf("reason should name the build tag, got %q", w.Body.String())
	}
}

func TestBundleServesIndexForClientRoutes(t *testing.T) {
	assets := fstest.MapFS{
		"index.html":    {Data: []byte("<html>milo</html>")},
		"assets/app.js": {Data: []byte("1")},
	}
	h := handlerFor(assets, time.Unix(0, 0))

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks/123", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "milo") {
		t.Fatalf("client route: status %d body %q, want index.html", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("client route Content-Type = %q, want text/html", ct)
	}

	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if w.Code != http.StatusOK || w.Body.String() != "1" {
		t.Fatalf("asset: status %d body %q", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("fingerprinted asset Cache-Control = %q, want immutable", cc)
	}
}
