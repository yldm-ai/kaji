//go:build !js

package workspace

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/delimited"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BenchmarkExtractFileLinkTokens500 measures regex file-link extraction across 500 assistant messages.
func BenchmarkExtractFileLinkTokens500(b *testing.B) {
	msgs := make([]string, 500)
	for i := range msgs {
		if i%4 == 0 {
			msgs[i] = fmt.Sprintf("Updated `apps/kaji/internal/ui/workspace/chat_pane.go:120` and `apps/kaji/internal/state/state.go:45` to handle case %d cleanly.", i)
		} else {
			msgs[i] = strings.Repeat("The implementation preserves layout stability and avoids blocking the main UI goroutine during streaming updates. ", 6)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		total := 0
		for _, m := range msgs {
			total += len(ExtractFileLinkTokens(m))
		}
		if total == 0 {
			b.Fatal("expected matches")
		}
	}
}

// BenchmarkPlainDocument500Lines measures building a plain TextView document from a 500-line prompt.
func BenchmarkPlainDocument500Lines(b *testing.B) {
	var sb strings.Builder
	for i := range 500 {
		fmt.Fprintf(&sb, "Line %03d: please inspect the module layout and explain how events flow through the system.\n", i)
	}
	text := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		doc := PlainDocument(text)
		if len(doc.Blocks) != 1 {
			b.Fatalf("got %d blocks", len(doc.Blocks))
		}
	}
}

// BenchmarkComposerCompletions5000Files measures "@" file mention filtering over 5,000 workspace files.
func BenchmarkComposerCompletions5000Files(b *testing.B) {
	files := make([]protocol.FileEntry, 5000)
	for i := range files {
		files[i] = protocol.FileEntry{
			Name: fmt.Sprintf("module_%04d.go", i),
			Path: fmt.Sprintf("apps/kaji/internal/pkg_%02d/sub_%02d/module_%04d.go", i%50, i%20, i),
		}
	}
	files[4990] = protocol.FileEntry{Name: "diff_notes.go", Path: "apps/kaji/internal/ui/workspace/diff_notes.go"}
	files[4995] = protocol.FileEntry{Name: "diff_files.go", Path: "apps/kaji/internal/ui/workspace/diff_files.go"}
	src := completionSources{Files: files}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		got := completions(triggerMention, "Diff_Files", src)
		if len(got) == 0 {
			b.Fatal("expected match")
		}
	}
}

// BenchmarkBrowserConsoleMerge200 measures merging page console lines with user eval lines and flattening words.
func BenchmarkBrowserConsoleMerge200(b *testing.B) {
	page := make([]ConsoleLine, 200)
	for i := range page {
		page[i] = ConsoleLine{
			key:   fmt.Sprintf("page-%d", i+1),
			Text:  fmt.Sprintf("console message line %d (http://localhost:3000/app.js:%d)", i, i+10),
			level: "log",
			At:    float64(1000 + i*10),
		}
	}
	own := make([]ConsoleLine, 20)
	for i := range own {
		own[i] = ConsoleLine{
			key:  fmt.Sprintf("own-%d", i+1),
			Text: fmt.Sprintf("> expr %d", i),
			At:   float64(1005 + i*100),
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		var merged []ConsoleLine
		if i%2 == 0 {
			merged = MergeConsole(nil, page)
		} else {
			merged = MergeConsole(own, page)
		}
		if len(merged) == 0 {
			b.Fatal("expected merged lines")
		}
		if i%8 == 0 {
			_ = consoleWords(merged)
		}
	}
}

// BenchmarkTableColumnsAndReveal measures CSV table column sizing, UTF-16 line offset lookup, and editor reveal selection.
func BenchmarkTableColumnsAndReveal(b *testing.B) {
	var sb strings.Builder
	sb.WriteString("id,name,email,amount,status,region,created_at,updated_at,notes,score\n")
	for i := range 300 {
		fmt.Fprintf(&sb, "%d,User %d,user%d@example.com,%.2f,active,us-east-1,2026-12-01,2026-12-25,regular account note %d,%d\n",
			i, i, i, float64(i)*12.34, i, i%100)
	}
	csvText := sb.String()
	tbl := delimited.Parse(csvText, false)
	lines := strings.Split(csvText, "\n")
	rev := state.EditorReveal{Path: "data.csv", Line: 50, Column: 8, EndLine: 52, EndColumn: 0}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		cols := tableColumns(tbl)
		if len(cols) != 10 {
			b.Fatalf("cols = %d", len(cols))
		}
		_ = lineOffset(csvText, 50, 24)
		_ = revealSelection(rev, len(lines), func(i int) string { return lines[i] })
	}
}

