package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/task"
)

// 手机经 Milo Cloud 中转拿大的任务 JSON 时要压缩，小回答、变化推送和文件下载不压缩。
func TestMobileCompressesLargeJSON(t *testing.T) {
	big := `{"x":"` + strings.Repeat("任务记录", 20000) + `"}`
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", "rev-1")
		if r.URL.Query().Get("small") != "" {
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, big)
	})
	request := func(target, encoding string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		if encoding != "" {
			r.Header.Set("Accept-Encoding", encoding)
		}
		return r
	}

	r := request("/api/tasks/t1", "br, gzip;q=0.8")
	if !mobileCompressible(r) {
		t.Fatal("task GET with gzip should be compressible")
	}
	w := httptest.NewRecorder()
	serveCompressed(w, r, handler)
	if w.Code != http.StatusCreated || w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("ETag") != "rev-1" || w.Body.Len() >= len(big)/5 {
		t.Fatalf("large JSON: status %d encoding %q etag %q size %d of %d", w.Code, w.Header().Get("Content-Encoding"), w.Header().Get("ETag"), w.Body.Len(), len(big))
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if plain, _ := io.ReadAll(zr); string(plain) != big {
		t.Fatal("decompressed body differs")
	}

	w = httptest.NewRecorder()
	serveCompressed(w, request("/api/tasks?small=1", "gzip"), handler)
	if w.Header().Get("Content-Encoding") != "" || w.Body.String() != `{"ok":true}` || w.Code != http.StatusOK {
		t.Fatalf("small JSON should pass through: %q %q %d", w.Header().Get("Content-Encoding"), w.Body.String(), w.Code)
	}
	for _, r := range []*http.Request{request("/api/tasks/t1", ""), request("/api/tasks/t1", "br"), request("/api/stream", "gzip"), request("/api/tasks/t1/artifacts/a1", "gzip"), request("/api/tasks/t1/files", "gzip"), httptest.NewRequest(http.MethodPost, "/api/tasks", nil)} {
		if r.Method == http.MethodPost {
			r.Header.Set("Accept-Encoding", "gzip")
		}
		if mobileCompressible(r) {
			t.Fatalf("%s %s %q should not be compressed", r.Method, r.URL.Path, r.Header.Get("Accept-Encoding"))
		}
	}
}

// 手机第一次打开长任务时只带最近的记录，并报出前面略过的条数，增量刷新能接上。
func TestMobileTailKeepsRecentEvents(t *testing.T) {
	events := make([]task.AutonomousEvent, mobileTaskTail+25)
	for i := range events {
		events[i].Seq = i + 1
	}
	kept, from := mobileTail(events)
	if from != 25 || len(kept) != mobileTaskTail || kept[0].Seq != 26 || kept[len(kept)-1].Seq != len(events) {
		t.Fatalf("tail: from %d len %d first %d", from, len(kept), kept[0].Seq)
	}
	short, from := mobileTail(events[:10])
	if from != 0 || len(short) != 10 {
		t.Fatalf("short task should be untouched: from %d len %d", from, len(short))
	}
}
