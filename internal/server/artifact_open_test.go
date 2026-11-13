package server

import (
	"reflect"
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
