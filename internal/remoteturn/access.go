package remoteturn

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/milo-dev/milo/internal/runner"
)

// accessGuard 决定 Milo Cloud 任务对本机允许目录（工作目录、任务文件目录、技能目录）之外的访问，按任务的权限模式：
//
//   - 完全访问（full）：都放行。
//   - 帮我批准（auto）：只有敏感位置（密钥、凭据、Milo 自己的数据）弹权限卡片，其余直接放行。
//     写入和命令在推理服务器上已经过运行器的风险审查，这里不再重复问。
//   - 请求批准（ask）：读取也弹卡片；写入和命令运行器已经问过用户，同样不再重复问。
//
// 用户在这一轮批准或拒绝过的路径记下来，同一位置（及其下的文件）不重复弹卡片。
type accessGuard struct {
	// zh 为真时卡片上的理由用中文，跟随界面语言。
	zh      bool
	mode    string
	session string
	approve runner.ProviderPermissionHandler
	// private 是额外的敏感目录（Milo 数据目录：里面有 Milo Cloud 令牌等凭据）。
	private []string
	home    string

	mu      sync.Mutex
	asking  sync.Mutex
	granted []string
	denied  []string
}

func newAccessGuard(locale, mode, session string, approve runner.ProviderPermissionHandler, private ...string) *accessGuard {
	home, _ := os.UserHomeDir()
	g := &accessGuard{zh: locale != "en", mode: mode, session: session, approve: approve, home: home}
	for _, dir := range private {
		if dir != "" && filepath.IsAbs(dir) {
			g.private = append(g.private, filepath.Clean(dir))
		}
	}
	return g
}

// check 实现 executor.OutsideAccess。
func (g *accessGuard) check(ctx context.Context, path string, write bool) error {
	if g.mode == "full" {
		return nil
	}
	reason := g.sensitive(path)
	if reason == "" && (write || g.mode != "ask") {
		return nil
	}
	if reason == "" {
		reason = g.text("在任务工作目录之外", "Outside the task folder")
	}
	if g.decided(path, &g.granted) {
		return nil
	}
	if g.decided(path, &g.denied) {
		return g.deniedError(path)
	}
	// 同一时间只弹一张卡片：Grep、Glob 常常连着访问同一目录，等前一张答完再看是否已经批过。
	g.asking.Lock()
	defer g.asking.Unlock()
	if g.decided(path, &g.granted) {
		return nil
	}
	if g.decided(path, &g.denied) {
		return g.deniedError(path)
	}
	if g.approve == nil {
		return g.deniedError(path)
	}
	tool := "Read"
	if write {
		tool = "Write"
	}
	input, _ := json.Marshal(map[string]string{"file_path": path})
	decision, err := g.approve(ctx, runner.ProviderPermissionRequest{RequestID: "access-" + randomID(), SessionID: g.session, Tool: tool, Input: input, Reason: reason})
	if err != nil {
		return err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if decision != runner.PermissionAllowOnce {
		g.denied = append(g.denied, path)
		return g.deniedError(path)
	}
	g.granted = append(g.granted, path)
	return nil
}

func (g *accessGuard) deniedError(path string) error {
	return errors.New(g.text("用户没有批准访问 "+path+"，不要再尝试读取这个位置", "The user did not approve access to "+path+"; do not try to read this location again"))
}

func (g *accessGuard) text(chinese, english string) string {
	if g.zh {
		return chinese
	}
	return english
}

// decided 判断 path 是否落在已记下的某个路径上或其下。
func (g *accessGuard) decided(path string, list *[]string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, done := range *list {
		if within(path, done) {
			return true
		}
	}
	return false
}

// sensitive 返回路径为什么算敏感（给卡片看的理由），不敏感返回空字符串。按路径文本和解析符号链接后的真实位置各看一次。
func (g *accessGuard) sensitive(path string) string {
	candidates := []string{filepath.Clean(path)}
	if real, err := filepath.EvalSymlinks(path); err == nil && real != candidates[0] {
		candidates = append(candidates, real)
	}
	for _, candidate := range candidates {
		if reason := g.sensitiveOne(candidate); reason != "" {
			return reason
		}
	}
	return ""
}

// sensitiveDirs 是用户目录下存放密钥、登录凭据的位置（相对用户目录，用 / 书写）。
var sensitiveDirs = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".config/gcloud", ".config/gh", ".password-store",
	".claude", ".codex", ".grok", ".lark-cli",
	"Library/Keychains", "Library/Cookies", "Library/Application Support/Google/Chrome", "Library/Application Support/Firefox",
	"AppData/Roaming/Microsoft/Credentials", "AppData/Roaming/Microsoft/Protect", "AppData/Local/Google/Chrome/User Data",
}

