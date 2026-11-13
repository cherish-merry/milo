package task

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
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
	Branch string `json:"branch,omitempty"`
	// FromTree / ToTree 是执行前后工作区（含未提交与未跟踪文件）的 git 树对象，供查看逐行对比；
	// 拍不到快照时为空，界面只列文件不给对比。
	FromTree  string           `json:"from_tree,omitempty"`
	ToTree    string           `json:"to_tree,omitempty"`
	Commits   []TaskCommit     `json:"commits,omitempty"`
	Files     []TaskFileChange `json:"files,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
}

type TaskCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

type TaskFileChange struct {
	Path string `json:"path"`
	// OldPath 是重命名前的路径。
	OldPath string `json:"old_path,omitempty"`
	Status  string `json:"status"`
	Added   int    `json:"added,omitempty"`
	Removed int    `json:"removed,omitempty"`
}

func (c *TaskChanges) Empty() bool {
	return c == nil || len(c.Commits) == 0 && len(c.Files) == 0
}

type gitSnapshot struct {
	root   string
	head   string
	branch string
	tree   string
	// env 让 git 能读到任务目录里的快照对象。
	env     []string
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
	return runGitEnv(ctx, ex, dir, nil, args...)
}

func runGitEnv(ctx context.Context, ex executor.Executor, dir string, env []string, args ...string) ([]byte, error) {
	// 观察不得修改仓库：禁用可选锁，避免与 Agent 的 git 操作争用 index.lock。
	result, err := ex.Run(ctx, executor.Command{Name: "git", Args: append([]string{"-C", dir}, args...), Dir: dir, Env: append([]string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}, env...), Timeout: gitCommandTimeout, MaxOutput: 16 << 20})
	if err == nil {
		err = result.Err()
	}
	return result.Stdout, err
}

// captureGitSnapshot 记录工作目录所在仓库的 HEAD 与未提交改动；不是 git 仓库时返回 nil。
// taskID 非空时另拍一份工作区树快照，存在该任务自己的目录里，供查看逐行对比。
func captureGitSnapshot(ctx context.Context, ex executor.Executor, dir, taskID string) *gitSnapshot {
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
	if env, index, ok := snapshotGitEnv(ctx, ex, snapshot.root, taskID); ok {
		snapshot.env = env
		snapshot.tree = captureWorktreeTree(ctx, ex, snapshot.root, env, index)
	}
	return snapshot
}

// snapshotGitEnv 让 git 把快照对象写进任务自己的目录（<设备数据目录>/tasks/<任务 ID>/git-snapshots），
// 同时把仓库的对象库挂成只读的备用库：没变的文件直接复用仓库里的对象，项目的 .git 不写入任何东西。
// 删除任务时整个目录一起删掉，快照不留残余。返回的 index 是这个任务专用的临时暂存区。
func snapshotGitEnv(ctx context.Context, ex executor.Executor, root, taskID string) (env []string, index string, ok bool) {
	if taskID == "" {
		return nil, "", false
	}
	info, err := ex.Info(ctx)
	if err != nil || info.DataDir == "" {
		return nil, "", false
	}
	space := filepath.Join(info.DataDir, "tasks", taskID, "git-snapshots")
	objects := filepath.Join(space, "objects")
	if err = ex.MkdirAll(ctx, objects, 0o700); err != nil {
		return nil, "", false
	}
	out, err := runGit(ctx, ex, root, "rev-parse", "--git-path", "objects")
	if err != nil {
		return nil, "", false
	}
	repoObjects := strings.TrimSpace(string(out))
	if !filepath.IsAbs(repoObjects) {
		repoObjects = filepath.Join(root, repoObjects)
	}
	alternates := []string{repoObjects}
	// 仓库自己也挂了备用库（git clone --reference 等）时一并带上，否则读不到那部分对象。
	if data, err := ex.ReadFile(ctx, filepath.Join(repoObjects, "info", "alternates"), 1<<20); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if !filepath.IsAbs(line) {
				line = filepath.Join(repoObjects, line)
			}
			alternates = append(alternates, line)
		}
	}
	separator := ":"
	if info.OS == "windows" {
		separator = ";"
	}
	return []string{"GIT_OBJECT_DIRECTORY=" + objects, "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + strings.Join(alternates, separator)}, filepath.Join(space, "index"), true
}

// captureWorktreeTree 把工作区当前内容（遵守 .gitignore，含未跟踪文件）写成一个 git 树对象并返回其哈希。
// 用任务目录里的临时 index 和对象库，不改动仓库的暂存区、分支、引用和对象库。失败时返回空，不影响改动列表。
func captureWorktreeTree(ctx context.Context, ex executor.Executor, root string, env []string, index string) string {
	// git 自己会占用 <index>.lock，这里的互斥锁换个名字。
	unlock, err := ex.Lock(ctx, index+".milo")
	if err != nil {
		return ""
	}
	defer unlock()
	// 先复制仓库的 index 作为起点：沿用其中的文件状态缓存，不必重新读取没变的文件。
	// 复制失败时沿用上次留下的临时 index，结果一样正确，只是慢一些。
	if out, err := runGit(ctx, ex, root, "rev-parse", "--git-path", "index"); err == nil {
		real := strings.TrimSpace(string(out))
		if !filepath.IsAbs(real) {
			real = filepath.Join(root, real)
		}
		if data, err := ex.ReadFile(ctx, real, 256<<20); err == nil {
			_ = ex.WriteFile(ctx, index, data, 0o600)
		}
	}
	env = append(append([]string{}, env...), "GIT_INDEX_FILE="+index)
	if _, err = runGitEnv(ctx, ex, root, env, "add", "-A", "--ignore-errors", "--", ":/"); err != nil {
		return ""
	}
	out, err := runGitEnv(ctx, ex, root, env, "write-tree")
	if err != nil {
		return ""
	}
	tree := strings.TrimSpace(string(out))
	if !isGitObjectID(tree) {
		return ""
	}
	return tree
}

// isGitObjectID 判断是否是 SHA-1 或 SHA-256 对象 ID。
func isGitObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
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
	if before.tree != "" && after.tree != "" {
		if treeFiles, ok := diffGitTrees(ctx, ex, after.root, after.env, before.tree, after.tree, skip); ok {
			changes.FromTree, changes.ToTree = before.tree, after.tree
			files = treeFiles
		}
	}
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
		if changes.ToTree != "" {
			// 有树快照时文件列表已经是精确的本轮改动，提交只用来列出提交记录。
		} else if out, err := runGit(ctx, ex, after.root, "diff", "--numstat", "-z", before.head, after.head); err == nil {
			for path, counts := range parseNumstat(out) {
				if !skip(path) {
					files[path] = TaskFileChange{Path: path, Status: "committed", Added: counts[0], Removed: counts[1]}
				}
			}
		}
	}
	for path, entry := range after.entries {
		if changes.ToTree != "" {
			break
		}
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
		if changes.ToTree != "" {
			break
		}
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

// diffGitTrees 比较执行前后的两棵工作区树，得到本轮真实改动的文件和行数（含重命名）。
func diffGitTrees(ctx context.Context, ex executor.Executor, root string, env []string, from, to string, skip func(string) bool) (map[string]TaskFileChange, bool) {
	files := map[string]TaskFileChange{}
	if from == to {
		return files, true
	}
	out, err := runGitEnv(ctx, ex, root, env, "diff", "--name-status", "-z", "-M", "--no-ext-diff", from, to)
	if err != nil {
		return nil, false
	}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(fields); i++ {
		code := fields[i]
		if code == "" {
			continue
		}
		change := TaskFileChange{Path: fields[i+1]}
		i++
		switch code[0] {
		case 'R', 'C':
			if i+1 >= len(fields) {
				continue
			}
			change.OldPath, change.Path = change.Path, fields[i+1]
			i++
			change.Status = "renamed"
		case 'A':
			change.Status = "added"
		case 'D':
			change.Status = "deleted"
		default:
			change.Status = "modified"
		}
		if !skip(change.Path) {
			files[change.Path] = change
		}
	}
	if out, err = runGitEnv(ctx, ex, root, env, "diff", "--numstat", "-z", "-M", "--no-ext-diff", from, to); err == nil {
		for path, counts := range parseNumstat(out) {
			if change, ok := files[path]; ok {
				change.Added, change.Removed = counts[0], counts[1]
				files[path] = change
			}
		}
	}
	return files, true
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

// TaskFileDiff 是一个文件在两次工作区快照之间的统一格式对比。
type TaskFileDiff struct {
	Diff      string `json:"diff"`
	Truncated bool   `json:"truncated,omitempty"`
}

const maxFileDiffBytes = 2 << 20

// ErrDiffUnavailable 表示请求的快照不属于这个任务记录过的改动，或这段改动没有快照。
var ErrDiffUnavailable = errors.New("这段改动没有可查看的对比")

// TaskChangeDiff 返回任务记录过的改动里某个文件的对比。from、to 必须是本任务改动记录里出现过的快照，
// path 必须是记录过的文件，不接受任意 git 参数。
func (f *Store) TaskChangeDiff(taskID, from, to, path string) (TaskFileDiff, error) {
	t, err := f.LoadTask(taskID)
	if err != nil {
		return TaskFileDiff{}, err
	}
	if !isGitObjectID(from) || !isGitObjectID(to) || path == "" {
		return TaskFileDiff{}, ErrDiffUnavailable
	}
	knownFrom, knownTo := false, false
	paths := map[string]bool{}
	for _, event := range t.Events {
		c := event.Changes
		if event.Kind != "changes" || c == nil || c.FromTree == "" {
			continue
		}
		knownFrom = knownFrom || c.FromTree == from
		knownTo = knownTo || c.ToTree == to
		for _, file := range c.Files {
			if file.Path == path {
				paths[file.Path] = true
				if file.OldPath != "" {
					paths[file.OldPath] = true
				}
			}
		}
	}
	if !knownFrom || !knownTo || !paths[path] {
		return TaskFileDiff{}, ErrDiffUnavailable
	}
	workspace, err := f.TaskExecutionDirectory(t)
	if err != nil {
		return TaskFileDiff{}, err
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return TaskFileDiff{}, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	// 改动记录里的路径相对仓库根目录；用 top + literal 路径规格，不受当前目录和通配符影响。
	args := []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "-M", from, to, "--"}
	for p := range paths {
		args = append(args, ":(top,literal)"+p)
	}
	env, _, ok := snapshotGitEnv(ctx, ex, workspace, t.ID)
	if !ok {
		return TaskFileDiff{}, ErrDiffUnavailable
	}
	result, err := ex.Run(ctx, executor.Command{Name: "git", Args: append([]string{"-C", workspace}, args...), Dir: workspace, Env: append([]string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}, env...), Timeout: gitCommandTimeout, MaxOutput: maxFileDiffBytes})
	if err == nil {
		err = result.Err()
	}
	if err != nil {
		return TaskFileDiff{}, err
	}
	return TaskFileDiff{Diff: string(result.Stdout), Truncated: result.Truncated}, nil
}
