package server

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 网页预览要取页面旁边的样式、脚本：只放行网页素材类型，按纯文本返回，仍然限制在任务工作目录内。
func TestTaskFileServesWebAssets(t *testing.T) {
	base := t.TempDir()
	site := filepath.Join(base, "site")
	if err := os.MkdirAll(site, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(site, "styles.css"):  "body{color:red}",
		filepath.Join(site, "logo.svg"):    "<svg/>",
		filepath.Join(site, ".env"):        "TOKEN=x",
		filepath.Join(site, "config.json"): "{}",
		filepath.Join(base, "outside.css"): "outside",
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := New(base, base)
	workspace, err := s.Store.RegisterTaskWorkspace("", "site", site, false)
	if err != nil {
		t.Fatal(err)
	}
	created, err := s.Store.CreateTaskInWorkspace("官网", "claude-code", workspace)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.Handler()
	for path, want := range map[string]int{
		"styles.css": 200, "logo.svg": 200, filepath.Join(workspace.Path, "styles.css"): 200,
		".env": 415, "config.json": 415, "missing.css": 404,
		"../outside.css": 403, filepath.Join(base, "outside.css"): 403,
	} {
		rec := teamCall(t, handler, "GET", "/api/tasks/"+created.ID+"/files?path="+url.QueryEscape(path), "")
		if rec.Code != want {
			t.Errorf("%s: got %d want %d: %s", path, rec.Code, want, rec.Body)
		}
		if want == 200 && (!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") || rec.Header().Get("X-Content-Type-Options") != "nosniff") {
			t.Errorf("%s must not be executable on this origin: %v", path, rec.Header())
		}
	}
}
