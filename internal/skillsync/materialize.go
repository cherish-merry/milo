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
		if err := s.replaceDir(user, staging, filepath.Join(skillsDir, name), b); err != nil {
			failures = append(failures, name+"："+err.Error())
			delete(skills, name)
			continue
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
func (s *Store) replaceDir(user, staging, target string, b Bundle) error {
	tmp, err := os.MkdirTemp(staging, ".sync-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, f := range b.Files {
		dst := filepath.Join(tmp, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := s.copyBlob(user, f, dst); err != nil {
			return err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func (s *Store) copyBlob(user string, f File, dst string) error {
	src, err := s.OpenBlob(user, f.SHA256)
	if err != nil {
		return err
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644|f.Mode.Perm()&0o111)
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
		fmt.Fprintf(&b, "- 技能说明里的 Base directory（%s/<目录>）在推理服务器上，不能用 mcp__milo__ 工具访问。技能的脚本和参考文件到用户电脑上的原目录读取和运行：\n", filepath.Join(l.Cwd, ".claude", "skills"))
		for _, skill := range l.Skills {
			fmt.Fprintf(&b, "  - %s：%s\n", skill.Dir, skill.LocalDir)
		}
		b.WriteString("- 技能里的 !`命令` 在这里不会执行；需要它们的输出时，用 mcp__milo__Bash 在用户电脑上运行。\n")
	}
	fmt.Fprintf(&b, "- 你的记忆目录是 %s，在推理服务器上，只属于当前登录用户，所有任务共用。读写记忆用 mcp__milo__Read、Write、Edit、Glob、Grep，路径照写；这个目录里的读写直接在推理服务器上完成，不需要用户确认。不要用 Bash 操作记忆目录（Bash 在用户电脑上执行）。\n", l.MemoryDir)
	return b.String()
}
