package toolbridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/platform"
)

const (
	readFileLimit     = 20 << 20
	readDefaultLines  = 2000
	readLineRunes     = 2000
	readOutputChars   = 100000
	bashDefaultMillis = 120000
	bashMaxMillis     = 600000
	bashOutputBytes   = 30000
	// 模型接受的单张图片上限（原始字节数和边长）；超过时提示先缩小，而不是让这一轮在模型请求上失败。
	readImageBytes = 4 << 20
	readImageSide  = 8000
)

// content 是 MCP 工具结果的一块内容：文本，或 Read 返回的图片。
type content struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Data     string `json:"data,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
}

func textContent(text string) []content { return []content{{Type: "text", Text: text}} }

type schema = map[string]any

func property(kind, description string) schema {
	return schema{"type": kind, "description": description}
}

var readOnly = schema{"readOnlyHint": true}

var toolDefinitions = []schema{
	{
		"name":        "Read",
		"description": "读取文件，相对路径按任务工作目录解析。文本按 cat -n 格式返回带行号的内容，默认从第 1 行读最多 2000 行，长文件用 offset/limit 分段读；PNG、JPEG、GIF、WebP 图片直接呈现给你看，截图后用它查看。修改文件前先读。工作目录外的位置可能要用户批准或不开放：用户拒绝后不要换别的工具绕过，按报错提示处理。",
		"inputSchema": schema{"type": "object", "required": []string{"file_path"}, "properties": schema{
			"file_path": property("string", "文件路径：绝对路径，或相对任务工作目录的路径"),
			"offset":    property("integer", "从第几行开始读（从 1 开始）"),
			"limit":     property("integer", "最多读多少行"),
		}},
		"annotations": readOnly,
	},
	{
		"name":        "Write",
		"description": "在任务设备上写入文件，已存在则整体覆盖，缺少的上级目录会自动创建。修改已有文件优先用 Edit。",
		"inputSchema": schema{"type": "object", "required": []string{"file_path", "content"}, "properties": schema{
			"file_path": property("string", "文件路径：绝对路径，或相对任务工作目录的路径"),
			"content":   property("string", "完整的文件内容"),
		}},
	},
	{
		"name":        "Edit",
		"description": "在任务设备上精确替换文件中的一段文字。old_string 必须与文件内容逐字一致（含缩进），且在文件中唯一；要替换所有出现处时设置 replace_all。",
		"inputSchema": schema{"type": "object", "required": []string{"file_path", "old_string", "new_string"}, "properties": schema{
			"file_path":   property("string", "文件路径：绝对路径，或相对任务工作目录的路径"),
			"old_string":  property("string", "要替换的原文"),
			"new_string":  property("string", "替换后的文字"),
			"replace_all": property("boolean", "替换所有出现处，默认 false"),
		}},
	},
	{
		"name":        "Bash",
		"description": "在任务设备上用用户的 shell 执行命令，工作目录是任务工作目录。每次调用都是新的 shell：cd 和环境变量不会保留到下一次，需要时在同一条命令里 cd。不支持交互输入。默认超时 2 分钟，最长 10 分钟。",
		"inputSchema": schema{"type": "object", "required": []string{"command"}, "properties": schema{
			"command":     property("string", "要执行的命令"),
			"timeout":     property("integer", "超时毫秒数，最大 600000"),
			"description": property("string", "用一句话说明这条命令做什么"),
		}},
	},
	{
		"name":        "Glob",
		"description": "在任务工作目录内按 glob 模式查找文件（如 **/*.go、src/**/*.{ts,tsx}），按修改时间从新到旧返回绝对路径。跳过 .git 和 node_modules。",
		"inputSchema": schema{"type": "object", "required": []string{"pattern"}, "properties": schema{
			"pattern": property("string", "glob 模式"),
			"path":    property("string", "搜索的目录，默认任务工作目录"),
		}},
		"annotations": readOnly,
	},
	{
		"name":        "Grep",
		"description": "在任务工作目录内按正则表达式（RE2 语法）搜索文件内容。跳过 .git、node_modules、二进制文件和超过 4 MiB 的文件。",
		"inputSchema": schema{"type": "object", "required": []string{"pattern"}, "properties": schema{
			"pattern":     property("string", "正则表达式"),
			"path":        property("string", "搜索的文件或目录，默认任务工作目录"),
			"glob":        property("string", "只搜索匹配的文件，如 *.go；不含 / 时按文件名匹配"),
			"output_mode": schema{"type": "string", "enum": []string{"content", "files_with_matches", "count"}, "description": "content 返回匹配行（默认），files_with_matches 只返回文件，count 返回每个文件的匹配数"},
			"-i":          property("boolean", "忽略大小写"),
			"head_limit":  property("integer", "最多返回多少条，默认 200"),
		}},
		"annotations": readOnly,
	},
}

func (s *Session) call(ctx context.Context, name string, raw json.RawMessage) ([]content, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	var text string
	var blocks []content
	var err error
	switch name {
	case "Read":
		blocks, err = s.read(ctx, raw)
	case "Write":
		text, err = s.write(ctx, raw)
	case "Edit":
		text, err = s.edit(ctx, raw)
	case "Bash":
		text, err = s.bash(ctx, raw)
	case "Glob":
		text, err = s.glob(ctx, raw)
	case "Grep":
		text, err = s.grep(ctx, raw)
	default:
		return textContent("未知工具：" + name), true
	}
	if err != nil {
		if errors.Is(err, executor.ErrDeviceOffline) {
			return textContent("任务设备已断开连接，操作没有执行：" + err.Error()), true
		}
		return textContent(err.Error()), true
	}
	if blocks != nil {
		return blocks, false
	}
	return textContent(text), false
}

func decode(raw json.RawMessage, v any) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("参数无效：%v", err)
	}
	return nil
}

// resolve 把相对路径解释为相对任务工作目录。
func (s *Session) resolve(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("缺少路径")
	}
	if !clientpath.IsAbs(path) {
		path = clientpath.Join(s.Root, path)
	}
	return clientpath.Clean(path), nil
}

// within 判断 path 是否在 root 里（按路径文本，不解析符号链接）。
// 路径可能是客户端系统的形式（Windows 的 C:\... 或 POSIX 的 /home/...），按自身形态比较。
func within(path, root string) bool {
	return clientpath.Within(path, root)
}

// execFor 返回操作 path 的执行器：推理服务器上开放的目录在本机执行，其余转回设备。
func (s *Session) execFor(path string) (executor.Executor, error) {
	if s.Server != nil && within(path, s.Server.Dir) {
		if err := s.Server.Policy(path); err != nil {
			s.Server.rejected.Add(1)
			return nil, err
		}
		return &serverExec{dir: s.Server}, nil
	}
	return s.Exec, nil
}

// confine 限制免确认的只读工具（Read/Glob/Grep）只看任务工作目录、ReadRoots 和推理服务器上开放的目录：
// 它们不经过权限判断，读其他位置要用 Bash，由运行器的权限模式决定，与本地模式“工作目录外需要确认”一致。
// DeviceDecides 时由设备一侧按权限模式决定，这里不拦。
func (s *Session) confine(path string) error {
	if s.DeviceDecides {
		return nil
	}
	roots := append([]string{s.Root}, s.ReadRoots...)
	if s.Server != nil {
		roots = append(roots, s.Server.Dir)
	}
	for _, root := range roots {
		if clientpath.Within(path, root) {
			return nil
		}
	}
	return fmt.Errorf("只能读取任务工作目录（%s）内的文件；需要其他位置的内容时用 Bash，它会经过权限确认", clientpath.Clean(s.Root))
}

func describeFileError(path string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("文件不存在：%s", path)
	case errors.Is(err, executor.ErrTooLarge):
		return fmt.Errorf("文件超过 %d MiB，无法整体读取：%s", readFileLimit>>20, path)
	}
	return err
}

func (s *Session) read(ctx context.Context, raw json.RawMessage) ([]content, error) {
	var in struct {
		FilePath string `json:"file_path"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
	}
	if err := decode(raw, &in); err != nil {
		return nil, err
	}
	path, err := s.resolve(in.FilePath)
	if err != nil {
		return nil, err
	}
	if err = s.confine(path); err != nil {
		return nil, err
	}
	exec, err := s.execFor(path)
	if err != nil {
		return nil, err
	}
	data, err := exec.ReadFile(ctx, path, readFileLimit)
	if err != nil {
		return nil, describeFileError(path, err)
	}
	if mime := imageType(data); mime != "" {
		return imageContent(path, data, mime)
	}
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return nil, fmt.Errorf("这是二进制文件，Read 只能读取文本和图片：%s", path)
	}
	if len(data) == 0 {
		return textContent("<文件为空>"), nil
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	start := max(in.Offset, 1)
	limit := in.Limit
	if limit <= 0 {
		limit = readDefaultLines
	}
	if start > len(lines) {
		return nil, fmt.Errorf("文件只有 %d 行，offset %d 超出范围", len(lines), start)
	}
	end := min(start-1+limit, len(lines))
	var out strings.Builder
	shown := start - 1
	for i := start - 1; i < end; i++ {
		line := lines[i]
		if runes := []rune(line); len(runes) > readLineRunes {
			line = string(runes[:readLineRunes]) + "…"
		}
		entry := fmt.Sprintf("%6d\t%s\n", i+1, line)
		if out.Len()+len(entry) > readOutputChars {
			break
		}
		out.WriteString(entry)
		shown = i + 1
	}
	if shown < len(lines) {
		fmt.Fprintf(&out, "\n（文件共 %d 行，这里显示第 %d–%d 行；用 offset 和 limit 继续读取）", len(lines), start, shown)
	}
	return textContent(out.String()), nil
}

