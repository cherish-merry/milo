package server

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// 技能的导入、导出与删除。导入沿用本机约定：通用技能放在 ~/.agents/skills，
// 再软链到 ~/.claude/skills；Codex 直接读取 ~/.agents/skills。
// 删除不直接抹掉文件：实体目录移到数据目录的回收站，软链直接移除。

const (
	skillImportLimit   = 50 << 20
	skillUnpackedLimit = 200 << 20
	skillFileLimit     = 5000
)

func (s *Service) registerSkillTransfer(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/skills/import", permissionLocalOnly(s.importSkill))
	mux.HandleFunc("GET /api/skills/{id}/export", permissionLocalOnly(s.exportSkill))
	mux.HandleFunc("DELETE /api/skills/{id}", permissionLocalOnly(s.deleteSkill))
}

type skillFile struct {
	Path string
	Mode fs.FileMode
	Data []byte
}

func (s *Service) importSkill(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	target := r.URL.Query().Get("target")
	if !validSkillTarget(target) {
		writeError(w, http.StatusBadRequest, errors.New(text(zh, "请选择安装位置。", "Choose where to install the skill.")))
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, skillImportLimit+1))
	if err != nil || len(data) > skillImportLimit {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New(text(zh, "技能文件不能超过 50 MB。", "Skill files must be 50 MB or smaller.")))
		return
	}
	id, files, err := unpackSkill(data, r.URL.Query().Get("name"), zh)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	skill, err := s.installSkillFiles(target, id, files, r.URL.Query().Get("overwrite") == "1", zh)
	if writeSkillInstallError(w, err, id, zh) {
		return
	}
	// 本地文件覆盖后不再是 FlowHub 上的那个版本。
	s.setSkillSource(id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"skill": skill})
}

func validSkillTarget(target string) bool {
	return target == "agents" || target == "claude-code" || target == "codex"
}

// errSkillExists 表示目标位置已有同名技能，需要用户确认覆盖。
var errSkillExists = errors.New("skill exists")

// installSkillFiles 把解包后的技能写到目标位置。通用技能放在 ~/.agents/skills 并软链给 Claude Code；
// 同名技能存在且未确认覆盖时返回 errSkillExists，确认覆盖后旧版本进回收站。
func (s *Service) installSkillFiles(target, id string, files []skillFile, overwrite, zh bool) (installedSkill, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return installedSkill{}, err
	}
	root := map[string]string{"agents": filepath.Join(home, ".agents", "skills"), "claude-code": filepath.Join(home, ".claude", "skills"), "codex": filepath.Join(home, ".codex", "skills")}[target]
	destination := filepath.Join(root, id)
	link := ""
	if target == "agents" {
		link = filepath.Join(home, ".claude", "skills", id)
	}
	existing := []string{}
	for _, item := range []string{destination, link} {
		if item == "" {
			continue
		}
		if _, err := os.Lstat(item); err == nil {
			existing = append(existing, item)
		}
	}
	if len(existing) > 0 {
		if !overwrite {
			return installedSkill{}, errSkillExists
		}
		for _, item := range existing {
			if _, err := s.discardSkillPath(item, target, id); err != nil {
				return installedSkill{}, err
			}
		}
	}
	if err := writeSkillFiles(root, id, files); err != nil {
		return installedSkill{}, err
	}
	if link != "" {
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err == nil {
			err = os.Symlink(destination, link)
		}
		if err != nil {
			return installedSkill{}, errors.New(text(zh, "技能已安装，但未能链接到 Claude Code。", "The skill was installed but could not be linked for Claude Code."))
		}
	}
	skill, ok := readSkill(target, root, id, false)
	if !ok {
		return installedSkill{}, errors.New(text(zh, "技能已写入，但读取失败。", "The skill was written but could not be read back."))
	}
	return skill, nil
}

// writeSkillInstallError 写出安装失败的响应；没有错误时返回 false。
func writeSkillInstallError(w http.ResponseWriter, err error, id string, zh bool) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, errSkillExists):
		writeJSON(w, http.StatusConflict, map[string]any{"code": "skill_exists", "id": id, "error": text(zh, "已存在同名技能「"+id+"」。", "A skill named “"+id+"” already exists.")})
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
	return true
}

