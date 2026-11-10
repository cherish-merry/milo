package server

import (
	"encoding/base64"
	"encoding/binary"
	"testing"
	"unicode/utf16"

	"github.com/milo-dev/milo/internal/executor"
)

func TestPowershellEncodedRoundTrip(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(powershellEncoded(windowsFolderPicker))
	if err != nil || len(raw)%2 != 0 {
		t.Fatalf("invalid encoding: %v (%d bytes)", err, len(raw))
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	if got := string(utf16.Decode(units)); got != windowsFolderPicker {
		t.Fatalf("decoded script differs:\n%s", got)
	}
}

func TestFolderPicker(t *testing.T) {
	for goos, want := range map[string]bool{"darwin": true, "windows": true, "linux": false} {
		if _, ok := folderPickerCommand(goos, "/home"); ok != want {
			t.Errorf("folderPickerCommand(%q) available = %v, want %v", goos, ok, want)
		}
	}

	picked := base64.StdEncoding.EncodeToString([]byte(`C:\Users\小明\项目`))
	if got, err := folderPickerPath("windows", []byte(picked+"\r\n")); err != nil || got != `C:\Users\小明\项目` {
		t.Fatalf("windows path = %q, %v", got, err)
	}
	if got, err := folderPickerPath("darwin", []byte("/Users/me/project/\n")); err != nil || got != "/Users/me/project/" {
		t.Fatalf("darwin path = %q, %v", got, err)
	}
	if _, err := folderPickerPath("windows", []byte("")); err == nil {
		t.Fatal("empty output should be an error")
	}

	if !folderPickerCancelled("windows", executor.Result{ExitCode: 2}) || folderPickerCancelled("windows", executor.Result{ExitCode: 1}) {
		t.Fatal("windows cancellation is exit code 2")
	}
	if !folderPickerCancelled("darwin", executor.Result{ExitCode: 1, Stderr: []byte("User canceled. (-128)")}) {
		t.Fatal("darwin cancellation is error -128")
	}
}
