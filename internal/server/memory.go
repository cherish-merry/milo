package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/milo-dev/milo/internal/memory"
)

// 记忆页的接口：查看、新增、修改、删除 Milo 的共享记忆，以及从各运行时自带的旧记忆里挑选导入。
// 导入只在用户勾选后做一次，之后两边各管各的，不同步。

func (s *Service) registerMemory(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/memory", s.listMemory)
	mux.HandleFunc("POST /api/memory", s.saveMemory)
	mux.HandleFunc("PUT /api/memory/{name}", s.saveMemory)
	mux.HandleFunc("DELETE /api/memory/{name}", s.deleteMemory)
	mux.HandleFunc("GET /api/memory/import", s.memoryImportCandidates)
	mux.HandleFunc("POST /api/memory/import", s.importMemory)
}

func (s *Service) listMemory(w http.ResponseWriter, r *http.Request) {
	entries, err := s.Memory.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "dir": s.Memory.Dir})
}

// saveMemory 新增（POST）或修改（PUT，路径里是原名字）一条记忆；改了名字就是新建一条、删掉原来那条。
func (s *Service) saveMemory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Type        string `json:"type"`
		Body        string `json:"body"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("内容不是合法 JSON"))
		return
	}
	original := r.PathValue("name")
	entry := memory.Entry{Name: input.Name, Description: input.Description, Type: input.Type, Body: input.Body}
	if original == "" {
		if _, err := s.Memory.Get(strings.TrimSpace(input.Name)); err == nil {
			writeError(w, http.StatusConflict, errors.New("已有同名的记忆"))
			return
		}
		entry.Source = memory.Source{Imported: "user"}
	} else {
		old, err := s.Memory.Get(original)
		if err != nil {
			writeError(w, http.StatusNotFound, errors.New("没有这条记忆"))
			return
		}
		entry.Source = old.Source
		if strings.TrimSpace(input.Name) != original {
			if _, err := s.Memory.Get(strings.TrimSpace(input.Name)); err == nil {
				writeError(w, http.StatusConflict, errors.New("已有同名的记忆"))
				return
			}
		}
	}
	if _, err := s.Memory.Put(entry); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if original != "" && strings.TrimSpace(input.Name) != original {
		if err := s.Memory.Delete(original); err != nil && !errors.Is(err, memory.ErrNotFound) {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	saved, err := s.Memory.Get(strings.TrimSpace(input.Name))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": saved})
}

func (s *Service) deleteMemory(w http.ResponseWriter, r *http.Request) {
	if err := s.Memory.Delete(r.PathValue("name")); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, memory.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// memoryCandidate 是一条可导入的旧记忆。ID 是来源标识（运行时:文件[#段落]），导入后记在记忆的 source.imported 上，据此标出已导入的。
type memoryCandidate struct {
	ID          string `json:"id"`
	Runtime     string `json:"runtime"`
	Group       string `json:"group"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Type        string `json:"type"`
	Body        string `json:"body"`
	Imported    bool   `json:"imported"`
}

func (s *Service) memoryImportCandidates(w http.ResponseWriter, r *http.Request) {
	candidates, err := s.collectMemoryCandidates()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": candidates})
}

func (s *Service) collectMemoryCandidates() ([]memoryCandidate, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	candidates := append(append(claudeMemoryCandidates(home), codexMemoryCandidates(home)...), grokMemoryCandidates(home)...)
	entries, err := s.Memory.List()
	if err != nil {
		return nil, err
	}
	imported := map[string]bool{}
	for _, entry := range entries {
		imported[entry.Source.Imported] = true
	}
	for i := range candidates {
		candidates[i].Imported = imported[candidates[i].ID]
	}
	return candidates, nil
}

