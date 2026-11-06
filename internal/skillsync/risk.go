package skillsync

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// 上传技能前的规则检查：客户端用它决定哪些文件不上传，调度服务收到后再查一遍（不信任客户端）。
// 只看确定性的特征（文件名、二进制、密钥格式、身份证号）；更细的判断交给模型审核（见 Reviewer）。

// sensitiveNames 是通常保存凭据的文件名（小写）。
var sensitiveNames = map[string]bool{
	".env": true, ".netrc": true, ".npmrc": true, ".pypirc": true, ".git-credentials": true, ".htpasswd": true,
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true,
	"credentials": true, "credentials.json": true, "kubeconfig": true,
	"secrets.json": true, "secrets.yaml": true, "secrets.yml": true,
}

// sensitiveExts 是密钥、证书私钥和密码库的扩展名。
var sensitiveExts = map[string]bool{".pem": true, ".key": true, ".p12": true, ".pfx": true, ".keystore": true, ".jks": true, ".ppk": true, ".kdbx": true}

// envTemplates 是 .env 的示例文件，不含真实值。
var envTemplates = map[string]bool{".env.example": true, ".env.sample": true, ".env.template": true, ".env.dist": true}

// sensitiveName 判断文件名是否像凭据文件，返回原因。
func sensitiveName(rel string) string {
	name := strings.ToLower(path.Base(rel))
	switch {
	case envTemplates[name]:
		return ""
	case sensitiveNames[name], strings.HasPrefix(name, ".env."):
		return "疑似凭据文件（" + name + "）"
	case sensitiveExts[path.Ext(name)]:
		return "疑似密钥文件（" + path.Ext(name) + "）"
	}
	return ""
}

type secretPattern struct {
	name string
	re   *regexp.Regexp
	// value 是排除占位符时看的子匹配：0 是整个匹配，-1 表示不排除（格式本身足够确定）。
	value int
}

var secretPatterns = []secretPattern{
	{name: "私钥", re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----`), value: -1},
	{name: "AWS 访问密钥", re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{name: "GitHub 令牌", re: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{60,})\b`)},
	{name: "GitLab 令牌", re: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{name: "Slack 令牌", re: regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`)},
	{name: "Anthropic API 密钥", re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`)},
	{name: "API 密钥（sk-）", re: regexp.MustCompile(`\bsk-(?:proj-)?([A-Za-z0-9_-]{32,})`), value: 1},
	{name: "Google API 密钥", re: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{name: "Stripe 密钥", re: regexp.MustCompile(`\b[sr]k_live_[0-9A-Za-z]{20,}`)},
	{name: "JWT 令牌", re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`), value: -1},
	{name: "明文密码或密钥", re: regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|secret|api[_-]?key|access[_-]?key|access[_-]?token|auth[_-]?token|client[_-]?secret|app[_-]?secret|private[_-]?key)["']?\s*[:=]\s*["']([^"'\s]{12,})["']`), value: 1},
	{name: "身份证号", re: regexp.MustCompile(`\b[1-9]\d{5}(?:19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]\b`), value: -1},
}

// placeholder 判断取到的值是不是示例占位符（xxx、<YOUR_KEY>、${VAR}、{{var}}、****…），或者缺少数字和字母的混合。
func placeholder(value string) bool {
	lower := strings.ToLower(value)
	for _, mark := range []string{"xxx", "<", ">", "${", "{{", "$(", "***", "...", "…", "your", "example", "placeholder", "changeme", "redacted", "dummy", "sample", "test", "env."} {
		if strings.Contains(lower, mark) {
			return true
		}
	}
	letters, digits := false, false
	for _, r := range value {
		switch {
		case r >= '0' && r <= '9':
			digits = true
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			letters = true
		}
	}
	return !letters || !digits
}

// Binary 判断内容是不是二进制：前 8000 个字节里有 NUL。
func Binary(data []byte) bool { return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 }

// findSecret 返回内容里第一处疑似密钥或个人敏感信息的说明（含行号），没有时为空。
func findSecret(data []byte) string {
	for _, p := range secretPatterns {
		for _, match := range p.re.FindAllSubmatchIndex(data, 20) {
			if p.value >= 0 && match[2*p.value] >= 0 && placeholder(string(data[match[2*p.value]:match[2*p.value+1]])) {
				continue
			}
			line := bytes.Count(data[:match[0]], []byte{'\n'}) + 1
			return fmt.Sprintf("第 %d 行疑似%s", line, p.name)
		}
	}
	return ""
}

// InspectFile 检查技能里的一个文件，返回不能上传的原因；没有问题时为空。
func InspectFile(rel string, data []byte) string {
	if reason := sensitiveName(rel); reason != "" {
		return reason
	}
	if Binary(data) {
		return "二进制文件（只在本机使用，不上传）"
	}
	if reason := findSecret(data); reason != "" {
		return reason
	}
	return ""
}

// InspectBundle 是调度服务收到技能时的规则检查：任何一个文件不合规，整个技能都不收下。
func InspectBundle(b Bundle, read func(sha string) ([]byte, error)) string {
	if b.Kind != KindSkill {
		return ""
	}
	var total int64
	for _, f := range b.Files {
		if total += f.Size; total > maxBundleSize {
			return fmt.Sprintf("总大小超过 %d MiB", maxBundleSize>>20)
		}
		if reason := sensitiveName(f.Path); reason != "" {
			return f.Path + "：" + reason
		}
		data, err := read(f.SHA256)
		if err != nil {
			return f.Path + "：读取失败"
		}
		if reason := InspectFile(f.Path, data); reason != "" {
			return f.Path + "：" + reason
		}
	}
	return ""
}
