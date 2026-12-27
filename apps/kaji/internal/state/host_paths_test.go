package state

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A file is named with the separator of the computer it is on, not with that of the device the app runs on.
func TestPathsUseTheSeparatorOfTheirComputer(t *testing.T) {
	s, _, _ := newPromptTestState(t)
	for dir, sep := range map[string]string{"/home/dev/app": "/", `C:\src\app`: `\`} {
		p := protocol.Project{ID: "p", Path: dir}
		_, attachment := s.projectUpload("local", p, "notes.txt", "text/plain")
		got := attachment(nil).Path
		if base := got[len(dir):]; got[:len(dir)] != dir || base[:1] != sep || len(splitAny(base)) < 3 || base != joinWith(sep, splitAny(base)) {
			t.Errorf("an upload to %s is named %q", dir, got)
		}
	}
	for _, c := range []struct{ cwd, entry, want string }{
		{"/home/dev/app", "cmd/main.go", "/home/dev/app/cmd/main.go"},
		{"/home/dev/app", "/home/dev/lib/lib.go", "/home/dev/lib/lib.go"},
		{"/home/dev/app", "", "/home/dev/app"},
		{`C:\src\app`, "cmd/main.go", `C:\src\app\cmd\main.go`},
		{`C:\src\app`, "D:/lib/lib.go", `D:\lib\lib.go`},
	} {
		if got := FullPath(protocol.Workspace{Cwd: c.cwd}, c.entry); got != c.want {
			t.Errorf("%q in %s is %q, want %q", c.entry, c.cwd, got, c.want)
		}
	}
}

func splitAny(p string) []string {
	var out []string
	for i, start := 1, 1; i <= len(p); i++ {
		if i == len(p) || p[i] == '/' || p[i] == '\\' {
			out, start = append(out, p[start:i]), i+1
		}
	}
	return out
}

func joinWith(sep string, parts []string) (out string) {
	for _, p := range parts {
		out += sep + p
	}
	return out
}
