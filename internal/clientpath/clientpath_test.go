package clientpath

import "testing"

// 这些断言与运行测试的系统无关：路径形态由字符串本身决定，所以 Windows 和 Linux 上结果一致。
func TestIsAbs(t *testing.T) {
	cases := map[string]bool{
		`C:\Users\alice`:     true,
		`C:/Users/alice`:     true,
		`\\server\share\dir`: true,
		`\\?\C:\verylong`:    true,
		`/home/alice`:        true,
		`relative/path`:      false,
		`C:relative`:         false,
		`C:`:                 false,
		``:                   false,
	}
	for path, want := range cases {
		if got := IsAbs(path); got != want {
			t.Errorf("IsAbs(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestClean(t *testing.T) {
	cases := map[string]string{
		`C:\work\\sub\..\a.txt`:     `C:\work\a.txt`,
		`c:/work/./a.txt`:           `C:\work\a.txt`,
		`C:\..\..\a.txt`:            `C:\a.txt`,
		`C:\`:                       `C:\`,
		`C:..\a`:                    `C:..\a`,
		`C:a\..\..`:                 `C:..`,
		`C:a\..`:                    `C:.`,
		`\\server\share\..\..\x`:    `\\x`,
		`\\?\C:\work\..\x`:          `\\?\C:\x`,
		`/home/alice/../bob/./a.go`: `/home/bob/a.go`,
		``:                          `.`,
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJoin(t *testing.T) {
	cases := []struct{ base, rel, want string }{
		{`C:\Users\alice`, `project\file.txt`, `C:\Users\alice\project\file.txt`},
		{`C:\Users\alice`, `project/file.txt`, `C:\Users\alice\project\file.txt`},
		{`C:\Users\alice\`, `..\bob`, `C:\Users\bob`},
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
		{`c:\Work\a.txt`, `C:\work`, true},
		{`C:/work/a.txt`, `C:\work\`, true},
		{`C:\a.txt`, `C:\`, true},
		{`C:\workspace\a.txt`, `C:\work`, false},
		{`C:\work\..\other\a.txt`, `C:\work`, false},
		{`D:\work\a.txt`, `C:\work`, false},
		{`/work/a.txt`, `C:\work`, false},
		{`C:\work\a.txt`, `/work`, false},
		{`/home/alice/a.txt`, `/home/alice`, true},
		{`/home/alice/a.txt`, `/`, true},
		{`/home/alice2/a.txt`, `/home/alice`, false},
		{`/home/Alice/a.txt`, `/home/alice`, false},
	}
	for _, c := range cases {
		if got := Within(c.path, c.root); got != c.want {
			t.Errorf("Within(%q, %q) = %v, want %v", c.path, c.root, got, c.want)
		}
	}
}

func TestDirAndBase(t *testing.T) {
	cases := []struct{ path, dir, base string }{
		{`C:\work\sub\a.txt`, `C:\work\sub`, `a.txt`},
		{`C:\a.txt`, `C:\`, `a.txt`},
		{`C:\`, `C:\`, `C:\`},
		{`C:\work\`, `C:\`, `work`},
		{`\\server\share\a`, `\\server\share`, `a`},
		{`/home/alice/a.txt`, `/home/alice`, `a.txt`},
	}
	for _, c := range cases {
		if got := Dir(c.path); got != c.dir {
			t.Errorf("Dir(%q) = %q, want %q", c.path, got, c.dir)
		}
		if got := Base(c.path); got != c.base {
			t.Errorf("Base(%q) = %q, want %q", c.path, got, c.base)
		}
	}
}
