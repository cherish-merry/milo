package skillsync

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// 单个技能的上限：单个文件超出时跳过这个文件（技能的脚本和资源本来就在用户电脑上使用，
// 推理服务器上的 Claude Code 只读 SKILL.md）；总量超出时这一份不同步并显示原因。
// 二进制文件、疑似凭据文件和含疑似密钥的文件同样跳过（见 risk.go）；SKILL.md 本身有问题时整个技能不同步。
const (
	maxFileSize   = 4 << 20
	maxBundleSize = 32 << 20
	maxFiles      = 2000
)

// 推理服务对技能的配额（调度服务按同样的数字校验，见 validate）：
// 一个技能实际上传的文件合计不超过 MaxSkillSize（跳过的文件不算），超出时整个技能不同步；
// 每个账号最多同步 MaxSkillsPerUser 个技能（用户级在前、项目级按工作区在后），之后的不同步。记忆不受这两条限制。
const (
	MaxSkillSize     = 2 << 20
	MaxSkillsPerUser = 100
)

// skipNames 是不随技能同步的目录和文件：版本库、依赖缓存和系统杂项。
var skipNames = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true, ".DS_Store": true}

// Target 是一次扫描的范围：用户的家目录和要同步项目级技能的工作区。
type Target struct {
	Home       string
	Workspaces []string
	// Included 是用户选了要同步的技能；其余的只列出，不读取内容、不同步。为 nil 时读取全部（服务端检查用）。
	Included map[string]bool
}

// Item 是扫描到的一个技能；Error 非空时这份没有可同步的内容。
type Item struct {
	Bundle
	Excluded bool   `json:"excluded"`
	Error    string `json:"error,omitempty"`
	// Skipped 是没有上传的文件：过大、二进制、疑似凭据或含疑似密钥。
	Skipped []Skipped `json:"skipped,omitempty"`
	digest  string
}

// Skipped 是没有上传的一个文件和原因。
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type cached struct {
	size    int64
	modTime time.Time
	sha     string
	// risk 是内容检查的结果（见 InspectFile），只对技能文件检查。
	risk string
}

// Scanner 扫描本机的技能；文件大小和修改时间不变时沿用上次的摘要，不重读内容。
type Scanner struct {
	hashes map[string]cached
	blobs  map[string]string // SHA-256 → 本机文件
}

func NewScanner() *Scanner { return &Scanner{hashes: map[string]cached{}, blobs: map[string]string{}} }

// Scan 列出 target 范围内的技能。只能在一个 goroutine 里调用。
func (s *Scanner) Scan(target Target) []Item {
	hashes, blobs := map[string]cached{}, map[string]string{}
	var items []Item
	add := func(item Item) {
		key := item.Key()
		if target.Included != nil && !target.Included[key] {
			item.Excluded, item.Files = true, nil
		} else if item.Error == "" {
			item.Skipped, item.Error = s.collect(&item.Bundle, hashes, blobs)
			item.digest = item.Bundle.Digest()
		}
		items = append(items, item)
	}
	for _, item := range listRoots(SkillRoots(target.Home)) {
		item.Source = SourceUser
		add(item)
	}
	for _, workspace := range target.Workspaces {
		for _, item := range listRoots(SkillRoots(workspace)) {
			item.Source, item.Workspace = SourceProject, workspace
			add(item)
		}
	}
	s.hashes, s.blobs = hashes, blobs
	limitSkills(items)
	return items
}

// limitSkills 把超过每个账号技能数上限的那些标为不同步；关掉的和本来就不能同步的不占名额。
func limitSkills(items []Item) {
	count := 0
	for i := range items {
		item := &items[i]
		if item.Kind != KindSkill || item.Excluded || item.Error != "" {
			continue
		}
		if count++; count > MaxSkillsPerUser {
			item.Files, item.Skipped = nil, nil
			item.Error = fmt.Sprintf("超过每个账号最多同步 %d 个技能的上限，可关掉用不到的技能", MaxSkillsPerUser)
			item.digest = item.Bundle.Digest()
		}
	}
}

// SkillRoots 是 base（家目录或工作区）下的技能目录，按优先级排列：Claude Code、通用（.agents）、Codex、
// Codex 自带。Claude Code 和 Codex 的技能格式相同，都同步给推理服务器上的 Agent 用；同名时前面的为准。
func SkillRoots(base string) []string {
	return []string{
		filepath.Join(base, ".claude", "skills"),
		filepath.Join(base, ".agents", "skills"),
		filepath.Join(base, ".codex", "skills"),
		filepath.Join(base, ".codex", "skills", ".system"),
	}
}

