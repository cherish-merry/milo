package flow

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ListFlows 加载每个流程最新的不可变修订版本。
func (f *Store) ListFlows() ([]FlowSpec, error) {
	root := filepath.Join(f.Root, "flows")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []FlowSpec{}, nil
	}
	if err != nil {
		return nil, err
	}
	flows := make([]FlowSpec, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !ValidID(entry.Name()) {
			continue
		}
		revisions, readErr := os.ReadDir(filepath.Join(root, entry.Name(), "revisions"))
		if readErr != nil {
			continue
		}
		latest := 0
		for _, revision := range revisions {
			var value int
			if _, scanErr := fmt.Sscanf(revision.Name(), "%06d.json", &value); scanErr == nil && value > latest {
				latest = value
			}
		}
		if latest > 0 {
			if spec, loadErr := f.LoadFlow(entry.Name(), latest); loadErr == nil {
				flows = append(flows, spec)
			}
		}
	}
	sort.Slice(flows, func(i, j int) bool { return flows[i].ID < flows[j].ID })
	return flows, nil
}
