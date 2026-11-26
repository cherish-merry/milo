package skillsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	"sync"
	"time"
)

// 每个用户在服务端的上限。
const (
	maxUserSize  = 512 << 20
	maxUserFiles = 50000
	maxManifest  = 32 << 20
)

// ErrInvalid 表示清单不合法，服务端拒绝收下。
var ErrInvalid = errors.New("invalid sync manifest")

var userName = regexp.MustCompile(`[^A-Za-z0-9._@-]`)

// SafeUser 把用户名变成可以当目录名的形式。
func SafeUser(name string) string {
	safe := userName.ReplaceAllString(name, "_")
	if safe == "" || safe == "." || safe == ".." {
		return "anonymous"
	}
	return safe
}

// Store 按用户保存同步来的清单和文件内容：<Dir>/<用户>/state.json 和 blobs/。
// 调度服务用它接收客户端的技能、保存用户的记忆；推理服务器用它接收调度服务下发的内容并展开到 Agent 的目录。
type Store struct {
	Dir string
	Now func() time.Time
	// Inspect 检查新收到或变了的技能，返回不收下的原因（调度服务用 InspectBundle）；为空时不检查。
	Inspect func(b Bundle, read func(sha string) ([]byte, error)) string
	// Review 为 true 时，通过规则检查的新内容先标为审核中，审核通过后才下发（见 Reviewer）。
	Review bool
	// OnCommit 在用户的清单变化后调用，比如安排审核。
	OnCommit func(user string)

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (s *Store) lock(user string) func() {
	s.mu.Lock()
	if s.locks == nil {
		s.locks = map[string]*sync.Mutex{}
	}
	l, ok := s.locks[user]
	if !ok {
		l = &sync.Mutex{}
		s.locks[user] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) userDir(user string) string { return filepath.Join(s.Dir, SafeUser(user)) }

func (s *Store) blobPath(user, sha string) string {
	return filepath.Join(s.userDir(user), "blobs", sha[:2], sha)
}

// State 返回用户当前的清单；从没同步过时 Digest 为空。
func (s *Store) State(user string) (State, error) {
	unlock := s.lock(user)
	defer unlock()
	return s.state(user)
}

func (s *Store) state(user string) (State, error) {
	data, err := os.ReadFile(filepath.Join(s.userDir(user), "state.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return State{Bundles: []Synced{}}, nil
	}
	if err != nil {
		return State{}, err
	}
	var state State
	if err = json.Unmarshal(data, &state); err != nil {
		return State{}, err
	}
	return state, nil
}

// Missing 返回 shas 中服务端还没有的内容。
func (s *Store) Missing(user string, shas []string) ([]string, error) {
	missing := []string{}
	for _, sha := range shas {
		if !sha256Hex.MatchString(sha) {
			return nil, fmt.Errorf("%w: bad sha256 %q", ErrInvalid, sha)
		}
		if _, err := os.Stat(s.blobPath(user, sha)); err != nil {
			missing = append(missing, sha)
		}
	}
	return missing, nil
}

// PutBlob 保存一份内容；实际摘要和 sha 不符时拒绝。
func (s *Store) PutBlob(user, sha string, r io.Reader) error {
	if !sha256Hex.MatchString(sha) {
		return fmt.Errorf("%w: bad sha256 %q", ErrInvalid, sha)
	}
	target := s.blobPath(user, sha)
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".upload-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(r, maxFileSize+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n > maxFileSize {
		return fmt.Errorf("%w: file larger than %d MiB", ErrInvalid, maxFileSize>>20)
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		return fmt.Errorf("%w: content does not match sha256", ErrInvalid)
	}
	return os.Rename(tmp.Name(), target)
}

// OpenBlob 打开一份已保存的内容。
func (s *Store) OpenBlob(user, sha string) (*os.File, error) {
	if !sha256Hex.MatchString(sha) {
		return nil, fmt.Errorf("%w: bad sha256 %q", ErrInvalid, sha)
	}
	return os.Open(s.blobPath(user, sha))
}

// Commit 用 bundles 替换用户的整份清单。引用的内容必须都已上传；不再引用的内容随后删除。
// 内容没变的技能保留原来的同步时间。
func (s *Store) Commit(user string, bundles []Bundle) (State, error) {
	if err := validate(bundles); err != nil {
		return State{}, err
	}
	unlock := s.lock(user)
	defer unlock()
	return s.commit(user, bundles)
}

// commit 是已校验、已持有用户锁时的 Commit。
func (s *Store) commit(user string, bundles []Bundle) (State, error) {
	used := map[string]bool{}
	for _, b := range bundles {
		for _, f := range b.Files {
			if !used[f.SHA256] {
				if _, err := os.Stat(s.blobPath(user, f.SHA256)); err != nil {
					return State{}, fmt.Errorf("%w: content %s of %s was not uploaded", ErrInvalid, f.SHA256[:12], f.Path)
				}
			}
			used[f.SHA256] = true
		}
	}
	previous, err := s.state(user)
	if err != nil {
		return State{}, err
	}
	before := map[string]Synced{}
	for _, b := range previous.Bundles {
		before[b.Key()] = b
	}
	now := s.now().UTC()
	next := State{Digest: ManifestDigest(bundles), UpdatedAt: previous.UpdatedAt, Bundles: make([]Synced, 0, len(bundles))}
	if next.Digest == previous.Digest {
		return previous, nil
	}
	read := func(sha string) ([]byte, error) { return os.ReadFile(s.blobPath(user, sha)) }
	for _, b := range bundles {
		synced := Synced{Bundle: b, Digest: b.Digest(), SyncedAt: now}
		if old, ok := before[b.Key()]; ok && old.Digest == synced.Digest {
			// 内容没变：沿用原来的同步时间和检查结果，不重新审核。
			synced.SyncedAt, synced.Review = old.SyncedAt, old.Review
		} else if s.Inspect != nil && b.Kind == KindSkill {
			synced.Review = s.inspect(b, read, now)
		}
		next.Bundles = append(next.Bundles, synced)
	}
	next.UpdatedAt = now
	data, err := json.Marshal(next)
	if err != nil {
		return State{}, err
	}
	dir := s.userDir(user)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return State{}, err
	}
	if err = writeAtomic(filepath.Join(dir, "state.json"), data, 0o600); err != nil {
		return State{}, err
	}
	s.collectGarbage(user, used)
	if s.OnCommit != nil {
		s.OnCommit(user)
	}
	return next, nil
}

// inspect 对一个技能做规则检查：不通过时有风险；通过时开启了模型审核就等待审核，否则直接通过。
func (s *Store) inspect(b Bundle, read func(sha string) ([]byte, error), now time.Time) *Review {
	if reason := s.Inspect(b, read); reason != "" {
		return &Review{Status: ReviewRejected, Reason: reason, At: now}
	}
	if s.Review {
		return &Review{Status: ReviewPending}
	}
	return &Review{Status: ReviewPassed, At: now}
}

// Recheck 检查还没有检查结果的技能（开启检查之前同步的），返回是否有改动。
func (s *Store) Recheck(user string) (bool, error) {
	if s.Inspect == nil {
		return false, nil
	}
	unlock := s.lock(user)
	defer unlock()
	state, err := s.state(user)
	if err != nil {
		return false, err
	}
	read := func(sha string) ([]byte, error) { return os.ReadFile(s.blobPath(user, sha)) }
	changed := false
	for i := range state.Bundles {
		if b := &state.Bundles[i]; b.Review == nil && b.Kind == KindSkill {
			b.Review, changed = s.inspect(b.Bundle, read, s.now().UTC()), true
		}
	}
	if !changed {
		return false, nil
	}
	data, err := json.Marshal(state)
	if err != nil {
		return false, err
	}
	return true, writeAtomic(filepath.Join(s.userDir(user), "state.json"), data, 0o600)
}

// Published 返回能下发到推理服务器的清单：没有检查的、检查通过的内容；审核中和有风险的不在其中。
// 从没同步过时 Digest 为空。
func (s *Store) Published(user string) (State, error) {
	state, err := s.State(user)
	if err != nil || state.Digest == "" {
		return state, err
	}
	published := State{UpdatedAt: state.UpdatedAt, Bundles: []Synced{}}
	for _, b := range state.Bundles {
		if b.published() {
			b.Review = nil
			published.Bundles = append(published.Bundles, b)
		}
	}
	published.Digest = ManifestDigest(Bundles(published))
	return published, nil
}

// Pending 返回用户等待审核的内容。
func (s *Store) Pending(user string) ([]Synced, error) {
	state, err := s.State(user)
	if err != nil {
		return nil, err
	}
	var pending []Synced
	for _, b := range state.Bundles {
		if b.Review != nil && b.Review.Status == ReviewPending {
			pending = append(pending, b)
		}
	}
	return pending, nil
}

// SetReview 记下一份内容的审核结果；内容在审核期间又变了时不记（新内容会重新审核），返回 false。
func (s *Store) SetReview(user, key, digest string, review Review) (bool, error) {
	unlock := s.lock(user)
	defer unlock()
	state, err := s.state(user)
	if err != nil {
		return false, err
	}
	for i := range state.Bundles {
		if state.Bundles[i].Key() != key || state.Bundles[i].Digest != digest {
			continue
		}
		state.Bundles[i].Review = &review
		data, err := json.Marshal(state)
		if err != nil {
			return false, err
		}
		return true, writeAtomic(filepath.Join(s.userDir(user), "state.json"), data, 0o600)
	}
	return false, nil
}

// Users 返回有清单的用户（目录名）。
func (s *Store) Users() []string {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	var users []string
	for _, entry := range entries {
		if _, err := os.Stat(filepath.Join(s.Dir, entry.Name(), "state.json")); entry.IsDir() && err == nil {
			users = append(users, entry.Name())
		}
	}
	return users
}

// collectGarbage 删除清单不再引用的内容；失败不影响同步，下次再删。
func (s *Store) collectGarbage(user string, used map[string]bool) {
	root := filepath.Join(s.userDir(user), "blobs")
	_ = filepath.WalkDir(root, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if name := entry.Name(); sha256Hex.MatchString(name) && !used[name] {
			_ = os.Remove(p)
		}
		return nil
	})
}