// imageType 按文件头识别模型能查看的图片格式，不是图片时返回空。
func imageType(data []byte) string {
	switch mime := http.DetectContentType(data); mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mime
	}
	return ""
}

// imageContent 把图片作为 MCP 图片内容交给模型查看（远程模式下 Agent 验收界面要看截图）。
// 超过模型接受的大小时报错并提示先缩小，WebP 没有内置解码器，只检查字节数。
func imageContent(path string, data []byte, mime string) ([]content, error) {
	if len(data) > readImageBytes {
		return nil, fmt.Errorf("图片有 %d KiB，超过模型能查看的 %d MiB：先缩小或压缩（macOS 可用 sips -Z 1600 <文件>）再读：%s", len(data)>>10, readImageBytes>>20, path)
	}
	if config, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && (config.Width > readImageSide || config.Height > readImageSide) {
		return nil, fmt.Errorf("图片 %d×%d 超过模型能查看的 %d 像素边长：先缩小再读：%s", config.Width, config.Height, readImageSide, path)
	}
	return []content{{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: mime}}, nil
}

// filePerm 沿用已有文件的权限，新文件用 0644。
func filePerm(ctx context.Context, exec executor.Executor, path string) fs.FileMode {
	if info, err := exec.Stat(ctx, path); err == nil {
		return info.Mode.Perm()
	}
	return 0o644
}