// unpackSkill 接受 zip（含 .skill）或单个 SKILL.md，返回技能 ID 和以技能目录为根的文件列表。
func unpackSkill(data []byte, filename string, zh bool) (string, []skillFile, error) {
	stem := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(filepath.Base(filename), ".zip"), ".skill"), ".md")
	if !bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		if len(data) == 0 || bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
			return "", nil, errors.New(text(zh, "请选择技能压缩包（.zip / .skill）或 SKILL.md。", "Choose a skill archive (.zip / .skill) or a SKILL.md file."))
		}
		id, err := skillIDFor(data, "", stem, zh)
		return id, []skillFile{{Path: "SKILL.md", Mode: 0o644, Data: data}}, err
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, errors.New(text(zh, "压缩包无法读取。", "The archive could not be read."))
	}
	var files []skillFile
	var total uint64
	roots := map[string]bool{}
	for _, entry := range reader.File {
		name := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(entry.Name, "\\", "/")), "/")
		if entry.FileInfo().IsDir() || name == "" || name == "." || strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store" {
			continue
		}
		if entry.Mode()&fs.ModeSymlink != 0 || name != strings.TrimPrefix(strings.ReplaceAll(entry.Name, "\\", "/"), "./") {
			return "", nil, errors.New(text(zh, "压缩包里包含不安全的路径或链接。", "The archive contains unsafe paths or links."))
		}
		total += entry.UncompressedSize64
		if len(files) >= skillFileLimit || total > skillUnpackedLimit {
			return "", nil, errors.New(text(zh, "压缩包内容过大。", "The archive is too large."))
		}
		if path.Base(name) == "SKILL.md" && strings.Count(name, "/") <= 1 {
			roots[strings.TrimSuffix(name, "SKILL.md")] = true
		}
		rc, err := entry.Open()
		if err != nil {
			return "", nil, errors.New(text(zh, "压缩包无法读取。", "The archive could not be read."))
		}
		content, err := io.ReadAll(io.LimitReader(rc, skillUnpackedLimit))
		rc.Close()
		if err != nil {
			return "", nil, errors.New(text(zh, "压缩包无法读取。", "The archive could not be read."))
		}
		mode := fs.FileMode(0o644)
		if entry.Mode()&0o111 != 0 {
			mode = 0o755
		}
		files = append(files, skillFile{Path: name, Mode: mode, Data: content})
	}
	// 根目录有 SKILL.md 时以根为技能目录；否则只能有一个一级目录带 SKILL.md。
	prefix := ""
	if !roots[""] {
		if len(roots) == 0 {
			return "", nil, errors.New(text(zh, "压缩包里没有找到 SKILL.md。", "No SKILL.md was found in the archive."))
		}
		if len(roots) > 1 {
			return "", nil, errors.New(text(zh, "压缩包里有多个技能，请一次导入一个。", "The archive contains several skills. Import one at a time."))
		}
		for root := range roots {
			prefix = root
		}
	}
	var document []byte
	kept := files[:0]
	for _, file := range files {
		if !strings.HasPrefix(file.Path, prefix) {
			continue
		}
		file.Path = strings.TrimPrefix(file.Path, prefix)
		if file.Path == "SKILL.md" {
			document = file.Data
		}
		kept = append(kept, file)
	}
	id, err := skillIDFor(document, strings.TrimSuffix(prefix, "/"), stem, zh)
	return id, kept, err
}

var skillSlugInvalid = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// skillIDFor 依次采用前言里的 name、压缩包目录名和文件名，作为安装目录名。
func skillIDFor(document []byte, folder, stem string, zh bool) (string, error) {
	front, _ := splitSkillFrontMatter(string(document))
	var meta struct {
		Name string `yaml:"name"`
	}
	_ = yaml.Unmarshal([]byte(front), &meta)
	for _, candidate := range []string{meta.Name, folder, stem} {
		slug := strings.Trim(skillSlugInvalid.ReplaceAllString(strings.TrimSpace(candidate), "-"), "-.")
		if len(slug) > 64 {
			slug = slug[:64]
		}
		if skillIdentifier.MatchString(slug) && slug != "SKILL" {
			return slug, nil
		}
	}
	return "", errors.New(text(zh, "无法确定技能名称，请在 SKILL.md 前言里填写 name。", "Could not determine the skill name. Add a name to the SKILL.md front matter."))
}

