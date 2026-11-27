package runner

import "testing"

func TestWithinDirs(t *testing.T) {
	dirs := []string{"/data/tasks/x/work"}
	cases := []struct {
		paths []string
		want  bool
	}{
		{[]string{"/data/tasks/x/work/task.json"}, true},
		{[]string{"/data/tasks/x/work/deliverables/a.md", "/data/tasks/x/work/b"}, true},
		{[]string{"/data/tasks/x/work/../task.json"}, false},
		{[]string{"/data/tasks/x/work/a", "/etc/hosts"}, false},
		{[]string{"work/a"}, false},
		{nil, false},
	}
	for _, c := range cases {
		if got := withinDirs(c.paths, dirs); got != c.want {
			t.Errorf("withinDirs(%v) = %v, want %v", c.paths, got, c.want)
		}
	}
	if withinDirs([]string{"/data/tasks/x/work/a"}, nil) {
		t.Error("no task dirs should allow nothing")
	}
}