func TestContainsFoldEquivalence(t *testing.T) {
	cases := [][2]string{
		{"apps/kaji/internal/ui/workspace/diff_files.go", "diff_files"},
		{"apps/kaji/internal/ui/workspace/Diff_Files.go", "diff_files"},
		{"apps/kaji/internal/ui/workspace/diff_files.go", ""},
		{"short", "longerquery"},
		{"Café Menu", "café"},
		{"abcABC", "cab"},
		{"abc", "xyz"},
	}
	for _, tc := range cases {
		s, q := tc[0], strings.ToLower(tc[1])
		got := containsFold(s, q)
		want := strings.Contains(strings.ToLower(s), q)
		if got != want {
			t.Errorf("containsFold(%q, %q) = %v, want %v", s, q, got, want)
		}
	}
}

func TestPlainDocumentCases(t *testing.T) {
	for _, text := range []string{"", "single line", "a\nb", "\n", "a\n\nb\n"} {
		doc := PlainDocument(text)
		if len(doc.Blocks) != 1 {
			t.Fatalf("plainDocument(%q): got %d blocks", text, len(doc.Blocks))
		}
	}
	doc := PlainDocument("one\n\ntwo\n")
	if len(doc.Blocks) != 1 {
		t.Fatalf("got %d blocks", len(doc.Blocks))
	}
}

func TestHasToolOutputEquivalence(t *testing.T) {
	zero := 0
	cases := []*protocol.ToolCallDetail{
		nil,
		{},
		{Command: "ls"},
		{OldString: "a"},
		{NewString: "b"},
		{Output: "ok"},
		{ExitCode: &zero},
		{Content: "hello"},
		{RawInput: map[string]any{"q": "go"}},
	}
	for i, d := range cases {
		if got, want := hasToolOutput(d), reviewdata.ToolOutput(d) != ""; got != want {
			t.Errorf("case %d: hasToolOutput = %v, want %v", i, got, want)
		}
	}
}

func TestExtractFileLinkTokensEquivalence(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"plain text without ticks", nil},
		{"unclosed `foo.go", nil},
		{"Updated `apps/kaji/internal/ui/workspace/chat_pane.go:120` and `apps/kaji/internal/state/state.go:45:12`.", []string{"apps/kaji/internal/ui/workspace/chat_pane.go:120", "apps/kaji/internal/state/state.go:45:12"}},
		{"duplicate `a.go` and `a.go` and `http.go` and `b.ts:10`", []string{"a.go", "http.go", "b.ts:10"}},
		{"odd ticks `not a path `real/file.py:9` end", []string{"real/file.py:9"}},
		{"bad ext `foo.exe` and trailing colon `foo.go:` and good `x/y.yaml`", []string{"x/y.yaml"}},
	}
	for _, tc := range cases {
		got := ExtractFileLinkTokens(tc.text)
		if len(got) != len(tc.want) {
			t.Errorf("extractFileLinkTokens(%q) = %v, want %v", tc.text, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("extractFileLinkTokens(%q)[%d] = %q, want %q", tc.text, i, got[i], tc.want[i])
			}
		}
	}
	if got := DiffLanguageForPath("pkg/mod_00/file_001.go"); got != "go" {
		t.Errorf("DiffLanguageForPath(.go) = %q, want go", got)
	}
	if got := DiffLanguageForPath("Makefile"); got != "Makefile" {
		t.Errorf("DiffLanguageForPath(Makefile) = %q, want Makefile", got)
	}
}

