package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/executor"
)

// task_sidecar.go 是「旁路」：能从文件和执行记录里看出来的，Milo 自己记进任务文档，不让模型为了汇报多跑一次来回
// （12-07 实测同一任务比直接用 Codex 慢 101 秒，多出的 10 次来回大半花在读写 task.json 上）。
// 现在有两样：交付目录里出现的新文件自动登记成产出；一项标成完成却没写证据时，从这一轮的命令和截图里补上。
// 模型自己写了的永远优先，旁路只补空缺；写文档走和 UpdateProgress 同一把锁。

const (
	// sidecarScanInterval 是运行中扫描交付目录的最小间隔。
	sidecarScanInterval = 2 * time.Second
	// sidecarOutputLimit 是一个任务最多自动登记的文件数：再多说明目录里放的不是给用户的成品。
	sidecarOutputLimit = 12
)

// sidecarImagePath 匹配命令或输出里出现的图片绝对路径。
var sidecarImagePath = regexp.MustCompile(`(?:/|[A-Za-z]:[\\/])[^\s"'<>|*?` + "`" + `]+\.(?i:png|jpe?g|webp|gif)`)

// sidecarEvidence 是补进 result.evidence 的一条。
type sidecarEvidence struct {
	Kind    string `json:"kind"`
	Ref     string `json:"ref"`
	Summary string `json:"summary"`
}

// deliverableFiles 列出交付目录第一层的文件（最新的在前）；子目录是网页的素材之类，不逐个登记。
func (f *Store) deliverableFiles(ctx context.Context, t *Task) []string {
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return nil
	}
	var files []string
	// 成员的交付物写在群主任务的交付目录里（见成员规则），那里也要看；别的成员的文件由调用方按修改时间筛掉。
	for _, dir := range f.deliverableDirs(t) {
		found, err := ex.Glob(ctx, executor.GlobQuery{Root: dir, Pattern: "*", Limit: 4 * sidecarOutputLimit})
		if err != nil {
			continue
		}
		for _, path := range found.Paths {
			name := clientpath.Base(path)
			if strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || strings.HasSuffix(name, ".tmp") || strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".lock") {
				continue
			}
			files = append(files, path)
		}
	}
	return files
}

// deliverableDirs 是这个任务会往里放交付物的目录：自己的交付目录；成员子任务再加群主任务的。
func (f *Store) deliverableDirs(t *Task) []string {
	var dirs []string
	if dir, err := f.TaskFilesDir(t); err == nil {
		dirs = append(dirs, clientpath.Join(dir, "deliverables"))
	}
	if t.Parent != nil && t.Parent.TaskID != "" {
		if parent, err := f.LoadTask(t.Parent.TaskID); err == nil && parent.Device() == t.Device() {
			if dir, err := f.TaskFilesDir(parent); err == nil {
				dirs = append(dirs, clientpath.Join(dir, "deliverables"))
			}
		}
	}
	return dirs
}

