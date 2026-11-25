package remoteturn

import (
	"fmt"
	"html"
	"net/http"
)

// WriteLoginPage 写一个说明登录结果的小页面：浏览器里完成登录后用户看到的就是它，调度服务和 Milo 客户端共用。
func WriteLoginPage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	title, message = html.EscapeString(title), html.EscapeString(message)
	fmt.Fprintf(w, loginPage, title, title, message)
}

const loginPage = `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s · Milo</title>
<style>
:root{color-scheme:light dark;--ink:#1f2328;--muted:#59636e;--paper:#fff;--page:#f6f8fa;--line:#d1d9e0}
@media(prefers-color-scheme:dark){:root{--ink:#e6edf3;--muted:#9198a1;--paper:#151b23;--page:#0d1117;--line:#3d444d}}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--page);color:var(--ink);font:14px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
main{width:min(440px,calc(100vw - 32px));box-sizing:border-box;padding:32px;border:1px solid var(--line);border-radius:12px;background:var(--paper)}
small{display:block;margin-bottom:8px;color:var(--muted);font-size:12px;letter-spacing:.04em}
h1{margin:0 0 8px;font-size:20px;line-height:1.4}
p{margin:0;color:var(--muted);overflow-wrap:anywhere}
</style></head>
<body><main><small>MILO</small><h1>%s</h1><p>%s</p></main></body></html>
`
