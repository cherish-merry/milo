package server

import (
	"reflect"
	"strings"
	"testing"
)

func TestOpenFileCommand(t *testing.T) {
	cases := []struct {
		goos   string
		reveal bool
		name   string
		args   []string
	}{
		{"darwin", false, "/usr/bin/open", []string{"/w/a & b.md"}},
		{"darwin", true, "/usr/bin/open", []string{"-R", "/w/a & b.md"}},
		{"windows", false, "rundll32.exe", []string{"url.dll,FileProtocolHandler", "/w/a & b.md"}},
		{"linux", true, "xdg-open", []string{"/w"}},
	}
	for _, c := range cases {
		command, ok := openFileCommand(c.goos, "/w/a & b.md", c.reveal)
		if !ok || command.Name != c.name || !reflect.DeepEqual(command.Args, c.args) {
			t.Fatalf("%s reveal=%v: %+v", c.goos, c.reveal, command)
		}
	}
	if _, ok := openFileCommand("plan9", "/w/a", false); ok {
		t.Fatal("unsupported system should not get a command")
	}
	if !executableExtensions[".command"] || !executableExtensions[".exe"] || executableExtensions[".pdf"] {
		t.Fatal("executable file types should only be revealed")
	}
}

func TestExternalURL(t *testing.T) {
	valid := []string{
		"http://127.0.0.1:8766",
		"https://example.com/a?b=1&c=2",
		"  https://example.com/path  ",
	}
	for _, raw := range valid {
		if got, err := externalURL(raw); err != nil || got == "" {
			t.Fatalf("valid URL %q: %q, %v", raw, got, err)
		}
	}
	invalid := []string{"", "javascript:alert(1)", "file:///C:/secret.txt", "ftp://example.com", "http://", "https:///path", "http://example.com/" + strings.Repeat("x", 4090)}
	for _, raw := range invalid {
		if got, err := externalURL(raw); err == nil {
			t.Fatalf("invalid URL %q should be rejected, got %q", raw, got)
		}
	}
}