// validate 检查来自对端的清单：路径不能越出技能目录，同一份内容只出现一次，总量有上限。
func validate(bundles []Bundle) error {
	keys := map[string]bool{}
	var total int64
	files, skills := 0, 0
	for _, b := range bundles {
		switch {
		case b.Kind == KindSkill && (b.Source == SourceUser && b.Workspace == "" || b.Source == SourceProject && b.Workspace != ""):
			if !skillDirName.MatchString(b.Dir) {
				return fmt.Errorf("%w: bad skill directory %q", ErrInvalid, b.Dir)
			}
		case b.Kind == KindMemory && b.Workspace == "" && b.Dir == memoryDir:
		default:
			return fmt.Errorf("%w: bad bundle %s", ErrInvalid, b.Key())
		}
		if len(b.Workspace) > 4096 || len(b.LocalDir) > 4096 || len(b.Name) > 256 || len(b.Description) > 4096 {
			return fmt.Errorf("%w: bundle %s has oversized fields", ErrInvalid, b.Dir)
		}
		if keys[b.Key()] {
			return fmt.Errorf("%w: duplicated bundle %s", ErrInvalid, b.Dir)
		}
		keys[b.Key()] = true
		var size int64
		paths := map[string]bool{}
		for _, f := range b.Files {
			// 清理后不变、不是绝对路径、不以 .. 开头，才一定落在技能目录内。
			clean := path.Clean(f.Path)
			if f.Path == "" || clean != f.Path || path.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") ||
				strings.ContainsAny(clean, "\\\x00") || len(clean) > 1024 || !sha256Hex.MatchString(f.SHA256) || f.Size < 0 || f.Size > maxFileSize {
				return fmt.Errorf("%w: bad file %q in %s", ErrInvalid, f.Path, b.Dir)
			}
			if paths[clean] {
				return fmt.Errorf("%w: duplicated file %q in %s", ErrInvalid, f.Path, b.Dir)
			}
			paths[clean] = true
			total += f.Size
			size += f.Size
			files++
		}
		if b.Kind == KindSkill {
			// 技能配额：单个技能不超过 MaxSkillSize，每个账号不超过 MaxSkillsPerUser 个（客户端扫描时已按同样的数字挡下）。
			if size > MaxSkillSize {
				return fmt.Errorf("%w: skill %s is %d bytes, over the %d MB limit", ErrInvalid, b.Dir, size, MaxSkillSize>>20)
			}
			if skills++; skills > MaxSkillsPerUser {
				return fmt.Errorf("%w: more than %d skills", ErrInvalid, MaxSkillsPerUser)
			}
		}
	}
	if total > maxUserSize || files > maxUserFiles {
		return fmt.Errorf("%w: more than %d MiB or %d files in total", ErrInvalid, maxUserSize>>20, maxUserFiles)
	}
	return nil
}

