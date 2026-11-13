package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// MiloHub 上的技能包（见 docs/milohub.md）。列表和详情转发 MiloHub 的 JSON；
// 安装时下载包里登记的文件并按 digest 校验，校验通过才写入本机。

type miloHubFile struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type miloHubArchive struct {
	Kind       string    `json:"kind"`
	Namespace  string    `json:"namespace"`
	Name       string    `json:"name"`
	Version    string    `json:"version"`
	Visibility string    `json:"visibility"`
	Published  time.Time `json:"published_at"`
	Title      string    `json:"title"`
	Summary    string    `json:"summary"`
	Readme     string    `json:"readme,omitempty"`
	Skill      *struct {
		ID      string `json:"id"`
		Version string `json:"version,omitempty"`
	} `json:"skill,omitempty"`
	Files []miloHubFile `json:"files"`
	// 以下字段由 Milo 补充：本机是否已有同名技能，以及从这个包安装的版本。
	Installed        bool   `json:"installed,omitempty"`
	InstalledVersion string `json:"installed_version,omitempty"`
}

func (p miloHubArchive) file(name string) (miloHubFile, bool) {
	for _, file := range p.Files {
		if file.Name == name {
			return file, true
		}
	}
	return miloHubFile{}, false
}

// errMiloHubOutdated：MiloHub 没有技能接口时，GET 会落到首页 HTML，POST 返回 405。
var errMiloHubOutdated = errors.New("this MiloHub does not support skills; upgrade MiloHub")

func archivePath(kind, namespace, name, version string) string {
	return fmt.Sprintf("/api/v1/%s/%s/%s/%s", kind, url.PathEscape(namespace), url.PathEscape(name), url.PathEscape(version))
}

func (s *Service) registerMiloHubAssets(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/milohub/skills", s.listMiloHubSkills)
	mux.HandleFunc("GET /api/milohub/skills/{namespace}/{name}/{version}", s.getMiloHubSkill)
	mux.HandleFunc("POST /api/milohub/skills/install", permissionLocalOnly(s.installMiloHubSkill))
	mux.HandleFunc("POST /api/milohub/skills/publish", permissionLocalOnly(s.publishMiloHubSkill))
}

// fetchMiloHubArchives 返回最新版本列表与本次使用的注册表地址；失败时已写好错误响应。
func (s *Service) fetchMiloHubArchives(w http.ResponseWriter, r *http.Request, kind, query string) ([]miloHubArchive, string, bool) {
	data, status, registry, err := s.miloHubRequest(r.Context(), http.MethodGet, "/api/v1/"+kind+"?q="+url.QueryEscape(strings.TrimSpace(query)), nil)
	if err != nil || status < 200 || status >= 300 {
		relayMiloHub(w, data, status, err)
		return nil, "", false
	}
	var envelope struct {
		Packages []miloHubArchive `json:"packages"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		writeError(w, http.StatusBadGateway, errMiloHubOutdated)
		return nil, "", false
	}
	if envelope.Packages == nil {
		envelope.Packages = []miloHubArchive{}
	}
	return envelope.Packages, registry, true
}

// fetchMiloHubArchive 读取指定版本，并确认 MiloHub 返回的身份与请求一致；失败时已写好错误响应。
func (s *Service) fetchMiloHubArchive(w http.ResponseWriter, r *http.Request, kind, namespace, name, version string) (miloHubArchive, string, bool) {
	data, status, registry, err := s.miloHubRequest(r.Context(), http.MethodGet, archivePath(kind, namespace, name, version), nil)
	if err != nil || status < 200 || status >= 300 {
		relayMiloHub(w, data, status, err)
		return miloHubArchive{}, "", false
	}
	var envelope struct {
		Package miloHubArchive `json:"package"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		writeError(w, http.StatusBadGateway, errMiloHubOutdated)
		return miloHubArchive{}, "", false
	}
	pkg := envelope.Package
	if pkg.Kind != kind || pkg.Namespace != namespace || pkg.Name != name || pkg.Version != version {
		writeError(w, http.StatusBadGateway, errors.New("MiloHub package identity mismatch"))
		return miloHubArchive{}, "", false
	}
	return pkg, registry, true
}

