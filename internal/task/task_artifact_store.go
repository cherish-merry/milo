package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/milo-dev/milo/internal/storage"
)

// 产出副本单独存成文件：tasks/<id>/artifacts/<sha256>。以前副本以 base64 内嵌在 task.json 里，
// 一个 2 MB 的产出就让 task.json 变成近 3 MB，而执行中每写一条事件都要读取、解析、比较整份 task.json。
// 任务记录里只留摘要和大小（TaskArtifact.Stored 标记副本在文件里），下载和打开时按摘要读取并核对。
// 旧任务里内嵌的副本照常可读；启动时 MigrateTaskArtifacts 把它们搬出来，原文件备份为 task.json.pre-artifacts。

const taskArtifactDir = "artifacts"

var artifactDigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (f *Store) artifactBlobPath(taskID, digest string) (string, error) {
	if !artifactDigestPattern.MatchString(digest) {
		return "", errors.New("invalid artifact digest")
	}
	dir, err := f.TaskDir(taskID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, taskArtifactDir, digest), nil
}

// externalizeArtifacts 把内存里的产出副本写成文件并从记录里去掉。摘要对不上的副本保持内嵌，绝不丢数据。
func (f *Store) externalizeArtifacts(t *Task) error {
	for i := range t.Artifacts {
		artifact := &t.Artifacts[i]
		if artifact.Linked || artifact.Content == nil {
			continue
		}
		digest := sha256.Sum256(artifact.Content)
		if len(artifact.Content) != artifact.Size || hex.EncodeToString(digest[:]) != artifact.SHA256 {
			continue
		}
		path, err := f.artifactBlobPath(t.ID, artifact.SHA256)
		if err != nil {
			return err
		}
		if info, statErr := os.Stat(path); statErr != nil || info.Size() != int64(artifact.Size) {
			if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				return err
			}
			if err = storage.SyncWrite(path, artifact.Content, 0600); err != nil {
				return err
			}
		}
		artifact.Stored, artifact.Content = true, nil
	}
	return nil
}

// ArtifactContent 返回已捕获产出的字节：旧记录内嵌在任务里，新记录在 artifacts/ 下。调用方负责核对摘要。
func (f *Store) ArtifactContent(taskID string, artifact TaskArtifact) ([]byte, error) {
	if artifact.Content != nil || !artifact.Stored {
		return artifact.Content, nil
	}
	path, err := f.artifactBlobPath(taskID, artifact.SHA256)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// MigrateTaskArtifacts 把 task.json 里内嵌的产出副本搬到 artifacts/ 下，升级后启动时执行一次。
// 只处理事件已在 events.jsonl 的任务（否则 task.json 里还有内嵌事件，留给事件迁移先做）；
// 迁移前把原 task.json 复制为 task.json.pre-artifacts，旧版本 Milo 和人工检查都还能读到原样。
func (f *Store) MigrateTaskArtifacts() (int, error) {
	dirs, err := os.ReadDir(filepath.Join(f.Root, "tasks"))
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	migrated := 0
	for _, entry := range dirs {
		if !entry.IsDir() || !storage.ValidID(entry.Name()) {
			continue
		}
		done, err := f.migrateTaskArtifacts(entry.Name())
		if err != nil {
			fmt.Fprintf(os.Stderr, "milo: skip artifact migration for task %s: %v\n", entry.Name(), err)
			continue
		}
		if done {
			migrated++
		}
	}
	return migrated, nil
}

func (f *Store) migrateTaskArtifacts(id string) (bool, error) {
	dir, err := f.TaskDir(id)
	if err != nil {
		return false, err
	}
	path := filepath.Join(dir, "task.json")
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(raw, []byte(`"captured_content"`)) {
		return false, nil
	}
	if _, err = os.Stat(filepath.Join(dir, taskEventsFile)); err != nil {
		return false, nil
	}
	unlock, err := storage.LockTaskStorage(f.Root, id)
	if err != nil {
		return false, err
	}
	defer unlock()
	// 持锁后重读：执行中的任务可能刚写过。
	t, raw, err := f.loadTaskMetadata(id)
	if err != nil {
		return false, err
	}
	backup := path + ".pre-artifacts"
	if _, statErr := os.Stat(backup); os.IsNotExist(statErr) {
		if err = storage.SyncWrite(backup, raw, 0600); err != nil {
			return false, err
		}
	}
	if err = f.externalizeArtifacts(t); err != nil {
		return false, err
	}
	data, err := marshalTaskMetadata(t)
	if err != nil {
		return false, err
	}
	if err = storage.SyncWrite(path, data, 0600); err != nil {
		return false, err
	}
	f.rememberMetadata(id, t, data)
	return true, nil
}