// sameOutputPath 判断登记的路径和交付目录里的文件是不是同一个：登记时可以写绝对路径，也可以写 deliverables/... 这样的相对路径。
func sameOutputPath(declared, file string) bool {
	declared = strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(declared), `\`, "/"), "./")
	file = strings.ReplaceAll(file, `\`, "/")
	if declared == "" {
		return false
	}
	return declared == file || strings.HasSuffix(file, "/"+declared)
}

// addSidecarOutputs 把还没登记的交付文件追加进文档的 outputs，返回是否有改动。node 是这些文件归到的清单项（可为空）。
// skipped 记着已经处理过的路径：模型或用户把自动登记的那条删掉后不再加回来。
func addSidecarOutputs(fields map[string]json.RawMessage, files []string, node string, skipped map[string]bool) bool {
	var outputs []json.RawMessage
	if raw := fields["outputs"]; len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &outputs) != nil {
			return false
		}
	}
	var declared []string
	ids := map[string]bool{}
	for _, raw := range outputs {
		var output TaskOutput
		if json.Unmarshal(raw, &output) == nil {
			declared = append(declared, output.Path)
			ids[output.ID] = true
		}
	}
	changed := false
	for _, file := range files {
		if skipped[file] {
			continue
		}
		skipped[file] = true
		registered := false
		for _, path := range declared {
			if sameOutputPath(path, file) {
				registered = true
				break
			}
		}
		if registered || len(outputs) >= sidecarOutputLimit {
			continue
		}
		name := clientpath.Base(file)
		sum := sha256.Sum256([]byte(name))
		id := "file-" + hex.EncodeToString(sum[:4])
		if ids[id] {
			continue
		}
		title := name
		if dot := strings.LastIndex(name, "."); dot > 0 {
			title = name[:dot]
		}
		raw, _ := json.Marshal(TaskOutput{ID: id, NodeID: node, Type: OutputFile, Title: title, Path: file})
		outputs = append(outputs, raw)
		ids[id] = true
		changed = true
	}
	if changed {
		fields["outputs"], _ = json.Marshal(outputs)
	}
	return changed
}

// turnCommand 是这一轮跑过的一条命令和它的输出。
type turnCommand struct {
	command, output string
	failed, done    bool
}

// turnCommands 从这一轮的事件里按先后取出命令：Codex 的结果事件自带命令原文，Claude 的命令在 tool_progress、输出在 tool_result，用调用编号对上。
func turnCommands(events []AutonomousEvent) []turnCommand {
	start := 0
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == "user" || events[i].Kind == "scheduled" {
			start = i
			break
		}
	}
	var commands []turnCommand
	index := map[string]int{}
	for _, event := range events[start:] {
		p := event.Progress
		if event.Kind != "progress" || p == nil || p.ToolUseID == "" {
			continue
		}
		shell := p.Tool == "Bash" || p.Tool == "command_execution" || p.Tool == "shell" || p.Tool == "exec_command"
		if !shell {
			continue
		}
		at, ok := index[p.ToolUseID]
		if !ok {
			at = len(commands)
			index[p.ToolUseID] = at
			commands = append(commands, turnCommand{})
		}
		switch p.Kind {
		case "tool_use", "tool_progress":
			if text := strings.TrimSpace(strings.TrimPrefix(p.Summary, p.Tool)); text != "" {
				commands[at].command = text
			}
		case "tool_result":
			if commands[at].command == "" {
				commands[at].command = strings.TrimSpace(p.Summary)
			}
			commands[at].output, commands[at].failed, commands[at].done = p.Detail, p.IsError, true
		}
	}
	return commands
}

// shellCommandText 去掉运行时包在外面的 shell 壳（/bin/zsh -lc '...'），只留用户认得的命令。
func shellCommandText(command string) string {
	command = strings.TrimSpace(command)
	for _, shell := range []string{"/bin/zsh -lc ", "/bin/bash -lc ", "/bin/sh -lc ", "/bin/sh -c ", "bash -lc ", "zsh -lc "} {
		if strings.HasPrefix(command, shell) {
			command = strings.TrimSpace(strings.TrimPrefix(command, shell))
			if len(command) >= 2 && (command[0] == '\'' || command[0] == '"') && command[len(command)-1] == command[0] {
				command = command[1 : len(command)-1]
			}
			break
		}
	}
	return command
}

func shortenRunes(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}

// sidecarScreenshotLimit 是一项最多自动附几张截图。
const sidecarScreenshotLimit = 3

// sidecarAbsolutePath 匹配命令里出现的绝对路径，用来找验收脚本所在的目录。
var sidecarAbsolutePath = regexp.MustCompile(`(?:^|[\s"'=])(/[^\s"'<>|*?;&()` + "`" + `]+)`)

// evidenceFiles 是挑证据时对文件系统的两个提问，测试里可以替换；都为空时不附截图以外的核对。
type evidenceFiles struct {
	// fresh 报告路径是不是这一轮里生成或改过的图片文件：以前留下的旧截图不算证据。
	fresh func(path string) bool
	// images 列出目录第一层的图片，最新的在前。
	images func(dir string) []string
}

// collectSidecarEvidence 从这一轮的命令里挑证据：最后一条成功且有输出的命令（验收通常是最后跑的那条），
// 加上这一轮生成的截图（最多三张）：先找验收命令里提到的目录（验收脚本通常把截图存在自己旁边），再找各条命令和输出里提到的图片路径。
// checked 是模型说的一句「试了什么」，有就用作命令的说明。读写任务文档自身的命令不算。
func collectSidecarEvidence(events []AutonomousEvent, checked string, files evidenceFiles) []sidecarEvidence {
	commands := turnCommands(events)
	var evidence []sidecarEvidence
	verify := ""
	for i := len(commands) - 1; i >= 0; i-- {
		c := commands[i]
		if !c.done || c.failed || strings.TrimSpace(c.output) == "" || strings.Contains(c.command, "task.json") {
			continue
		}
		summary := checked
		if summary == "" {
			summary = shortenRunes(c.output, 80)
		}
		verify = shellCommandText(c.command)
		evidence = append(evidence, sidecarEvidence{Kind: "command", Ref: shortenRunes(verify, 160), Summary: summary})
		break
	}
	seen := map[string]bool{}
	var images []string
	add := func(path string) {
		if len(images) >= sidecarScreenshotLimit || seen[path] {
			return
		}
		seen[path] = true
		if files.fresh == nil || files.fresh(path) {
			images = append(images, path)
		}
	}
	if files.images != nil {
		dirs := map[string]bool{}
		for _, match := range sidecarAbsolutePath.FindAllStringSubmatch(verify, -1) {
			dir := clientpath.Dir(match[1])
			// 太浅的目录（/tmp、家目录）里什么都有，不翻。
			if dirs[dir] || strings.Count(strings.Trim(dir, "/"), "/") < 1 {
				continue
			}
			dirs[dir] = true
			for _, path := range files.images(dir) {
				add(path)
			}
		}
	}
	for i := len(commands) - 1; i >= 0; i-- {
		found := sidecarImagePath.FindAllString(commands[i].command+"\n"+commands[i].output, -1)
		for j := len(found) - 1; j >= 0; j-- {
			add(found[j])
		}
	}
	for _, path := range images {
		evidence = append(evidence, sidecarEvidence{Kind: "screenshot", Ref: path, Summary: "验收时的截图"})
	}
	return evidence
}

// addSidecarEvidence 给文档里已完成、却没有证据的那几项（ids）补上证据，返回是否有改动。
// 每一项的 result.checked（模型用 UpdateProgress 说的一句「试了什么」）优先作为说明。
func addSidecarEvidence(fields map[string]json.RawMessage, ids []string, events []AutonomousEvent, files evidenceFiles) bool {
	var plan []map[string]json.RawMessage
	if json.Unmarshal(fields["plan"], &plan) != nil {
		return false
	}
	changed := false
	for _, item := range plan {
		var id, status string
		_ = json.Unmarshal(item["id"], &id)
		_ = json.Unmarshal(item["status"], &status)
		wanted := false
		for _, want := range ids {
			wanted = wanted || want == id
		}
		if !wanted || status != "completed" {
			continue
		}
		result := map[string]json.RawMessage{}
		if raw := item["result"]; len(raw) > 0 && string(raw) != "null" {
			if json.Unmarshal(raw, &result) != nil {
				continue
			}
		}
		if raw := result["evidence"]; len(raw) > 0 && string(raw) != "null" && string(raw) != "[]" {
			continue
		}
		var checked string
		_ = json.Unmarshal(result["checked"], &checked)
		evidence := collectSidecarEvidence(events, strings.TrimSpace(checked), files)
		if len(evidence) == 0 {
			continue
		}
		result["evidence"], _ = json.Marshal(evidence)
		item["result"], _ = json.Marshal(result)
		changed = true
	}
	if changed {
		fields["plan"], _ = json.Marshal(plan)
	}
	return changed
}

// sidecar 在轮询里（持有 o.mu）补登记产出和证据，返回文档是否被改过并已采纳。
// 交付目录每隔几秒扫一次，轮次结束时再扫一次；刚标成完成的项只补一次证据。
func (o *taskStageObserver) sidecar(final bool) bool {
	scan := final || time.Since(o.scanned) >= sidecarScanInterval
	if !scan && len(o.justCompleted) == 0 {
		return false
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	var files []string
	if scan {
		o.scanned = time.Now()
		for _, file := range o.rt.Store.deliverableFiles(ctx, o.task) {
			if !o.outputSeen[file] {
				files = append(files, file)
			}
		}
	}
	completed := o.justCompleted
	o.justCompleted = nil
	if len(files) == 0 && len(completed) == 0 {
		return false
	}
	if o.outputSeen == nil {
		o.outputSeen = map[string]bool{}
	}
	doc, err := o.rt.Store.openTaskDocument(o.task)
	if err != nil {
		return false
	}
	unlock, err := doc.lock(ctx)
	if err != nil {
		return false
	}
	defer unlock()
	data, err := doc.read(ctx)
	if err != nil {
		return false
	}
	fields, err := taskDocumentObject(data)
	if err != nil {
		// 文档正被改写或写坏了：这次不动，文件留到下次再登记。
		o.justCompleted = completed
		return false
	}
	// 这一轮从最后一条用户消息算起；之前就在的图片不是这次验收的截图。
	var since time.Time
	for i := len(o.task.Events) - 1; i >= 0; i-- {
		if kind := o.task.Events[i].Kind; kind == "user" || kind == "scheduled" {
			since = o.task.Events[i].Time
			break
		}
	}
	evidenceSource := evidenceFiles{
		fresh: func(path string) bool {
			info, err := doc.ex.Stat(ctx, path)
			return err == nil && !info.IsDir() && info.Size > 0 && !info.ModTime.Before(since)
		},
		images: func(dir string) []string {
			found, err := doc.ex.Glob(ctx, executor.GlobQuery{Root: dir, Pattern: "*.{png,jpg,jpeg,webp}", Limit: 2 * sidecarScreenshotLimit})
			if err != nil {
				return nil
			}
			return found.Paths
		},
	}
	// 群主交付目录是几个成员共用的：只认这一轮里写的文件，别的成员早先交的不算这个成员的。
	own := ""
	if dir, dirErr := o.rt.Store.TaskFilesDir(o.task); dirErr == nil {
		own = clientpath.Join(dir, "deliverables")
	}
	var kept []string
	for _, file := range files {
		info, err := doc.ex.Lstat(ctx, file)
		if err != nil || info.IsDir() || info.Size == 0 {
			continue
		}
		if shared := own == "" || !strings.HasPrefix(file, own); shared && info.ModTime.Before(since) {
			o.outputSeen[file] = true
			continue
		}
		kept = append(kept, file)
	}
	changed := addSidecarOutputs(fields, kept, o.activeNode(), o.outputSeen)
	if addSidecarEvidence(fields, completed, o.task.Events, evidenceSource) {
		changed = true
	}
	if !changed {
		return false
	}
	next, err := json.MarshalIndent(fields, "", "  ")
	if err != nil || doc.write(ctx, next) != nil {
		return false
	}
	return adoptTaskDocument(o.task, next)
}

// activeNode 是新文件归到的清单项：正在做的那一项；没有时，清单只有一项就归它，否则归这一轮最后完成的一项。
func (o *taskStageObserver) activeNode() string {
	last := ""
	for _, item := range o.task.Plan {
		if item.Status == "in_progress" {
			return item.ID
		}
		if item.Status == "completed" && item.ActiveRound() == max(1, o.task.Rounds) {
			last = item.ID
		}
	}
	if len(o.task.Plan) == 1 {
		return o.task.Plan[0].ID
	}
	return last
}