func (s *Service) importMemory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		IDs []string `json:"ids"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || len(input.IDs) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("请选择要导入的记忆"))
		return
	}
	candidates, err := s.collectMemoryCandidates()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	byID := map[string]memoryCandidate{}
	for _, c := range candidates {
		byID[c.ID] = c
	}
	var imported []string
	var failed []string
	for _, id := range input.IDs {
		c, ok := byID[id]
		if !ok || c.Imported {
			continue
		}
		name := s.freeMemoryName(c.Name)
		entry := memory.Entry{Name: name, Description: c.Description, Type: c.Type, Body: c.Body, Source: memory.Source{Imported: c.ID, Runtime: c.Runtime}}
		if _, err := s.Memory.Put(entry); err != nil {
			failed = append(failed, c.Name+"："+err.Error())
			continue
		}
		imported = append(imported, name)
	}
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "failed": failed})
}

// freeMemoryName 给导入的记忆找一个不冲突的名字：同名已存在就加 -2、-3…。
func (s *Service) freeMemoryName(name string) string {
	base := memorySlug(name)
	candidate := base
	for i := 2; ; i++ {
		if _, err := s.Memory.Get(candidate); errors.Is(err, memory.ErrNotFound) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
}

var slugStrip = regexp.MustCompile(`[^\p{L}\p{N}_-]+`)

func memorySlug(value string) string {
	slug := strings.Trim(slugStrip.ReplaceAllString(strings.ToLower(strings.TrimSpace(value)), "-"), "-_")
	if r := []rune(slug); len(r) > 56 {
		slug = strings.Trim(string(r[:56]), "-_")
	}
	if slug == "" || !memory.ValidName(slug) {
		slug = "imported"
	}
	return slug
}

func clipText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	if r := []rune(value); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return value
}

// claudeMemoryCandidates：Claude Code 的记忆按工作目录放在 ~/.claude/projects/<目录>/memory/，一条一个文件。
func claudeMemoryCandidates(home string) []memoryCandidate {
	dirs, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", "memory"))
	var out []memoryCandidate
	for _, dir := range dirs {
		group := claudeProjectLabel(filepath.Base(filepath.Dir(dir)))
		files, _ := filepath.Glob(filepath.Join(dir, "*.md"))
		sort.Strings(files)
		for _, file := range files {
			if filepath.Base(file) == "MEMORY.md" {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			entry, err := memory.Parse(data)
			if err != nil || entry.Body == "" {
				continue
			}
			name := entry.Name
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(file), ".md")
			}
			out = append(out, memoryCandidate{ID: "claude-code:" + file, Runtime: "claude-code", Group: group, Name: name, Description: clipText(firstNonEmpty(entry.Description, entry.Body), memory.MaxDescription), Type: knownMemoryType(entry.Type), Body: clipBody(entry.Body)})
		}
	}
	return out
}

// claudeProjectLabel 把 Claude 的项目目录名（路径里的 / 换成 -）还原成大致的路径，给用户辨认来源。
func claudeProjectLabel(dir string) string {
	return strings.ReplaceAll(dir, "-", "/")
}

// codexMemoryCandidates：Codex 的记忆全局一份，memory_summary.md 里的用户画像、偏好和通用经验各成一条候选；
// MEMORY.md 里按任务分组的流水不适合整批搬，不列。
func codexMemoryCandidates(home string) []memoryCandidate {
	file := filepath.Join(home, ".codex", "memories", "memory_summary.md")
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var out []memoryCandidate
	sections := markdownSections(string(data), "## ")
	if profile := strings.TrimSpace(sections["User Profile"]); profile != "" {
		out = append(out, memoryCandidate{ID: "codex:" + file + "#profile", Runtime: "codex", Group: "用户画像", Name: "codex-user-profile", Description: "Codex 整理的用户画像：" + clipText(profile, 120), Type: "user", Body: clipBody(profile)})
	}
	for _, kind := range []struct{ section, group, kind, prefix string }{{"User preferences", "用户偏好", "feedback", "codex-preference"}, {"General Tips", "通用经验", "reference", "codex-tip"}} {
		for i, bullet := range markdownBullets(sections[kind.section]) {
			out = append(out, memoryCandidate{ID: fmt.Sprintf("codex:%s#%s-%d", file, kind.prefix, i+1), Runtime: "codex", Group: kind.group, Name: fmt.Sprintf("%s-%d", kind.prefix, i+1), Description: clipText(bullet, memory.MaxDescription), Type: kind.kind, Body: clipBody(bullet)})
		}
	}
	return out
}

// grokMemoryCandidates：Grok 的 memory-v2 有全局和按工作区两层，每个主题一个文件（# 标题、一句说明、正文）。
func grokMemoryCandidates(home string) []memoryCandidate {
	root := filepath.Join(home, ".grok", "memory-v2")
	var dirs []string
	dirs = append(dirs, filepath.Join(root, "global"))
	workspaces, _ := filepath.Glob(filepath.Join(root, "workspaces", "*"))
	dirs = append(dirs, workspaces...)
	var out []memoryCandidate
	for _, dir := range dirs {
		group := "全局"
		if filepath.Base(dir) != "global" {
			group = "工作区 " + filepath.Base(dir)
		}
		files, _ := filepath.Glob(filepath.Join(dir, "topics", "*.md"))
		sort.Strings(files)
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				continue
			}
			title, description, body := grokTopic(string(data))
			if body == "" {
				continue
			}
			out = append(out, memoryCandidate{ID: "grok:" + file, Runtime: "grok", Group: group, Name: firstNonEmpty(memorySlug(strings.TrimSuffix(filepath.Base(file), ".md")), memorySlug(title)), Description: clipText(grokDescription(title, description, body), memory.MaxDescription), Type: "project", Body: clipBody(body)})
		}
	}
	return out
}

func grokTopic(text string) (title, description, body string) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if rest, ok := strings.CutPrefix(text, "# "); ok {
		title, text, _ = strings.Cut(rest, "\n")
		text = strings.TrimSpace(text)
	}
	if first, _, ok := strings.Cut(text, "\n\n"); ok && !strings.HasPrefix(first, "#") && !strings.HasPrefix(first, "-") {
		description = strings.TrimSpace(first)
	}
	return strings.TrimSpace(title), description, strings.TrimSpace(text)
}

// markdownSections 按指定级别的标题切段：标题文字 → 段落内容。
func markdownSections(text, prefix string) map[string]string {
	sections := map[string]string{}
	current := ""
	var b strings.Builder
	flush := func() {
		if current != "" {
			sections[current] = b.String()
		}
		b.Reset()
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, prefix) {
			flush()
			current = strings.TrimSpace(strings.TrimPrefix(line, prefix))
			continue
		}
		b.WriteString(line + "\n")
	}
	flush()
	return sections
}

func markdownBullets(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if item, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok && strings.TrimSpace(item) != "" {
			out = append(out, strings.TrimSpace(item))
		}
	}
	return out
}

func knownMemoryType(value string) string {
	for _, t := range memory.Types {
		if value == t {
			return t
		}
	}
	return "project"
}

func clipBody(body string) string {
	if len(body) <= memory.MaxBody {
		return body
	}
	cut := memory.MaxBody - 16
	for cut > 0 && !utf8Start(body[cut]) {
		cut--
	}
	return body[:cut] + "\n…（已截断）"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

func grokDescription(title, description, body string) string {
	switch {
	case title != "" && description != "":
		return title + "：" + description
	case title != "":
		return title
	default:
		return body
	}
}
