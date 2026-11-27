package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/executor"
)

// LocatedArtifact 是产出版本在工作目录所在设备上的一个本地文件，供系统默认应用打开。
type LocatedArtifact struct {
	Artifact TaskArtifact
	Executor executor.Executor
	Info     executor.Info
	// Path 是设备上的绝对路径。
	Path string
}

// LocateTaskArtifact 找到产出版本在设备上的文件：工作目录里的原文件内容与该版本一致时直接用原文件；
// 原文件已改写或移走时，把保存的副本写到任务目录下的 opened/<版本 ID>/ 再打开，删除任务时一起删掉。
// 只登记路径、没有副本的大文件改写后无法还原，返回 ErrArtifactChanged。
func (f *Store) LocateTaskArtifact(taskID, artifactID string) (LocatedArtifact, error) {
	t, err := f.LoadTask(taskID)
	if err != nil {
		return LocatedArtifact{}, err
	}
	var artifact *TaskArtifact
	for i := range t.Artifacts {
		if t.Artifacts[i].ID == artifactID {
			artifact = &t.Artifacts[i]
			break
		}
	}
	if artifact == nil {
		return LocatedArtifact{}, os.ErrNotExist
	}
	var content []byte
	if !artifact.Linked {
		if content, err = f.ArtifactContent(taskID, *artifact); err != nil {
			return LocatedArtifact{}, errors.New("captured artifact integrity check failed")
		}
		digest := sha256.Sum256(content)
		if len(content) != artifact.Size || hex.EncodeToString(digest[:]) != artifact.SHA256 {
			return LocatedArtifact{}, errors.New("captured artifact integrity check failed")
		}
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return LocatedArtifact{}, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	info, err := ex.Info(ctx)
	if err != nil {
		return LocatedArtifact{}, err
	}
	located := LocatedArtifact{Artifact: *artifact, Executor: ex, Info: info}
	if workspace, err := f.TaskExecutionDirectory(t); err == nil {
		roots := f.TaskFileRoots(t)
		if path := artifactWorkspacePath(ctx, ex, workspace, roots, t, *artifact); path != "" {
			if base, rel, ok := fileLocation(workspace, roots, path); ok {
				if file, err := ex.ReadConfined(ctx, executor.ConfinedRead{Base: base, Name: rel, Hash: true}); err == nil && file.SHA256 == artifact.SHA256 {
					located.Path = clientpath.Join(base, rel)
					return located, nil
				}
			}
		}
	}
	if artifact.Linked {
		return LocatedArtifact{}, ErrArtifactChanged
	}
	if info.DataDir == "" {
		return LocatedArtifact{}, errors.New("设备没有提供 Milo 数据目录")
	}
	name := filepath.Base(artifact.Name)
	if name == "." || name == string(filepath.Separator) || name == "" {
		name = "artifact"
	}
	dir := filepath.Join(info.DataDir, "tasks", t.ID, "opened", artifact.ID)
	if err := ex.MkdirAll(ctx, dir, 0o700); err != nil {
		return LocatedArtifact{}, err
	}
	path := filepath.Join(dir, name)
	// 已写出过同一版本时直接复用；副本只读，避免使用者以为改了它就改了交付物。
	if existing, err := ex.ReadFile(ctx, path, int64(artifact.Size)+1); err != nil || hex.EncodeToString(sha256Of(existing)) != artifact.SHA256 {
		if err := ex.WriteFile(ctx, path, content, 0o400); err != nil {
			return LocatedArtifact{}, err
		}
	}
	located.Path = path
	return located, nil
}

// LocateTaskPath 找到对话正文里写的一个路径在设备上的位置，供系统默认应用打开（目录在文件管理器里打开）。
// 相对路径按工作目录解析，`~` 是设备上的用户目录，绝对路径可以在工作目录之外：Agent 按要求把文件搬到仓库外、
// 或引用系统里别处的目录时，用户点了也要能开（用户 11-22）。只要求它在设备上存在；看到的就是现在磁盘上的东西，不核对版本。
// 可执行文件由调用方只在文件管理器里选中，不会被运行。
func (f *Store) LocateTaskPath(taskID, name string) (LocatedArtifact, error) {
	t, err := f.LoadTask(taskID)
	if err != nil {
		return LocatedArtifact{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return LocatedArtifact{}, os.ErrNotExist
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return LocatedArtifact{}, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	info, err := ex.Info(ctx)
	if err != nil {
		return LocatedArtifact{}, err
	}
	if name == "~" || strings.HasPrefix(name, "~/") || strings.HasPrefix(name, `~\`) {
		if info.Home == "" {
			return LocatedArtifact{}, errors.New("设备没有提供用户目录，无法解析 ~")
		}
		name = clientpath.Join(info.Home, strings.TrimLeft(name[1:], `/\`))
	}
	if !clientpath.IsAbs(name) {
		workspace, err := f.TaskExecutionDirectory(t)
		if err != nil {
			return LocatedArtifact{}, err
		}
		name = clientpath.Join(workspace, name)
	}
	name = clientpath.Clean(name)
	if _, err := ex.Stat(ctx, name); err != nil {
		return LocatedArtifact{}, fmt.Errorf("%w: %v", os.ErrNotExist, err)
	}
	return LocatedArtifact{Executor: ex, Info: info, Path: name}, nil
}

func sha256Of(data []byte) []byte {
	digest := sha256.Sum256(data)
	return digest[:]
}

// artifactWorkspacePath 返回版本对应的文件位置（工作目录相对路径或任务文件目录里的绝对路径）：大文件记在版本上，副本版本取登记它的产出路径。
func artifactWorkspacePath(ctx context.Context, ex executor.Executor, workspace string, roots []string, t *Task, artifact TaskArtifact) string {
	if artifact.Path != "" {
		return artifact.Path
	}
	if artifact.OutputID == "" {
		return ""
	}
	for _, output := range taskOutputs(t) {
		if output.ID == artifact.OutputID && output.Type == OutputFile {
			path, problem := resolveOutputPath(ctx, ex, workspace, roots, output.Path)
			if problem == "" {
				return path
			}
		}
	}
	return ""
}
