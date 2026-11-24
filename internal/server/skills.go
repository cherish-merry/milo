package server

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// 技能由运行器 CLI 自己装载；这里只读取它们既有的安装目录用于展示和依赖检查，
// 不复制技能、不改写 CLI 配置，也不代表技能已获执行授权。
// 顺序即展示与查找顺序：共享目录 ~/.agents/skills 在前（它是「所有运行时」技能的规范位置），然后是各运行时自己的目录。
var skillRoots = []struct{ Source, Dir string }{
	{"agents", filepath.Join(".agents", "skills")},
	{"claude-code", filepath.Join(".claude", "skills")},
	{"codex", filepath.Join(".codex", "skills")},
	{"codex", filepath.Join(".codex", "skills", ".system")},
	{"grok", filepath.Join(".grok", "skills")},
	{"deepseek", filepath.Join(".dsh", "skills")},
}

const skillDocumentLimit = 512 << 10

type installedSkill struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Version     string   `json:"version,omitempty"`
	Source      string   `json:"source"`
	Sources     []string `json:"sources,omitempty"`
	Path        string   `json:"path"`
	Document    string   `json:"document,omitempty"`
	// Builtin 表示只有 Codex 自带的 .system 副本，不能删除。
	Builtin bool `json:"builtin,omitempty"`
	// Runtimes 是实际会加载这个技能的运行时（按各运行时读取的目录算，见 skillRootRuntimes）。
	Runtimes []string `json:"runtimes"`
}

func (s *Service) registerSkills(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("GET /api/skills/{id}", s.getSkill)
}

func (s *Service) listSkills(w http.ResponseWriter, r *http.Request) {
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	skills := []installedSkill{}
	roots := []string{}
	// 同一真实目录被多个运行器软链时只算一次；同名但各自独立安装的副本合并成一条，
	// 并记下每个运行器各自是否装了它，筛选才能和运行器自己看到的数量对上。
	seen, index := map[string]bool{}, map[string]int{}
	for _, root := range skillDirectories() {
		roots = append(roots, root.Dir)
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			skill, ok := readSkill(root.Source, root.Dir, entry.Name(), false)
			if !ok {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(skill.ID+" "+skill.Name+" "+skill.Description), query) {
				continue
			}
			if seen[skill.Path] {
				continue
			}
			seen[skill.Path] = true
			skill.Builtin = filepath.Base(root.Dir) == ".system"
			if at, merged := index[skill.ID]; merged {
				builtin := skills[at].Builtin && skill.Builtin
				// 共享目录是规范位置，装在那里的技能只算「通用」，不再按具体运行器重复归类。
				if skill.Source == "agents" {
					skill.Sources = []string{"agents"}
					skills[at] = skill
				} else if !slices.Contains(skills[at].Sources, "agents") && !slices.Contains(skills[at].Sources, skill.Source) {
					skills[at].Sources = append(skills[at].Sources, skill.Source)
				}
				skills[at].Builtin = builtin
				continue
			}
			skill.Sources = []string{skill.Source}
			index[skill.ID] = len(skills)
			skills = append(skills, skill)
		}
	}
	for i := range skills {
		skills[i].Runtimes = skillRuntimes(skills[i].ID)
	}
	sort.SliceStable(skills, func(i, j int) bool { return skills[i].ID < skills[j].ID })
	writeJSON(w, http.StatusOK, map[string]any{"skills": skills, "roots": roots})
}

func (s *Service) getSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	source := r.URL.Query().Get("source")
	for _, root := range skillDirectories() {
		if skill, ok := readSkill(root.Source, root.Dir, id, true); ok && (source == "" || source == skill.Source) {
			skill.Runtimes = skillRuntimes(id)
			writeJSON(w, http.StatusOK, map[string]any{"skill": skill})
			return
		}
	}
	writeError(w, http.StatusNotFound, errors.New("skill not installed"))
}

// skillDirectories 返回本机实际可能存在的技能目录，顺序即展示与查找顺序。
func skillDirectories() []struct{ Source, Dir string } {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	resolved := make([]struct{ Source, Dir string }, 0, len(skillRoots))
	for _, root := range skillRoots {
		resolved = append(resolved, struct{ Source, Dir string }{root.Source, filepath.Join(home, root.Dir)})
	}
	return resolved
}

// 技能常被从共享目录软链到各运行器目录；按真实位置归属，使「通用」与具体运行器互斥。
func skillSource(scanned, path string) string {
	for _, root := range skillDirectories() {
		dir := root.Dir
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		if strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return root.Source
		}
	}
	return scanned
}

var skillIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// readSkill 只接受规范的技能目录名，避免路径穿越读到技能目录以外的文件。
func readSkill(source, dir, id string, document bool) (installedSkill, bool) {
	if !skillIdentifier.MatchString(id) {
		return installedSkill{}, false
	}
	path := filepath.Join(dir, id, "SKILL.md")
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return installedSkill{}, false
	}
	source = skillSource(source, path)
	data, err := os.ReadFile(path)
	if err != nil {
		return installedSkill{}, false
	}
	if len(data) > skillDocumentLimit {
		data = data[:skillDocumentLimit]
	}
	front, body := splitSkillFrontMatter(string(data))
	skill := installedSkill{ID: id, Name: id, Source: source, Path: path}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Version     string `yaml:"version"`
	}
	if yaml.Unmarshal([]byte(front), &meta) == nil {
		if name := strings.TrimSpace(meta.Name); name != "" {
			skill.Name = name
		}
		skill.Description = strings.TrimSpace(meta.Description)
		skill.Version = strings.TrimSpace(meta.Version)
	}
	if skill.Description == "" {
		skill.Description = firstParagraph(body)
	}
	if document {
		skill.Document = body
	}
	return skill, true
}

// splitSkillFrontMatter 拆分 SKILL.md 的 YAML 前言和正文；没有前言时正文即全文。
func splitSkillFrontMatter(text string) (string, string) {
	trimmed := strings.TrimPrefix(text, "\xef\xbb\xbf")
	if !strings.HasPrefix(trimmed, "---") {
		return "", trimmed
	}
	rest := strings.TrimPrefix(trimmed, "---")
	rest = strings.TrimPrefix(rest, "\r")
	if !strings.HasPrefix(rest, "\n") {
		return "", trimmed
	}
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", trimmed
	}
	front := rest[1:end]
	body := rest[end+len("\n---"):]
	if line := strings.IndexByte(body, '\n'); line >= 0 {
		body = body[line+1:]
	} else {
		body = ""
	}
	return front, strings.TrimLeft(body, "\r\n")
}

func firstParagraph(body string) string {
	for _, block := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n") {
		text := strings.TrimSpace(block)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		return strings.Join(strings.Fields(text), " ")
	}
	return ""
}
