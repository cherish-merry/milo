// Package webui serves the built Milo frontend from the backend process so a
// packaged client needs no separate dev server. Assets are only present in
// builds made with the miloui tag; other builds report Available as false.
package webui

import (
	"bytes"
	"io"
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
		return http.HandlerFunc(serveMissingBundle)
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

// missingBundleReason is the one-line answer for tools and scripts.
const missingBundleReason = "frontend bundle not built into this binary; run the dev server or build with -tags miloui"

// serveMissingBundle answers for a backend built without the miloui tag. A
// browser gets a page that explains the situation in words; other clients get
// the one-line reason. The status stays 404 so a packaged client probing the
// owner of a data directory can tell this backend has no interface to show.
func serveMissingBundle(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Error(w, missingBundleReason, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	io.WriteString(w, missingBundlePage)
}

// missingBundlePage follows the desktop loading page's look so the two read as
// one product. It names the dev server's default address because the backend
// cannot know whether one is running.
const missingBundlePage = `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>Milo</title>
    <style>
      :root { color-scheme: light dark; }
      body {
        margin: 0; height: 100vh; display: flex; align-items: center; justify-content: center;
        background: #f7f7f5; color: #1f1e1b;
        font: 14px/1.6 -apple-system, "PingFang SC", "Helvetica Neue", sans-serif;
      }
      @media (prefers-color-scheme: dark) { body { background: #1f1e1b; color: #f7f7f5; } }
      main { max-width: 30rem; padding: 2rem; }
      h1 { font-size: 1.1rem; font-weight: 600; margin: 0 0 .5rem; }
      p { margin: 0 0 .75rem; opacity: .7; }
      code { font: 13px ui-monospace, Menlo, monospace; white-space: nowrap; }
      a { color: inherit; }
    </style>
  </head>
  <body>
    <main>
      <h1>这个 Milo 后端没有内置界面</h1>
      <p>它是开发用的后端，编译时没有带上前端（缺少 <code>-tags miloui</code>），只提供接口。</p>
      <p>开发时请打开前端开发服务器，默认在 <a href="http://127.0.0.1:1420">http://127.0.0.1:1420</a>（<code>make web-dev</code> 会把它和后端一起启动）。</p>
      <p>要得到带界面的客户端，请用打包脚本构建（macOS 上是 <code>make mac-dmg</code>）。</p>
    </main>
  </body>
</html>
`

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
