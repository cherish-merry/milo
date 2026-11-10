package server

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 飞书连接器用到的 lark-cli 不随客户端打包：首次连接前从飞书官方发布页下载固定版本的压缩包，
// 按下表的 SHA-256 校验后解出 lark-cli，放进数据目录的私有 bin（见 lark_cli.go），Milo 和之后启动的任务都从 PATH 找到它。
// 升级 lark-cli 时同时更新版本号和下表（来自官方发布的 checksums.txt）。

const larkCLIVersion = "1.0.97"

var larkCLIChecksums = map[string]string{
	"darwin-arm64":  "64e856a05c8dfdac5dbecd316766e4b05299f230f54833b674a623df3ac13f1c",
	"darwin-amd64":  "1f5d3899138bc058662a027d0034ed69d21287d83322993afc01fee559b78de0",
	"linux-arm64":   "2dec3e362ecce05b535854a0205035bb4ccdb72dbbed9a321890c2089da16bc5",
	"linux-amd64":   "7ce11848724f0b0bc8204012140adbf76fe7c1fc8abd41c1878bc97b7228126b",
	"windows-arm64": "4fef85e999fc54de1234b0bb622766f096870db2b86a396545e01a4156abfb3b",
	"windows-amd64": "88ee81ec73be12432b2297df010098b5069e5ff0403123e1cd308ad0061f1397",
}

// larkCLISources 依次尝试：官方 GitHub 发布页，以及同一份发布在 npmmirror 上的镜像。内容都按上表校验。
var larkCLISources = []string{
	"https://github.com/larksuite/cli/releases/download/v%[1]s/%[2]s",
	"https://registry.npmmirror.com/-/binary/lark-cli/v%[1]s/%[2]s",
}

const (
	larkArchiveLimit = 200 << 20
	larkBinaryLimit  = 400 << 20
)

// connectorInstall 记录 Milo 安装的 lark-cli，存放在 <数据目录>/connectors/feishu/installed.json。
type connectorInstall struct {
	Source      string    `json:"source"`
	Version     string    `json:"version"`
	Digest      string    `json:"digest"`
	Platform    string    `json:"platform"`
	InstalledAt time.Time `json:"installed_at"`
}

func connectorPlatform() string { return runtime.GOOS + "-" + runtime.GOARCH }

// larkArchiveExt 是官方发布包的格式：Windows 是 zip，其余平台是 tar.gz。
func larkArchiveExt(platform string) string {
	if strings.HasPrefix(platform, "windows-") {
		return ".zip"
	}
	return ".tar.gz"
}

func (s *Service) feishuInstallPath() string {
	return filepath.Join(s.DataDir, "connectors", "feishu", "installed.json")
}

// feishuInstalled 返回 Milo 的安装记录；可执行文件已不在时记录无效。
func (s *Service) feishuInstalled() (connectorInstall, bool) {
	var record connectorInstall
	data, err := os.ReadFile(s.feishuInstallPath())
	if err != nil || json.Unmarshal(data, &record) != nil || larkBinDir == "" {
		return connectorInstall{}, false
	}
	info, err := os.Lstat(filepath.Join(larkBinDir, larkBinaryName))
	if err != nil || !info.Mode().IsRegular() {
		return connectorInstall{}, false
	}
	return record, true
}

