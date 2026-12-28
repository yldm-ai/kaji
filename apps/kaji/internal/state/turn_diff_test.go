package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func promptRow(seq int64, turnID, text, from, to string, stat *protocol.TurnDiffStat) protocol.TimelineRow {
	return protocol.TimelineRow{Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: turnID, Text: text, CheckpointRef: from, EndCheckpointRef: to, TurnDiff: stat}}
}

func TestTurnDiffsListsCheckpointedTurnsNewestFirst(t *testing.T) {
	stat := &protocol.TurnDiffStat{Additions: 3, Deletions: 1, Files: 2}
	rows := []protocol.TimelineRow{
		promptRow(1, "turn-a", "first\nmore", "s1", "e1", stat),
		{Sequence: 2, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, TurnID: "turn-a", Text: "done"}},
		// A turn whose end checkpoint failed is no longer comparable once a later turn exists.
		promptRow(3, "turn-b", "second", "s2", "", nil),
		// Turns without a checkpoint (outside git) and retired turns are left out.
		promptRow(4, "turn-c", "third", "", "", nil),
		{Sequence: 5, Retired: true, Item: protocol.TimelineItem{Type: protocol.TimelineUserMessage, TurnID: "turn-r", CheckpointRef: "sr"}},
		promptRow(6, "turn-d", "running", "s4", "", nil),
	}
	got := TurnDiffs(rows)
	if len(got) != 2 {
		t.Fatalf("turns = %+v, want 2", got)
	}
	if got[0].TurnID != "turn-d" || !got[0].Running() || got[0].Number != 2 || got[0].FromRef != "s4" {
		t.Fatalf("latest = %+v", got[0])
	}
	if got[1].TurnID != "turn-a" || got[1].Running() || got[1].Number != 1 || got[1].Prompt != "first" || got[1].ToRef != "e1" || got[1].Stat != stat || got[1].PromptSeq != 1 {
		t.Fatalf("first = %+v", got[1])
	}
}

// A page read after a reconnect and the first live row behind it can come before anything is worked out again.
func TestTurnsOfAPageBeforeALiveRow(t *testing.T) {
	var s *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	live := func(seq int64) {
		s.applyStreamEvent(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: "se-1", Row: &protocol.TimelineRow{SessionID: "se-1", Epoch: 1, Sequence: seq, Item: protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "on it"}}})
	}
	s.SelectedSessionID.Set("se-1")
	first := promptRow(1, "turn-a", "first", "s1", "e1", nil)
	s.TimelineSignal("se-1").Set([]protocol.TimelineRow{first})
	live(2)
	if turns := s.DiffReview.Turns.Get(); len(turns) != 1 {
		t.Fatalf("turns = %+v, want the first", turns)
	}
	s.Scope.Batch(func() {
		s.TimelineSignal("se-1").Set([]protocol.TimelineRow{first, promptRow(3, "turn-b", "second", "s3", "", nil)})
		live(4)
	})
	if turns := s.DiffReview.Turns.Get(); len(turns) != 2 || turns[0].TurnID != "turn-b" {
		t.Fatalf("turns = %+v, want the one of the page as well", turns)
	}
}

func TestReconcileTurnSelection(t *testing.T) {
	turns := []TurnDiff{{TurnID: "turn-b"}, {TurnID: "turn-a"}}
	if got := ReconcileTurnSelection("turn-a", turns); got != "turn-a" {
		t.Fatalf("kept selection = %q", got)
	}
	// A rewind retired the selected turn: the scope goes back to the latest turn.
	if got := ReconcileTurnSelection("turn-z", turns); got != "" {
		t.Fatalf("gone selection = %q, want latest", got)
	}
	if got := ReconcileTurnSelection("", nil); got != "" {
		t.Fatalf("latest selection = %q", got)
	}
}