// listRoots 按顺序列出几个技能目录里的技能：同名的只取第一个，链接到同一个实际目录的只算一次。
func listRoots(roots []string) []Item {
	var items []Item
	names, reals := map[string]bool{}, map[string]bool{}
	for _, root := range roots {
		for _, item := range listSkills(root) {
			real, err := filepath.EvalSymlinks(item.LocalDir)
			if err != nil {
				real = item.LocalDir
			}
			if names[item.Dir] || reals[real] {
				continue
			}
			names[item.Dir], reals[real] = true, true
			items = append(items, item)
		}
	}
	return items
}

// Blob 返回内容为 sha 的本机文件，供上传时读取。
func (s *Scanner) Blob(sha string) (string, bool) {
	path, ok := s.blobs[sha]
	return path, ok
}

// listSkills 列出技能目录下含 SKILL.md 的子目录；子目录常是指向共享目录的符号链接，按目标读取。
func listSkills(root string) []Item {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var items []Item
	for _, entry := range entries {
		name := entry.Name()
		if !skillDirName.MatchString(name) {
			continue
		}
		dir := filepath.Join(root, name)
		if info, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil || info.IsDir() {
			continue
		}
		item := Item{Bundle: Bundle{Kind: KindSkill, Dir: name, Name: name, LocalDir: dir}}
		if title, description := skillMeta(filepath.Join(dir, "SKILL.md")); title != "" {
			item.Name, item.Description = title, description
		} else {
			item.Description = description
		}
		items = append(items, item)
	}
	return items
}

// collect 读取一份内容的文件清单，返回跳过的文件和不能同步的原因。技能文件逐个做风险检查，记忆不查。
func (s *Scanner) collect(b *Bundle, hashes map[string]cached, blobs map[string]string) (skipped []Skipped, problem string) {
	inspect := b.Kind == KindSkill
	root, err := filepath.EvalSymlinks(b.LocalDir)
	if err != nil {
		return nil, "读取失败：" + err.Error()
	}
	var total int64
	b.Files = nil
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if skipNames[entry.Name()] && path != root {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		// 目录内的符号链接只跟随到普通文件；指向目录的不展开，避免循环和越界。
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if info.Size() > maxFileSize {
			if rel == "SKILL.md" || b.Kind == KindMemory {
				return fmt.Errorf("%s 超过 %d MiB", rel, maxFileSize>>20)
			}
			skipped = append(skipped, Skipped{Path: rel, Reason: fmt.Sprintf("超过 %d MiB", maxFileSize>>20)})
			return nil
		}
		if inspect {
			if reason := sensitiveName(rel); reason != "" {
				skipped = append(skipped, Skipped{Path: rel, Reason: reason})
				return nil
			}
		}
		if total += info.Size(); total > maxBundleSize {
			return fmt.Errorf("总大小超过 %d MiB", maxBundleSize>>20)
		}
		if len(b.Files) >= maxFiles {
			return fmt.Errorf("文件超过 %d 个", maxFiles)
		}
		sha, risk, err := s.hash(path, info, hashes, inspect)
		if err != nil {
			return err
		}
		if risk != "" {
			if rel == "SKILL.md" {
				return fmt.Errorf("SKILL.md %s，没有同步", risk)
			}
			total -= info.Size()
			skipped = append(skipped, Skipped{Path: rel, Reason: risk})
			return nil
		}
		blobs[sha] = path
		b.Files = append(b.Files, File{Path: rel, Size: info.Size(), Mode: info.Mode().Perm(), SHA256: sha})
		return nil
	})
	if walkErr != nil {
		b.Files = nil
		var pathErr *fs.PathError
		if errors.As(walkErr, &pathErr) {
			return nil, "读取失败：" + pathErr.Error()
		}
		return nil, walkErr.Error()
	}
	sort.Slice(b.Files, func(i, j int) bool { return b.Files[i].Path < b.Files[j].Path })
	if b.Kind == KindSkill && total > MaxSkillSize {
		b.Files = nil
		return nil, fmt.Sprintf("技能大小 %s，超过 %d MB 上限", formatKB(total), MaxSkillSize>>20)
	}
	return skipped, ""
}

// formatKB 把字节数写成 KB，保留一位小数。
func formatKB(size int64) string {
	return fmt.Sprintf("%.1f KB", float64(size)/1024)
}

// hash 返回文件内容的摘要和风险检查结果；大小和修改时间不变时沿用上次的结果，不重读内容。
func (s *Scanner) hash(path string, info fs.FileInfo, hashes map[string]cached, inspect bool) (string, string, error) {
	if c, ok := s.hashes[path]; ok && c.size == info.Size() && c.modTime.Equal(info.ModTime()) {
		hashes[path] = c
		return c.sha, c.risk, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(data)
	c := cached{size: info.Size(), modTime: info.ModTime(), sha: hex.EncodeToString(sum[:])}
	if inspect {
		if Binary(data) {
			c.risk = "二进制文件（只在本机使用，不上传）"
		} else {
			c.risk = findSecret(data)
		}
	}
	hashes[path] = c
	return c.sha, c.risk, nil
}
