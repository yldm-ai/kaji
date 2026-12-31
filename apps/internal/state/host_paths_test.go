package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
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

// The folder of a Windows computer is called by its name on every device, and its project holds it.
func TestAWindowsFolderIsCalledByItsName(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	toast := func(what string, show func()) {
		t.Helper()
		app.Post(show)
		app.Settle()
		if !app.Exists("text:"+what) || app.Exists(`text:C:\src`) {
			t.Errorf("no toast says just %q", what)
		}
	}
	toast("shop · make is done", func() {
		s.onTerminalAttention(protocol.TerminalAttentionEvent{WorkspaceID: "none", TerminalID: "t", Cwd: `C:\src\shop`, Body: "make is done"})
	})
	toast("api · tests are done", func() {
		s.onTerminalAttentionOn("other", protocol.TerminalAttentionEvent{WorkspaceID: "none", TerminalID: "t", Cwd: `C:\src\shop\api`, Body: "tests are done"})
	})
	toast("Added 2 items to shop", func() {
		s.endFileCopy(FileCopy{HostID: "other", cwd: `C:\src\shop`}, []string{"a.txt", "b.txt"}, 0, false, false, nil)
	})
	if got := AttachedPicture(protocol.SessionAttachment{Path: `C:\src\shop\plan.png`}, `C:\src\shop`).Name; got != "plan.png" {
		t.Errorf("the picture is called %q", got)
	}
}

func TestAFolderInAWindowsProjectBelongsToIt(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "p-shop", Path: `C:\src\shop`, IsGitRepo: true}, {ID: "p-api", Path: `C:\src\shop\api`}, {ID: "p-root", Path: "/", IsGitRepo: true}}, nil)
	for dir, want := range map[string]string{`C:\src\shop`: "p-shop", `C:\src\shop\web`: "p-shop", "C:/src/shop/web": "p-shop", `C:\src\shop\api\cmd`: "p-api", `C:\src\shopping`: "", "/srv": "p-root", "/": "p-root"} {
		got := ""
		if p := s.projectHolding(dir); p != nil {
			got = p.ID
		}
		if got != want {
			t.Errorf("%s belongs to %q, want %q", dir, got, want)
		}
	}
	s.RememberProjectWorktree(`C:\src\shop`, true)
	if !s.ProjectWorktreePreference(`C:\src\shop\web`) {
		t.Error("a folder in the project did not take the project's choice")
	}
}

func TestCleanHostPath(t *testing.T) {
	for p, want := range map[string]string{
		"/src/shop/": "/src/shop", "/src//shop/../blog": "/src/blog", "/": "/", `/src/a\b`: `/src/a\b`,
		`C:\src\shop\`: `C:\src\shop`, "C:/src/./shop": `C:\src\shop`, `C:\`: `C:\`, "c:/": `c:\`, `\\nas\src\shop\`: `\\nas\src\shop`,
	} {
		if got := cleanHostPath(p); got != want {
			t.Errorf("%s is %s, want %s", p, got, want)
		}
	}
}

// TestTheWorktreeChoiceIsStoredAsTheHostSpellsIt remembers the choice under the path of the project's host, which gives it to clients on other systems and to the command line.
func TestTheWorktreeChoiceIsStoredAsTheHostSpellsIt(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "p-shop", Path: "/src/shop", IsGitRepo: true}, {ID: "p-win", Path: `D:\work\shop`, IsGitRepo: true}}, nil)
	for dir, want := range map[string][]string{
		"/src/shop/web/":    {"/src/shop", "/src/shop/web"},
		"D:/work/shop/web/": {`D:\work\shop`, `D:\work\shop\web`},
		"D:/notes":          {`D:\notes`},
	} {
		if got := s.projectPrefKeys(dir); !slices.Equal(got, want) {
			t.Errorf("%s is kept under %q, want %q", dir, got, want)
		}
	}
	s.RememberProjectWorktree("/src/shop", true)
	if !s.Chat.Preferences.GetUntracked().WorktreeByProject["/src/shop"] {
		t.Errorf("stored %v", s.Chat.Preferences.GetUntracked().WorktreeByProject)
	}
}
