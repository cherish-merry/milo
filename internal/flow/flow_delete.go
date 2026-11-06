package flow

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// DeleteImportedFlow removes a Flow from the local library. Registry content is unaffected.
func (f *Store) DeleteImportedFlow(id, confirmation string) error {
	if !ValidID(id) {
		return errors.New("invalid flow ID")
	}
	root := filepath.Join(f.Root, "flows")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(root, ".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	flows, err := f.ListFlows()
	if err != nil {
		return err
	}
	for _, spec := range flows {
		if spec.ID != id {
			continue
		}
		if confirmation != spec.Name {
			return ErrConfirmation
		}
		return os.RemoveAll(filepath.Join(root, id))
	}
	return os.ErrNotExist
}
