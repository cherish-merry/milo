package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 技能由各运行时 CLI 自己从固定目录加载，四个运行时读取的用户级目录各不相同：
//
//	Claude Code  ~/.claude/skills
//	Codex        ~/.codex/skills、~/.agents/skills
//	Grok         ~/.grok/skills、~/.agents/skills，并默认兼容读取 ~/.claude/skills
//	DeepSeek     ~/.dsh/skills、~/.agents/skills
//
// 所以「所有运行时都能用」= 技能放在 ~/.agents/skills，再软链一份到 ~/.claude/skills。

// skillRuntimeOrder 是界面上运行时的固定顺序。
var skillRuntimeOrder = []string{"claude-code", "codex", "deepseek", "grok"}

// skillRootRuntimes：每个技能目录（按 skillRoots 的 Source）会被哪些运行时加载。
var skillRootRuntimes = map[string][]string{
	"agents":      {"codex", "grok", "deepseek"},
	"claude-code": {"claude-code", "grok"},
	"codex":       {"codex"},
	"grok":        {"grok"},
	"deepseek":    {"deepseek"},
}

// skillTargetDirs 是安装目标对应的目录（相对用户主目录）。agents =「所有运行时」，安装时另外软链给 Claude Code。
var skillTargetDirs = map[string]string{
	"agents":      filepath.Join(".agents", "skills"),
	"claude-code": filepath.Join(".claude", "skills"),
	"codex":       filepath.Join(".codex", "skills"),
	"grok":        filepath.Join(".grok", "skills"),
	"deepseek":    filepath.Join(".dsh", "skills"),
}

// skillRuntimes 返回会加载这个技能的运行时：看它在哪些目录里出现（软链也算），按固定顺序返回。
func skillRuntimes(id string) []string {
	found := map[string]bool{}
	for _, root := range skillDirectories() {
		if _, err := os.Stat(filepath.Join(root.Dir, id, "SKILL.md")); err != nil {
			continue
		}
		for _, runtime := range skillRootRuntimes[root.Source] {
			found[runtime] = true
		}
	}
	runtimes := []string{}
	for _, runtime := range skillRuntimeOrder {
		if found[runtime] {
			runtimes = append(runtimes, runtime)
		}
	}
	return runtimes
}

func (s *Service) registerSkillRuntimes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/skills/{id}/share", s.shareSkill)
	mux.HandleFunc("POST /api/skills/share-all", s.shareAllSkills)
}

func (s *Service) shareSkill(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	id := r.PathValue("id")
	if !skillIdentifier.MatchString(id) {
		writeError(w, http.StatusBadRequest, errors.New("invalid skill id"))
		return
	}
	if err := s.shareSkillWithAllRuntimes(id, zh); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "runtimes": skillRuntimes(id)})
}

// shareAllSkills 把所有还没对齐的技能都改成所有运行时可用；Codex 自带的技能跳过。
func (s *Service) shareAllSkills(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	shared, failed := []string{}, []string{}
	for _, id := range s.unsharedSkillIDs() {
		if err := s.shareSkillWithAllRuntimes(id, zh); err != nil {
			failed = append(failed, id+"："+err.Error())
			continue
		}
		shared = append(shared, id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"shared": shared, "failed": failed})
}

// unsharedSkillIDs 列出不是所有运行时都能用、且可以对齐的技能（不含 Codex 自带的）。
func (s *Service) unsharedSkillIDs() []string {
	seen := map[string]bool{}
	ids := []string{}
	for _, root := range skillDirectories() {
		if filepath.Base(root.Dir) == ".system" {
			continue
		}
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			id := entry.Name()
			if seen[id] || !skillIdentifier.MatchString(id) {
				continue
			}
			if _, err := os.Stat(filepath.Join(root.Dir, id, "SKILL.md")); err != nil {
				continue
			}
			seen[id] = true
			if len(skillRuntimes(id)) < len(skillRuntimeOrder) {
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// shareSkillWithAllRuntimes 让一个技能所有运行时都能用：
//   - 规范位置 ~/.agents/skills/<id> 还没有时，从运行时专属目录里挑出这个技能的原件：
//     原件是运行时目录里的实体目录就搬过去；是指向别处（如某个仓库）的软链，就让共享目录同样指向那里，不动原件。
//   - ~/.claude/skills/<id> 改成指向共享目录的软链（Claude Code 只读自己的目录）。
//   - 其余运行时目录里的同名副本会和共享目录重复：软链直接去掉，实体目录移进回收站（可找回）。
func (s *Service) shareSkillWithAllRuntimes(id string, zh bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	shared := filepath.Join(home, skillTargetDirs["agents"], id)
	claude := filepath.Join(home, skillTargetDirs["claude-code"], id)
	others := []string{claude}
	for _, target := range []string{"codex", "grok", "deepseek"} {
		others = append(others, filepath.Join(home, skillTargetDirs[target], id))
	}
	if _, err := os.Stat(filepath.Join(shared, "SKILL.md")); err != nil {
		source := ""
		for _, candidate := range others {
			if _, err := os.Stat(filepath.Join(candidate, "SKILL.md")); err == nil {
				source = candidate
				break
			}
		}
		if source == "" {
			if isCodexBuiltinSkill(home, id) {
				return errors.New(text(zh, "这是 Codex 自带的技能，只能在 Codex 里用。", "This skill ships with Codex and only works there."))
			}
			return os.ErrNotExist
		}
		if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
			return err
		}
		if _, err := os.Lstat(shared); err == nil {
			// 共享目录里有同名但不完整的东西（坏链接、没有 SKILL.md 的目录）：先挪开。
			if _, err := s.discardSkillPath(shared, "agents", id); err != nil {
				return err
			}
		}
		info, err := os.Lstat(source)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(source)
			if err != nil {
				return err
			}
			if err = os.Symlink(target, shared); err != nil {
				return err
			}
		} else if err = os.Rename(source, shared); err != nil {
			return err
		}
	}
	for _, other := range others {
		info, err := os.Lstat(other)
		if err != nil {
			continue
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			if resolved, err := filepath.EvalSymlinks(other); err == nil {
				if want, err := filepath.EvalSymlinks(shared); err == nil && resolved == want && other == claude {
					continue
				}
			}
		}
		if _, err := s.discardSkillPath(other, "dup", id); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(claude), 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(claude); errors.Is(err, os.ErrNotExist) {
		if err := os.Symlink(shared, claude); err != nil {
			return errors.New(text(zh, "已放进共享目录，但没能链接给 Claude Code："+err.Error(), "Moved to the shared folder but could not link it for Claude Code: "+err.Error()))
		}
	}
	return nil
}

func isCodexBuiltinSkill(home, id string) bool {
	_, err := os.Stat(filepath.Join(home, ".codex", "skills", ".system", id, "SKILL.md"))
	return err == nil
}