func TestDiffFileFingerprintFollowsContent(t *testing.T) {
	f := protocol.CheckoutDiffFile{Path: "a.go", Status: "modified", NewContent: "package a\n"}
	// git hash-object of "package a\n".
	if got, want := DiffFileFingerprint(f), "2a93cdef549545101b086408d9ee767fda0c02c2"; got != want {
		t.Fatalf("fingerprint = %q, want %q", got, want)
	}
	same := f
	same.Additions = 9
	if DiffFileFingerprint(same) != DiffFileFingerprint(f) {
		t.Fatal("fingerprint changed without a content change")
	}
	changed := f
	changed.NewContent = "package a\n\nfunc A() {}\n"
	if DiffFileFingerprint(changed) == DiffFileFingerprint(f) {
		t.Fatal("fingerprint kept across a content change")
	}
	deleted := protocol.CheckoutDiffFile{Path: "a.go", Status: "deleted", Deletions: 1, Patch: "-package a\n"}
	if DiffFileFingerprint(deleted) == DiffFileFingerprint(protocol.CheckoutDiffFile{Path: "a.go", Status: "deleted", Deletions: 2, Patch: "-package a\n-x\n"}) {
		t.Fatal("deleted files with different patches share a fingerprint")
	}
	// A deferred new file keeps its fingerprint when the turn ends and it turns from untracked to added, so its loaded diff stays shown.
	untracked := protocol.CheckoutDiffFile{Path: "gen.pb.go", Status: "untracked", Additions: 304, Deferred: true}
	added := untracked
	added.Status = "added"
	if DiffFileFingerprint(untracked) != DiffFileFingerprint(added) {
		t.Fatal("an untracked file and the same file added have different fingerprints")
	}
	// Loading a deferred file, or leaving a loaded one out as the diff grows, is not a change of it. An edit is, though its line counts stay the same.
	left := protocol.CheckoutDiffFile{Path: "a.go", Status: "modified", Additions: 1, Deletions: 1, Deferred: true, OldBlob: "0a", NewBlob: DiffFileFingerprint(f)}
	if DiffFileFingerprint(left) != DiffFileFingerprint(f) {
		t.Fatal("a file has another fingerprint while its contents are left out")
	}
	edited := left
	edited.NewBlob = DiffFileFingerprint(changed)
	if DiffFileFingerprint(edited) == DiffFileFingerprint(left) {
		t.Fatal("an edit of a deferred file kept its fingerprint")
	}
	gone := protocol.CheckoutDiffFile{Path: "a.go", Status: "deleted", Deletions: 1, OldContent: "package a\n", Patch: "-package a\n"}
	if DiffFileFingerprint(gone) != DiffFileFingerprint(protocol.CheckoutDiffFile{Path: "a.go", Status: "deleted", Deletions: 1, Deferred: true, OldBlob: DiffFileFingerprint(f)}) || DiffFileFingerprint(gone) == DiffFileFingerprint(f) {
		t.Fatal("a deleted file's fingerprint does not follow the text it had")
	}
}

func TestPruneOldestKeepsNewest(t *testing.T) {
	m := map[string]DiffViewedMark{}
	for i := 0; i < diffReviewMaxEntries+5; i++ {
		m[string(rune('a'+i%26))+string(rune('0'+i/26))] = DiffViewedMark{At: int64(i)}
	}
	got := pruneOldest(m, func(v DiffViewedMark) int64 { return v.At })
	if len(got) != diffReviewMaxEntries {
		t.Fatalf("kept %d, want %d", len(got), diffReviewMaxEntries)
	}
	for _, v := range got {
		if v.At < 5 {
			t.Fatalf("kept an old entry at %d", v.At)
		}
	}
}

// Whichever answer comes first, the live diff or the refresh, selects the first file, and later ones keep what the user selected.
func TestTheFirstAnswerSelectsTheFirstFile(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	})
	files := []protocol.CheckoutDiffFile{{Path: "alpha.go"}, {Path: "beta.go"}}
	show := func(files []protocol.CheckoutDiffFile) string {
		app.Post(func() {
			s.DiffReview.Show(protocol.CheckoutDiffRequest{Cwd: "/w"}, protocol.CheckoutDiffResponse{Files: files})
		})
		app.Settle()
		return s.SelectedDiffPath.GetUntracked()
	}
	if got := show(nil); got != "" {
		t.Errorf("without files %q is selected", got)
	}
	if got := show(files); got != "alpha.go" {
		t.Errorf("the first answer selects %q", got)
	}
	app.Post(func() { s.SelectedDiffPath.Set("beta.go") })
	if got := show(files); got != "beta.go" {
		t.Errorf("an update selects %q", got)
	}
	if got := show(files[:1]); got != "alpha.go" {
		t.Errorf("without the selected file %q is selected", got)
	}
	app.Post(func() { s.DiffReview.clear() })
	if got := show(files[1:]); got != "beta.go" {
		t.Errorf("another scope without the selected file selects %q", got)
	}
	// A file that is selected before its changes are there waits for them.
	app.Post(func() { s.SelectedDiffPath.Set("gamma.go") })
	if got := show(files); got != "gamma.go" {
		t.Errorf("a file that has not come yet gives way to %q", got)
	}
}