// installFeishu 下载本机平台的官方 lark-cli，校验通过后安装到数据目录。
func (s *Service) installFeishu(w http.ResponseWriter, r *http.Request) {
	zh := strings.HasPrefix(r.Header.Get("Accept-Language"), "zh")
	if larkBinDir == "" {
		writeError(w, http.StatusInternalServerError, errors.New(text(zh, "无法创建连接器目录。", "Unable to create the connector directory.")))
		return
	}
	platform := connectorPlatform()
	sum, ok := larkCLIChecksums[platform]
	if !ok {
		writeError(w, http.StatusNotFound, errors.New(text(zh, "飞书命令行工具不支持本机平台（"+platform+"），请手动安装 lark-cli 后重试。", "The Feishu CLI does not support this platform ("+platform+"). Install lark-cli manually and try again.")))
		return
	}
	c := s.feishu
	c.mu.Lock()
	if c.installing {
		c.mu.Unlock()
		writeError(w, http.StatusConflict, errors.New(text(zh, "正在安装，请稍候。", "Installation is already in progress.")))
		return
	}
	c.installing = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.installing = false
		c.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	source, err := installLarkCLI(ctx, platform, sum)
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New(text(zh, "安装飞书命令行工具失败：", "Unable to install the Feishu CLI: ")+err.Error()))
		return
	}
	record := connectorInstall{Source: source, Version: larkCLIVersion, Digest: "sha256:" + sum, Platform: platform, InstalledAt: s.Now().UTC()}
	if data, err := json.MarshalIndent(record, "", "  "); err == nil {
		_ = os.WriteFile(s.feishuInstallPath(), data, 0o600)
	}
	s.feishu.forgetStatus()
	writeJSON(w, http.StatusOK, s.feishuConnectorState(r.Context()))
}

// installLarkCLI 依次从各个来源下载压缩包，第一份校验通过的解出 lark-cli 并原子替换；返回实际使用的地址。
func installLarkCLI(ctx context.Context, platform, sum string) (string, error) {
	ext := larkArchiveExt(platform)
	name := "lark-cli-" + larkCLIVersion + "-" + platform + ext
	var failures []string
	for _, pattern := range larkCLISources {
		source := fmt.Sprintf(pattern, larkCLIVersion, name)
		err := installLarkCLIFrom(ctx, source, sum, ext)
		if err == nil {
			return source, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		failures = append(failures, err.Error())
	}
	return "", errors.New(strings.Join(failures, "; "))
}

func installLarkCLIFrom(ctx context.Context, source, sum, ext string) error {
	archive, err := os.CreateTemp(larkBinDir, ".lark-cli-*"+ext)
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New("download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download returned HTTP %d", resp.StatusCode)
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(archive, hash), io.LimitReader(resp.Body, larkArchiveLimit+1))
	if err != nil {
		return errors.New("download interrupted")
	}
	if n > larkArchiveLimit {
		return errors.New("download is too large")
	}
	if hex.EncodeToString(hash.Sum(nil)) != sum {
		return errors.New("checksum mismatch")
	}
	if ext == ".zip" {
		return extractLarkCLIZip(archive, n)
	}
	if _, err = archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return extractLarkCLI(archive)
}

// extractLarkCLIZip 从 Windows 的 zip 发布包里取出 lark-cli.exe。
func extractLarkCLIZip(archive io.ReaderAt, size int64) error {
	reader, err := zip.NewReader(archive, size)
	if err != nil {
		return errors.New("invalid archive")
	}
	for _, file := range reader.File {
		if !file.Mode().IsRegular() || path.Base(path.Clean(strings.ReplaceAll(file.Name, `\`, "/"))) != larkBinaryName {
			continue
		}
		entry, err := file.Open()
		if err != nil {
			return errors.New("invalid archive")
		}
		defer entry.Close()
		return replaceLarkCLI(entry)
	}
	return errors.New(larkBinaryName + " was not found in the archive")
}

// extractLarkCLI 从 tar.gz 发布包里取出名为 lark-cli 的普通文件。
func extractLarkCLI(archive io.Reader) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return errors.New("invalid archive")
	}
	defer gz.Close()
	reader := tar.NewReader(gz)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return errors.New("lark-cli was not found in the archive")
		}
		if err != nil {
			return errors.New("invalid archive")
		}
		if header.Typeflag != tar.TypeReg || path.Base(path.Clean(header.Name)) != larkBinaryName {
			continue
		}
		return replaceLarkCLI(reader)
	}
}

// replaceLarkCLI 先写同目录临时文件，再改名替换已安装的 lark-cli。
func replaceLarkCLI(content io.Reader) error {
	part, err := os.CreateTemp(larkBinDir, ".lark-cli-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(part.Name())
	n, err := io.Copy(part, io.LimitReader(content, larkBinaryLimit+1))
	if closeErr := part.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n > larkBinaryLimit {
		return errors.New("lark-cli is too large")
	}
	if err = os.Chmod(part.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(part.Name(), filepath.Join(larkBinDir, larkBinaryName))
}
