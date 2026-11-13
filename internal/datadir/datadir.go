// Package datadir 决定 Milo 的数据目录。
//
// 任务、上传文件、自动化、工作空间登记和系统配置（模型、连接器、Prompt、Flow 模板、日志）都放在同一个
// 数据目录里，默认 ~/.milo。换目录时在默认目录（Base）里记一个指向 data-dir.json，下次启动按它定位；
// 不迁移旧数据，换回来仍能看到。
package datadir

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const pointerName = "data-dir.json"

type pointer struct {
	Dir string `json:"dir,omitempty"`
}

// Default 是各平台统一的默认数据目录 ~/.milo。
func Default() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".milo"), nil
}

// Chosen 读取 base 里记下的自定义目录，没有设置时返回空。
func Chosen(base string) (string, error) {
	data, err := os.ReadFile(filepath.Join(base, pointerName))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	var p pointer
	if err == nil {
		err = json.Unmarshal(data, &p)
	}
	return p.Dir, err
}

// Resolve 返回这次启动要用的数据目录。自定义目录不可用（例如移动硬盘没接上）时退回 base，
// 并在 warning 里说明；启动时不新建自定义目录，否则会让数据看起来全丢了。
func Resolve(base string) (dir, warning string) {
	chosen, err := Chosen(base)
	if err != nil {
		return base, "数据目录设置无法读取：" + err.Error()
	}
	if chosen == "" {
		return base, ""
	}
	if info, err := os.Stat(chosen); err != nil || !info.IsDir() {
		return base, fmt.Sprintf("数据目录 %s 不存在或无法访问，暂时使用默认目录；接上磁盘后重新打开 Milo 即可恢复", chosen)
	}
	resolved, err := Prepare(chosen)
	if err != nil {
		return base, fmt.Sprintf("数据目录 %s 不可用（%v），暂时使用默认目录", chosen, err)
	}
	return resolved, ""
}

// Save 记下下次启动使用的目录；dir 与 base 相同时清除设置，恢复默认。
func Save(base, dir string) error {
	path := filepath.Join(base, pointerName)
	if dir == "" || Same(dir, base) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(base, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(pointer{Dir: dir})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(base, ".data-dir-*")
	if err != nil {
		return err
	}
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

// Prepare 确认目录可用作数据目录：绝对路径、能创建、可写，返回解析过符号链接的路径。
func Prepare(dir string) (string, error) {
	if dir == "~" || len(dir) > 1 && dir[0] == '~' && (dir[1] == '/' || dir[1] == filepath.Separator) {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, dir[1:])
		}
	}
	if dir == "" || !filepath.IsAbs(dir) {
		return "", errors.New("请填写绝对路径")
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("无法创建目录：%w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("这个路径不是目录")
	}
	probe, err := os.CreateTemp(dir, ".milo-write-check-*")
	if err != nil {
		return "", fmt.Errorf("目录不可写：%w", err)
	}
	name := probe.Name()
	probe.Close()
	os.Remove(name)
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return dir, nil
}

// Summary 统计目录里的任务和自动化数量，用于设置页展示。
type Summary struct {
	Tasks       int `json:"tasks"`
	Automations int `json:"automations"`
}

func Summarize(root string) Summary {
	count := func(name string) int {
		entries, err := os.ReadDir(filepath.Join(root, name))
		if err != nil {
			return 0
		}
		n := 0
		for _, entry := range entries {
			if entry.Name() != "" && entry.Name()[0] != '.' {
				n++
			}
		}
		return n
	}
	return Summary{Tasks: count("tasks"), Automations: count("automations")}
}

// Same 比较两个目录是否相同，忽略符号链接差异。
func Same(a, b string) bool {
	return canonical(a) == canonical(b)
}

func canonical(dir string) string {
	if dir == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return filepath.Clean(dir)
}
