package registry

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/flow"
)

var componentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// legacyVersionPattern 只用于读取旧版本已写入的包；新发布必须满足 releaseVersionPattern。
var legacyVersionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?$`)

// releaseVersionPattern 是仅含小写字母的 SemVer 2.0（不含构建元数据），避免大小写不敏感的文件系统上 1.0.0-RC 与 1.0.0-rc 互相覆盖。
var releaseVersionPattern = regexp.MustCompile(`^(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-(?:0|[1-9][0-9]*|[0-9]*[a-z-][0-9a-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[a-z-][0-9a-z-]*))*)?$`)

var (
	ErrExists   = errors.New("package version already exists")
	ErrNotFound = errors.New("package not found")
)

// InvalidError 标记调用方输入错误，消息可以返回给客户端；其他错误只记录在服务端日志。
type InvalidError struct{ Err error }

func (e InvalidError) Error() string { return e.Err.Error() }
func (e InvalidError) Unwrap() error { return e.Err }
func invalid(message string) error   { return InvalidError{errors.New(message)} }

type Package struct {
	Namespace  string        `json:"namespace"`
	Name       string        `json:"name"`
	Version    string        `json:"version"`
	Visibility string        `json:"visibility"`
	Digest     string        `json:"digest"`
	Published  time.Time     `json:"published_at"`
	Downloads  int64         `json:"downloads"`
	Spec       flow.FlowSpec `json:"flow"`
}

type Summary struct {
	Namespace  string    `json:"namespace"`
	Name       string    `json:"name"`
	Version    string    `json:"version"`
	Visibility string    `json:"visibility"`
	Digest     string    `json:"digest"`
	Published  time.Time `json:"published_at"`
	Downloads  int64     `json:"downloads"`
	Title      string    `json:"title"`
	Summary    string    `json:"summary"`
	// Nodes 是环节数；早期模板按转成环节后的数量统计。
	Nodes int `json:"nodes"`
}

type Store struct {
	root string
	mu   sync.Mutex
	now  func() time.Time
}

func New(root string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(root, "packages"), 0700); err != nil {
		return nil, err
	}
	return &Store{root: root, now: time.Now}, nil
}

func validComponent(value string) bool { return componentPattern.MatchString(value) }

func (s *Store) packagePath(namespace, name, version string) (string, bool) {
	if !validComponent(namespace) || !validComponent(name) || !legacyVersionPattern.MatchString(version) {
		return "", false
	}
	return filepath.Join(s.root, "packages", namespace, name, version+".json"), true
}

func digestSpec(spec flow.FlowSpec) (string, []byte, error) {
	body, err := flow.MarshalPackageJSON(spec)
	if err != nil {
		return "", nil, err
	}
	hash := sha256.Sum256(body)
	return "sha256:" + hex.EncodeToString(hash[:]), body, nil
}

func digestMatches(spec flow.FlowSpec, expected string) bool {
	for _, marshal := range []func(flow.FlowSpec) ([]byte, error){flow.MarshalPackageJSON} {
		body, err := marshal(spec)
		if err != nil {
			continue
		}
		hash := sha256.Sum256(body)
		if "sha256:"+hex.EncodeToString(hash[:]) == expected {
			return true
		}
	}
	return false
}

// decodePackage 只接受完整且摘要一致的包文件；半写入或损坏的文件视为不存在。
func decodePackage(body []byte) (Package, bool) {
	var pkg Package
	if json.Unmarshal(body, &pkg) != nil || !digestMatches(pkg.Spec, pkg.Digest) {
		return Package{}, false
	}
	return pkg, true
}

func (s *Store) Publish(namespace, name, version, visibility string, spec flow.FlowSpec) (Package, error) {
	if !validComponent(namespace) || !validComponent(name) {
		return Package{}, invalid("namespace and name must be 1-63 lowercase letters, digits, '.', '_' or '-'")
	}
	if len(version) > 64 || !releaseVersionPattern.MatchString(version) {
		return Package{}, invalid("version must be a lowercase semantic version such as 1.2.0 or 1.2.0-rc.1")
	}
	path, _ := s.packagePath(namespace, name, version)
	if visibility == "" {
		visibility = "public"
	}
	if visibility != "public" && visibility != "private" && visibility != "organization" {
		return Package{}, invalid("invalid visibility")
	}
	if err := spec.Validate(); err != nil {
		return Package{}, InvalidError{fmt.Errorf("invalid flow: %w", err)}
	}
	if strings.TrimSpace(spec.Readme) == "" {
		return Package{}, invalid("flow README is required")
	}
	digest, _, err := digestSpec(spec)
	if err != nil {
		return Package{}, InvalidError{err}
	}
	pkg := Package{Namespace: namespace, Name: name, Version: version, Visibility: visibility, Digest: digest, Published: s.now().UTC(), Spec: spec}
	body, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		return Package{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := filepath.Dir(path)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return Package{}, err
	}
	// 先在同目录写完并落盘临时文件，再用硬链接发布：最终文件要么完整存在，要么不存在，且已有版本不会被覆盖。
	file, err := os.CreateTemp(dir, "."+version+".*.tmp")
	if err != nil {
		return Package{}, err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(body); err == nil {
		if err = file.Chmod(0444); err == nil {
			err = file.Sync()
		}
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Package{}, err
	}
	if err = os.Link(file.Name(), path); errors.Is(err, os.ErrExist) {
		existing, readErr := os.ReadFile(path)
		if readErr != nil {
			return Package{}, readErr
		}
		if _, ok := decodePackage(existing); ok {
			return Package{}, ErrExists
		}
		// 旧版非原子写入可能在崩溃后留下半写入文件；它从未可读，用完整内容替换。
		log.Printf("milohub: replacing unreadable package file %s", path)
		err = os.Rename(file.Name(), path)
	}
	if err != nil {
		return Package{}, err
	}
	if d, dirErr := os.Open(dir); dirErr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return pkg, nil
}

// Get 返回指定版本；不存在、损坏或身份与路径不符（例如大小写不敏感的文件系统）都视为未找到。
func (s *Store) Get(namespace, name, version string) (Package, error) {
	path, ok := s.packagePath(namespace, name, version)
	if !ok {
		return Package{}, ErrNotFound
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Package{}, ErrNotFound
	}
	if err != nil {
		return Package{}, err
	}
	pkg, ok := decodePackage(body)
	if !ok {
		log.Printf("milohub: skipping unreadable package file %s", path)
		return Package{}, ErrNotFound
	}
	if pkg.Namespace != namespace || pkg.Name != name || pkg.Version != version {
		return Package{}, ErrNotFound
	}
	return pkg, nil
}

func summary(pkg Package) Summary {
	return Summary{Namespace: pkg.Namespace, Name: pkg.Name, Version: pkg.Version, Visibility: pkg.Visibility, Digest: pkg.Digest, Published: pkg.Published, Downloads: pkg.Downloads, Title: pkg.Spec.Name, Summary: pkg.Spec.Summary, Nodes: len(pkg.Spec.Normalized().Steps)}
}

// publicVersions 读取一个包的全部公开版本，按语义化版本从高到低排序；无法读取的文件会被跳过并记录。
func (s *Store) publicVersions(namespace, name string) ([]Summary, error) {
	dir := filepath.Join(s.root, "packages", namespace, name)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	items := []Summary{}
	for _, entry := range entries {
		version, isJSON := strings.CutSuffix(entry.Name(), ".json")
		if entry.IsDir() || !isJSON || !legacyVersionPattern.MatchString(version) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		body, err := os.ReadFile(path)
		if err != nil {
			log.Printf("milohub: skipping unreadable package file %s: %v", path, err)
			continue
		}
		pkg, ok := decodePackage(body)
		if !ok {
			log.Printf("milohub: skipping unreadable package file %s", path)
			continue
		}
		if pkg.Namespace != namespace || pkg.Name != name || pkg.Version != version || pkg.Visibility != "public" {
			continue
		}
		items = append(items, summary(pkg))
	}
	sort.SliceStable(items, func(i, j int) bool {
		if c := CompareVersions(items[i].Version, items[j].Version); c != 0 {
			return c > 0
		}
		return items[i].Published.After(items[j].Published)
	})
	return items, nil
}

// Versions 列出一个包的公开版本，最新（语义化版本最高）在前。
func (s *Store) Versions(namespace, name string) ([]Summary, error) {
	if !validComponent(namespace) || !validComponent(name) {
		return nil, ErrNotFound
	}
	items, err := s.publicVersions(namespace, name)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(items) == 0 {
		return nil, ErrNotFound
	}
	return items, err
}

// List 返回每个包语义化版本最高的公开版本，按发布时间从新到旧排列。
func (s *Store) List(query string) ([]Summary, error) {
	root := filepath.Join(s.root, "packages")
	namespaces, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	query = strings.ToLower(strings.TrimSpace(query))
	result := []Summary{}
	for _, namespace := range namespaces {
		if !namespace.IsDir() || !validComponent(namespace.Name()) {
			continue
		}
		names, err := os.ReadDir(filepath.Join(root, namespace.Name()))
		if err != nil {
			log.Printf("milohub: skipping namespace %s: %v", namespace.Name(), err)
			continue
		}
		for _, name := range names {
			if !name.IsDir() || !validComponent(name.Name()) {
				continue
			}
			versions, err := s.publicVersions(namespace.Name(), name.Name())
			if err != nil {
				log.Printf("milohub: skipping package %s/%s: %v", namespace.Name(), name.Name(), err)
				continue
			}
			if len(versions) == 0 {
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

// CompareVersions 按 SemVer 2.0 优先级比较 a 与 b：核心版本逐段按数值比较；有预发布标识的版本低于对应正式版；
// 预发布标识逐个比较，纯数字按数值且低于字母数字标识，前缀相同时标识更多者更高。
func CompareVersions(a, b string) int {
	coreA, preA, _ := strings.Cut(a, "-")
	coreB, preB, _ := strings.Cut(b, "-")
	partsA, partsB := strings.Split(coreA, "."), strings.Split(coreB, ".")
	for i := 0; i < len(partsA) && i < len(partsB); i++ {
		if c := compareNumeric(partsA[i], partsB[i]); c != 0 {
			return c
		}
	}
	if c := cmp.Compare(len(partsA), len(partsB)); c != 0 {
		return c
	}
	switch {
	case preA == preB:
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	}
	idsA, idsB := strings.Split(preA, "."), strings.Split(preB, ".")
	for i := 0; i < len(idsA) && i < len(idsB); i++ {
		numericA, numericB := numeric(idsA[i]), numeric(idsB[i])
		c := 0
		switch {
		case numericA && numericB:
			c = compareNumeric(idsA[i], idsB[i])
		case numericA:
			c = -1
		case numericB:
			c = 1
		default:
			c = strings.Compare(idsA[i], idsB[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(idsA), len(idsB))
}

func numeric(value string) bool {
	return value != "" && strings.Trim(value, "0123456789") == ""
}

// compareNumeric 比较任意长度的十进制数字串，不会溢出。
func compareNumeric(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if c := cmp.Compare(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}
