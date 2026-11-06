package flow

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

var ErrInvalidFlowHistoryRequest = errors.New("flow ID and positive revision are required")

// FlowRevisionSummary 描述不可变的目录快照，按最新优先排序。
type FlowRevisionSummary struct {
	Revision    int    `json:"revision"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (f *Store) ListFlowRevisions(id string) ([]FlowRevisionSummary, error) {
	if !ValidID(id) {
		return nil, ErrInvalidFlowHistoryRequest
	}
	dir, err := f.FlowDir(id)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(filepath.Join(dir, "revisions"))
	if err != nil {
		return nil, err
	}
	revisions := make([]FlowRevisionSummary, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		revision, err := strconv.Atoi(strings.TrimSuffix(entry.Name(), ".json"))
		if err != nil || revision < 1 || entry.Name() != fmt.Sprintf("%06d.json", revision) {
			continue
		}
		spec, err := f.LoadFlow(id, revision)
		if err != nil {
			return nil, err
		}
		revisions = append(revisions, FlowRevisionSummary{Revision: spec.Revision, Name: spec.Name, Description: spec.Summary})
	}
	if len(revisions) == 0 {
		return nil, os.ErrNotExist
	}
	sort.Slice(revisions, func(i, j int) bool { return revisions[i].Revision > revisions[j].Revision })
	return revisions, nil
}

// RestoreFlow 复制所选规范的全部内容，而不只是 UI 投影。
// 共享修订写入器在其进程锁保护下原子比较当前最新版本；
// 绝不重写旧快照和运行引用。
func (f *Store) RestoreFlow(id string, revision, baseRevision int) (FlowSpec, error) {
	if !ValidID(id) || revision < 1 || baseRevision < 1 {
		return FlowSpec{}, ErrInvalidFlowHistoryRequest
	}
	spec, err := f.LoadFlow(id, revision)
	if err != nil {
		return FlowSpec{}, err
	}
	spec.Revision = baseRevision + 1
	if err := f.saveFlow(spec, &baseRevision); err != nil {
		return FlowSpec{}, err
	}
	return spec, nil
}
