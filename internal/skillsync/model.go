// Package skillsync 把用户电脑上的技能增量同步到推理服务，并在服务端按用户保存 Agent 的记忆。
//
// 技能：客户端扫描家目录和各工作区下 Claude Code、通用（.agents）、Codex 的技能目录（见 SkillRoots），
// 有变化时只上传服务端没有的文件内容
// （按 SHA-256 去重），再提交新的清单。调度服务按用户保存清单和文件；推理服务器在接到一轮时比对清单摘要，
// 只在变化时补齐，再按用户、按工作区放到 Agent 的工作目录里。
//
// 记忆：只在服务端，按登录用户隔离。调度服务保存每个用户的记忆，一轮开始前下发到推理服务器，
// 结束后把这一轮改动的文件收回来合并，换到哪台推理服务器都是同一份。
package skillsync

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/milo-dev/milo/internal/clientpath"
)

const (
	KindSkill  = "skill"
	KindMemory = "memory"

	SourceUser    = "user"
	SourceProject = "project"

	// memoryDir 是记忆在清单里的 Dir：每个用户只有一份记忆。
	memoryDir = "memory"
)

// File 是同步的一个文件；Path 是相对技能或记忆目录的路径，用 / 分隔。
type File struct {
	Path   string      `json:"path"`
	Size   int64       `json:"size"`
	Mode   fs.FileMode `json:"mode"`
	SHA256 string      `json:"sha256"`
}

// Bundle 是一个技能或一个用户的记忆。Workspace 是用户电脑上的工作区目录（项目级技能才有），
// LocalDir 是技能在用户电脑上的位置：推理服务器据此告诉 Agent 去哪里运行技能脚本。
type Bundle struct {
	Kind        string `json:"kind"`
	Source      string `json:"source,omitempty"`
	Workspace   string `json:"workspace,omitempty"`
	Dir         string `json:"dir"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	LocalDir    string `json:"local_dir"`
	Files       []File `json:"files"`
}

// Key 唯一标识一个技能或记忆，跨扫描保持不变。
func (b Bundle) Key() string { return Key(b.Kind, b.Workspace, b.Dir) }

func Key(kind, workspace, dir string) string { return kind + "|" + workspace + "|" + dir }

// Digest 是内容摘要：说明、位置和每个文件的路径、权限、内容都相同时不变。
func (b Bundle) Digest() string {
	files := append([]File(nil), b.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	h := sha256.New()
	h.Write([]byte(b.Key() + "\x00" + b.Source + "\x00" + b.Name + "\x00" + b.Description + "\x00" + b.LocalDir + "\n"))
	for _, f := range files {
		h.Write([]byte(f.Path + "\x00" + f.SHA256 + "\x00" + (f.Mode.Perm() & 0o111).String() + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ManifestDigest 是整份清单的摘要，客户端、调度服务和推理服务器都用它判断要不要同步。
func ManifestDigest(bundles []Bundle) string {
	digests := make([]string, 0, len(bundles))
	for _, b := range bundles {
		digests = append(digests, b.Digest())
	}
	sort.Strings(digests)
	sum := sha256.Sum256([]byte(strings.Join(digests, "\n")))
	return hex.EncodeToString(sum[:])
}

// Synced 是服务端保存的一份内容；SyncedAt 是这份内容最近一次被服务端收下的时间。
// Review 是服务端的风险检查结果，为空表示不检查（推理服务器上的副本、记忆）。
type Synced struct {
	Bundle
	Digest   string    `json:"digest"`
	SyncedAt time.Time `json:"synced_at"`
	Review   *Review   `json:"review,omitempty"`
}

// 风险检查的状态：审核中的和有风险的技能不下发到推理服务器。
const (
	ReviewPending  = "pending"
	ReviewPassed   = "passed"
	ReviewRejected = "rejected"
)

// Review 是调度服务对一个技能的风险检查结果：先做规则检查，开启模型审核时再由模型审核。
type Review struct {
	Status string  `json:"status"`
	Reason string  `json:"reason,omitempty"`
	Issues []Issue `json:"issues,omitempty"`
	// Model 是做审核的模型，规则检查没有通过时为空。
	Model    string    `json:"model,omitempty"`
	At       time.Time `json:"at,omitempty"`
	Attempts int       `json:"attempts,omitempty"`
}

// Issue 是审核发现的一处风险。
type Issue struct {
	File     string `json:"file,omitempty"`
	Category string `json:"category,omitempty"`
	Detail   string `json:"detail"`
}

// published 判断这份内容能不能下发到推理服务器。
func (s Synced) published() bool { return s.Review == nil || s.Review.Status == ReviewPassed }

// State 是服务端某个用户的整份清单。
type State struct {
	Digest    string    `json:"digest"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	Bundles   []Synced  `json:"bundles"`
}

// Bundles 返回清单里的内容，用于再推给下一级接收方。
func Bundles(s State) []Bundle {
	bundles := make([]Bundle, 0, len(s.Bundles))
	for _, b := range s.Bundles {
		bundles = append(bundles, b.Bundle)
	}
	return bundles
}

// WorkspaceKey 是工作区在推理服务器上的目录名：可读的目录名加路径摘要，同名工作区不会冲突。
func WorkspaceKey(workspace string) string {
	sum := sha256.Sum256([]byte(clientpath.Clean(workspace)))
	name := unsafeChars.ReplaceAllString(clientpath.Base(workspace), "-")
	name = strings.Trim(name, ".-")
	if name == "" {
		name = "ws"
	}
	if len(name) > 40 {
		name = name[:40]
	}
	return name + "-" + hex.EncodeToString(sum[:])[:8]
}

var (
	unsafeChars    = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	skillDirName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	sha256Hex      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	frontMatterEnd = regexp.MustCompile(`(?m)^---\s*$`)
)

// skillMeta 读取 SKILL.md 前言里的 name 和 description。
func skillMeta(path string) (name, description string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", ""
	}
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	if !strings.HasPrefix(text, "---") {
		return "", ""
	}
	rest := text[3:]
	end := frontMatterEnd.FindStringIndex(rest)
	if end == nil {
		return "", ""
	}
	var meta struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
	}
	if yaml.Unmarshal([]byte(rest[:end[0]]), &meta) != nil {
		return "", ""
	}
	return strings.TrimSpace(meta.Name), strings.Join(strings.Fields(meta.Description), " ")
}
