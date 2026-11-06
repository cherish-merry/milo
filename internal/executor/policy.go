package executor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RootsPolicy 只允许访问 roots 下的路径；路径先解析已存在部分的符号链接，防止借链接跳出。
func RootsPolicy(roots []string) (PathPolicy, error) {
	if len(roots) == 0 {
		return nil, errors.New("至少需要一个允许目录")
	}
	resolved := make([]string, 0, len(roots))
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("允许目录必须是绝对路径：%s", root)
		}
		// 还不存在的目录（比如第一次写记忆前的记忆目录）按已存在的上级解析。
		canonical, err := filepath.EvalSymlinks(filepath.Clean(root))
		if errors.Is(err, os.ErrNotExist) {
			canonical, err = resolveExisting(filepath.Clean(root)), nil
		}
		if err != nil {
			return nil, err
		}
		resolved = append(resolved, canonical)
	}
	return func(path string) error {
		if !filepath.IsAbs(path) {
			return fmt.Errorf("%w：%s 不是绝对路径", ErrOutsideRoots, path)
		}
		real := resolveExisting(filepath.Clean(path))
		for _, root := range resolved {
			if real == root || strings.HasPrefix(real, root+string(filepath.Separator)) {
				return nil
			}
		}
		return &os.PathError{Op: "access", Path: path, Err: ErrOutsideRoots}
	}, nil
}

// resolveExisting 解析路径中已存在部分的符号链接，不存在的尾部原样拼回。
func resolveExisting(path string) string {
	rest := ""
	for current := path; ; {
		if real, err := filepath.EvalSymlinks(current); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(current)
		if parent == current {
			return path
		}
		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}
