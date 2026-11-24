// Package storage 提供数据目录里记录的通用存储工具：原子写、记录锁、标识校验和生成。
package storage

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/milo-dev/milo/internal/platform"
)

// NewUUID 生成随机的 v4 UUID。
func NewUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex.EncodeToString(b[:4]), hex.EncodeToString(b[4:6]), hex.EncodeToString(b[6:8]), hex.EncodeToString(b[8:10]), hex.EncodeToString(b[10:]))
}

// ValidID 判断标识能否安全地用作单级目录名。
func ValidID(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.Base(s) == s && !strings.ContainsAny(s, "/\\\x00") && strings.TrimSpace(s) == s
}

var slugSeparator = regexp.MustCompile(`[^a-z0-9._-]+`)

// Slug 把名称或标识压成可做目录名的小写短串；全是中文等非 ASCII 字符时返回空串。
func Slug(value string) string {
	slug := strings.Trim(slugSeparator.ReplaceAllString(strings.ToLower(strings.TrimSpace(value)), "-"), "-._")
	if len(slug) > 48 {
		slug = strings.TrimRight(slug[:48], "-._")
	}
	return slug
}

// SyncWrite 先写临时文件并落盘，再原子替换目标文件。
func SyncWrite(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp-" + NewUUID()
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		file.Close()
		if !ok {
			os.Remove(tmp)
		}
	}()
	if _, err = file.Write(data); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = platform.Rename(tmp, path); err != nil {
		return err
	}
	if err = platform.SyncDir(filepath.Dir(path)); err != nil {
		return err
	}
	ok = true
	return nil
}
