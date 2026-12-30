//go:build !js

package providers

import "testing"

func TestSameFolderOnWindows(t *testing.T) {
	for _, c := range []struct {
		dir, want string
		same      bool
	}{
		{`c:\work\app`, `C:\Work\App`, true},
		{`C:/Work/App/`, `C:\Work\App`, true},
		{`\\NAS\Share\App`, `\\nas\share\app`, true},
		{`C:\Work\App2`, `C:\Work\App`, false},
		{`D:\Work\App`, `C:\Work\App`, false},
		{`/work/app/`, `/work/app`, true},
		{`/work/App`, `/work/app`, false},
		{`C:\Work\App`, ``, true},
	} {
		if got := sameFolder(c.dir, c.want); got != c.same {
			t.Errorf("sameFolder(%q, %q) = %v", c.dir, c.want, got)
		}
	}
}
