package skillsync

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
)

// 记忆只在服务端，按登录用户隔离：调度服务的 Store 保存每个用户的记忆，是唯一的权威副本；
// 推理服务器的 Store 接收下发的记忆并展开到 Agent 的记忆目录，一轮结束后再从目录收回，
// 由调度服务按文件合并回去。

// MemoryBundle 返回清单里的记忆。
func MemoryBundle(state State) (Bundle, bool) {
	for _, b := range state.Bundles {
		if b.Kind == KindMemory {
			return b.Bundle, true
		}
	}
	return Bundle{}, false
}

// EmptyMemory 是还没有内容的记忆。
func EmptyMemory() Bundle {
	return Bundle{Kind: KindMemory, Dir: memoryDir, Name: "记忆", Files: []File{}}
}

func (s *Store) memoryMarker(user string) string {
	return filepath.Join(s.userDir(user), "materialized")
}

// MaterializeMemory 把下发的记忆展开到 dir：只在记忆和上次展开或收回时不同时重写。
// 清单里没有记忆时保留目录里已有的内容。
func (s *Store) MaterializeMemory(user, dir string) error {
	unlock := s.lock(user)
	defer unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	state, err := s.state(user)
	if err != nil {
		return err
	}
	bundle, ok := MemoryBundle(state)
	if !ok {
		return nil
	}
	digest := bundle.Digest()
	if marked, _ := os.ReadFile(s.memoryMarker(user)); string(marked) == digest {
		return nil
	}
	if _, err = s.replaceDir(user, filepath.Dir(dir), dir, bundle); err != nil {
		return err
	}
	if err = os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return writeAtomic(s.memoryMarker(user), []byte(digest), 0o600)
}

// CaptureMemory 收回 Agent 在 dir 里写下的记忆：文件内容存进仓库，提交成新的清单。目录为空时清单不变。
func (s *Store) CaptureMemory(user, dir string) (State, error) {
	unlock := s.lock(user)
	defer unlock()
	bundle := EmptyMemory()
	bundle.LocalDir = dir
	scanner := NewScanner()
	if _, problem := scanner.collect(&bundle, map[string]cached{}, scanner.blobs); problem != "" {
		return State{}, &os.PathError{Op: "capture memory", Path: dir, Err: errorString(problem)}
	}
	// 清单里不记推理服务器上的路径：各台推理服务器的数据目录可能不同。
	bundle.LocalDir = ""
	if len(bundle.Files) == 0 {
		return s.state(user)
	}
	for _, f := range bundle.Files {
		if _, err := os.Stat(s.blobPath(user, f.SHA256)); err == nil {
			continue
		}
		file, err := os.Open(scanner.blobs[f.SHA256])
		if err != nil {
			return State{}, err
		}
		err = s.PutBlob(user, f.SHA256, file)
		file.Close()
		if err != nil {
			return State{}, err
		}
	}
	if err := validate([]Bundle{bundle}); err != nil {
		return State{}, err
	}
	state, err := s.commit(user, []Bundle{bundle})
	if err != nil {
		return State{}, err
	}
	return state, writeAtomic(s.memoryMarker(user), []byte(bundle.Digest()), 0o600)
}

// MergeMemory 把推理服务器上一轮的记忆改动合并进来：和 base（这一轮开始时下发的记忆）比，
// 只应用新增、修改和删除的文件，同时在别处写下的其他文件保持不变；同一个文件以后完成的一轮为准。
// fetch 读取本地还没有的文件内容。返回合并后的清单，没有改动时 changed 为 false。
func (s *Store) MergeMemory(user string, base, after Bundle, fetch Opener) (state State, changed bool, err error) {
	if after.Digest() == base.Digest() {
		state, err = s.State(user)
		return state, false, err
	}
	unlock := s.lock(user)
	defer unlock()
	current, err := s.state(user)
	if err != nil {
		return State{}, false, err
	}
	merged, ok := MemoryBundle(current)
	if !ok {
		merged = EmptyMemory()
	}
	files := map[string]File{}
	for _, f := range merged.Files {
		files[f.Path] = f
	}
	before := map[string]File{}
	for _, f := range base.Files {
		before[f.Path] = f
	}
	for _, f := range after.Files {
		if old, ok := before[f.Path]; ok && old.SHA256 == f.SHA256 && old.Mode == f.Mode {
			continue
		}
		if _, err := os.Stat(s.blobPath(user, f.SHA256)); err != nil {
			data, err := fetch(f.SHA256)
			if err != nil {
				return State{}, false, err
			}
			if err = s.PutBlob(user, f.SHA256, bytes.NewReader(data)); err != nil {
				return State{}, false, err
			}
		}
		files[f.Path] = f
	}
	kept := map[string]bool{}
	for _, f := range after.Files {
		kept[f.Path] = true
	}
	for path := range before {
		if !kept[path] {
			delete(files, path)
		}
	}
	merged.Files = make([]File, 0, len(files))
	for _, f := range files {
		merged.Files = append(merged.Files, f)
	}
	sort.Slice(merged.Files, func(i, j int) bool { return merged.Files[i].Path < merged.Files[j].Path })
	merged.LocalDir = ""
	if err = validate([]Bundle{merged}); err != nil {
		return State{}, false, err
	}
	state, err = s.commit(user, []Bundle{merged})
	return state, true, err
}

type errorString string

func (e errorString) Error() string { return string(e) }
