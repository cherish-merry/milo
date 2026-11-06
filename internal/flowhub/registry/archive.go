package registry

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// 技能以 zip 发布，和 Flow 一样按语义化版本不可变。每个版本是一个目录：
// package.json 是元数据，files/ 下是可下载的文件。技能只有一个 skill.zip，客户端下载后按 digest 校验。
const KindSkill = "skills"

// ArchiveLimit 是各类包上传的大小上限。
var ArchiveLimit = map[string]int64{KindSkill: 50 << 20}

const (
	archiveUnpackedLimit = 600 << 20
	archiveReadmeLimit   = 256 << 10
	skillFileName        = "skill.zip"
	packageMetaFile      = "package.json"
)

var skillIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type ArchiveFile struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type SkillInfo struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
}

type ArchivePackage struct {
	Kind       string        `json:"kind"`
	Namespace  string        `json:"namespace"`
	Name       string        `json:"name"`
	Version    string        `json:"version"`
	Visibility string        `json:"visibility"`
	Published  time.Time     `json:"published_at"`
	Title      string        `json:"title"`
	Summary    string        `json:"summary"`
	Readme     string        `json:"readme,omitempty"`
	Skill      *SkillInfo    `json:"skill,omitempty"`
	Files      []ArchiveFile `json:"files"`
}

func validKind(kind string) bool { return kind == KindSkill }

func (s *Store) archiveDir(kind, namespace, name, version string) (string, bool) {
	if !validKind(kind) || !validComponent(namespace) || !validComponent(name) || !releaseVersionPattern.MatchString(version) {
		return "", false
	}
	return filepath.Join(s.root, kind, namespace, name, version), true
}

