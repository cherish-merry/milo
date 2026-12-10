// Package team 保存角色目录和群：角色是一份职责加一个运行时/模型绑定，有自己的头像；
// 群是一个工作目录、一个群主绑定、若干角色成员和一段群聊（群主的对话模式任务）。
// 两者都是整份 JSON 文件（<数据目录>/roles.json、groups.json），由 Store 串行读改写。
package team

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

// Avatar 是角色的头像：一个字加一个颜色位（c1–c6）；Image 是用户上传的头像图片（data: URL），有图时优先显示图。
type Avatar struct {
	Glyph string `json:"glyph"`
	Color string `json:"color"`
	Image string `json:"image,omitempty"`
}

// MaxAvatarImageBytes 是头像图片 data URL 的上限；界面上传前会裁成 160×160 并压缩，正常只有十几 KB。
const MaxAvatarImageBytes = 256 * 1024

var avatarImagePattern = regexp.MustCompile(`^data:image/(png|jpeg|webp);base64,[A-Za-z0-9+/]+=*$`)

// Binding 是运行时 + 模型 + 推理强度；群主和角色都用它。
type Binding struct {
	Runtime string `json:"runtime"`
	Model   string `json:"model,omitempty"`
	Effort  string `json:"effort,omitempty"`
}

// Role 是可以拉进群里一起干活的助手：职责那一句给群主看，绑定给 Milo 用。没有别的配置。
type Role struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Enabled bool    `json:"enabled"`
	Avatar  Avatar  `json:"avatar"`
	Job     string  `json:"job"`
	Binding Binding `json:"binding"`
	// SkillsMode 为空是带全部技能（以后新装的也带）；"some" 是只带 Skills 里选中的。
	SkillsMode string   `json:"skills_mode,omitempty"`
	Skills     []string `json:"skills,omitempty"`
	// SkillsOff 是旧存法（取消勾选的名单），只读：还没按新样子保存过的角色继续照它生效，保存一次就换成上面两项。
	SkillsOff []string  `json:"skills_off,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Group 是持久的协作单位；ChatTask 是群主的对话模式任务，群聊就在那里。
type Group struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Workspace 是旧版拉群时绑定的工作目录；新建的群不再绑定，群聊和群下任务用 Milo 管理的默认目录。
	Workspace *task.TaskWorkspace `json:"workspace,omitempty"`
	// Folders 是在群里手动添加的目录：群聊、群下任务和成员子任务都能读写（见 task.Store.GroupFolders）。
	Folders []task.TaskWorkspace `json:"folders,omitempty"`
	Owner   Binding              `json:"owner"`
	// OwnerRole 是当群主的那个角色；群主的绑定在拉群时从它复制过来。旧群没有这个字段。
	OwnerRole string    `json:"owner_role,omitempty"`
	Members   []string  `json:"members"`
	ChatTask  string    `json:"chat_task,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

const (
	MaxNameRunes = 40
	MaxJobRunes  = 300
	MaxRoles     = 64
	MaxGroups    = 64
	MaxMembers   = 12
	MaxFolders   = 12
)

var (
	ErrRoleNotFound  = errors.New("角色不存在或已删除")
	ErrGroupNotFound = errors.New("群不存在或已删除")
	colorPattern     = regexp.MustCompile(`^c[1-6]$`)
)

type Store struct {
	Root  string
	Now   func() time.Time
	NewID func() string
	mu    sync.Mutex
}

func NewStore(root string, now func() time.Time, newID func() string) *Store {
	if now == nil {
		now = time.Now
	}
	if newID == nil {
		newID = storage.NewUUID
	}
	return &Store{Root: root, Now: now, NewID: newID}
}

type rolesFile struct {
	Roles []Role `json:"roles"`
}

type groupsFile struct {
	Groups []Group `json:"groups"`
}

