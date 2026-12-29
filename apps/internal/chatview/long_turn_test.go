package chatview

import (
	"cmp"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// longTurn is one prompt answered with steps tool calls, with a line of text after every lineEvery of them (none for 0), and last at the end.
func longTurn(steps, lineEvery int, last protocol.TimelineItem) []protocol.TimelineRow {
	var rows []protocol.TimelineRow
	add := func(it protocol.TimelineItem) {
		rows = append(rows, protocol.TimelineRow{SessionID: "a", Sequence: int64(len(rows) + 1), Item: it})
	}
	add(protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: "Tidy up"})
	for i := range steps {
		add(protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallCompleted, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: fmt.Sprintf("go test ./pkg%d", i)}})
		if lineEvery > 0 && i%lineEvery == lineEvery-1 {
			add(protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: fmt.Sprintf("Package %d is fine.", i)})
		}
	}
	add(last)
	return rows
}

// piece changes the last row in place, as a piece from the host does.
func piece(rows []protocol.TimelineRow, i int) {
	it := &rows[len(rows)-1].Item
	if it.Type == protocol.TimelineToolCall {
		it.Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: "go vet ./...", Output: fmt.Sprint("line ", i)}
		return
	}
	it.Text = fmt.Sprint("Reply piece ", i)
}

// projections are the two ways a conversation shows the turn that runs, with the rows they show.
var projections = []struct {
	name  string
	shown func(rows []protocol.TimelineRow) []*protocol.TimelineRow
	lay   func(rows []protocol.TimelineRow) int
}{
	{"desktop", func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
		var out []*protocol.TimelineRow
		for _, e := range ProjectReading(rows, DisplayCollapseTurns, true, nil, nil, nil) {
			out = append(out, e.Calls...)
			if e.Row != nil {
				out = append(out, e.Row)
			}
		}
		return out
	}, func(rows []protocol.TimelineRow) int {
		return len(ProjectReading(rows, DisplayCollapseTurns, true, nil, nil, nil))
	}},
	{"phone", func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
		var out []*protocol.TimelineRow
		for _, e := range PhoneTurns(rows, true, true, nil) {
			out = append(out, e.Steps...)
			if e.Row != nil {
				out = append(out, e.Row)
			}
		}
		return out
	}, func(rows []protocol.TimelineRow) int { return len(PhoneTurns(rows, true, true, nil)) }},
}

var longTurns = []struct {
	name  string
	every int
	last  protocol.TimelineItem
}{
	{"reply", 0, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true}},
	{"lines", 5, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Streaming: true}},
	{"step", 0, protocol.TimelineItem{Type: protocol.TimelineToolCall, ToolName: "Bash", ToolStatus: protocol.ToolCallRunning}},
}

// A turn of an agent is often one run of a few hundred steps. A piece that arrives at its end changes one row, and all the others stay the ones that were shown.
func TestAPieceOfALongTurnCostsOneRow(t *testing.T) {
	for _, p := range projections {
		for _, turn := range longTurns {
			t.Run(p.name+"/"+turn.name, func(t *testing.T) {
				rows := longTurn(300, turn.every, turn.last)
				piece(rows, 0)
				before := map[*protocol.TimelineRow]bool{}
				for _, r := range p.shown(rows) {
					before[r] = true
				}
				if len(before) != len(rows) {
					t.Fatalf("%d of %d rows show", len(before), len(rows))
				}
				piece(rows, 1)
				after := p.shown(rows)
				fresh := 0
				for _, r := range after {
					if !before[r] {
						fresh++
						if !reflect.DeepEqual(*r, rows[len(rows)-1]) {
							t.Errorf("row %d was copied again", r.Sequence)
						}
					}
				}
				if fresh != 1 || len(after) != len(rows) {
					t.Errorf("%d rows are new and %d show, want 1 and %d", fresh, len(after), len(rows))
				}

				short := longTurn(30, turn.every, turn.last)
				if step := (allocated(p.lay, rows) - allocated(p.lay, short)) / 270; step > 120 {
					t.Errorf("a piece allocates %d bytes for every step before it", step)
				}
			})
		}
	}
}

// allocated is how many bytes a piece at the end of rows allocates.
func allocated(lay func([]protocol.TimelineRow) int, rows []protocol.TimelineRow) int64 {
	const pieces = 50
	lay(rows)
	var from, to runtime.MemStats
	runtime.ReadMemStats(&from)
	for i := range pieces {
		piece(rows, i)
		lay(rows)
	}
	runtime.ReadMemStats(&to)
	return int64(to.TotalAlloc-from.TotalAlloc) / pieces
}

// What is kept follows every change of the timeline: rows that are replaced, removed, put between others and added, also when two conversations take turns.
func TestKeptRowsFollowTheTimeline(t *testing.T) {
	first, second := longTurn(80, 3, longTurns[2].last), longTurn(90, 0, longTurns[0].last)
	// A turn that is over comes from the cache of settled turns.
	over := projections[0]
	over.name, over.shown = "over", func(rows []protocol.TimelineRow) []*protocol.TimelineRow {
		var out []*protocol.TimelineRow
		for _, e := range ProjectReading(rows, DisplayCollapseToolCalls, false, nil, nil, nil) {
			out = append(out, e.Calls...)
			if e.Row != nil {
				out = append(out, e.Row)
			}
		}
		return out
	}
	shownIn := append(slices.Clone(projections), over)
	for i := range second {
		second[i].SessionID = "b"
	}
	check := func(what string) {
		t.Helper()
		for _, rows := range [][]protocol.TimelineRow{first, second} {
			for _, p := range shownIn {
				shown := p.shown(rows)
				slices.SortFunc(shown, func(a, b *protocol.TimelineRow) int { return cmp.Compare(a.Sequence, b.Sequence) })
				if len(shown) != len(rows) {
					t.Fatalf("%s, %s: %d of %d rows show", what, p.name, len(shown), len(rows))
				}
				for i, r := range shown {
					if !reflect.DeepEqual(*r, rows[i]) {
						t.Fatalf("%s, %s: row %d shows %+v, want %+v", what, p.name, i, *r, rows[i])
					}
				}
			}
		}
	}
	check("at first")
	first[7].Item.ToolStatus = protocol.ToolCallFailed
	second[20].Item.Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: "a.go"}
	check("after a change in the middle")
	first = slices.Delete(first, 10, 13)
	check("after rows went")
	between := first[9]
	between.Sequence++
	between.Item.CallID = "late"
	first = slices.Insert(first, 10, between)
	check("after a row came between others")
	for i := range 3 {
		next := second[5]
		next.Sequence = int64(len(second) + 10 + i)
		second = append(second, next)
	}
	check("after rows were added")
	second = slices.Clone(second)
	check("after the timeline was read again")
}

func BenchmarkLongTurnPiece(b *testing.B) {
	for _, p := range projections {
		for _, turn := range longTurns {
			for _, steps := range []int{5, 30, 300} {
				b.Run(fmt.Sprintf("%s/%s/steps=%d", p.name, turn.name, steps), func(b *testing.B) {
					rows := longTurn(steps, turn.every, turn.last)
					b.ReportAllocs()
					for i := range b.N {
						piece(rows, i)
						if p.lay(rows) == 0 {
							b.Fatal("nothing shows")
						}
					}
				})
			}
		}
	}
}
