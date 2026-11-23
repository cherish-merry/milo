package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/task"
)

// 交付物旧版本可以删：去掉记录和副本文件，最新版不能删，删完腾出的位置清掉「版本已满」的提示。
func TestDeleteOutputVersion(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerTasks(mux)
	created, err := s.Store.CreateTaskInWorkspace("写自评", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	for i, body := range []string{"v1", "v2", "v3"} {
		digest := sha256.Sum256([]byte(body))
		created.Artifacts = append(created.Artifacts, task.TaskArtifact{ID: body, OutputID: "o1", Name: "a.md", SHA256: hex.EncodeToString(digest[:]), Size: len(body), Content: []byte(body), CreatedAt: start.Add(time.Duration(i) * time.Minute)})
	}
	created.OutputIssues = map[string]string{"o1": "版本数已达上限，删掉旧版本后下一轮再归档"}
	if err = s.Store.SaveTask(created); err != nil {
		t.Fatal(err)
	}
	dir, _ := s.Store.TaskDir(created.ID)
	blob := func(body string) string {
		digest := sha256.Sum256([]byte(body))
		return filepath.Join(dir, "artifacts", hex.EncodeToString(digest[:]))
	}
	if _, err = os.Stat(blob("v1")); err != nil {
		t.Fatalf("副本应该已存成文件: %v", err)
	}

	if rec := manageCall(t, mux, created.ID, `{"action":"delete_version","artifact_id":"v3"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("最新版应拒删，得到 %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, mux, created.ID, `{"action":"delete_version","artifact_id":"nope"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的版本应 404，得到 %d", rec.Code)
	}
	rec := manageCall(t, mux, created.ID, `{"action":"delete_version","artifact_id":"v1"}`)
	if rec.Code != 200 {
		t.Fatalf("删除旧版本失败: %d %s", rec.Code, rec.Body)
	}
	var view struct {
		Task task.Task `json:"task"`
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if ids := []string{view.Task.Artifacts[0].ID, view.Task.Artifacts[1].ID}; len(view.Task.Artifacts) != 2 || ids[0] != "v2" || ids[1] != "v3" {
		t.Fatalf("版本列表不对: %+v", view.Task.Artifacts)
	}
	if saved, _ := s.Store.LoadTask(created.ID); saved.OutputIssues["o1"] != "" {
		t.Fatalf("腾出位置后不该再提示版本已满: %q", saved.OutputIssues["o1"])
	}
	if _, err = os.Stat(blob("v1")); !os.IsNotExist(err) {
		t.Fatalf("被删版本的副本应清掉: %v", err)
	}
	if _, err = os.Stat(blob("v2")); err != nil {
		t.Fatalf("其他版本的副本不能动: %v", err)
	}
	if res, _ := s.Store.LoadTask(created.ID); len(res.Artifacts) != 2 {
		t.Fatalf("删除没落盘: %d", len(res.Artifacts))
	}
}
