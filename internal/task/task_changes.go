package task

import (
	"bytes"
	"context"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/executor"
)

// TaskChanges 是 Milo 在一轮执行前后对工作目录 git 状态的观察结果，
// 不依赖 Agent 自述：哪些文件变了、新增了哪些提交。
type TaskChanges struct {
	Branch    string           `json:"branch,omitempty"`
	Commits   []TaskCommit     `json:"commits,omitempty"`
	Files     []TaskFileChange `json:"files,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
}

type TaskCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

type TaskFileChange struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
}

func (c *TaskChanges) Empty() bool {
	return c == nil || len(c.Commits) == 0 && len(c.Files) == 0
}

type gitSnapshot struct {
	root    string
	head    string
	branch  string
	entries map[string]gitEntry
}

type gitEntry struct {
	status    string
	added     int
	removed   int
	signature string
}

const (
	gitCommandTimeout = 10 * time.Second
	maxChangedFiles   = 200
	maxChangedCommits = 20
)

// runGit 在工作目录所在的设备上执行 git。
func runGit(ctx context.Context, ex executor.Executor, dir string, args ...string) ([]byte, error) {
	// 观察不得修改仓库：禁用可选锁，避免与 Agent 的 git 操作争用 index.lock。
	result, err := ex.Run(ctx, executor.Command{Name: "git", Args: append([]string{"-C", dir}, args...), Dir: dir, Env: []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}, Timeout: gitCommandTimeout, MaxOutput: 16 << 20})
	if err == nil {
		err = result.Err()
	}
	return result.Stdout, err
}

// captureGitSnapshot 记录工作目录所在仓库的 HEAD 与未提交改动；不是 git 仓库时返回 nil。
func captureGitSnapshot(ctx context.Context, ex executor.Executor, dir string) *gitSnapshot {
	if ex == nil {
		return nil
	}
	out, err := runGit(ctx, ex, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil
	}
	snapshot := &gitSnapshot{root: strings.TrimSpace(string(out)), entries: map[string]gitEntry{}}
	if out, err = runGit(ctx, ex, snapshot.root, "rev-parse", "--verify", "-q", "HEAD"); err == nil {
		snapshot.head = strings.TrimSpace(string(out))
	}
	if out, err = runGit(ctx, ex, snapshot.root, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		snapshot.branch = strings.TrimSpace(string(out))
	}
	out, err = runGit(ctx, ex, snapshot.root, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil
	}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		record := fields[i]
		if len(record) < 4 {
			continue
		}
		status, path := record[:2], record[3:]
		// 重命名记录后面紧跟原路径。
		if status[0] == 'R' || status[0] == 'C' {
			i++
		}
		snapshot.entries[path] = gitEntry{status: status}
	}
	if snapshot.head != "" {
		if out, err = runGit(ctx, ex, snapshot.root, "diff", "--numstat", "-z", "HEAD"); err == nil {
			for path, counts := range parseNumstat(out) {
				entry := snapshot.entries[path]
				entry.added, entry.removed = counts[0], counts[1]
				snapshot.entries[path] = entry
			}
		}
	}
	for path, entry := range snapshot.entries {
		// 同一文件在两次观察间再次被修改时，状态与行数可能不变；补充大小和修改时间区分。
		signature := entry.status + "|" + strconv.Itoa(entry.added) + "|" + strconv.Itoa(entry.removed)
		if info, statErr := ex.Lstat(ctx, filepath.Join(snapshot.root, path)); statErr == nil {
			signature += "|" + strconv.FormatInt(info.Size, 10) + "|" + strconv.FormatInt(info.ModTime.UnixNano(), 10)
		}
		entry.signature = signature
		snapshot.entries[path] = entry
	}
	return snapshot
}

// parseNumstat 解析 `git diff --numstat -z`；二进制文件的行数记为 0。
func parseNumstat(out []byte) map[string][2]int {
	result := map[string][2]int{}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		added, _ := strconv.Atoi(parts[0])
		removed, _ := strconv.Atoi(parts[1])
		path := parts[2]
		if path == "" && i+2 < len(fields) {
			// 重命名：-z 模式下原路径与新路径各占一个字段。
			path = fields[i+2]
			i += 2
		}
		result[path] = [2]int{added, removed}
	}
	return result
}

// diffGitSnapshots 只报告两次观察之间新发生的变化；执行前已存在的未提交改动不计入。
// metadata 是工作目录内 Milo 自己的任务目录（.milo），不算作代码改动。
func diffGitSnapshots(ctx context.Context, ex executor.Executor, before, after *gitSnapshot, metadata string) *TaskChanges {
	if before == nil || after == nil || before.root != after.root {
		return nil
	}
	changes := &TaskChanges{Branch: after.branch}
	skip := func(path string) bool {
		if metadata == "" {
			return false
		}
		absolute := filepath.Join(after.root, path)
		return absolute == metadata || strings.HasPrefix(absolute, metadata+string(filepath.Separator))
	}
	files := map[string]TaskFileChange{}
	if before.head != "" && after.head != "" && before.head != after.head {
		if out, err := runGit(ctx, ex, after.root, "log", "--format=%H%x00%s", "--max-count="+strconv.Itoa(maxChangedCommits+1), before.head+".."+after.head); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				parts := strings.SplitN(line, "\x00", 2)
				if len(parts) != 2 {
					continue
				}
				if len(changes.Commits) == maxChangedCommits {
					changes.Truncated = true
					break
				}
				changes.Commits = append(changes.Commits, TaskCommit{SHA: parts[0], Subject: parts[1]})
			}
		}
		if out, err := runGit(ctx, ex, after.root, "diff", "--numstat", "-z", before.head, after.head); err == nil {
			for path, counts := range parseNumstat(out) {
				if !skip(path) {
					files[path] = TaskFileChange{Path: path, Status: "committed", Added: counts[0], Removed: counts[1]}
				}
			}
		}
	}
	for path, entry := range after.entries {
		previous, existed := before.entries[path]
		if skip(path) || existed && previous.signature == entry.signature {
			continue
		}
		status := describeGitStatus(entry.status)
		// 执行前已是未提交新文件、本轮又改了它，对本轮来说是修改而不是新增。
		if existed && status == "added" {
			status = "modified"
		}
		change := TaskFileChange{Path: path, Status: status, Added: entry.added, Removed: entry.removed}
		// 未跟踪的新文件没有 numstat，按行数计入新增，便于看出改动规模。
		if entry.status == "??" && !existed {
			change.Added = countFileLines(ctx, ex, filepath.Join(after.root, path))
		}
		files[path] = change
	}
	for path := range before.entries {
		if _, still := after.entries[path]; still || skip(path) {
			continue
		}
		if _, committed := files[path]; !committed {
			// 执行前的未提交改动在本轮被还原。
			files[path] = TaskFileChange{Path: path, Status: "reverted"}
		}
	}
	for _, change := range files {
		changes.Files = append(changes.Files, change)
	}
	sort.Slice(changes.Files, func(i, j int) bool { return changes.Files[i].Path < changes.Files[j].Path })
	if len(changes.Files) > maxChangedFiles {
		changes.Files = changes.Files[:maxChangedFiles]
		changes.Truncated = true
	}
	if changes.Empty() {
		return nil
	}
	return changes
}

func describeGitStatus(status string) string {
	switch {
	case status == "??" || strings.Contains(status, "A"):
		return "added"
	case strings.Contains(status, "D"):
		return "deleted"
	case strings.Contains(status, "R"):
		return "renamed"
	default:
		return "modified"
	}
}

// countFileLines 统计不超过 1 MiB 的文本文件行数；二进制或更大的文件记为 0。
func countFileLines(ctx context.Context, ex executor.Executor, path string) int {
	info, err := ex.Lstat(ctx, path)
	if err != nil || !info.Mode.IsRegular() || info.Size > 1<<20 {
		return 0
	}
	data, err := ex.ReadFile(ctx, path, 1<<20)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		return 0
	}
	lines := bytes.Count(data, []byte("\n"))
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	return lines
}