// PublishArchive 校验上传的 zip，拆出可下载文件后整目录改名发布：版本目录要么完整存在，要么不存在。
func (s *Store) PublishArchive(kind, namespace, name, version, visibility, archivePath string) (ArchivePackage, error) {
	if !validKind(kind) {
		return ArchivePackage{}, ErrNotFound
	}
	if !validComponent(namespace) || !validComponent(name) {
		return ArchivePackage{}, invalid("namespace and name must be 1-63 lowercase letters, digits, '.', '_' or '-'")
	}
	if len(version) > 64 || !releaseVersionPattern.MatchString(version) {
		return ArchivePackage{}, invalid("version must be a lowercase semantic version such as 1.2.0 or 1.2.0-rc.1")
	}
	if visibility == "" {
		visibility = "public"
	}
	if visibility != "public" && visibility != "private" && visibility != "organization" {
		return ArchivePackage{}, invalid("invalid visibility")
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return ArchivePackage{}, invalid("the package must be a zip archive")
	}
	defer reader.Close()
	entries, err := archiveEntries(&reader.Reader)
	if err != nil {
		return ArchivePackage{}, err
	}
	final, _ := s.archiveDir(kind, namespace, name, version)
	parent := filepath.Dir(final)
	if err = os.MkdirAll(parent, 0o700); err != nil {
		return ArchivePackage{}, err
	}
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	staging := filepath.Join(parent, "."+version+"."+hex.EncodeToString(suffix)+".tmp")
	if err = os.MkdirAll(filepath.Join(staging, "files"), 0o700); err != nil {
		return ArchivePackage{}, err
	}
	defer os.RemoveAll(staging)
	pkg := ArchivePackage{Kind: kind, Namespace: namespace, Name: name, Version: version, Visibility: visibility, Published: s.now().UTC()}
	if err = stageSkill(&pkg, entries, archivePath, staging); err != nil {
		return ArchivePackage{}, err
	}
	body, err := json.MarshalIndent(pkg, "", "  ")
	if err == nil {
		err = writeSynced(filepath.Join(staging, packageMetaFile), body)
	}
	if err != nil {
		return ArchivePackage{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, statErr := os.Stat(final); statErr == nil {
		if _, readErr := s.readArchive(final); readErr == nil {
			return ArchivePackage{}, ErrExists
		}
		// 没有可读元数据的版本目录从未发布成功，用完整内容替换。
		log.Printf("flowhub: replacing unreadable package directory %s", final)
		if err = os.RemoveAll(final); err != nil {
			return ArchivePackage{}, err
		}
	}
	if err = os.Rename(staging, final); err != nil {
		return ArchivePackage{}, err
	}
	syncDir(parent)
	return pkg, nil
}

type archiveEntry struct {
	name string
	file *zip.File
}

// archiveEntries 拒绝路径穿越、链接和超大内容，返回规范化路径的普通文件。
func archiveEntries(reader *zip.Reader) ([]archiveEntry, error) {
	var entries []archiveEntry
	var total uint64
	for _, file := range reader.File {
		raw := strings.ReplaceAll(file.Name, "\\", "/")
		name := strings.TrimPrefix(path.Clean("/"+raw), "/")
		if file.FileInfo().IsDir() || name == "" || strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store" {
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 || name != strings.TrimPrefix(raw, "./") {
			return nil, invalid("the archive contains unsafe paths or links")
		}
		total += file.UncompressedSize64
		if len(entries) >= 5000 || total > archiveUnpackedLimit {
			return nil, invalid("the archive is too large")
		}
		entries = append(entries, archiveEntry{name: name, file: file})
	}
	return entries, nil
}

func readEntry(entry archiveEntry, limit int64) ([]byte, error) {
	rc, err := entry.file.Open()
	if err != nil {
		return nil, invalid("the archive could not be read")
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, invalid("the archive could not be read")
	}
	if int64(len(data)) > limit {
		return nil, invalid(entry.name + " is too large")
	}
	return data, nil
}

// stageSkill 要求根目录或唯一的一级目录里有 SKILL.md；整个 zip 原样作为 skill.zip 提供下载，由客户端解包。
func stageSkill(pkg *ArchivePackage, entries []archiveEntry, archivePath, staging string) error {
	var document *archiveEntry
	roots := map[string]bool{}
	for i, entry := range entries {
		if path.Base(entry.name) != "SKILL.md" || strings.Count(entry.name, "/") > 1 {
			continue
		}
		root := strings.TrimSuffix(entry.name, "SKILL.md")
		roots[root] = true
		if root == "" || document == nil {
			document = &entries[i]
		}
	}
	if document == nil {
		return invalid("no SKILL.md was found in the archive")
	}
	if !roots[""] && len(roots) > 1 {
		return invalid("the archive contains several skills; publish one at a time")
	}
	data, err := readEntry(*document, archiveReadmeLimit)
	if err != nil {
		return err
	}
	front, body := splitFrontMatter(string(data))
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Version     string `yaml:"version"`
	}
	_ = yaml.Unmarshal([]byte(front), &meta)
	id := strings.TrimSpace(meta.Name)
	if !skillIDPattern.MatchString(id) {
		id = strings.TrimSuffix(path.Dir(document.name), "/")
	}
	if !skillIDPattern.MatchString(id) {
		return invalid("SKILL.md front matter must declare a name made of letters, digits, '.', '_' or '-'")
	}
	pkg.Title, pkg.Summary, pkg.Readme = id, strings.TrimSpace(meta.Description), body
	pkg.Skill = &SkillInfo{ID: id, Version: strings.TrimSpace(meta.Version)}
	source, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer source.Close()
	file, err := copyFile(filepath.Join(staging, "files", skillFileName), source)
	if err != nil {
		return err
	}
	file.Name = skillFileName
	pkg.Files = []ArchiveFile{file}
	return nil
}

func copyFile(target string, source io.Reader) (ArchiveFile, error) {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o444)
	if err != nil {
		return ArchiveFile{}, err
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(source, archiveUnpackedLimit+1))
	if err == nil && size > archiveUnpackedLimit {
		err = invalid("the archive is too large")
	}
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return ArchiveFile{}, err
	}
	return ArchiveFile{Digest: "sha256:" + hex.EncodeToString(hash.Sum(nil)), Size: size}, nil
}

func writeSynced(target string, data []byte) error {
	_, err := copyFile(target, bytes.NewReader(data))
	return err
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}

// splitFrontMatter 拆分 SKILL.md 的 YAML 前言和正文；没有前言时正文即全文。
func splitFrontMatter(text string) (string, string) {
	trimmed := strings.TrimPrefix(text, "\xef\xbb\xbf")
	rest, ok := strings.CutPrefix(trimmed, "---")
	if !ok {
		return "", trimmed
	}
	rest = strings.TrimPrefix(rest, "\r")
	if !strings.HasPrefix(rest, "\n") {
		return "", trimmed
	}
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return "", trimmed
	}
	body := rest[end+len("\n---"):]
	if line := strings.IndexByte(body, '\n'); line >= 0 {
		body = body[line+1:]
	} else {
		body = ""
	}
	return rest[1:end], strings.TrimLeft(body, "\r\n")
}

