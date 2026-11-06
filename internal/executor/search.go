package executor

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSearchLimit = 200
	maxSearchEntries   = 200000
	maxGrepFileBytes   = 4 << 20
	maxGrepLineRunes   = 300
)

// 依赖目录和版本库内部不参与搜索，与常见代码搜索工具的默认行为一致。
var skippedSearchDirs = map[string]bool{".git": true, "node_modules": true}

// globRegexp 把 glob 转成正则：* 和 ? 不跨目录，**/ 匹配零或多级目录，支持 {a,b} 和 [...]。
func globRegexp(pattern string) (*regexp.Regexp, error) {
	runes := []rune(filepath.ToSlash(pattern))
	var b strings.Builder
	b.WriteString("^")
	braces := 0
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch c {
		case '*':
			if i+1 < len(runes) && runes[i+1] == '*' {
				i++
				if i+1 < len(runes) && runes[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '{':
			braces++
			b.WriteString("(?:")
		case '}':
			if braces > 0 {
				braces--
				b.WriteString(")")
			} else {
				b.WriteString(`\}`)
			}
		case ',':
			if braces > 0 {
				b.WriteString("|")
			} else {
				b.WriteString(",")
			}
		case '[':
			end := i + 1
			for end < len(runes) && runes[end] != ']' {
				end++
			}
			if end >= len(runes) {
				b.WriteString(`\[`)
				continue
			}
			class := string(runes[i+1 : end])
			if strings.HasPrefix(class, "!") {
				class = "^" + class[1:]
			}
			b.WriteString("[" + strings.ReplaceAll(class, `\`, `\\`) + "]")
			i = end
		case '\\':
			if i+1 < len(runes) {
				i++
				b.WriteString(regexp.QuoteMeta(string(runes[i])))
			}
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	if braces > 0 {
		return nil, errors.New("glob 中的 { } 不成对")
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

// splitGlobRoot 把绝对路径形式的 pattern 拆成不含通配符的目录前缀和剩余部分。
func splitGlobRoot(root, pattern string) (string, string) {
	if !filepath.IsAbs(pattern) {
		return root, pattern
	}
	index := strings.IndexAny(pattern, "*?[{")
	if index < 0 {
		return filepath.Dir(pattern), filepath.Base(pattern)
	}
	dir := filepath.Dir(pattern[:index+1])
	rel, err := filepath.Rel(dir, pattern)
	if err != nil {
		return root, pattern
	}
	return dir, rel
}

func (Local) Glob(ctx context.Context, q GlobQuery) (GlobResult, error) {
	root, pattern := splitGlobRoot(q.Root, q.Pattern)
	matcher, err := globRegexp(pattern)
	if err != nil {
		return GlobResult{}, err
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	type match struct {
		path string
		mod  time.Time
	}
	var matches []match
	result := GlobResult{Paths: []string{}}
	visited := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == root {
				return walkErr
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if visited++; visited > maxSearchEntries {
			result.Truncated = true
			return filepath.SkipAll
		}
		if d.IsDir() && path != root && skippedSearchDirs[d.Name()] {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." || !matcher.MatchString(filepath.ToSlash(rel)) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		matches = append(matches, match{path, info.ModTime()})
		return nil
	})
	if err != nil {
		return GlobResult{}, err
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].mod.After(matches[j].mod) })
	if len(matches) > limit {
		matches, result.Truncated = matches[:limit], true
	}
	for _, m := range matches {
		result.Paths = append(result.Paths, m.path)
	}
	return result, nil
}

func (Local) Grep(ctx context.Context, q GrepQuery) (GrepResult, error) {
	expr := q.Pattern
	if q.IgnoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return GrepResult{}, err
	}
	var filter *regexp.Regexp
	if q.Glob != "" {
		if filter, err = globRegexp(q.Glob); err != nil {
			return GrepResult{}, err
		}
	}
	limit := q.Limit
	if limit <= 0 {
		limit = defaultSearchLimit
	}
	result := GrepResult{Lines: []string{}}
	add := func(line string) bool {
		if len(result.Lines) >= limit {
			result.Truncated = true
			return false
		}
		result.Lines = append(result.Lines, line)
		return true
	}
	search := func(path string) bool {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxGrepFileBytes {
			return true
		}
		data, err := os.ReadFile(path)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			return true
		}
		count := 0
		for number, line := range strings.Split(string(data), "\n") {
			if !re.MatchString(line) {
				continue
			}
			count++
			switch q.Mode {
			case "files_with_matches":
				return add(path)
			case "count":
			default:
				if runes := []rune(line); len(runes) > maxGrepLineRunes {
					line = string(runes[:maxGrepLineRunes]) + "…"
				}
				if !add(path + ":" + strconv.Itoa(number+1) + ":" + line) {
					return false
				}
			}
		}
		if q.Mode == "count" && count > 0 {
			return add(path + ":" + strconv.Itoa(count))
		}
		return true
	}
	info, err := os.Stat(q.Root)
	if err != nil {
		return GrepResult{}, err
	}
	if !info.IsDir() {
		search(q.Root)
		return result, nil
	}
	visited := 0
	err = filepath.WalkDir(q.Root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if visited++; visited > maxSearchEntries {
			result.Truncated = true
			return filepath.SkipAll
		}
		if d.IsDir() {
			if path != q.Root && skippedSearchDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if filter != nil {
			target := d.Name()
			if strings.Contains(q.Glob, "/") {
				rel, _ := filepath.Rel(q.Root, path)
				target = filepath.ToSlash(rel)
			}
			if !filter.MatchString(target) {
				return nil
			}
		}
		if !search(path) {
			return filepath.SkipAll
		}
		return nil
	})
	return result, err
}