func (s *Store) readJSON(name string, value any) error {
	data, err := os.ReadFile(filepath.Join(s.Root, name))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

func (s *Store) writeJSON(name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(s.Root, 0700); err != nil {
		return err
	}
	return storage.SyncWrite(filepath.Join(s.Root, name), data, 0600)
}

// NormalizeRole 整理并校验一个角色：名字必填，头像缺字时取名字第一个字，颜色不合法时按 c1。
// SkillsSome 是 Role.SkillsMode 的取值：只带选中的技能。
const SkillsSome = "some"

func cleanSkillNames(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] || utf8.RuneCountInString(name) > 100 || len(out) >= 300 {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func NormalizeRole(r *Role) error {
	r.Name = strings.TrimSpace(r.Name)
	r.Job = strings.TrimSpace(r.Job)
	r.Avatar.Glyph = strings.TrimSpace(r.Avatar.Glyph)
	r.Binding.Runtime = strings.TrimSpace(r.Binding.Runtime)
	r.Binding.Model = strings.TrimSpace(r.Binding.Model)
	r.Binding.Effort = strings.TrimSpace(r.Binding.Effort)
	if r.Name == "" || utf8.RuneCountInString(r.Name) > MaxNameRunes {
		return errors.New("角色名字必填，不超过 40 个字")
	}
	if utf8.RuneCountInString(r.Job) > MaxJobRunes {
		return errors.New("职责不超过 300 个字")
	}
	if r.Binding.Runtime == "" {
		return errors.New("角色要绑定一个运行时")
	}
	// 技能名单：去空、去重，最多记 300 个名字。选了「只带选中的」就不再留旧的取消名单；带全部时选中的名单也清掉。
	r.Skills, r.SkillsOff = cleanSkillNames(r.Skills), cleanSkillNames(r.SkillsOff)
	if r.SkillsMode == SkillsSome {
		r.SkillsOff = nil
	} else {
		r.SkillsMode, r.Skills = "", nil
	}
	if r.Avatar.Glyph == "" {
		first, _ := utf8.DecodeRuneInString(r.Name)
		r.Avatar.Glyph = string(first)
	}
	if utf8.RuneCountInString(r.Avatar.Glyph) > 2 {
		r.Avatar.Glyph = string([]rune(r.Avatar.Glyph)[:2])
	}
	if !colorPattern.MatchString(r.Avatar.Color) {
		r.Avatar.Color = "c1"
	}
	r.Avatar.Image = strings.TrimSpace(r.Avatar.Image)
	if r.Avatar.Image != "" && (len(r.Avatar.Image) > MaxAvatarImageBytes || !avatarImagePattern.MatchString(r.Avatar.Image)) {
		return errors.New("头像图片要是 PNG、JPEG 或 WebP，不超过 256 KB")
	}
	return nil
}

func (s *Store) ListRoles() ([]Role, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listRoles()
}

func (s *Store) listRoles() ([]Role, error) {
	var file rolesFile
	if err := s.readJSON("roles.json", &file); err != nil {
		return nil, err
	}
	if file.Roles == nil {
		file.Roles = []Role{}
	}
	sort.SliceStable(file.Roles, func(i, j int) bool { return file.Roles[i].CreatedAt.Before(file.Roles[j].CreatedAt) })
	return file.Roles, nil
}

func (s *Store) LoadRole(id string) (*Role, error) {
	roles, err := s.ListRoles()
	if err != nil {
		return nil, err
	}
	for i := range roles {
		if roles[i].ID == id {
			return &roles[i], nil
		}
	}
	return nil, ErrRoleNotFound
}

// SaveRole 新增或整份替换一个角色；ID 为空时分配。
func (s *Store) SaveRole(r *Role) error {
	if err := NormalizeRole(r); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	roles, err := s.listRoles()
	if err != nil {
		return err
	}
	now := s.Now().UTC()
	if r.ID == "" {
		if len(roles) >= MaxRoles {
			return errors.New("角色最多 64 个")
		}
		r.ID = s.NewID()
		r.CreatedAt = now
		roles = append(roles, *r)
	} else {
		found := false
		for i := range roles {
			if roles[i].ID == r.ID {
				r.CreatedAt = roles[i].CreatedAt
				roles[i] = *r
				found = true
			}
		}
		if !found {
			return ErrRoleNotFound
		}
	}
	r.UpdatedAt = now
	for i := range roles {
		if roles[i].ID == r.ID {
			roles[i].UpdatedAt = now
		}
	}
	return s.writeJSON("roles.json", rolesFile{Roles: roles})
}

func (s *Store) DeleteRole(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	roles, err := s.listRoles()
	if err != nil {
		return err
	}
	kept := roles[:0]
	found := false
	for _, r := range roles {
		if r.ID == id {
			found = true
			continue
		}
		kept = append(kept, r)
	}
	if !found {
		return ErrRoleNotFound
	}
	if err = s.writeJSON("roles.json", rolesFile{Roles: kept}); err != nil {
		return err
	}
	// 群里的成员引用一并去掉。
	groups, err := s.listGroups()
	if err != nil {
		return err
	}
	changed := false
	for i := range groups {
		members := groups[i].Members[:0]
		for _, m := range groups[i].Members {
			if m != id {
				members = append(members, m)
			} else {
				changed = true
			}
		}
		groups[i].Members = members
	}
	if changed {
		return s.writeJSON("groups.json", groupsFile{Groups: groups})
	}
	return nil
}

func (s *Store) ListGroups() ([]Group, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listGroups()
}

func (s *Store) listGroups() ([]Group, error) {
	var file groupsFile
	if err := s.readJSON("groups.json", &file); err != nil {
		return nil, err
	}
	if file.Groups == nil {
		file.Groups = []Group{}
	}
	for i := range file.Groups {
		if file.Groups[i].Members == nil {
			file.Groups[i].Members = []string{}
		}
	}
	sort.SliceStable(file.Groups, func(i, j int) bool { return file.Groups[i].UpdatedAt.After(file.Groups[j].UpdatedAt) })
	return file.Groups, nil
}

func (s *Store) LoadGroup(id string) (*Group, error) {
	groups, err := s.ListGroups()
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].ID == id {
			return &groups[i], nil
		}
	}
	return nil, ErrGroupNotFound
}

