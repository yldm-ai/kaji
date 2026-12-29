package chatview

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fieldcheck"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func uncachedProjectReading(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) []Entry {
	out := project(rows, display, latestTurnOpen, expanded, pinned, held)
	markReplies(out)
	return out
}

func BenchmarkProjectCollapseTurns_2000Rows_LiveTokenStream(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	tokens := [2]string{"Streaming token A", "Streaming token B"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows[len(rows)-1].Item.Text = tokens[i&1]
		entries := Project(rows, DisplayCollapseTurns, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func BenchmarkPhoneTurns_2000Rows_LiveTokenStream(b *testing.B) {
	rows := makeBenchChatRows(100, 20)
	tokens := [2]string{"Streaming token A", "Streaming token B"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rows[len(rows)-1].Item.Text = tokens[i&1]
		entries := PhoneTurns(rows, true, true, nil)
		if len(entries) == 0 {
			b.Fatal("expected entries")
		}
	}
}

func TestProjectCacheInvalidationAndAccuracy(t *testing.T) {
	rows := makeBenchChatRows(10, 20) // 200 rows (>= minCachedChatRows)
	check := func(label string, r []protocol.TimelineRow, d Display, open bool, exp func(int64) bool, pin func(string) bool, held func(int64, int64) bool) {
		t.Helper()
		got := ProjectReading(r, d, open, exp, pin, held)
		want := uncachedProjectReading(r, d, open, exp, pin, held)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached projection mismatch (got %d, want %d)", label, len(got), len(want))
		}
	}

	// 1. Warm cache and stream tail updates with distinct strings.
	for i := 0; i < 5; i++ {
		rows[len(rows)-1].Item.Text = fmt.Sprintf("streaming token %d", i)
		check("streaming-collapse-turns", rows, DisplayCollapseTurns, true, nil, nil, nil)
		check("streaming-collapse-tools", rows, DisplayCollapseToolCalls, true, nil, nil, nil)
	}

	// 2. Mutate an earlier settled row's text (user message and assistant reply).
	rows[0].Item.Text = "Mutated prompt text"
	check("mutated-settled-prompt", rows, DisplayCollapseTurns, true, nil, nil, nil)
	rows[19].Item.Text = "Mutated reply text"
	check("mutated-settled-reply", rows, DisplayCollapseTurns, true, nil, nil, nil)

	// 3. Mutate an earlier settled row's Detail.FilePath in place (changes Summary.EditedFiles).
	for i := 1; i < 19; i++ {
		if rows[i].Item.Detail != nil && rows[i].Item.Detail.Type == protocol.ToolDetailEdit {
			rows[i].Item.Detail.FilePath = fmt.Sprintf("brand/new/unique/file_%d.go", i)
		}
	}
	check("mutated-detail-filepath", rows, DisplayCollapseTurns, true, nil, nil, nil)

	// 4. Toggle expanded callback.
	expSet := map[int64]bool{rows[0].Sequence: true}
	expFn := func(seq int64) bool { return expSet[seq] }
	check("expanded-initial", rows, DisplayCollapseTurns, false, expFn, nil, nil)
	expSet[rows[20].Sequence] = true
	check("expanded-added", rows, DisplayCollapseTurns, false, expFn, nil, nil)
	delete(expSet, rows[0].Sequence)
	check("expanded-removed", rows, DisplayCollapseTurns, false, expFn, nil, nil)

	// 5. Toggle pinned and held callbacks.
	pinSet := map[string]bool{rowKey(rows[1].Sequence): true}
	pinFn := func(k string) bool { return pinSet[k] }
	heldSeq := rows[40].Sequence
	heldFn := func(hostSeq, lastSeq int64) bool { return hostSeq == heldSeq }
	check("pinned-held-1", rows, DisplayCollapseTurns, false, expFn, pinFn, heldFn)
	pinSet[rowKey(rows[21].Sequence)] = true
	heldSeq = rows[60].Sequence
	check("pinned-held-2", rows, DisplayCollapseTurns, false, expFn, pinFn, heldFn)

	// 6. Append a new turn to rows and shrink rows.
	extra := makeBenchChatRows(1, 20)
	baseSeq := rows[len(rows)-1].Sequence
	for i := range extra {
		extra[i].Sequence += baseSeq
		extra[i].Item.TurnID = "turn-extra"
	}
	grown := append(rows, extra...)
	check("grown-rows", grown, DisplayCollapseTurns, true, expFn, nil, nil)
	check("shrunk-rows", grown[:100], DisplayCollapseTurns, false, expFn, nil, nil)
}

func TestPhoneTurnsCacheInvalidationAndAccuracy(t *testing.T) {
	rows := makeBenchChatRows(10, 20)
	uncached := func(r []protocol.TimelineRow, open, working bool, unf func(int64) bool) []PhoneEntry {
		visible := viewRows(r)
		if len(visible) == 0 {
			return nil
		}
		return appendPhoneTurnsSlice(nil, nil, visible, rows[0].Timestamp.Add(-rows[0].Timestamp.Sub(rows[0].Timestamp)), open, working, unf)
	}
	_ = uncached

	check := func(label string, r []protocol.TimelineRow, open, working bool, unf func(int64) bool) {
		t.Helper()
		got := PhoneTurns(r, open, working, unf)
		visible := viewRows(r)
		var zeroTime = r[0].Timestamp
		zeroTime = zeroTime.Add(-zeroTime.Sub(zeroTime))
		// Use genuine zero time.Time{} for uncached reference.
		var want []PhoneEntry
		if len(visible) > 0 {
			var rest []PhoneEntry
			want = appendPhoneTurnsSlice(nil, rest, visible, protocol.TimelineRow{}.Timestamp, open, working, unf)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: cached PhoneTurns mismatch (got %d, want %d)", label, len(got), len(want))
		}
	}

	for i := 0; i < 4; i++ {
		rows[len(rows)-1].Item.Text = fmt.Sprintf("phone token %d", i)
		check("phone-stream", rows, true, true, nil)
	}
	rows[0].Item.Text = "Edited first prompt"
	check("phone-mutated-settled", rows, true, true, nil)

	rows[19].Item.TurnDiff = &protocol.TurnDiffStat{Files: 3}
	check("phone-added-diff", rows, true, true, nil)
	rows[19].Item.TurnDiff.Files = 0
	check("phone-mutated-diff-inplace", rows, true, true, nil)

	unfold := map[int64]bool{rows[0].Sequence: true}
	unfFn := func(turn int64) bool { return unfold[turn] }
	check("phone-unfolded-1", rows, false, false, unfFn)
	unfold[rows[20].Sequence] = true
	check("phone-unfolded-2", rows, false, false, unfFn)
}

// The daemon sends a running call again with a new detail, for its output and for the lines the model writes, and the app puts it in the place of the row it holds.
func TestCachedProjectionShowsTheNewDetailOfACall(t *testing.T) {
	details := []*protocol.ToolCallDetail{
		{Type: protocol.ToolDetailShell},
		{Type: protocol.ToolDetailShell, Command: "go test ./..."},
		{Type: protocol.ToolDetailShell, Command: "go test ./...", Output: "ok  \tone"},
		{Type: protocol.ToolDetailShell, Command: "go test ./...", Output: "ok  \tone\nok  \ttwo"},
	}
	every := func(int64) bool { return true }
	for name, project := range map[string]func([]protocol.TimelineRow) []*protocol.TimelineRow{
		"turns": func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
			return entryRows(Project(rows, DisplayCollapseTurns, true, every))
		},
		"tool calls": func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
			return entryRows(Project(rows, DisplayCollapseToolCalls, true, every))
		},
		"phone": func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
			var out []*protocol.TimelineRow
			for _, e := range PhoneTurns(rows, true, true, every) {
				out = append(append(out, e.Row), e.Steps...)
			}
			return out
		},
	} {
		for place, back := range map[string]int{"last": 1, "earlier in the turn": 2, "in an earlier turn": 24} {
			t.Run(name+" "+place, func(t *testing.T) {
				rows := makeBenchChatRows(10, 20)
				at := len(rows) - back
				call := rows[at]
				call.Item = protocol.TimelineItem{Type: protocol.TimelineToolCall, TurnID: call.Item.TurnID, CallID: "call", ToolName: "Bash", ToolStatus: protocol.ToolCallRunning}
				for i, d := range details {
					call.Item.Detail = d
					rows[at] = call
					shown := project(rows)
					n := slices.IndexFunc(shown, func(r *protocol.TimelineRow) bool { return r != nil && r.Sequence == call.Sequence })
					if n < 0 {
						t.Fatalf("update %d: the call is not shown", i)
					}
					if got := shown[n].Item.Detail; got != d {
						t.Fatalf("update %d: the call shows %+v, want %+v", i, *got, *d)
					}
				}
			})
		}
	}
}