func (s *Store) readArchive(dir string) (ArchivePackage, error) {
	body, err := os.ReadFile(filepath.Join(dir, packageMetaFile))
	if err != nil {
		return ArchivePackage{}, err
	}
	var pkg ArchivePackage
	if err = json.Unmarshal(body, &pkg); err != nil {
		return ArchivePackage{}, err
	}
	return pkg, nil
}

// GetArchive 返回指定版本；不存在、损坏或身份与路径不符都视为未找到。
func (s *Store) GetArchive(kind, namespace, name, version string) (ArchivePackage, error) {
	dir, ok := s.archiveDir(kind, namespace, name, version)
	if !ok {
		return ArchivePackage{}, ErrNotFound
	}
	pkg, err := s.readArchive(dir)
	if errors.Is(err, os.ErrNotExist) {
		return ArchivePackage{}, ErrNotFound
	}
	if err != nil {
		log.Printf("flowhub: skipping unreadable package %s: %v", dir, err)
		return ArchivePackage{}, ErrNotFound
	}
	if pkg.Kind != kind || pkg.Namespace != namespace || pkg.Name != name || pkg.Version != version {
		return ArchivePackage{}, ErrNotFound
	}
	return pkg, nil
}

// OpenArchiveFile 打开版本里登记过的文件；文件名不在元数据里时视为未找到。
func (s *Store) OpenArchiveFile(pkg ArchivePackage, name string) (*os.File, ArchiveFile, error) {
	for _, file := range pkg.Files {
		if file.Name != name {
			continue
		}
		dir, _ := s.archiveDir(pkg.Kind, pkg.Namespace, pkg.Name, pkg.Version)
		handle, err := os.Open(filepath.Join(dir, "files", file.Name))
		if errors.Is(err, os.ErrNotExist) {
			return nil, ArchiveFile{}, ErrNotFound
		}
		return handle, file, err
	}
	return nil, ArchiveFile{}, ErrNotFound
}

func (s *Store) archiveVersions(kind, namespace, name string) ([]ArchivePackage, error) {
	root := filepath.Join(s.root, kind, namespace, name)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	items := []ArchivePackage{}
	for _, entry := range entries {
		if !entry.IsDir() || !releaseVersionPattern.MatchString(entry.Name()) {
			continue
		}
		pkg, err := s.GetArchive(kind, namespace, name, entry.Name())
		if err != nil || pkg.Visibility != "public" {
			continue
		}
		pkg.Readme = ""
		items = append(items, pkg)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if c := CompareVersions(items[i].Version, items[j].Version); c != 0 {
			return c > 0
		}
		return items[i].Published.After(items[j].Published)
	})
	return items, nil
}

// ArchiveVersions 列出一个包的公开版本，最新（语义化版本最高）在前。
func (s *Store) ArchiveVersions(kind, namespace, name string) ([]ArchivePackage, error) {
	if !validKind(kind) || !validComponent(namespace) || !validComponent(name) {
		return nil, ErrNotFound
	}
	items, err := s.archiveVersions(kind, namespace, name)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(items) == 0 {
		return nil, ErrNotFound
	}
	return items, err
}

// ListArchives 返回每个包语义化版本最高的公开版本，按发布时间从新到旧排列；列表不含 readme。
func (s *Store) ListArchives(kind, query string) ([]ArchivePackage, error) {
	if !validKind(kind) {
		return nil, ErrNotFound
	}
	root := filepath.Join(s.root, kind)
	namespaces, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []ArchivePackage{}, nil
	}
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	result := []ArchivePackage{}
	for _, namespace := range namespaces {
		if !namespace.IsDir() || !validComponent(namespace.Name()) {
			continue
		}
		names, err := os.ReadDir(filepath.Join(root, namespace.Name()))
		if err != nil {
			log.Printf("flowhub: skipping namespace %s/%s: %v", kind, namespace.Name(), err)
			continue
		}
		for _, name := range names {
			if !name.IsDir() || !validComponent(name.Name()) {
				continue
			}
			versions, err := s.archiveVersions(kind, namespace.Name(), name.Name())
			if err != nil || len(versions) == 0 {
				continue
			}
			latest := versions[0]
			haystack := strings.ToLower(latest.Namespace + "/" + latest.Name + " " + latest.Title + " " + latest.Summary)
			if query == "" || strings.Contains(haystack, query) {
				result = append(result, latest)
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Published.After(result[j].Published) })
	return result, nil
}
