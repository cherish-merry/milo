package task

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
)

// 对话附件先暂存在数据目录，随消息发送时再移入任务元数据目录，Agent 按工作目录相对路径读取。
const MaxChatFiles = 10
const MaxChatFileBytes = 100 << 20

// 暂存超过一天仍未随消息发送的附件视为放弃的草稿。
const stagedUploadTTL = 24 * time.Hour

type ChatFile struct {
	// ID 只在请求里引用暂存附件；入库后清空，改用 Path。
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	Size      int64  `json:"size,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

var ErrChatUploadMissing = errors.New("附件已失效，请重新上传")

func safeUploadName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == ':' {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	name = strings.TrimLeft(name, ".")
	if name == "" {
		name = "file"
	}
	for len(name) > 180 {
		ext := filepath.Ext(name)
		if len(ext) > 16 {
			ext = ""
		}
		stem := strings.TrimSuffix(name, ext)
		_, size := utf8.DecodeLastRuneInString(stem)
		name = stem[:len(stem)-size] + ext
	}
	return name
}

func (f *Store) stagedUploadDir(id string) (string, error) {
	if !runner.UUIDPattern.MatchString(id) {
		return "", errors.New("invalid upload ID")
	}
	return filepath.Join(f.Root, "uploads", id), nil
}

// StageChatUpload 保存一个待发送附件，返回供消息引用的 ID。
func (f *Store) StageChatUpload(name, mediaType string, content io.Reader) (ChatFile, error) {
	f.pruneStagedUploads()
	id := f.NewID()
	dir, err := f.stagedUploadDir(id)
	if err != nil {
		return ChatFile{}, err
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return ChatFile{}, err
	}
	name = safeUploadName(name)
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return ChatFile{}, err
	}
	size, err := io.Copy(file, io.LimitReader(content, MaxChatFileBytes+1))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	switch {
	case err != nil:
	case size == 0:
		err = errors.New("不能上传空文件")
	case size > MaxChatFileBytes:
		err = fmt.Errorf("单个附件不能超过 %d MiB", MaxChatFileBytes>>20)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return ChatFile{}, err
	}
	if len(mediaType) > 120 {
		mediaType = ""
	}
	return ChatFile{ID: id, Name: name, Size: size, MediaType: mediaType}, nil
}

func (f *Store) pruneStagedUploads() {
	root := filepath.Join(f.Root, "uploads")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := f.Now().Add(-stagedUploadTTL)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) && runner.UUIDPattern.MatchString(entry.Name()) {
			_ = os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
}

func (f *Store) stagedUpload(id string) (string, os.FileInfo, error) {
	dir, err := f.stagedUploadDir(id)
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].Type().IsRegular() {
		return "", nil, ErrChatUploadMissing
	}
	info, err := entries[0].Info()
	if err != nil {
		return "", nil, ErrChatUploadMissing
	}
	return filepath.Join(dir, entries[0].Name()), info, nil
}

// ValidateChatFiles 在启动执行前确认引用的暂存附件都还在。
func (f *Store) ValidateChatFiles(files []ChatFile) error {
	if len(files) > MaxChatFiles {
		return fmt.Errorf("一条消息最多 %d 个附件", MaxChatFiles)
	}
	seen := map[string]bool{}
	for _, file := range files {
		if seen[file.ID] {
			return errors.New("duplicate attachment")
		}
		seen[file.ID] = true
		if _, _, err := f.stagedUpload(file.ID); err != nil {
			return err
		}
	}
	return nil
}

// AttachChatFiles 把暂存附件移入任务元数据目录下的 uploads/，返回相对执行目录的路径。
// 暂存区在服务端，任务目录可能在用户设备上，所以统一分块写过去再删掉暂存文件。
func (f *Store) AttachChatFiles(t *Task, files []ChatFile) ([]ChatFile, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if err := f.ValidateChatFiles(files); err != nil {
		return nil, err
	}
	document, err := f.taskDocumentPath(t)
	if err != nil {
		return nil, err
	}
	workspace, err := f.TaskExecutionDirectory(t)
	if err != nil {
		return nil, err
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return nil, err
	}
	// 单个附件最大 100 MiB，跨设备写入给足时间。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	target := filepath.Join(filepath.Dir(document), "uploads")
	if err = ex.MkdirAll(ctx, target, 0o755); err != nil {
		return nil, err
	}
	attached := make([]ChatFile, 0, len(files))
	for _, file := range files {
		source, info, err := f.stagedUpload(file.ID)
		if err != nil {
			return attached, err
		}
		dest, err := copyToWorkspace(ctx, ex, source, target, info.Name())
		if err != nil {
			return attached, err
		}
		_ = os.Remove(source)
		_ = os.Remove(filepath.Dir(source))
		rel, err := filepath.Rel(workspace, dest)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel = dest
		}
		attached = append(attached, ChatFile{Name: info.Name(), Path: filepath.ToSlash(rel), Size: info.Size(), MediaType: file.MediaType})
	}
	return attached, nil
}

const uploadChunk = 4 << 20

// copyToWorkspace 在目标目录下以不重名的文件名独占创建，再分块追加内容。中途失败会留下不完整的文件，
// 但附件不会登记到消息里，Agent 不会被告知它的存在。
func copyToWorkspace(ctx context.Context, ex executor.Executor, source, dir, name string) (string, error) {
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	buffer := make([]byte, uploadChunk)
	n, err := io.ReadFull(in, buffer)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return "", err
	}
	first := append([]byte(nil), buffer[:n]...)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	dest := filepath.Join(dir, name)
	for i := 2; ; i++ {
		err = ex.CreateFile(ctx, dest, first, 0o644)
		if !errors.Is(err, fs.ErrExist) {
			break
		}
		dest = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
	}
	if err != nil {
		return "", err
	}
	for {
		n, err = in.Read(buffer)
		if n > 0 {
			if appendErr := ex.AppendFile(ctx, dest, buffer[:n]); appendErr != nil {
				return "", appendErr
			}
		}
		if err == io.EOF {
			return dest, nil
		}
		if err != nil {
			return "", err
		}
	}
}

// chatFilesNote 告诉 Agent 本条消息附带的文件已保存在哪里；用户原文保持不变。
func chatFilesNote(files []ChatFile, locale string) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	english := strings.HasPrefix(strings.ToLower(locale), "en")
	if english {
		b.WriteString("(Attachments from the user, saved relative to the working directory; read them when needed:")
	} else {
		b.WriteString("（用户随消息上传了附件，已保存在工作目录中，需要时直接读取：")
	}
	for _, file := range files {
		fmt.Fprintf(&b, "\n- `%s` (%s)", file.Path, humanBytes(file.Size))
	}
	if english {
		b.WriteString(")")
	} else {
		b.WriteString("）")
	}
	return b.String()
}

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