func writeAtomic(target string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(target), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Chmod(perm)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), target)
}

// 同步接口的路径前缀：技能和记忆各用一组。
const (
	SkillsPrefix = "/api/sync"
	MemoryPrefix = "/api/memory"
)

// Register 在 mux 上挂 prefix 下的同步接口；user 负责鉴权并返回请求所属的用户，拒绝时自己写好响应。
//
//	GET  <prefix>/state           当前清单
//	POST <prefix>/plan            {"blobs":[sha…]} → {"missing":[sha…]}
//	PUT  <prefix>/blobs/{sha}     上传一份内容
//	GET  <prefix>/blobs/{sha}     读取一份内容（调度服务收回记忆时用）
//	POST <prefix>/commit          {"bundles":[…]} → 新清单
func (s *Store) Register(mux *http.ServeMux, prefix string, user func(http.ResponseWriter, *http.Request) (string, bool)) {
	handle := func(pattern string, next func(http.ResponseWriter, *http.Request, string) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			name, ok := user(w, r)
			if !ok {
				return
			}
			if err := next(w, r, name); err != nil {
				status := http.StatusInternalServerError
				if errors.Is(err, ErrInvalid) {
					status = http.StatusBadRequest
				}
				writeJSON(w, status, map[string]string{"error": err.Error()})
			}
		})
	}
	handle("GET "+prefix+pathState, func(w http.ResponseWriter, _ *http.Request, user string) error {
		state, err := s.State(user)
		if err == nil {
			writeJSON(w, http.StatusOK, state)
		}
		return err
	})
	handle("POST "+prefix+pathPlan, func(w http.ResponseWriter, r *http.Request, user string) error {
		var plan struct {
			Blobs []string `json:"blobs"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxManifest)).Decode(&plan); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		missing, err := s.Missing(user, plan.Blobs)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"missing": missing})
		}
		return err
	})
	handle("GET "+prefix+pathBlobs+"{sha}", func(w http.ResponseWriter, r *http.Request, user string) error {
		file, err := s.OpenBlob(user, r.PathValue("sha"))
		if errors.Is(err, fs.ErrNotExist) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "content not found"})
			return nil
		}
		if err != nil {
			return err
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		_, err = io.Copy(w, file)
		return err
	})
	handle("PUT "+prefix+pathBlobs+"{sha}", func(w http.ResponseWriter, r *http.Request, user string) error {
		if err := s.PutBlob(user, r.PathValue("sha"), r.Body); err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	})
	handle("POST "+prefix+pathCommit, func(w http.ResponseWriter, r *http.Request, user string) error {
		var commit struct {
			Bundles []Bundle `json:"bundles"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxManifest)).Decode(&commit); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		state, err := s.Commit(user, commit.Bundles)
		if err == nil {
			writeJSON(w, http.StatusOK, state)
		}
		return err
	})
}

const (
	pathState  = "/state"
	pathPlan   = "/plan"
	pathBlobs  = "/blobs/"
	pathCommit = "/commit"
)

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
