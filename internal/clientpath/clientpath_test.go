package clientpath

import "testing"

// 这些断言与运行测试的系统无关：路径形态由字符串本身决定，所以 Windows 和 Linux 上结果一致。
func TestIsAbs(t *testing.T) {
	cases := map[string]bool{
		`C:\Users\alice`:      true,
		`C:/Users/alice`:      true,
		`\\server\share\dir`:  true,
		`/home/alice`:         true,
		`relative/path`:       false,
		`C:relative`:          false,
		`\\\\?\\C:\\verylong`: true,
		``:                    false,
	}
	for path, want := range cases {
		if got := IsAbs(path); got != want {
			t.Errorf("IsAbs(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestJoin(t *testing.T) {
	cases := []struct{ base, rel, want string }{
		{`C:\Users\alice`, `project\file.txt`, `C:\Users\alice\project\file.txt`},
		{`C:\Users\alice`, `project/file.txt`, `C:\Users\alice\project\file.txt`},
		{`C:\Users\alice`, `D:\other`, `D:\other`},
		{`/home/alice`, `project/file.txt`, `/home/alice/project/file.txt`},
		{`/home/alice`, `/etc/passwd`, `/etc/passwd`},
	}
	for _, c := range cases {
		if got := Join(c.base, c.rel); got != c.want {
			t.Errorf("Join(%q, %q) = %q, want %q", c.base, c.rel, got, c.want)
		}
	}
}

func TestWithin(t *testing.T) {
	cases := []struct {
		path, root string
		want       bool
	}{
		{`C:\work\a.txt`, `C:\work`, true},
		{`C:\work`, `C:\work`, true},
		{`C:\workspace\a.txt`, `C:\work`, false},
		{`C:\work\..\other\a.txt`, `C:\work`, false},
		{`/home/alice/a.txt`, `/home/alice`, true},
		{`/home/alice2/a.txt`, `/home/alice`, false},
	}
	for _, c := range cases {
		if got := Within(c.path, c.root); got != c.want {
			t.Errorf("Within(%q, %q) = %v, want %v", c.path, c.root, got, c.want)
		}
	}
}

func TestCleanAndDir(t *testing.T) {
	if got := Clean(`C:\work\\sub\..\a.txt`); got != `C:\work\a.txt` {
		t.Errorf("Clean = %q", got)
	}
	if got := Dir(`C:\work\sub\a.txt`); got != `C:\work\sub` {
		t.Errorf("Dir = %q", got)
	}
	if got := Dir(`C:\a.txt`); got != `C:\` {
		t.Errorf("Dir root = %q", got)
	}
	if got := Dir(`/home/alice/a.txt`); got != `/home/alice` {
		t.Errorf("Dir posix = %q", got)
	}
}
