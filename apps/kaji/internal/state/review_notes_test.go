package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReviewCommentsPromptRangesAndMarks(t *testing.T) {
	contents := map[string]string{"app.go": "a\nb\nc\nd\ne\n"}
	got := protocol.ReviewCommentsPrompt("Review:", []protocol.ReviewNote{
		{File: "app.go", StartLine: 1, EndLine: 2, Body: "Merge these"},
		{File: "app.go", StartLine: 0, EndLine: 0, Side: protocol.ReviewNoteSideOld, Body: "Keep the old check"},
		{File: "app.go", StartLine: 3, EndLine: 3, Outdated: true, Body: "Was here"},
	}, contents)
	want := "Review:\n\n" +
		"- `app.go:2-3`: Merge these\n  ```\n  1 | a\n  2 | b\n  3 | c\n  4 | d\n  ```\n" +
		"- `app.go:1 (removed lines)`: Keep the old check\n" +
		"- `app.go:4 (outdated)`: Was here\n"
	if got != want {
		t.Fatalf("prompt:\n%q\nwant\n%q", got, want)
	}
}

func TestAnchorReviewNotesFollowsShownDiff(t *testing.T) {
	notes := []protocol.ReviewNote{
		{ID: "new", File: "app.go", StartLine: 0, EndLine: 0, AnchorText: "func run() {"},
		{ID: "old", File: "app.go", StartLine: 0, EndLine: 0, Side: protocol.ReviewNoteSideOld, AnchorText: "func legacy() {"},
		{ID: "gone", File: "app.go", StartLine: 1, EndLine: 1, AnchorText: "missing"},
		{ID: "other", File: "other.go", StartLine: 5, EndLine: 5, AnchorText: "x"},
		{ID: "deferred", File: "api.pb.go", StartLine: 7, EndLine: 7, AnchorText: "y"},
	}
	files := []protocol.CheckoutDiffFile{{Path: "app.go", OldContent: "package app\nfunc legacy() {\n", NewContent: "package app\n\nfunc run() {\n"}, {Path: "api.pb.go", Generated: true, Deferred: true, Additions: 400}}
	got := AnchorReviewNotes(notes, files)
	if got[0].StartLine != 2 || got[0].Outdated {
		t.Fatalf("new side: %+v", got[0])
	}
	if got[1].StartLine != 1 || got[1].Outdated {
		t.Fatalf("old side: %+v", got[1])
	}
	if !got[2].Outdated || got[2].StartLine != 1 {
		t.Fatalf("gone: %+v", got[2])
	}
	if got[3].StartLine != 5 || got[3].Outdated {
		t.Fatalf("file not in the diff: %+v", got[3])
	}
	if got[4].StartLine != 7 || got[4].Outdated {
		t.Fatalf("generated file without contents: %+v", got[4])
	}
	if notes[0].StartLine != 0 || notes[2].Outdated {
		t.Fatal("input notes changed")
	}
}

func TestReviewNotesStateAnchoredIncrementalParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.SelectedWorkspaceID.Set("ws-1")
	notes := []protocol.ReviewNote{
		{ID: "n1", WorkspaceID: "ws-1", File: "a.go", StartLine: 0, EndLine: 0, AnchorText: "func alpha()"},
		{ID: "n2", WorkspaceID: "ws-1", File: "b.go", StartLine: 1, EndLine: 1, AnchorText: "func beta()"},
		{ID: "n3", WorkspaceID: "ws-1", File: "a.go", StartLine: 0, EndLine: 0, Side: protocol.ReviewNoteSideOld, AnchorText: "func oldAlpha()"},
		{ID: "n4", WorkspaceID: "ws-1", File: "c.go", StartLine: 4, EndLine: 4, AnchorText: "func gamma()"},
	}
	s.ReviewNotes.apply(protocol.ReviewNotesUpdate{WorkspaceID: "ws-1", Notes: notes})

	assertMatches := func(step string, files []protocol.CheckoutDiffFile) []protocol.ReviewNote {
		t.Helper()
		s.DiffFiles.Set(files)
		got := s.ReviewNotes.Anchored()
		want := AnchorReviewNotes(notes, files)
		if !slices.Equal(got, want) {
			t.Fatalf("%s:\ngot  %+v\nwant %+v", step, got, want)
		}
		return got
	}

	// Step 1: initial anchor across a.go and b.go (c.go absent).
	files1 := []protocol.CheckoutDiffFile{
		{Path: "a.go", OldContent: "pkg\nfunc oldAlpha()\n", NewContent: "pkg\nfunc alpha()\n"},
		{Path: "b.go", NewContent: "pkg\nfunc beta()\n"},
	}
	a1 := assertMatches("initial", files1)

	// Step 2: edit a.go in a way that does NOT move anchors -> must reuse slice with zero new allocation.
	files2 := []protocol.CheckoutDiffFile{
		{Path: "a.go", OldContent: "pkg\nfunc oldAlpha()\n", NewContent: "pkg\nfunc alpha()\n// trailing comment\n"},
		{Path: "b.go", NewContent: "pkg\nfunc beta()\n"},
	}
	a2 := assertMatches("content-change-same-lines", files2)
	if len(a1) != len(a2) || (len(a1) > 0 && &a1[0] != &a2[0]) {
		t.Fatalf("expected prevAnchored slice reuse when re-anchored notes are unchanged")
	}

	// Step 3: edit only a.go to shift alpha() down by 2 lines while b.go stays untouched.
	files3 := []protocol.CheckoutDiffFile{
		{Path: "a.go", OldContent: "pkg\nfunc oldAlpha()\n", NewContent: "pkg\n\n\nfunc alpha()\n"},
		{Path: "b.go", NewContent: "pkg\nfunc beta()\n"},
	}
	a3 := assertMatches("single-file-shift", files3)
	if a3[0].StartLine != 3 || a3[1].StartLine != 1 {
		t.Fatalf("unexpected lines after shift: %+v", a3)
	}

	// Step 4: a.go becomes deferred and c.go appears with gamma() on line 2.
	files4 := []protocol.CheckoutDiffFile{
		{Path: "a.go", Deferred: true},
		{Path: "b.go", NewContent: "pkg\nfunc beta()\n"},
		{Path: "c.go", NewContent: "pkg\n\nfunc gamma()\n"},
	}
	assertMatches("deferred-and-added-file", files4)

	// Step 5: b.go disappears from diff -> reverts to daemon line.
	files5 := []protocol.CheckoutDiffFile{
		{Path: "c.go", NewContent: "pkg\n\nfunc gamma()\n"},
	}
	assertMatches("removed-file", files5)
}
