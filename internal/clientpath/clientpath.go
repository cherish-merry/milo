// Package clientpath 处理"客户端操作系统上的路径"。
//
// 远程推理时工具在用户电脑上执行，路径属于那台机器；推理服务器可能跑在另一种系统上。
// 直接用 filepath 会按服务器的规则解析客户端路径（Windows 的 C:\... 在 Linux 上不算绝对路径，
// 反斜杠也不会被当成分隔符），所以这里按路径自身的形态判断是 Windows 还是 POSIX。
package clientpath

import (
	"path"
	"strings"
)

// IsWindows 报告路径是否是 Windows 形态：盘符（C:\、C:/ 或 C:rel）或 UNC（\\server\share）。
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

// IsAbs 报告路径在它所属的系统上是否是绝对路径。盘符相对路径（C:rel）不算。
func IsAbs(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) {
		return true
	}
	return IsWindows(p) && len(p) >= 3 && (p[2] == '\\' || p[2] == '/')
}

// Clean 按路径所属系统的规则清理：去掉多余分隔符和 . / ..。
func Clean(p string) string {
	if !IsWindows(p) {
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
	return cleanWindows(base + `\` + rel)
}

// Within 报告 p 是否在 root 之内（按文本比较，不解析符号链接）。
// Windows 路径不区分大小写，按不区分大小写比较。
func Within(p, root string) bool {
	p, root = Clean(p), Clean(root)
	if !IsWindows(root) {
		return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, "/")+"/")
	}
	if !IsWindows(p) {
		return false
	}
	if strings.EqualFold(p, root) {
		return true
	}
	prefix := strings.TrimSuffix(root, `\`) + `\`
	return len(p) > len(prefix) && strings.EqualFold(p[:len(prefix)], prefix)
}

// Dir 返回父目录，规则跟随路径所属系统。
func Dir(p string) string {
	if !IsWindows(p) {
		return path.Dir(p)
	}
	clean := Clean(p)
	prefix := windowsPrefix(clean)
	i := strings.LastIndex(clean, `\`)
	if i < len(prefix) {
		return prefix
	}
	return clean[:i]
}

// Base 返回最后一段名字，规则跟随路径所属系统。
func Base(p string) string {
	if !IsWindows(p) {
		return path.Base(p)
	}
	clean := Clean(p)
	rest := clean[len(windowsPrefix(clean)):]
	if rest == "" || rest == "." {
		return clean
	}
	return rest[strings.LastIndex(rest, `\`)+1:]
}

// windowsPrefix 返回已清理的 Windows 路径的根前缀：`C:\`、`C:`（盘符相对）或 `\\`（UNC）。
func windowsPrefix(clean string) string {
	switch {
	case strings.HasPrefix(clean, `\\`):
		return `\\`
	case len(clean) >= 3 && clean[1] == ':' && clean[2] == '\\':
		return clean[:3]
	case len(clean) >= 2 && clean[1] == ':':
		return clean[:2]
	}
	return ""
}

// cleanWindows 是 Windows 风格的清理：统一用反斜杠，处理 . 和 ..，保留盘符与 UNC 前缀。
// 有根的路径里 .. 不会越过根；盘符相对路径（C:rel）开头的 .. 保留。
func cleanWindows(p string) string {
	p = strings.ReplaceAll(p, "/", `\`)
	prefix, rooted := "", false
	switch {
	case strings.HasPrefix(p, `\\`):
		prefix, rooted, p = `\\`, true, p[2:]
	case len(p) >= 2 && p[1] == ':':
		prefix, p = strings.ToUpper(p[:1])+":", p[2:]
		if strings.HasPrefix(p, `\`) {
			prefix, rooted, p = prefix+`\`, true, p[1:]
		}
	}
	var parts []string
	for _, part := range strings.Split(p, `\`) {
		switch part {
		case "", ".":
		case "..":
			if n := len(parts); n > 0 && parts[n-1] != ".." {
				parts = parts[:n-1]
			} else if !rooted {
				parts = append(parts, "..")
			}
		default:
			parts = append(parts, part)
		}
	}
	joined := strings.Join(parts, `\`)
	if joined == "" && !rooted {
		return prefix + "."
	}
	return prefix + joined
}