func TestCachedAnnotationsByFileParity(t *testing.T) {
	notes := []protocol.ReviewNote{
		{ID: "n1", File: "a.go", Side: protocol.ReviewNoteSideNew, EndLine: 10},
		{ID: "n2", File: "b.go", Side: protocol.ReviewNoteSideOld, EndLine: 3},
		{ID: "n3", File: "a.go", Side: protocol.ReviewNoteSideNew, EndLine: 25},
	}
	byFile := cachedAnnotationsByFile(notes)
	if len(byFile) != 2 || len(byFile["a.go"]) != 2 || len(byFile["b.go"]) != 1 {
		t.Fatalf("unexpected byFile: %+v", byFile)
	}
	if got := cachedAnnotationsByFile(notes); len(got["a.go"]) != 2 || got["a.go"][0].ID != "n1" || got["a.go"][1].Line != 25 || got["b.go"][0].ID != "n2" {
		t.Fatalf("cache hit mismatch: %+v", got)
	}
	// Fresh slice with updated notes invalidates cache cleanly.
	updated := []protocol.ReviewNote{{ID: "n4", File: "c.go", Side: protocol.ReviewNoteSideNew, EndLine: 7}}
	byFile2 := cachedAnnotationsByFile(updated)
	if len(byFile2) != 1 || len(byFile2["c.go"]) != 1 || byFile2["c.go"][0].ID != "n4" {
		t.Fatalf("cache invalidation mismatch: %+v", byFile2)
	}
}

