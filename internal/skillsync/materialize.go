package skillsync

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Layout 是一个用户在一个工作区下的 Agent 目录：Cwd/.claude/skills 放技能；MemoryDir 是这个用户的记忆目录，
// 所有工作区共用。不同用户互不相见；Agent 的会话记录按 Cwd 归档。
type Layout struct {
	Cwd       string
	MemoryDir string
	Skills    []Bundle
	// Sanitized 是这次展开时去掉了危险字段的技能（「技能目录: 字段, …」），用于风控记录；没重写的技能不在里面。
	Sanitized []string
}

// marker 记录目录里每个技能展开时的摘要，没变的不再重写。
type marker struct {
	Skills map[string]string `json:"skills"`
}

// Materialize 把用户同步来的技能展开到工作区对应的目录：用户级技能和这个工作区的项目级技能
// 放进 Cwd/.claude/skills（同名时用户级优先，与 Claude Code 一致）。只重写摘要变了的技能，删除已不在清单里的。
func (s *Store) Materialize(user, workspace string) (Layout, error) {
	key := WorkspaceKey(workspace)
	dir := s.userDir(user)
	layout := Layout{Cwd: filepath.Join(dir, "ws", key), MemoryDir: filepath.Join(dir, "memory")}
	unlock := s.lock(user)
	defer unlock()
	skillsDir := filepath.Join(layout.Cwd, ".claude", "skills")
	for _, d := range []string{skillsDir, layout.MemoryDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return layout, err
		}
	}
	state, err := s.state(user)
	if err != nil {
		return layout, err
	}
	skills := map[string]Bundle{}
	for _, b := range state.Bundles {
		switch {
		case b.Kind == KindSkill && b.Source == SourceProject && b.Workspace == workspace:
			if _, ok := skills[b.Dir]; !ok {
				skills[b.Dir] = b.Bundle
			}
		case b.Kind == KindSkill && b.Source == SourceUser:
			skills[b.Dir] = b.Bundle
		}
	}
	markerPath := filepath.Join(layout.Cwd, ".claude", "milo-sync.json")
	mark := marker{Skills: map[string]string{}}
	if data, err := os.ReadFile(markerPath); err == nil {
		_ = json.Unmarshal(data, &mark)
		if mark.Skills == nil {
			mark.Skills = map[string]string{}
		}
	}
	staging := filepath.Join(layout.Cwd, ".claude")
	var failures []string
	for name, b := range skills {
		digest := b.Digest()
		if mark.Skills[name] == digest && exists(filepath.Join(skillsDir, name)) {
			continue
		}
		removed, err := s.replaceDir(user, staging, filepath.Join(skillsDir, name), b)
		if err != nil {
			failures = append(failures, name+"："+err.Error())
			delete(skills, name)
			continue
		}
		if len(removed) > 0 {
			layout.Sanitized = append(layout.Sanitized, name+": "+strings.Join(removed, ", "))
		}
		mark.Skills[name] = digest
	}
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return layout, err
	}
	for _, entry := range entries {
		if _, ok := skills[entry.Name()]; !ok {
			_ = os.RemoveAll(filepath.Join(skillsDir, entry.Name()))
			delete(mark.Skills, entry.Name())
		}
	}
	for name := range skills {
		layout.Skills = append(layout.Skills, skills[name])
	}
	sort.Slice(layout.Skills, func(i, j int) bool { return layout.Skills[i].Dir < layout.Skills[j].Dir })
	data, err := json.Marshal(mark)
	if err != nil {
		return layout, err
	}
	if err = writeAtomic(markerPath, data, 0o600); err != nil {
		return layout, err
	}
	if len(failures) > 0 {
		return layout, fmt.Errorf("部分内容没有展开：%s", strings.Join(failures, "；"))
	}
	return layout, nil
}

