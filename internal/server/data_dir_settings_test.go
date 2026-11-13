package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/datadir"
)

func dataDirCall(t *testing.T, handler http.Handler, method, body string) (*httptest.ResponseRecorder, dataDirView) {
	t.Helper()
	request := httptest.NewRequest(method, "/api/settings/data-dir", strings.NewReader(body))
	request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:1423"
	request.Header.Set("Sec-Fetch-Site", "same-origin")
	request.Header.Set("X-Milo-Workspace", "1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var view dataDirView
	_ = json.Unmarshal(recorder.Body.Bytes(), &view)
	return recorder, view
}

func TestDataDirSettingsTakeEffectOnNextStart(t *testing.T) {
	base, custom := t.TempDir(), filepath.Join(t.TempDir(), "milo-data")
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerDataDirSettings(mux)

	if rec, view := dataDirCall(t, mux, "GET", ""); rec.Code != 200 || view.Custom || view.Next != "" || view.Dir != base || view.DefaultDir != base {
		t.Fatalf("initial view %d %+v", rec.Code, view)
	}
	body, _ := json.Marshal(map[string]any{"dir": custom})
	rec, view := dataDirCall(t, mux, "PUT", string(body))
	if rec.Code != 200 || !view.Custom || view.Next == "" || view.Dir != base {
		t.Fatalf("switch %d %s", rec.Code, rec.Body)
	}
	if dir, _ := datadir.Resolve(base); dir != view.Next {
		t.Fatalf("next start uses %s, want %s", dir, view.Next)
	}
	// 新目录启动后：正在使用自定义目录，不再提示重新打开。
	next := New(view.Next, view.Next)
	next.BaseDir = base
	nextMux := http.NewServeMux()
	next.registerDataDirSettings(nextMux)
	if _, again := dataDirCall(t, nextMux, "GET", ""); !again.Custom || again.Next != "" || again.Dir != view.Next {
		t.Fatalf("after restart %+v", again)
	}
	// 恢复默认：要求重新打开回到默认目录。
	if rec, reset := dataDirCall(t, nextMux, "PUT", `{"dir":""}`); rec.Code != 200 || reset.Custom || reset.Next != base {
		t.Fatalf("reset %d %s", rec.Code, rec.Body)
	}
	if rec, _ := dataDirCall(t, mux, "PUT", `{"dir":"relative/path"}`); rec.Code != 400 {
		t.Fatalf("relative path should be rejected, got %d", rec.Code)
	}
}

func TestDataDirSettingsRejectWorkspaceMilo(t *testing.T) {
	base, project := t.TempDir(), t.TempDir()
	s := New(base, base)
	if _, err := s.Store.RegisterTaskWorkspace("", "项目", project, false); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerDataDirSettings(mux)
	body, _ := json.Marshal(map[string]any{"dir": filepath.Join(project, ".milo")})
	if rec, _ := dataDirCall(t, mux, "PUT", string(body)); rec.Code != 400 || !strings.Contains(rec.Body.String(), "工作空间") {
		t.Fatalf("workspace .milo should be rejected, got %d %s", rec.Code, rec.Body)
	}
}
