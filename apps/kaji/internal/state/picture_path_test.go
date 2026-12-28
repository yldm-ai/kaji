package state

import "testing"

func TestPathInFolder(t *testing.T) {
	for _, c := range []struct{ cwd, path, want string }{
		{"/work", ".kaji/a.png", ".kaji/a.png"},
		{"/work", "/work/.kaji/a.png", ".kaji/a.png"},
		{"/work/", "/work/.kaji/a.png", ".kaji/a.png"},
		{"/work", "/workspace/a.png", "/workspace/a.png"},
		{`C:\work`, `C:\work\a.png`, "a.png"},
		{`C:\work`, `C:\work2\a.png`, `C:\work2\a.png`},
	} {
		if got := PathInFolder(c.cwd, c.path); got != c.want {
			t.Errorf("%s in %s is %s, want %s", c.path, c.cwd, got, c.want)
		}
	}
}