func TestPass4WorkspaceParity(t *testing.T) {
	// 1. orderDiffFiles preserves staged + unstaged pairs under the same path.
	files := []protocol.CheckoutDiffFile{
		{Path: "b.go", Staged: false},
		{Path: "a.go", Staged: true},
		{Path: "a.go", Staged: false},
		{Path: "gen.pb.go", Generated: true},
	}
	ordered := orderDiffFiles(files, nil)
	if len(ordered) != 4 || ordered[0].Path != "a.go" || !ordered[0].Staged || ordered[1].Path != "a.go" || ordered[1].Staged || ordered[2].Path != "b.go" || ordered[3].Path != "gen.pb.go" {
		t.Fatalf("unexpected orderDiffFiles: %+v", ordered)
	}

	// 2. isFileLinkPathByte table parity across all 256 byte values.
	for c := 0; c < 256; c++ {
		b := byte(c)
		want := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.' || b == '/' || b == '-'
		if got := isFileLinkPathByte(b); got != want {
			t.Errorf("isFileLinkPathByte(%d) = %v, want %v", c, got, want)
		}
	}

	// 3. SWAR isASCIIString parity.
	for _, s := range []string{"", "short", strings.Repeat("abcdefgh", 5), strings.Repeat("abcdefgh", 4) + "é", "日本語" + strings.Repeat("a", 16)} {
		want := true
		for i := 0; i < len(s); i++ {
			if s[i] >= 0x80 {
				want = false
				break
			}
		}
		if got := IsASCIIString(s); got != want {
			t.Errorf("isASCIIString(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestPass8WorkspaceParity(t *testing.T) {
	// 1. orderDiffFilesPerm parity vs orderDiffFiles across duplicates, custom importance order, and generated files.
	files := []protocol.CheckoutDiffFile{
		{Path: "pkg/z.go", Staged: false, Additions: 2},
		{Path: "pkg/a.go", Staged: true, Additions: 3},
		{Path: "pkg/a.go", Staged: false, Additions: 1},
		{Path: "gen/api.pb.go", Generated: true, Additions: 100},
		{Path: "cmd/main.go", Staged: false, Additions: 5},
	}
	for _, order := range [][]string{nil, {"cmd/main.go", "pkg/z.go"}} {
		want := orderDiffFiles(files, order)
		perm := orderDiffFilesPerm(files, order)
		if len(perm) != len(want) {
			t.Fatalf("perm len = %d, want %d", len(perm), len(want))
		}
		for i, idx := range perm {
			if files[idx] != want[i] {
				t.Fatalf("order=%v idx %d: got %+v, want %+v", order, i, files[idx], want[i])
			}
		}
	}

	// 2. VisibleDiffFiles permutation cache hit (content edit) and invalidation (path/generated change).
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	defer cx.Dispose()
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
	s.DiffFiles.Set(files)
	vis := VisibleDiffFiles(cx, s, NewGeneratedLoads(cx))
	got0 := vis.Get()
	want0 := orderDiffFiles(files, nil)
	if !diffFilesEqual(got0, want0) {
		t.Fatalf("initial VisibleDiffFiles mismatch")
	}
	filesEdit := append([]protocol.CheckoutDiffFile(nil), files...)
	filesEdit[1].Additions = 99
	filesEdit[1].NewContent = "updated"
	s.DiffFiles.Set(filesEdit)
	got1 := vis.Get()
	want1 := orderDiffFiles(filesEdit, nil)
	if !diffFilesEqual(got1, want1) {
		t.Fatalf("VisibleDiffFiles after content edit mismatch")
	}
	filesAdded := append(append([]protocol.CheckoutDiffFile(nil), filesEdit...), protocol.CheckoutDiffFile{Path: "aaa.go", Additions: 1})
	s.DiffFiles.Set(filesAdded)
	got2 := vis.Get()
	want2 := orderDiffFiles(filesAdded, nil)
	if !diffFilesEqual(got2, want2) {
		t.Fatalf("VisibleDiffFiles after path add mismatch")
	}

	// 3. EqualReviewComment parity vs reflect.DeepEqual.
	now := time.Now().UTC().Truncate(time.Second)
	n1 := protocol.ReviewNote{ID: "n1", WorkspaceID: "ws", File: "a.go", StartLine: 1, EndLine: 2, Body: "fix", CreatedAt: now}
	n2 := n1
	n2.Body = "fix2"
	th1 := protocol.PRThread{ID: "t1", Path: "a.go", Line: 10, Comments: []protocol.PRTimelineItem{{ID: "c1", Body: "hi", CreatedAt: now}}}
	th2 := protocol.PRThread{ID: "t1", Path: "a.go", Line: 10, Comments: []protocol.PRTimelineItem{{ID: "c1", Body: "hi", CreatedAt: now}}}
	th3 := protocol.PRThread{ID: "t1", Path: "a.go", Line: 10, Comments: []protocol.PRTimelineItem{{ID: "c1", Body: "bye", CreatedAt: now}}}
	pairs := [][2]state.ReviewComment{
		{{Note: &n1}, {Note: &n1}},
		{{Note: &n1}, {Note: &n2}},
		{{Thread: &th1}, {Thread: &th2}},
		{{Thread: &th1}, {Thread: &th3}},
		{{Note: &n1}, {Thread: &th1}},
	}
	for i, p := range pairs {
		if got, want := EqualReviewComment(p[0], p[1]), reflect.DeepEqual(p[0], p[1]); got != want {
			t.Errorf("EqualReviewComment pair %d = %v, want %v", i, got, want)
		}
	}

	// 5. OutlineLevel consistency with top-level computation.
	hs := []textview.Heading{{Anchor: "a", Level: 2}, {Anchor: "b", Level: 4}, {Anchor: "c", Level: 3}}
	top := 6
	for _, x := range hs {
		top = min(top, x.Level)
	}
	for _, h := range hs {
		if got, want := h.Level-top, OutlineLevel(hs, h); got != want {
			t.Errorf("heading %q depth = %d, want %d", h.Anchor, got, want)
		}
	}
}

func TestDiffFilesViewViewportWindowing(t *testing.T) {
	makeFiles := func(n int) []protocol.CheckoutDiffFile {
		out := make([]protocol.CheckoutDiffFile, n)
		for i := range out {
			out[i] = protocol.CheckoutDiffFile{
				Path:       fmt.Sprintf("pkg/file_%03d.go", i),
				Status:     "modified",
				Additions:  2,
				Deletions:  1,
				OldContent: "package pkg\nfunc a() {}\n",
				NewContent: "package pkg\nfunc b() {}\n",
			}
		}
		return out
	}

	// Small stack (<= diffLazyMinFiles) mounts all files eagerly.
	smallFiles := makeFiles(6)
	smallApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.DiffFiles.Set(smallFiles)
		hooks := DiffStackHooks{
			Nav:      &DiffNav{Stack: &core.Ref{}, Hunks: map[*DiffFileHunks]bool{}},
			Scrolled: core.NewSignal(cx, false),
			Top:      &core.Ref{},
		}
		return DiffFilesView(cx, s, s.DiffFiles.Get, nil, DiffNoteHooks{}, hooks)
	}, nsgotest.Size(1000, 600), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	smallApp.WaitFor("id:diff-file-pkg/file_005.go >> id:diff-viewer", 3*time.Second)

	// Large stack (> diffLazyMinFiles) mounts initial visible files, keeps far-offscreen files as placeholders, and mounts an offscreen file when selected via the tree.
	largeFiles := makeFiles(30)
	var s *state.AppState
	largeApp := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.DiffFiles.Set(largeFiles)
		hooks := DiffStackHooks{
			Nav:      &DiffNav{Stack: &core.Ref{}, Hunks: map[*DiffFileHunks]bool{}},
			Scrolled: core.NewSignal(cx, false),
			Top:      &core.Ref{},
		}
		return DiffFilesView(cx, s, s.DiffFiles.Get, nil, DiffNoteHooks{}, hooks)
	}, nsgotest.Size(1000, 600), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	largeApp.WaitFor("id:diff-file-pkg/file_000.go >> id:diff-viewer", 3*time.Second)
	largeApp.WaitFor("id:diff-file-pkg/file_029.go", 3*time.Second)
	if largeApp.Exists("id:diff-file-pkg/file_029.go >> id:diff-viewer") {
		t.Fatal("expected far-offscreen file_029 diff-viewer to be deferred until scrolled/selected")
	}
	// Selecting file_029 mounts its diff-viewer immediately.
	largeApp.Post(func() { s.SelectedDiffPath.Set("pkg/file_029.go") })
	largeApp.WaitFor("id:diff-file-pkg/file_029.go >> id:diff-viewer", 3*time.Second)
}

func TestPass10WorkspaceParity(t *testing.T) {
	// 1. EqualSwarm and EqualSwarmTask parity vs reflect.DeepEqual.
	now := time.Now().UTC().Truncate(time.Second)
	stop := protocol.TurnLimit{Kind: protocol.LimitSwarmCost}
	sw1 := protocol.SwarmInfo{
		ID: "sw-1", CallerSessionID: "se-1", MaxWorkers: 4,
		Budget: protocol.SwarmBudget{CostUSD: 1.25, MaxCostUSD: 10, Minutes: 3.5, MaxMinutes: 30, Stop: &stop},
		Tasks: []protocol.SwarmTaskState{
			{TaskID: "t1", Title: "Done", State: protocol.SwarmStateDone},
			{TaskID: "t2", Title: "Wait low", State: protocol.SwarmStateWaiting, Priority: 1, NotBefore: &now},
			{TaskID: "t3", Title: "Wait high", State: protocol.SwarmStateWaiting, Priority: 5},
			{TaskID: "t4", Title: "Run", State: protocol.SwarmStateRunning, SessionID: "se-2"},
		},
	}
	sw2 := sw1
	sw2.Tasks = append([]protocol.SwarmTaskState(nil), sw1.Tasks...)
	stopCopy := stop
	sw2.Budget.Stop = &stopCopy
	nowCopy := now
	sw2.Tasks[1].NotBefore = &nowCopy
	sw3 := sw2
	sw3.Tasks = append([]protocol.SwarmTaskState(nil), sw2.Tasks...)
	sw3.Tasks[3].State = protocol.SwarmStateDone

	if got, want := EqualSwarm(sw1, sw2), reflect.DeepEqual(sw1, sw2); got != want {
		t.Errorf("EqualSwarm(same) = %v, want %v", got, want)
	}
	if got, want := EqualSwarm(sw1, sw3), reflect.DeepEqual(sw1, sw3); got != want {
		t.Errorf("EqualSwarm(diff) = %v, want %v", got, want)
	}
	sorted := SwarmTasks(sw1)
	if len(sorted) != 4 || sorted[0].TaskID != "t4" || sorted[1].TaskID != "t3" || sorted[2].TaskID != "t2" || sorted[3].TaskID != "t1" {
		t.Fatalf("unexpected SwarmTasks order: %+v", sorted)
	}

	// 2. completions matchForgeItem parity for numeric and non-numeric queries.
	forge := []protocol.ForgeItem{
		{Kind: protocol.ForgeItemIssue, Number: 12, Title: "Fix parser crash"},
		{Kind: protocol.ForgeItemIssue, Number: 120, Title: "Add cache"},
		{Kind: protocol.ForgeItemChangeRequest, Number: 45, Title: "Refactor diff tree"},
	}
	gotNum := completions(triggerForge, "12", completionSources{Forge: forge})
	if len(gotNum) != 2 || gotNum[0].Forge.Number != 12 || gotNum[1].Forge.Number != 120 {
		t.Fatalf("numeric forge completions = %+v", gotNum)
	}
	gotWord := completions(triggerForge, "Diff", completionSources{Forge: forge})
	if len(gotWord) != 1 || gotWord[0].Forge.Number != 45 {
		t.Fatalf("word forge completions = %+v", gotWord)
	}

	// 3. DiffFilesView tree single-file line-count update keeps file + ancestor folder totals in sync.
	files := []protocol.CheckoutDiffFile{
		{Path: "pkg/a/one.go", Status: "modified", Additions: 2, Deletions: 1, OldContent: "a\n", NewContent: "b\n"},
		{Path: "pkg/a/two.go", Status: "modified", Additions: 3, Deletions: 2, OldContent: "c\n", NewContent: "d\n"},
		{Path: "pkg/b/three.go", Status: "added", Additions: 5, Deletions: 0, OldContent: "", NewContent: "e\n"},
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.DiffFiles.Set(files)
		hooks := DiffStackHooks{
			Nav:      &DiffNav{Stack: &core.Ref{}, Hunks: map[*DiffFileHunks]bool{}},
			Scrolled: core.NewSignal(cx, false),
			Top:      &core.Ref{},
		}
		return DiffFilesView(cx, s, s.DiffFiles.Get, nil, DiffNoteHooks{}, hooks)
	}, nsgotest.Size(1000, 600), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.WaitFor("id:diff-file-tree >> text:+10", 3*time.Second)

	// Update only pkg/a/one.go additions 2 -> 9 (folder pkg/a total 5 -> 12, folder pkg total 10 -> 17).
	updated := append([]protocol.CheckoutDiffFile(nil), files...)
	updated[0].Additions = 9
	updated[0].NewContent = "b2\n"
	app.Post(func() { s.DiffFiles.Set(updated) })
	app.WaitFor("id:diff-file-tree >> text:+17", 3*time.Second)
	app.WaitFor("id:diff-file-tree >> text:+12", 3*time.Second)
	app.WaitFor("id:diff-file-tree >> text:+9", 3*time.Second)

	// Structural change (add a new file) rebuilds tree cleanly.
	added := append(append([]protocol.CheckoutDiffFile(nil), updated...), protocol.CheckoutDiffFile{
		Path: "pkg/b/four.go", Status: "added", Additions: 7, Deletions: 0, NewContent: "f\n",
	})
	app.Post(func() { s.DiffFiles.Set(added) })
	app.WaitFor("id:diff-file-tree >> text:four.go", 3*time.Second)
}

func BenchmarkSwarmEqualAndSort(b *testing.B) {
	now := time.Now().UTC().Truncate(time.Second)
	tasks := make([]protocol.SwarmTaskState, 64)
	states := []string{protocol.SwarmStateRunning, protocol.SwarmStateWaiting, protocol.SwarmStateDone}
	for i := range tasks {
		tasks[i] = protocol.SwarmTaskState{
			TaskID:    fmt.Sprintf("task-%03d", i),
			Title:     fmt.Sprintf("Task %d", i),
			State:     states[i%3],
			Priority:  i % 10,
			NotBefore: &now,
		}
	}
	sw1 := protocol.SwarmInfo{ID: "sw-1", CallerSessionID: "se-1", MaxWorkers: 8, Tasks: tasks}
	sw2 := sw1
	sw2.Tasks = append([]protocol.SwarmTaskState(nil), tasks...)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !EqualSwarm(sw1, sw2) {
			b.Fatal("expected equal")
		}
		sorted := SwarmTasks(sw1)
		if len(sorted) != len(tasks) {
			b.Fatal("unexpected len")
		}
	}
}