// sensitiveFiles 是用户目录下的凭据文件。
var sensitiveFiles = []string{".netrc", ".npmrc", ".pypirc", ".git-credentials", ".bash_history", ".zsh_history"}

// sensitiveNames 是任何位置都按凭据对待的文件名（小写比较）；.env 系列另外判断。
var sensitiveNames = []string{"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "credentials", "credentials.json", "secrets.json", "token.json"}

var sensitiveExts = []string{".pem", ".key", ".p12", ".pfx", ".keystore", ".jks", ".kdbx"}

func (g *accessGuard) sensitiveOne(path string) string {
	for _, dir := range g.private {
		if within(path, dir) || within(dir, path) {
			return g.text("Milo 的数据目录，里面有登录凭据", "Milo's data folder, which holds sign-in credentials")
		}
	}
	if g.home != "" {
		// 用户目录本身或它的上级：Grep、Glob 会一路扫进密钥和凭据。
		if within(g.home, path) {
			return g.text("整个用户目录，会扫到密钥和登录凭据", "Your whole home folder, which includes keys and credentials")
		}
		for _, dir := range sensitiveDirs {
			full := filepath.Join(g.home, filepath.FromSlash(dir))
			// 在这些位置里，或是它们的上级目录（比如整个 ~/Library）。
			if within(path, full) || within(full, path) {
				return g.text("存放密钥或登录凭据的位置", "A location that stores keys or sign-in credentials")
			}
		}
		for _, file := range sensitiveFiles {
			if path == filepath.Join(g.home, file) {
				return g.text("登录凭据文件", "A credentials file")
			}
		}
	}
	if strings.HasPrefix(filepath.ToSlash(path), "/etc/") {
		switch filepath.Base(path) {
		case "shadow", "gshadow", "sudoers", "master.passwd":
			return g.text("系统账号和密码文件", "System account and password file")
		}
	}
	name := strings.ToLower(filepath.Base(path))
	if name == ".env" || strings.HasPrefix(name, ".env.") && name != ".env.example" && name != ".env.sample" {
		return g.text("环境变量文件，通常存有密钥", "An environment file, which usually holds secrets")
	}
	for _, sensitive := range sensitiveNames {
		if name == sensitive || strings.HasPrefix(name, sensitive+".") && strings.HasPrefix(sensitive, "id_") {
			return g.text("密钥或凭据文件", "A key or credentials file")
		}
	}
	for _, ext := range sensitiveExts {
		if strings.HasSuffix(name, ext) {
			return g.text("密钥或证书文件", "A key or certificate file")
		}
	}
	return ""
}

// within 判断 path 是否就是 root 或在 root 之下（Windows 上不区分大小写）。
func within(path, root string) bool {
	path, root = filepath.Clean(path), filepath.Clean(root)
	if os.PathSeparator == '\\' {
		path, root = strings.ToLower(path), strings.ToLower(root)
	}
	if path == root {
		return true
	}
	if !strings.HasSuffix(root, string(os.PathSeparator)) {
		root += string(os.PathSeparator)
	}
	return strings.HasPrefix(path, root)
}

func randomID() string {
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "x"
	}
	return hex.EncodeToString(raw)
}