// NormalizeGroup 整理并校验一个群：名字必填、群主要有运行时、成员去重且都是已有角色。
func (s *Store) NormalizeGroup(g *Group) error {
	g.Name = strings.TrimSpace(g.Name)
	g.Owner.Runtime = strings.TrimSpace(g.Owner.Runtime)
	g.Owner.Model = strings.TrimSpace(g.Owner.Model)
	g.Owner.Effort = strings.TrimSpace(g.Owner.Effort)
	if g.Name == "" || utf8.RuneCountInString(g.Name) > MaxNameRunes {
		return errors.New("群名必填，不超过 40 个字")
	}
	if g.Owner.Runtime == "" {
		return errors.New("群主要有一个运行时")
	}
	roles, err := s.ListRoles()
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, r := range roles {
		known[r.ID] = true
	}
	seen := map[string]bool{}
	members := make([]string, 0, len(g.Members))
	for _, m := range g.Members {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		if !known[m] {
			return errors.New("成员里有不存在的角色")
		}
		seen[m] = true
		members = append(members, m)
	}
	if len(members) > MaxMembers {
		return errors.New("一个群最多 12 个成员")
	}
	g.Members = members
	return nil
}

// SaveGroup 新增或整份替换一个群；ID 为空时分配。调用方先 NormalizeGroup。
func (s *Store) SaveGroup(g *Group) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups, err := s.listGroups()
	if err != nil {
		return err
	}
	now := s.Now().UTC()
	if g.ID == "" {
		if len(groups) >= MaxGroups {
			return errors.New("群最多 64 个")
		}
		g.ID = s.NewID()
		g.CreatedAt = now
		g.UpdatedAt = now
		groups = append(groups, *g)
	} else {
		found := false
		for i := range groups {
			if groups[i].ID == g.ID {
				g.CreatedAt = groups[i].CreatedAt
				g.UpdatedAt = now
				groups[i] = *g
				found = true
			}
		}
		if !found {
			return ErrGroupNotFound
		}
	}
	return s.writeJSON("groups.json", groupsFile{Groups: groups})
}

func (s *Store) DeleteGroup(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups, err := s.listGroups()
	if err != nil {
		return err
	}
	kept := groups[:0]
	found := false
	for _, g := range groups {
		if g.ID == id {
			found = true
			continue
		}
		kept = append(kept, g)
	}
	if !found {
		return ErrGroupNotFound
	}
	return s.writeJSON("groups.json", groupsFile{Groups: kept})
}

// RoleByID 从列表里找角色，供只读场景避免重复读文件。
func RoleByID(roles []Role, id string) *Role {
	for i := range roles {
		if roles[i].ID == id {
			return &roles[i]
		}
	}
	return nil
}