// downloadMiloHubFile 把包里的一个文件写到 out，大小或摘要与登记不符时报错；调用方负责丢弃写坏的内容。
func (s *Service) downloadMiloHubFile(ctx context.Context, pkg miloHubArchive, file miloHubFile, limit int64, out io.Writer) error {
	algorithm, expected, _ := strings.Cut(file.Digest, ":")
	if algorithm != "sha256" || len(expected) != 64 {
		return errors.New("MiloHub package has no usable digest")
	}
	if file.Size > limit {
		return fmt.Errorf("MiloHub file is too large (%d MB)", file.Size>>20)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	response, _, err := s.miloHubOpen(ctx, http.MethodGet, archivePath(pkg.Kind, pkg.Namespace, pkg.Name, pkg.Version)+"/files/"+url.PathEscape(file.Name), nil, "")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("MiloHub download failed: HTTP %d", response.StatusCode)
	}
	var sum hash.Hash = sha256.New()
	size, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(response.Body, limit+1))
	if err != nil {
		return fmt.Errorf("MiloHub download failed: %w", err)
	}
	if size != file.Size || size > limit {
		return errors.New("MiloHub download size mismatch")
	}
	if hex.EncodeToString(sum.Sum(nil)) != expected {
		return errors.New("MiloHub download digest mismatch")
	}
	return nil
}

// skillHubSource 记录从 MiloHub 安装或发布到 MiloHub 的技能来源，存放在数据目录，不写进技能目录。
type skillHubSource struct {
	Registry  string `json:"registry"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	Digest    string `json:"digest,omitempty"`
}

var skillSourcesMu sync.Mutex

func (s *Service) skillSourcesPath() string {
	return filepath.Join(s.DataDir, "settings", "skill-sources.json")
}

func (s *Service) skillSources() map[string]skillHubSource {
	sources := map[string]skillHubSource{}
	if data, err := os.ReadFile(s.skillSourcesPath()); err == nil {
		_ = json.Unmarshal(data, &sources)
	}
	return sources
}

// setSkillSource 更新一个技能的来源；source 为 nil 时删除记录。
func (s *Service) setSkillSource(id string, source *skillHubSource) {
	skillSourcesMu.Lock()
	defer skillSourcesMu.Unlock()
	sources := s.skillSources()
	if _, ok := sources[id]; !ok && source == nil {
		return
	}
	if source == nil {
		delete(sources, id)
	} else {
		sources[id] = *source
	}
	data, err := json.MarshalIndent(sources, "", "  ")
	if err != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(s.skillSourcesPath()), 0o700) == nil {
		_ = os.WriteFile(s.skillSourcesPath(), data, 0o600)
	}
}

func (s *Service) listMiloHubSkills(w http.ResponseWriter, r *http.Request) {
	packages, registry, ok := s.fetchMiloHubArchives(w, r, "skills", r.URL.Query().Get("q"))
	if !ok {
		return
	}
	installed := map[string]bool{}
	for _, root := range skillDirectories() {
		entries, _ := os.ReadDir(root.Dir)
		for _, entry := range entries {
			installed[entry.Name()] = true
		}
	}
	sources := s.skillSources()
	for i, pkg := range packages {
		if pkg.Skill == nil {
			continue
		}
		packages[i].Installed = installed[pkg.Skill.ID]
		if source, ok := sources[pkg.Skill.ID]; ok && packages[i].Installed && source.Registry == registry && source.Namespace == pkg.Namespace && source.Name == pkg.Name {
			packages[i].InstalledVersion = source.Version
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": packages})
}

func (s *Service) getMiloHubSkill(w http.ResponseWriter, r *http.Request) {
	if pkg, _, ok := s.fetchMiloHubArchive(w, r, "skills", r.PathValue("namespace"), r.PathValue("name"), r.PathValue("version")); ok {
		writeJSON(w, http.StatusOK, map[string]any{"package": pkg})
	}
}

func (s *Service) installMiloHubSkill(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	var input struct {
		Namespace string `json:"namespace"`
		Name      string `json:"name"`
		Version   string `json:"version"`
		Target    string `json:"target"`
		Overwrite bool   `json:"overwrite,omitempty"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !validSkillTarget(input.Target) {
		writeError(w, http.StatusBadRequest, errors.New(text(zh, "请选择安装位置。", "Choose where to install the skill.")))
		return
	}
	pkg, registry, ok := s.fetchMiloHubArchive(w, r, "skills", input.Namespace, input.Name, input.Version)
	if !ok {
		return
	}
	file, ok := pkg.file("skill.zip")
	if !ok {
		writeError(w, http.StatusBadGateway, errors.New("MiloHub skill package has no skill.zip"))
		return
	}
	var archive bytes.Buffer
	if err := s.downloadMiloHubFile(r.Context(), pkg, file, skillImportLimit, &archive); err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	stem := pkg.Name
	if pkg.Skill != nil && pkg.Skill.ID != "" {
		stem = pkg.Skill.ID
	}
	id, files, err := unpackSkill(archive.Bytes(), stem+".zip", zh)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	skill, err := s.installSkillFiles(input.Target, id, files, input.Overwrite, zh)
	if writeSkillInstallError(w, err, id, zh) {
		return
	}
	s.setSkillSource(id, &skillHubSource{Registry: registry, Namespace: pkg.Namespace, Name: pkg.Name, Version: pkg.Version, Digest: file.Digest})
	writeJSON(w, http.StatusOK, map[string]any{"skill": skill})
}

