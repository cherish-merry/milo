// Package webui serves the built Milo frontend from the backend process so a
// packaged client needs no separate dev server. Assets are only present in
// builds made with the miloui tag; other builds report Available as false.
package webui

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// Available reports whether this build carries the frontend bundle.
func Available() bool { return assets != nil }

// Handler serves the bundle with single-page fallback to index.html.
func Handler() http.Handler { return handlerFor(assets, buildTime()) }

func handlerFor(assets fs.FS, modTime time.Time) http.Handler {
	if assets == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "frontend bundle not built into this binary; run the dev server or build with -tags miloui", http.StatusNotFound)
		})
	}
	files := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 界面带工具审批按钮，禁止被其他站点嵌入，防点击劫持。
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if info, err := fs.Stat(assets, name); name == "" || err != nil || info.IsDir() {
			// Unknown paths belong to the client router, not to a missing asset.
			serveIndex(w, r, assets, modTime)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			// Vite fingerprints these names, so they are safe to cache hard.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, assets fs.FS, modTime time.Time) {
	data, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		http.Error(w, "index.html missing from bundle", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "index.html", modTime, bytes.NewReader(data))
}
