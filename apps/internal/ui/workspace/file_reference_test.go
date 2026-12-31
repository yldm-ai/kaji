//go:build !js

package workspace

import (
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRevealSelection(t *testing.T) {
	text := []string{"package a", "", "func 水() {}", "}"}
	at := func(line, column int) editor.Position { return editor.Position{Line: line, Column: column} }
	for name, c := range map[string]struct {
		reveal       state.EditorReveal
		anchor, head editor.Position
	}{
		"search match":              {state.EditorReveal{Line: 3, Column: 5, Length: 1}, at(2, 5), at(2, 6)},
		"line":                      {state.EditorReveal{Line: 3, EndLine: 3}, at(2, 0), at(2, 11)},
		"line and column":           {state.EditorReveal{Line: 3, Column: 5, EndLine: 3}, at(2, 5), at(2, 11)},
		"column past the line":      {state.EditorReveal{Line: 1, Column: 40, EndLine: 1}, at(0, 0), at(0, 9)},
		"lines":                     {state.EditorReveal{Line: 1, EndLine: 3}, at(0, 0), at(2, 11)},
		"range with columns":        {state.EditorReveal{Line: 1, Column: 8, EndLine: 3, EndColumn: 4}, at(0, 8), at(2, 4)},
		"empty line":                {state.EditorReveal{Line: 2, EndLine: 2}, at(1, 0), at(1, 0)},
		"past the end of the file":  {state.EditorReveal{Line: 90, EndLine: 90}, at(3, 0), at(3, 1)},
		"ends past the end of file": {state.EditorReveal{Line: 3, EndLine: 90}, at(2, 0), at(3, 1)},
	} {
		got := revealSelection(c.reveal, len(text), func(i int) string { return text[i] })
		if got.Anchor != c.anchor || got.Head != c.head {
			t.Errorf("%s selects %+v, want %+v to %+v", name, got, c.anchor, c.head)
		}
	}
}

func TestNamedFilesOfAllKindsAreFound(t *testing.T) {
	for text, want := range map[string][]string{
		"`out/chart.png`, `IMG_1.JPG`, `report.pdf`, `prices.xlsx`, `day.csv` and `demo.mp4`": {"out/chart.png", "IMG_1.JPG", "report.pdf", "prices.xlsx", "day.csv", "demo.mp4"},
		"`http_client.go:7` but not `http://example.com/a.html`":                              {"http_client.go:7"},
		"`app/(shop)/[...slug]/page.tsx`, `src/routes/+page.svelte` and `@types/a.d.ts`":      {"app/(shop)/[...slug]/page.tsx", "src/routes/+page.svelte", "@types/a.d.ts"},
		"见 `文档/说明.md:3` 和 `docs/Überblick.md`":                                                {"文档/说明.md:3", "docs/Überblick.md"},
		"`会话`在说明.md`状态`里":                                                                     nil,
		"```\ngo build\n```\nwrites `图表.png`":                                                 {"图表.png"},
		"`go run cmd/main.go`, `open(a.md`, `me@example.md`, `*.go` and `fmt.Println`":        nil,
	} {
		if got := ExtractFileLinkTokens(text); !slices.Equal(got, want) {
			t.Errorf("%s: found %q, want %q", text, got, want)
		}
	}
}

func TestReferencesWithRangesAreFound(t *testing.T) {
	text := "See `pkg/a.go:12-20`, `pkg/a.go#L4`, `App.swift:3:7` and `10:30`."
	want := []string{"pkg/a.go:12-20", "pkg/a.go#L4", "App.swift:3:7"}
	if got := ExtractFileLinkTokens(text); !slices.Equal(got, want) {
		t.Errorf("found %s, want %s", strings.Join(got, ", "), strings.Join(want, ", "))
	}
}

// The actions of a reference go by the paths of the workspace's computer: a Windows file outside the workspace is not in its file tree, whatever this device runs.
func TestReferencesOnAWindowsComputer(t *testing.T) {
	var actions []referenceAction
	link := chatview.Link{Kind: chatview.LinkFile}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		st.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Title: "Main", Cwd: `C:\src\app`}})
		st.SelectedWorkspaceID.Set("ws-1")
		actions = referenceActions(cx, st, func() chatview.Link { return link })
		return core.View{}
	}, nsgotest.Size(400, 300), nsgotest.Idiom(core.IdiomDesktop))
	action := func(id string) referenceAction {
		return actions[slices.IndexFunc(actions, func(a referenceAction) bool { return a.id == id })]
	}
	for p, want := range map[string]struct {
		inside bool
		full   string
	}{"cmd/main.go": {true, `C:\src\app\cmd\main.go`}, "D:/lib/lib.go": {false, `D:\lib\lib.go`}} {
		link.Path = p
		if got := action("reveal").shown(); got != want.inside {
			t.Errorf("%s can be shown in the file tree: %v", p, got)
		}
		app.Post(action("copy-path").run)
		app.Settle()
		if app.Clipboard != want.full {
			t.Errorf("the path copied of %s is %q, want %q", p, app.Clipboard, want.full)
		}
	}
}

func TestPictureOfAWindowsComputerGoesByItsFile(t *testing.T) {
	if got := PictureName(nil, protocol.SessionAttachment{Path: `C:\src\app\plan.png`}); got != "plan.png" {
		t.Errorf("the picture is called %q", got)
	}
}