// writeSkillFiles 先写到同目录的临时文件夹，完整写入后再改名，避免留下半个技能。
func writeSkillFiles(root, id string, files []skillFile) error {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	staging := filepath.Join(root, ".milo-import-"+hex.EncodeToString(suffix))
	if err := os.Mkdir(staging, 0o755); err != nil {
		return err
	}
	for _, file := range files {
		target := filepath.Join(staging, filepath.FromSlash(file.Path))
		if !strings.HasPrefix(target, staging+string(filepath.Separator)) {
			os.RemoveAll(staging)
			return errors.New("unsafe skill path")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			os.RemoveAll(staging)
			return err
		}
		if err := os.WriteFile(target, file.Data, file.Mode); err != nil {
			os.RemoveAll(staging)
			return err
		}
	}
	if err := os.Rename(staging, filepath.Join(root, id)); err != nil {
		os.RemoveAll(staging)
		return err
	}
	return nil
}

func (s *Service) exportSkill(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	skill, ok := findSkill(id, r.URL.Query().Get("source"))
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("skill not installed"))
		return
	}
	data, err := skillArchive(filepath.Dir(skill.Path), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("unable to export skill"))
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.zip"`, id))
	_, _ = w.Write(data)
}

// findSkill 按展示顺序找到已安装的技能；source 为空时取第一个。
func findSkill(id, source string) (installedSkill, bool) {
	for _, root := range skillDirectories() {
		skill, ok := readSkill(root.Source, root.Dir, id, false)
		if ok && (source == "" || source == skill.Source) {
			return skill, true
		}
	}
	return installedSkill{}, false
}

// skillArchive 把技能目录打成以技能 ID 为顶层目录的 zip，导出和发布到 FlowHub 共用。
func skillArchive(dir, id string) ([]byte, error) {
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	err := filepath.WalkDir(dir, func(current string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !entry.Type().IsRegular() || entry.Name() == ".DS_Store" {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, current)
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name, header.Method = path.Join(id, filepath.ToSlash(relative)), zip.Deflate
		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		file, err := os.Open(current)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(writer, file)
		return err
	})
	if err == nil {
		err = archive.Close()
	}
	return buffer.Bytes(), err
}

// deleteSkill 删除 Milo 能看到的全部副本；Codex 自带的 .system 技能不能删除。
func (s *Service) deleteSkill(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	id := r.PathValue("id")
	if !skillIdentifier.MatchString(id) {
		writeError(w, http.StatusBadRequest, errors.New("invalid skill id"))
		return
	}
	removed, builtin := []string{}, false
	for _, root := range skillDirectories() {
		candidate := filepath.Join(root.Dir, id)
		if _, err := os.Lstat(candidate); err != nil {
			continue
		}
		if filepath.Base(root.Dir) == ".system" {
			builtin = true
			continue
		}
		moved, err := s.discardSkillPath(candidate, root.Source, id)
		if err != nil {
			writeError(w, http.StatusInternalServerError, errors.New(text(zh, "删除失败："+err.Error(), "Delete failed: "+err.Error())))
			return
		}
		removed = append(removed, moved)
	}
	if len(removed) == 0 {
		if builtin {
			writeError(w, http.StatusForbidden, errors.New(text(zh, "这是 Codex 自带的技能，不能删除。", "This skill ships with Codex and cannot be deleted.")))
			return
		}
		writeError(w, http.StatusNotFound, errors.New("skill not installed"))
		return
	}
	s.setSkillSource(id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed, "trash": s.skillTrash()})
}

func (s *Service) skillTrash() string { return filepath.Join(s.DataDir, "trash", "skills") }

// discardSkillPath 移除软链；实体目录移到回收站，返回被移除的路径。
func (s *Service) discardSkillPath(item, source, id string) (string, error) {
	info, err := os.Lstat(item)
	if err != nil {
		return "", err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return item, os.Remove(item)
	}
	trash := s.skillTrash()
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return "", err
	}
	// 同一秒内多次丢弃同一技能（删除后马上覆盖安装）时名称会撞上，加序号区分。
	base := filepath.Join(trash, time.Now().Format("20060102-150405")+"-"+source+"-"+id)
	target := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			break
		}
		target = fmt.Sprintf("%s-%d", base, n)
	}
	return item, os.Rename(item, target)
}
