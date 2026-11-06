package flow

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Store struct {
	Root  string
	Now   func() time.Time
	NewID func() string
}

func NewStore(root string) *Store {
	return &Store{Root: root, Now: time.Now, NewID: NewUUID}
}
func NewUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex.EncodeToString(b[:4]), hex.EncodeToString(b[4:6]), hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]), hex.EncodeToString(b[10:]))
}
func (f *Store) FlowDir(id string) (string, error) {
	if !ValidID(id) {
		return "", errors.New("invalid flow ID")
	}
	return filepath.Join(f.Root, "flows", id), nil
}
func SyncWrite(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp-" + NewUUID()
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		file.Close()
		if !ok {
			os.Remove(tmp)
		}
	}()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return err
	}
	ok = true
	return nil
}

var ErrFlowRevisionConflict = errors.New("flow revision conflicts with existing content")

func (f *Store) SaveFlow(spec FlowSpec) error {
	return f.saveFlow(spec, nil)
}

// expectedRevision 使目录编辑在所有不可变修订写入器共用的跨进程锁保护下进行比较并交换。
func (f *Store) saveFlow(spec FlowSpec, expectedRevision *int) error {
	// 本地库只存环节格式；早期模板（导入、FlowHub 安装）在这里一次转好。
	spec = spec.Normalized()
	if err := spec.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	dir, err := f.FlowDir(spec.ID)
	if err != nil {
		return err
	}
	revDir := filepath.Join(dir, "revisions")
	if err = os.MkdirAll(revDir, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(revDir, ".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if expectedRevision != nil {
		entries, err := os.ReadDir(revDir)
		if err != nil {
			return err
		}
		latest := 0
		for _, entry := range entries {
			var revision int
			if strings.HasSuffix(entry.Name(), ".json") {
				if _, err := fmt.Sscanf(entry.Name(), "%d.json", &revision); err == nil && revision > latest {
					latest = revision
				}
			}
		}
		if latest != *expectedRevision || spec.Revision != latest+1 {
			return ErrFlowRevisionConflict
		}
	}
	path := filepath.Join(revDir, fmt.Sprintf("%06d.json", spec.Revision))
	if existing, readErr := os.ReadFile(path); readErr == nil {
		if string(existing) == string(data) {
			return nil
		}
		return ErrFlowRevisionConflict
	} else if !os.IsNotExist(readErr) {
		return readErr
	}
	return SyncWrite(path, data, 0o444)
}
func (f *Store) LoadFlow(id string, revision int) (FlowSpec, error) {
	dir, err := f.FlowDir(id)
	if err != nil {
		return FlowSpec{}, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "revisions", fmt.Sprintf("%06d.json", revision)))
	if err != nil {
		return FlowSpec{}, err
	}
	var s FlowSpec
	if err = json.Unmarshal(data, &s); err != nil {
		return FlowSpec{}, err
	}
	// 早期模板的存档不改写，读取时按环节呈现。
	s = s.Normalized()
	return s, s.Validate()
}
