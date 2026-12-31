package protocol

import (
	"path/filepath"
	"testing"
)

// The name of a folder is taken from paths of every connected computer, whichever system this one runs.
func TestPathName(t *testing.T) {
	for _, c := range []struct{ path, want string }{
		{`C:\Users\ann\src\shop`, "shop"},
		{`C:\Users\ann\src\shop\`, "shop"},
		{"D:/work/shop", "shop"},
		{`C:\`, `\`},
		{`\\nas\projects\shop`, "shop"},
		{"/home/ann/shop", "shop"},
		{"/home/ann/shop/", "shop"},
		{"/", string(filepath.Separator)},
		{"", "."},
	} {
		if got := PathName(c.path); got != c.want {
			t.Errorf("PathName(%q) = %q, want %q", c.path, got, c.want)
		}
	}
	if filepath.Separator == '/' {
		if got := PathName(`/home/ann/a\b`); got != `a\b` {
			t.Errorf(`the name of /home/ann/a\b is %q`, got)
		}
	}
	if got := WorkspacePlaceholderTitle("", `C:\src\shop`); got != "shop" {
		t.Errorf("the title of a workspace on Windows is %q", got)
	}
}
