package task

import (
	"errors"
	"os"
	"path/filepath"
)

// 交付物的历史版本由用户在界面上删除（用户 11-23：版本要能打开和删除）。
// 只删旧版本：最新版就是交付物本身，删了它产出会退回上一版、下一轮又被重新归档，用户看到的是来回跳。

var (
	ErrVersionNotFound = errors.New("这个版本已不存在，请刷新")
	ErrLatestVersion   = errors.New("最新版本就是当前交付物，不能删除")
)

// DeleteOutputVersion 从任务记录里去掉一个产出的旧版本，返回被去掉的版本；调用方保存任务后再调 PruneArtifactFiles 清掉它的副本。
func (t *Task) DeleteOutputVersion(artifactID string) (TaskArtifact, error) {
	index := -1
	for i, artifact := range t.Artifacts {
		if artifact.ID == artifactID {
			index = i
			break
		}
	}
	if index < 0 {
		return TaskArtifact{}, ErrVersionNotFound
	}
	removed := t.Artifacts[index]
	outputID := outputArtifactID(removed)
	if outputID == "" {
		return TaskArtifact{}, ErrVersionNotFound
	}
	versions := t.outputVersions(outputID)
	if versions[len(versions)-1].ID == artifactID {
		return TaskArtifact{}, ErrLatestVersion
	}
	t.Artifacts = append(t.Artifacts[:index:index], t.Artifacts[index+1:]...)
	// 因为版本满了没归档的改动，腾出位置后下一轮就能归档，提示不再成立。
	if t.OutputIssues[outputID] == outputVersionLimitIssue {
		delete(t.OutputIssues, outputID)
	}
	return removed, nil
}

// PruneArtifactFiles 删掉被去掉的版本留在数据目录里的副本：摘要相同的副本还被别的版本用着时保留。
// 尽力而为：清理失败只多占一点空间，不影响任务。
func (f *Store) PruneArtifactFiles(t *Task, removed TaskArtifact) {
	dir, err := f.TaskDir(t.ID)
	if err != nil {
		return
	}
	_ = os.RemoveAll(filepath.Join(dir, "opened", removed.ID))
	if removed.Linked || !removed.Stored {
		return
	}
	for _, artifact := range t.Artifacts {
		if artifact.SHA256 == removed.SHA256 && artifact.Stored {
			return
		}
	}
	if path, err := f.artifactBlobPath(t.ID, removed.SHA256); err == nil {
		_ = os.Remove(path)
	}
}
