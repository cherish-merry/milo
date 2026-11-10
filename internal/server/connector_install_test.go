package server

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func zipArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, body := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractLarkCLIZip(t *testing.T) {
	previousDir, previousName := larkBinDir, larkBinaryName
	t.Cleanup(func() { larkBinDir, larkBinaryName = previousDir, previousName })
	larkBinDir, larkBinaryName = t.TempDir(), "lark-cli.exe"

	archive := zipArchive(t, map[string]string{"README.md": "readme", "LICENSE": "license", "lark-cli.exe": "binary"})
	if err := extractLarkCLIZip(bytes.NewReader(archive), int64(len(archive))); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(larkBinDir, "lark-cli.exe"))
	if err != nil || string(got) != "binary" {
		t.Fatalf("installed lark-cli.exe = %q, %v", got, err)
	}

	archive = zipArchive(t, map[string]string{"README.md": "readme"})
	if err := extractLarkCLIZip(bytes.NewReader(archive), int64(len(archive))); err == nil {
		t.Fatal("an archive without lark-cli.exe should be rejected")
	}
}

func TestLarkArchiveExt(t *testing.T) {
	for platform, want := range map[string]string{"windows-amd64": ".zip", "windows-arm64": ".zip", "darwin-arm64": ".tar.gz", "linux-amd64": ".tar.gz"} {
		if got := larkArchiveExt(platform); got != want {
			t.Errorf("larkArchiveExt(%q) = %q, want %q", platform, got, want)
		}
		if _, ok := larkCLIChecksums[platform]; !ok {
			t.Errorf("no checksum for %s", platform)
		}
	}
}
