//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// linkSpace is a workspace next to a folder that does not belong to it.
func linkSpace(t *testing.T) (ws, outside string) {
	t.Helper()
	base := t.TempDir()
	ws, outside = filepath.Join(base, "ws"), filepath.Join(base, "outside")
	mkdirs(t, ws, filepath.Join(outside, "deep"))
	return ws, outside
}

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.Symlink(target, at); err != nil {
		t.Skip("no symbolic links here:", err)
	}
}

func move(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

// writes are the ways to write one file that the static policy may allow.
func writes(ws, rel string) map[string]Verdict {
	return map[string]Verdict{
		"edit":     Classify(Action{Kind: KindEdit, Paths: []string{filepath.Join(ws, rel)}, Cwd: ws}, []string{ws}),
		"touch":    Classify(Action{Kind: KindShell, Command: "touch " + rel, Cwd: ws}, []string{ws}),
		"redirect": Classify(Action{Kind: KindShell, Command: "echo x > " + rel, Cwd: ws}, []string{ws}),
		"build":    Classify(Action{Kind: KindShell, Command: "go build -o " + rel + " .", Cwd: ws}, []string{ws}),
	}
}

// Every write is allowed first, then the links change, and the same write needs a review.
func TestWritesFollowLinksAsTheyAreNow(t *testing.T) {
	for _, tc := range []struct {
		name, rel      string
		before, change func(t *testing.T, ws, outside string)
	}{
		{"the second of two links leads elsewhere", "a/deep/f", func(t *testing.T, ws, _ string) {
			mkdirs(t, filepath.Join(ws, "in", "deep"))
			link(t, "in", filepath.Join(ws, "b"))
			link(t, "b", filepath.Join(ws, "a"))
		}, func(t *testing.T, ws, _ string) {
			move(t, filepath.Join(ws, "b"), filepath.Join(ws, "old"))
			link(t, filepath.Join("..", "outside"), filepath.Join(ws, "b"))
		}},
		{"the folder moves out behind two links", "a/deep/f", func(t *testing.T, ws, _ string) {
			mkdirs(t, filepath.Join(ws, "in", "deep"))
			link(t, "in", filepath.Join(ws, "b"))
			link(t, "b", filepath.Join(ws, "a"))
		}, func(t *testing.T, ws, outside string) {
			move(t, filepath.Join(ws, "in"), filepath.Join(outside, "in"))
			move(t, filepath.Join(ws, "b"), filepath.Join(ws, "old"))
			link(t, filepath.Join("..", "outside", "in"), filepath.Join(ws, "b"))
		}},
		{"a link takes the place of a parent folder", "p/deep/f", func(t *testing.T, ws, _ string) {
			mkdirs(t, filepath.Join(ws, "p", "deep"))
		}, func(t *testing.T, ws, outside string) {
			move(t, filepath.Join(ws, "p"), filepath.Join(outside, "p"))
			link(t, filepath.Join("..", "outside", "p"), filepath.Join(ws, "p"))
		}},
		{"a link appears where nothing was", "n/f", func(*testing.T, string, string) {}, func(t *testing.T, ws, _ string) {
			link(t, filepath.Join("..", "outside"), filepath.Join(ws, "n"))
		}},
		{"a link leads to a file that does not exist", "l", func(*testing.T, string, string) {}, func(t *testing.T, ws, _ string) {
			link(t, filepath.Join("..", "outside", "new"), filepath.Join(ws, "l"))
		}},
		{"links with missing folders in between", "l/x/f", func(*testing.T, string, string) {}, func(t *testing.T, ws, outside string) {
			link(t, "m/a/b", filepath.Join(ws, "l"))
			link(t, "../n/c", filepath.Join(ws, "m"))
			link(t, filepath.Join(outside, "new", "folder"), filepath.Join(filepath.Dir(ws), "n"))
		}},
		{"a link inside a missing folder's target", "l/f", func(*testing.T, string, string) {}, func(t *testing.T, ws, _ string) {
			link(t, "none/../../outside/new", filepath.Join(ws, "l"))
		}},
		{"two links lead to a folder that does not exist", "l/f", func(*testing.T, string, string) {}, func(t *testing.T, ws, outside string) {
			link(t, "m", filepath.Join(ws, "l"))
			link(t, filepath.Join(outside, "new"), filepath.Join(ws, "m"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ws, outside := linkSpace(t)
			tc.before(t, ws, outside)
			for range 2 {
				for how, v := range writes(ws, tc.rel) {
					if v.Outcome != Allow {
						t.Errorf("%s before: %+v", how, v)
					}
				}
			}
			tc.change(t, ws, outside)
			for how, v := range writes(ws, tc.rel) {
				if v.Outcome != Review {
					t.Errorf("%s after: %+v", how, v)
				}
			}
		})
	}
}

func TestLinkToMissingFileInsideStaysAllowed(t *testing.T) {
	ws, _ := linkSpace(t)
	link(t, "new", filepath.Join(ws, "l"))
	for how, v := range writes(ws, "l") {
		if v.Outcome != Allow {
			t.Errorf("%s: %+v", how, v)
		}
	}
}

// The answer names the place where the write creates the file.
func TestResolvePathOfMissingTargets(t *testing.T) {
	ws, outside := linkSpace(t)
	link(t, "m/a/b", filepath.Join(ws, "l"))
	link(t, "../n/c", filepath.Join(ws, "m"))
	link(t, filepath.Join(outside, "new", "folder"), filepath.Join(filepath.Dir(ws), "n"))
	want := filepath.Join(resolvePath(outside), "new", "folder", "c", "a", "b", "x", "f")
	if got := resolvePath(filepath.Join(ws, "l", "x", "f")); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	// The same links, once the folders are there, lead a real write to that place.
	mkdirs(t, filepath.Dir(want))
	if err := os.WriteFile(filepath.Join(ws, "l", "x", "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
}

func TestLinkToMissingCredentialAsks(t *testing.T) {
	ws, outside := linkSpace(t)
	link(t, filepath.Join(outside, ".ssh", "authorized_keys"), filepath.Join(ws, "notes.txt"))
	for how, v := range writes(ws, "notes.txt") {
		if v.Outcome != Ask {
			t.Errorf("%s: %+v", how, v)
		}
	}
}

func TestLinksInACircleAreNotInside(t *testing.T) {
	ws, _ := linkSpace(t)
	link(t, "b", filepath.Join(ws, "a"))
	link(t, "a", filepath.Join(ws, "b"))
	for how, v := range writes(ws, "a") {
		if v.Outcome != Review {
			t.Errorf("%s: %+v", how, v)
		}
	}
}

// A program goes up from where the link leads to, the text of the path from where the link lies.
func TestGoingUpFromALinkNeedsReview(t *testing.T) {
	ws, _ := linkSpace(t)
	mkdirs(t, filepath.Join(ws, "sub"))
	link(t, filepath.Join("..", "outside", "deep"), filepath.Join(ws, "o"))
	link(t, "sub", filepath.Join(ws, "s"))
	for command, want := range map[string]Outcome{
		"touch o/../f":            Review,
		"touch ./o/.././f":        Review,
		"echo x > o/../f":         Review,
		"cp a.go o/../f":          Review,
		"go build -o o/../f .":    Review,
		"go build -o=o/../f .":    Review,
		"cat o/../f":              Review,
		"cd s && touch ../f":      Review,
		"touch sub/../f":          Allow,
		"touch missing/../f":      Allow,
		"cd sub && touch ../f":    Allow,
		"go test ./sub/../sub/x/": Allow,
	} {
		if v := Classify(Action{Kind: KindShell, Command: command, Cwd: ws}, []string{ws}); v.Outcome != want {
			t.Errorf("%q: %+v", command, v)
		}
	}
	raw := ws + "/o/../f"
	if v := Classify(Action{Kind: KindEdit, Paths: []string{raw}, Cwd: ws}, []string{ws}); v.Outcome != Review {
		t.Errorf("edit: %+v", v)
	}
	if v := Classify(Action{Kind: KindRead, Paths: []string{raw}, Cwd: ws}, []string{ws}); v.Outcome != Review {
		t.Errorf("read: %+v", v)
	}
}

// A rule that covers a command with other arguments is made from the links as they are at each request.
func TestCommandRulesFollowLinksAsTheyAreNow(t *testing.T) {
	ws, outside := linkSpace(t)
	mkdirs(t, filepath.Join(ws, "in", "deep"))
	link(t, "in", filepath.Join(ws, "b"))
	link(t, "b", filepath.Join(ws, "a"))
	req := protocol.SessionPermissionRequest{ToolName: "Bash", Command: "pytest " + filepath.Join(ws, "a", "deep")}
	if rules := CommandRules(req, ws); len(rules) != 1 || rules[0] != (protocol.PermissionRule{Command: "pytest"}) {
		t.Fatalf("before: %+v", rules)
	}
	move(t, filepath.Join(ws, "in"), filepath.Join(outside, "in"))
	move(t, filepath.Join(ws, "b"), filepath.Join(ws, "old"))
	link(t, filepath.Join(outside, "in"), filepath.Join(ws, "b"))
	if rules := CommandRules(req, ws); len(rules) != 1 || !rules[0].Exact {
		t.Errorf("after: %+v", rules)
	}
}

// Where everything exists, the result is that of the standard library.
func TestResolvePathLikeTheStandardLibrary(t *testing.T) {
	ws, outside := linkSpace(t)
	mkdirs(t, filepath.Join(ws, "sub", "x"))
	link(t, outside, filepath.Join(ws, "abs"))
	link(t, filepath.Join("sub", "x"), filepath.Join(ws, "rel"))
	link(t, "rel/../x", filepath.Join(ws, "up"))
	link(t, filepath.Join("..", "..", "abs", "deep"), filepath.Join(ws, "sub", "x", "far"))
	for _, rel := range []string{".", "abs", "abs/deep", "rel", "up", "up/far", "rel/far", "sub/x/far"} {
		p := filepath.Join(ws, rel)
		want, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := resolvePath(p); got != want {
			t.Errorf("%s: got %s, want %s", rel, got, want)
		}
		if got, want := resolvePath(filepath.Join(p, "new", "file")), filepath.Join(want, "new", "file"); got != want {
			t.Errorf("%s/new/file: got %s, want %s", rel, got, want)
		}
	}
}

// cp and mv write files that their operands do not name: the one in a folder they are given, and all of a folder they take.
func TestCopiesAreJudgedByWhereTheyLand(t *testing.T) {
	ws, outside := linkSpace(t)
	mkdirs(t, filepath.Join(ws, "in", "deep"), filepath.Join(ws, "tree", "deep"), filepath.Join(ws, "far"), filepath.Join(ws, "plain", "deep"),
		filepath.Join(ws, "kit", ".claude"), filepath.Join(ws, "kits", "one", ".vscode"), filepath.Join(ws, "clone", ".git"), filepath.Join(ws, "shell"))
	for _, f := range []string{"a.txt", "b.txt", "in/b.txt", "tree/deep/a.txt", "plain/a.txt", "plain/deep/c.txt", "kit/x", "shell/.envrc"} {
		if err := os.WriteFile(filepath.Join(ws, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link(t, filepath.Join(outside, "a.txt"), filepath.Join(ws, "in", "a.txt"))
	link(t, filepath.Join(outside, "a.txt"), filepath.Join(ws, "in", "deep", "a.txt"))
	link(t, outside, filepath.Join(ws, "far", "out"))
	for command, want := range map[string]Outcome{
		"cp a.txt in":                        Review,
		"cp a.txt in/":                       Review,
		"cp b.txt a.txt in/":                 Review,
		"cp -R tree/. in":                    Review,
		"cp -R tree/ in":                     Review,
		"cp -RT tree in":                     Review,
		"cp -R far near && touch near/out/x": Review,
		"cp -R kit/. .":                      Review,
		"cp -a kit new":                      Review,
		"cp -r kits new":                     Review,
		"mv kit new":                         Review,
		"cp -r clone new":                    Review,
		"cp -r shell/. .":                    Review,
		"cp a.txt plain":                     Allow,
		"cp b.txt in/":                       Allow,
		"cp a.txt b.txt plain/deep/":         Allow,
		"cp -r plain new":                    Allow,
		"cp -R plain/. .":                    Allow,
		"cp -R plain in":                     Allow,
		"mv plain new":                       Allow,
		"mv a.txt b.txt plain":               Allow,
	} {
		if v := Classify(Action{Kind: KindShell, Command: command, Cwd: ws}, []string{ws}); v.Outcome != want {
			t.Errorf("%q: %+v", command, v)
		}
	}
}
