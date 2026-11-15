// Package clientpath 处理"客户端操作系统上的路径"。
//
// 远程推理时工具在用户电脑上执行，路径属于那台机器；推理服务器可能跑在另一种系统上。
// 直接用 filepath 会按服务器的规则解析客户端路径（Windows 的 C:\... 在 Linux 上不算绝对路径，
// 反斜杠也不会被当成分隔符），所以这里按路径自身的形态判断是 Windows 还是 POSIX。
package clientpath

import (
	"path"
	"path/filepath"
	"strings"
)

// IsWindows 报告路径是否是 Windows 形态：盘符（C:\ 或 C:/）或 UNC（\\server\share）。
func IsWindows(p string) bool {
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	if len(p) >= 2 && p[1] == ':' {
		c := p[0]
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	return false
}

// IsAbs 报告路径在它所属的系统上是否是绝对路径。
func IsAbs(p string) bool {
	if p == "" {
		return false
	}
	if strings.HasPrefix(p, "/") {
		return true
	}
	if !IsWindows(p) {
		return false
	}
	if strings.HasPrefix(p, `\\`) {
		return true
	}
	return len(p) >= 3 && (p[2] == '\\' || p[2] == '/')
}

// Clean 按路径所属系统的规则清理：去掉多余分隔符和 . / ..。
func Clean(p string) string {
	if p == "" || !IsWindows(p) {
		return path.Clean(p)
	}
	return cleanWindows(p)
}

// Join 把相对路径接到基目录后面，使用基目录所属系统的分隔符。
func Join(base, rel string) string {
	if rel == "" {
		return Clean(base)
	}
	if IsAbs(rel) {
		return Clean(rel)
	}
	if !IsWindows(base) {
		return path.Join(base, rel)
	}
	return cleanWindows(strings.TrimSuffix(base, `\`) + `\` + strings.ReplaceAll(rel, "/", `\`))
}

// Within 报告 p 是否在 root 之内（按文本比较，不解析符号链接）。
func Within(p, root string) bool {
	p, root = Clean(p), Clean(root)
	if p == root {
		return true
	}
	sep := "/"
	if IsWindows(root) {
		sep = `\`
	}
	return strings.HasPrefix(p, strings.TrimSuffix(root, sep)+sep)
}

// Dir 返回父目录，规则跟随路径所属系统。
func Dir(p string) string {
	if p == "" || !IsWindows(p) {
		return path.Dir(p)
	}
	clean := Clean(p)
	if i := strings.LastIndex(clean, `\`); i > 0 {
		if i == 2 && clean[1] == ':' {
			return clean[:3]
		}
		return clean[:i]
	}
	return clean
}

// cleanWindows 是 Windows 风格的分隔符清理：统一用反斜杠，处理 . 和 ..，保留盘符与 UNC 前缀。
func cleanWindows(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	prefix := ""
	switch {
	case strings.HasPrefix(p, `\\`):
		prefix = `\\`
		p = strings.TrimPrefix(p, `\\`)
	case len(p) >= 2 && p[1] == ':':
		prefix = strings.ToUpper(p[:1]) + `:`
		p = p[2:]
		if strings.HasPrefix(p, `\`) {
			prefix += `\`
			p = p[1:]
		}
	case strings.HasPrefix(p, `\`):
		prefix = `\`
		p = strings.TrimPrefix(p, `\`)
	}
	var parts []string
	for _, part := range strings.Split(p, `\`) {
		switch part {
		case "", ".":
		case "..":
			if n := len(parts); n > 0 && parts[n-1] != ".." {
				parts = parts[:n-1]
			}
		default:
			parts = append(parts, part)
		}
	}
	joined := strings.Join(parts, `\`)
	if prefix == "" {
		return joined
	}
	if strings.HasSuffix(prefix, `\`) {
		return prefix + joined
	}
	return prefix + `\` + joined
}

// FromSlash 把本地路径转成客户端使用的形式；只在调用方明确知道要跨系统时使用。
func FromSlash(p string, windows bool) string {
	if !windows {
		return filepath.ToSlash(p)
	}
	return strings.ReplaceAll(p, "/", `\`)
}