func entryRows(entries []Entry) []*protocol.TimelineRow {
	var out []*protocol.TimelineRow
	for _, e := range entries {
		out = append(append(out, e.Row), e.Calls...)
	}
	return out
}

func TestProjectAndPhoneCacheConcurrentRace(t *testing.T) {
	base := makeBenchChatRows(10, 20)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			local := make([]protocol.TimelineRow, len(base))
			copy(local, base)
			for i := 0; i < 30; i++ {
				local[len(local)-1].Item.Text = fmt.Sprintf("g%d-tok%d", id, i)
				e1 := Project(local, DisplayCollapseTurns, true, nil)
				e2 := Project(local, DisplayCollapseToolCalls, true, nil)
				p1 := PhoneTurns(local, true, true, nil)
				if len(e1) == 0 || len(e2) == 0 || len(p1) == 0 {
					t.Errorf("empty projection")
				}
			}
		}(g)
	}
	wg.Wait()
}

func TestSameRowChecksEveryField(t *testing.T) {
	fieldcheck.EveryField(t, sameRow)
}

func TestOpenTurnPrefixCacheParity(t *testing.T) {
	// Single long open turn (>= 64 rows, settledLen == 0) to exercise the open-turn prefix cache.
	rows := makeBenchChatRows(1, 120)
	checkProject := func(label string, r []protocol.TimelineRow, d Display, open bool) {
		t.Helper()
		got := ProjectReading(r, d, open, nil, nil, nil)
		want := uncachedProjectReading(r, d, open, nil, nil, nil)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: ProjectReading open-turn cache mismatch (got %d, want %d)", label, len(got), len(want))
		}
	}
	checkPhone := func(label string, r []protocol.TimelineRow, open, working bool) {
		t.Helper()
		got := PhoneTurns(r, open, working, nil)
		visible := viewRows(r)
		var want []PhoneEntry
		if len(visible) > 0 {
			want = appendPhoneTurnsSlice(nil, nil, visible, protocol.TimelineRow{}.Timestamp, open, working, nil)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: PhoneTurns open-turn cache mismatch (got %d, want %d)", label, len(got), len(want))
		}
	}

	// 1. Streaming assistant reply growth on the last row.
	for i := range 5 {
		rows[len(rows)-1].Item.Text = fmt.Sprintf("open reply token %d", i)
		for _, d := range []Display{DisplayCollapseTurns, DisplayCollapseToolCalls, DisplayFull} {
			checkProject(fmt.Sprintf("reply-%s-%d", d, i), rows, d, true)
		}
		checkPhone(fmt.Sprintf("phone-reply-%d", i), rows, true, true)
		checkPhone(fmt.Sprintf("phone-reply-idle-%d", i), rows, true, false)
	}

	// 2. Streaming tool call output detail on the last row (before reply).
	toolRows := slices.Clone(rows[:len(rows)-1])
	last := &toolRows[len(toolRows)-1]
	last.Item = protocol.TimelineItem{
		Type:       protocol.TimelineToolCall,
		TurnID:     last.Item.TurnID,
		CallID:     "live-bash",
		ToolName:   "Bash",
		ToolStatus: protocol.ToolCallRunning,
		Detail:     &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go test"},
	}
	for i := range 4 {
		last.Item.Detail = &protocol.ToolCallDetail{
			Type:    protocol.ToolDetailShell,
			Command: "go test",
			Output:  fmt.Sprintf("line %d", i),
		}
		for _, d := range []Display{DisplayCollapseTurns, DisplayCollapseToolCalls, DisplayFull} {
			checkProject(fmt.Sprintf("tool-lines-%s-%d", d, i), toolRows, d, true)
		}
		checkPhone(fmt.Sprintf("phone-tool-lines-%d", i), toolRows, true, true)
	}

	// 3. Appending a new step to the open turn.
	extraStep := toolRows[len(toolRows)-1]
	extraStep.Sequence++
	extraStep.Item.CallID = "live-bash-2"
	extraStep.Item.Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go vet"}
	grown := append(slices.Clone(toolRows), extraStep)
	checkProject("step-append", grown, DisplayCollapseTurns, true)
	checkPhone("phone-step-append", grown, true, true)

	// 4. Mutating an earlier row inside the open-turn prefix must invalidate the cached prefix.
	grown[10].Item.Text = "mid-turn mutation"
	checkProject("mid-turn-mutation", grown, DisplayCollapseTurns, true)
	checkPhone("phone-mid-turn-mutation", grown, true, true)

	// 5. Shrinking below threshold or closing the turn.
	checkProject("closed-turn", grown, DisplayCollapseTurns, false)
	checkPhone("phone-closed-turn", grown, false, false)
	checkProject("shrunk-turn", grown[:32], DisplayCollapseTurns, true)
	checkPhone("phone-shrunk-turn", grown[:32], true, true)
}