func (s *Session) write(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		FilePath string  `json:"file_path"`
		Content  *string `json:"content"`
	}
	if err := decode(raw, &in); err != nil {
		return "", err
	}
	if in.Content == nil {
		return "", errors.New("缺少 content")
	}
	path, err := s.resolve(in.FilePath)
	if err != nil {
		return "", err
	}
	exec, err := s.execFor(path)
	if err != nil {
		return "", err
	}
	if info, err := exec.Stat(ctx, path); err == nil && info.IsDir() {
		return "", fmt.Errorf("这是目录，不能写入：%s", path)
	}
	if err = exec.MkdirAll(ctx, clientpath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err = exec.WriteFile(ctx, path, []byte(*in.Content), filePerm(ctx, exec, path)); err != nil {
		return "", err
	}
	return fmt.Sprintf("已写入 %s（%d 字节）", path, len(*in.Content)), nil
}

func (s *Session) edit(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		FilePath   string `json:"file_path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := decode(raw, &in); err != nil {
		return "", err
	}
	path, err := s.resolve(in.FilePath)
	if err != nil {
		return "", err
	}
	if in.OldString == "" {
		return "", errors.New("old_string 不能为空；新建文件请用 Write")
	}
	if in.OldString == in.NewString {
		return "", errors.New("old_string 与 new_string 相同，没有需要修改的内容")
	}
	exec, err := s.execFor(path)
	if err != nil {
		return "", err
	}
	data, err := exec.ReadFile(ctx, path, readFileLimit)
	if err != nil {
		return "", describeFileError(path, err)
	}
	content := string(data)
	count := strings.Count(content, in.OldString)
	switch {
	case count == 0:
		return "", errors.New("文件中没有找到 old_string；先用 Read 确认当前内容，注意缩进和空白")
	case count > 1 && !in.ReplaceAll:
		return "", fmt.Errorf("old_string 在文件中出现了 %d 次；补充上下文使其唯一，或设置 replace_all", count)
	}
	if in.ReplaceAll {
		content = strings.ReplaceAll(content, in.OldString, in.NewString)
	} else {
		content = strings.Replace(content, in.OldString, in.NewString, 1)
	}
	if err = exec.WriteFile(ctx, path, []byte(content), filePerm(ctx, exec, path)); err != nil {
		return "", err
	}
	return fmt.Sprintf("已修改 %s（替换 %d 处）", path, count), nil
}

func (s *Session) bash(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := decode(raw, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Command) == "" {
		return "", errors.New("缺少 command")
	}
	millis := in.Timeout
	if millis <= 0 {
		millis = bashDefaultMillis
	}
	millis = min(millis, bashMaxMillis)
	shell, args := platform.ShellCommandFor(s.Shell, in.Command, false)
	result, err := s.Exec.Run(ctx, executor.Command{Name: shell, Args: args, Dir: s.Root, Timeout: time.Duration(millis) * time.Millisecond, MaxOutput: bashOutputBytes})
	if err != nil {
		return "", err
	}
	var out strings.Builder
	out.Write(result.Stdout)
	if len(result.Stderr) > 0 {
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			out.WriteString("\n")
		}
		out.Write(result.Stderr)
	}
	if result.Truncated {
		fmt.Fprintf(&out, "\n（输出超过 %d 字节，已截断）", bashOutputBytes)
	}
	switch {
	case result.TimedOut:
		fmt.Fprintf(&out, "\n命令超过 %d 毫秒未结束，已终止", millis)
		return "", errors.New(strings.TrimSpace(out.String()))
	case result.ExitCode != 0:
		fmt.Fprintf(&out, "\n退出码 %d", result.ExitCode)
		return "", errors.New(strings.TrimSpace(out.String()))
	}
	if out.Len() == 0 {
		return "（命令执行成功，没有输出）", nil
	}
	return out.String(), nil
}

func (s *Session) searchRoot(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return s.Root, nil
	}
	root, err := s.resolve(path)
	if err != nil {
		return "", err
	}
	return root, s.confine(root)
}

func (s *Session) glob(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
	}
	if err := decode(raw, &in); err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Pattern) == "" {
		return "", errors.New("缺少 pattern")
	}
	root, err := s.searchRoot(in.Path)
	if err != nil {
		return "", err
	}
	if clientpath.IsAbs(in.Pattern) {
		// 绝对路径的模式按其中不含通配符的目录前缀限制。
		prefix := in.Pattern
		if index := strings.IndexAny(prefix, "*?[{"); index >= 0 {
			prefix = clientpath.Dir(prefix[:index+1])
		}
		if err = s.confine(clientpath.Clean(prefix)); err != nil {
			return "", err
		}
	}
	exec, err := s.execFor(root)
	if err != nil {
		return "", err
	}
	result, err := exec.Glob(ctx, executor.GlobQuery{Root: root, Pattern: in.Pattern})
	if err != nil {
		return "", err
	}
	if len(result.Paths) == 0 {
		return "没有匹配的文件", nil
	}
	text := strings.Join(result.Paths, "\n")
	if result.Truncated {
		text += "\n（结果过多，只列出最近修改的一部分；请缩小范围）"
	}
	return text, nil
}

func (s *Session) grep(ctx context.Context, raw json.RawMessage) (string, error) {
	var in struct {
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		Glob       string `json:"glob"`
		OutputMode string `json:"output_mode"`
		IgnoreCase bool   `json:"-i"`
		HeadLimit  int    `json:"head_limit"`
	}
	if err := decode(raw, &in); err != nil {
		return "", err
	}
	if in.Pattern == "" {
		return "", errors.New("缺少 pattern")
	}
	root, err := s.searchRoot(in.Path)
	if err != nil {
		return "", err
	}
	exec, err := s.execFor(root)
	if err != nil {
		return "", err
	}
	result, err := exec.Grep(ctx, executor.GrepQuery{Root: root, Pattern: in.Pattern, Glob: in.Glob, IgnoreCase: in.IgnoreCase, Mode: in.OutputMode, Limit: in.HeadLimit})
	if err != nil {
		return "", err
	}
	if len(result.Lines) == 0 {
		return "没有匹配", nil
	}
	text := strings.Join(result.Lines, "\n")
	if result.Truncated {
		text += "\n（结果已达上限，后面还有匹配；请缩小范围或调大 head_limit）"
	}
	return text, nil
}
