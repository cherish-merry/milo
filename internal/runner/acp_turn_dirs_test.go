package runner

import (
	"path/filepath"
	"testing"
)

func TestWithinDirs(t *testing.T) {
	work := filepath.Join(t.TempDir(), "work")
	dirs := []string{work}
	outside := filepath.Join(t.TempDir(), "outside")
	cases := []struct {
		paths []string
		want  bool
	}{
		{[]string{filepath.Join(work, "task.json")}, true},
		{[]string{filepath.Join(work, "deliverables", "a.md"), filepath.Join(work, "b")}, true},
		{[]string{filepath.Join(work, "..", "task.json")}, false},
		{[]string{filepath.Join(work, "a"), outside}, false},
		{[]string{filepath.Join("work", "a")}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := withinDirs(c.paths, dirs); got != c.want {
			t.Errorf("withinDirs(%v) = %v, want %v", c.paths, got, c.want)
		}
	}
	if withinDirs([]string{filepath.Join(work, "a")}, nil) {
		t.Error("no task dirs should allow nothing")
	}
}