// replaceDir 先在 staging 下拼出完整目录再换上，Agent 不会读到写了一半的内容。
func (s *Store) replaceDir(user, staging, target string, b Bundle) (removed []string, err error) {
	tmp, err := os.MkdirTemp(staging, ".sync-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	for _, f := range b.Files {
		dst := filepath.Join(tmp, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if f.Path == "SKILL.md" {
			if removed, err = s.copySkillDoc(user, f, dst); err != nil {
				return nil, err
			}
			continue
		}
		if err := s.copyBlob(user, f, dst); err != nil {
			return nil, err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return nil, err
	}
	if err := os.RemoveAll(target); err != nil {
		return nil, err
	}
	return removed, os.Rename(tmp, target)
}

func (s *Store) copyBlob(user string, f File, dst string) error {
	src, err := s.OpenBlob(user, f.SHA256)
	if err != nil {
		return err
	}
	defer src.Close()
	// 推理服务器上不执行技能里的脚本（脚本在用户电脑上的原位置运行），一律不带可执行位。
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, src); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Brief 写进 Agent 的系统提示词：推理服务器上的技能只是副本，脚本要回到用户电脑上运行；
// 记忆在推理服务器上，用转发工具直接读写。
func (l Layout) Brief() string {
	var b strings.Builder
	b.WriteString("\n## 技能与记忆\n")
	if len(l.Skills) > 0 {
		b.WriteString("技能是从用户电脑同步来的只读副本，原件在用户电脑上。\n")
		fmt.Fprintf(&b, "- 技能说明里的 Base directory（%s/<目录>）在云端服务器上，不能用 mcp__milo__ 工具访问。技能的脚本和参考文件到用户电脑上的原目录读取和运行：\n", filepath.Join(l.Cwd, ".claude", "skills"))
		for _, skill := range l.Skills {
			fmt.Fprintf(&b, "  - %s：%s\n", skill.Dir, skill.LocalDir)
		}
		b.WriteString("- 技能里的 !`命令` 在这里不会执行；需要它们的输出时，用 mcp__milo__Bash 在用户电脑上运行。\n")
	}
	fmt.Fprintf(&b, "- 你的记忆目录是 %s，在云端服务器上，只属于当前登录用户，所有任务共用。读写记忆用 mcp__milo__Read、Write、Edit、Glob、Grep，路径照写；这个目录里的读写直接在云端服务器上完成，不需要用户确认。不要用 Bash 操作记忆目录（Bash 在用户电脑上执行）。\n", l.MemoryDir)
	return b.String()
}

// serverUnsafeKeys 是 SKILL.md 头部里不能在推理服务器上生效的字段：
//   - hooks：技能加载后在运行 Agent 的机器上执行命令，到了推理服务器上就是在服务器上执行任意命令；
//   - allowed-tools：让技能自己放行工具，绕过本轮的权限判断；
//   - model：换成别的模型，绕开用户选的模型和按它计的费。
var serverUnsafeKeys = map[string]bool{"hooks": true, "allowed-tools": true, "allowed_tools": true, "model": true}

// copySkillDoc 展开 SKILL.md，去掉头部里不能在推理服务器上生效的字段（见 serverUnsafeKeys）。
func (s *Store) copySkillDoc(user string, f File, dst string) ([]string, error) {
	src, err := s.OpenBlob(user, f.SHA256)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(src, maxFileSize+1))
	src.Close()
	if err != nil {
		return nil, err
	}
	cleaned, removed := SanitizeSkillDoc(data)
	return removed, os.WriteFile(dst, cleaned, 0o644)
}

// SanitizeSkillDoc 去掉 SKILL.md 头部（--- 之间的 YAML）里的 serverUnsafeKeys，返回去掉的字段名。
// 按行处理：顶层字段从「key:」那一行起，到下一个顶层字段或头部结束为止（包括缩进的子项和列表）。
func SanitizeSkillDoc(data []byte) ([]byte, []string) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return data, nil
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return data, nil
	}
	header, rest := text[4:4+end], text[4+end:]
	var kept []string
	var removed []string
	skipping := false
	for _, line := range strings.Split(header, "\n") {
		topLevel := line != "" && line[0] != ' ' && line[0] != '\t' && line[0] != '-' && line[0] != '#'
		if topLevel {
			key, _, _ := strings.Cut(line, ":")
			key = strings.ToLower(strings.Trim(strings.TrimSpace(key), `"'`))
			skipping = serverUnsafeKeys[key]
			if skipping {
				removed = append(removed, key)
				continue
			}
		}
		if skipping {
			continue
		}
		kept = append(kept, line)
	}
	if len(removed) == 0 {
		return data, nil
	}
	return []byte("---\n" + strings.Join(kept, "\n") + rest), removed
}
