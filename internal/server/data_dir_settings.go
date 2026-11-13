package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/milo-dev/milo/internal/datadir"
)

// 数据目录放着任务、上传文件、自动化、工作空间分组和系统配置（模型、连接器、Prompt、Flow 模板、日志），
// 默认 ~/.milo，可以另选。选择记在默认目录的 data-dir.json，重新打开 Milo 后生效，不迁移旧数据。

type dataDirView struct {
	// Dir 是正在使用的目录；Next 是重新打开后要用的目录，与 Dir 相同时为空。
	Dir          string          `json:"dir"`
	DefaultDir   string          `json:"default_dir"`
	Custom       bool            `json:"custom"`
	Next         string          `json:"next,omitempty"`
	Summary      datadir.Summary `json:"summary"`
	Error        string          `json:"error,omitempty"`
	NativePicker bool            `json:"native_picker"`
}

func (s *Service) registerDataDirSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/data-dir", s.getDataDirSettings)
	mux.HandleFunc("PUT /api/settings/data-dir", s.putDataDirSettings)
	mux.HandleFunc("POST /api/settings/data-dir/pick", s.pickDataDir)
}

func (s *Service) baseDir() string {
	if s.BaseDir != "" {
		return s.BaseDir
	}
	return s.DataDir
}

func (s *Service) dataDirView(ctx context.Context) (dataDirView, error) {
	base := s.baseDir()
	view := dataDirView{Dir: s.DataDir, DefaultDir: base, Summary: datadir.Summarize(s.DataDir), Error: s.DataDirWarning}
	chosen, err := datadir.Chosen(base)
	if err != nil {
		return view, err
	}
	view.Custom = chosen != ""
	next := base
	if view.Custom {
		next = chosen
	}
	if !datadir.Same(next, s.DataDir) {
		view.Next = next
	}
	if ex, err := s.Store.WorkspaceExecutor(""); err == nil {
		if info, err := ex.Info(ctx); err == nil {
			_, view.NativePicker = folderPickerCommandTitled(info.OS, info.Home, "")
		}
	}
	return view, nil
}

func (s *Service) writeDataDirView(w http.ResponseWriter, r *http.Request) {
	view, err := s.dataDirView(r.Context())
	if err != nil {
		view.Error = "数据目录设置无法读取：" + err.Error()
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Service) getDataDirSettings(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	s.dataDirMu.Lock()
	defer s.dataDirMu.Unlock()
	s.writeDataDirView(w, r)
}

// putDataDirSettings 记下重新打开后使用的数据目录，dir 为空表示恢复默认。不迁移：旧目录原样留着，切回去仍能看到。
func (s *Service) putDataDirSettings(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	var input struct {
		Dir string `json:"dir"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.dataDirMu.Lock()
	defer s.dataDirMu.Unlock()
	base := s.baseDir()
	target := base
	if input.Dir != "" {
		resolved, err := datadir.Prepare(input.Dir)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		target = resolved
	}
	if err := s.checkNotWorkspaceMilo(target); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := datadir.Save(base, target); err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("无法保存设置："+err.Error()))
		return
	}
	log.Printf("data dir: next start uses %s", target)
	s.writeDataDirView(w, r)
}

// checkNotWorkspaceMilo 拒绝把某个工作空间里的 .milo 当数据目录：任务记录 tasks/<id>/task.json
// 会和工作空间里给 Agent 读写的 .milo/tasks/<id>/task.json 成为同一个文件，互相覆盖。
func (s *Service) checkNotWorkspaceMilo(dir string) error {
	if filepath.Base(dir) != ".milo" {
		return nil
	}
	workspaces, err := s.Store.ListTaskWorkspaces("")
	if err != nil {
		return nil
	}
	for _, workspace := range workspaces {
		if workspace.Path != "" && datadir.Same(filepath.Join(workspace.Path, ".milo"), dir) {
			return fmt.Errorf("这是工作空间「%s」里的 .milo 目录，Milo 会在这里给任务写说明文件，不能同时当数据目录，请换一个文件夹", workspace.Name)
		}
	}
	return nil
}

// pickDataDir 弹出本机目录选择器，只返回选中的路径；界面拿到后再调用 PUT 保存。
func (s *Service) pickDataDir(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	ex, err := s.Store.WorkspaceExecutor("")
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	info, err := ex.Info(ctx)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err)
		return
	}
	command, ok := folderPickerCommandTitled(info.OS, info.Home, "选择 Milo 数据目录")
	if !ok {
		writeError(w, http.StatusNotImplemented, errors.New("这台电脑没有原生目录选择器，请直接输入绝对路径"))
		return
	}
	result, err := ex.Run(ctx, command)
	if err == nil {
		err = result.Err()
	}
	var picked string
	if err == nil {
		picked, err = folderPickerPath(info.OS, result.Stdout)
	}
	if err != nil {
		if folderPickerCancelled(info.OS, result) {
			writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
		} else {
			writeError(w, http.StatusServiceUnavailable, errors.New("无法打开目录选择器，请直接输入绝对路径"))
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"path": filepath.Clean(picked)})
}