func (s *Service) publishMiloHubSkill(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	var input struct {
		ID      string `json:"id"`
		Source  string `json:"source,omitempty"`
		Version string `json:"version"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	skill, ok := findSkill(input.ID, input.Source)
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("skill not installed"))
		return
	}
	archive, err := skillArchive(filepath.Dir(skill.Path), skill.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("unable to package skill"))
		return
	}
	if len(archive) > skillImportLimit {
		writeError(w, http.StatusRequestEntityTooLarge, errors.New(text(zh, "技能打包后超过 50 MB，无法发布。", "The packaged skill exceeds 50 MB and cannot be published.")))
		return
	}
	base, _, err := s.miloHubTarget()
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	// 曾从同一注册表安装或发布过时沿用原包名，否则发布到 local 命名空间。
	namespace, name := "local", skillPackageName(skill.ID)
	if source, ok := s.skillSources()[skill.ID]; ok && source.Registry == base.String() {
		namespace, name = source.Namespace, source.Name
	}
	query := url.Values{"namespace": {namespace}, "name": {name}, "version": {strings.TrimSpace(input.Version)}, "visibility": {"public"}}
	data, status, registry, err := s.miloHubCall(r.Context(), http.MethodPost, "/api/v1/skills?"+query.Encode(), bytes.NewReader(archive), "application/zip", 5*time.Minute)
	if err == nil && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed) && !json.Valid(data) {
		err = errMiloHubOutdated
	}
	if err != nil || status < 200 || status >= 300 {
		relayMiloHub(w, data, status, err)
		return
	}
	var envelope struct {
		Package miloHubArchive `json:"package"`
	}
	if json.Unmarshal(data, &envelope) != nil {
		writeError(w, http.StatusBadGateway, errors.New("invalid MiloHub publish response"))
		return
	}
	pkg := envelope.Package
	file, _ := pkg.file("skill.zip")
	s.setSkillSource(skill.ID, &skillHubSource{Registry: registry, Namespace: pkg.Namespace, Name: pkg.Name, Version: pkg.Version, Digest: file.Digest})
	writeJSON(w, http.StatusCreated, map[string]any{"package": pkg})
}

// skillPackageName 把技能目录名转成 MiloHub 包名（小写，最长 63 个字符）。
func skillPackageName(id string) string {
	name := strings.ToLower(id)
	if len(name) > 63 {
		name = name[:63]
	}
	if name = strings.TrimRight(name, "-._"); name == "" {
		return "skill"
	}
	return name
}
