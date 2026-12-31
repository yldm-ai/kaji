package chatview

import (
	"cmp"
	"reflect"
	"slices"
	"sync"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// keptSlots is how many conversations keep the rows of their latest turn from one projection to the next.
const keptSlots = 16

// keptRows are the rows a conversation showed last, by sequence.
type keptRows struct {
	session string
	rows    []*protocol.TimelineRow
}

var (
	keptMu   sync.Mutex
	kept     [keptSlots]keptRows
	keptNext int
)

func sameSliceHeader[T any](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return (a == nil) == (b == nil)
	}
	return &a[0] == &b[0]
}

func sameMapHeader(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return (a == nil) == (b == nil)
	}
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// sameRow reports whether two timeline rows hold the same values and references without unsafe memory casting.
func sameRow(a, b *protocol.TimelineRow) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.Sequence != b.Sequence || a.Epoch != b.Epoch || a.Retired != b.Retired ||
		a.SessionID != b.SessionID || a.Timestamp != b.Timestamp {
		return false
	}
	x, y := &a.Item, &b.Item
	return x.Type == y.Type &&
		x.Streaming == y.Streaming &&
		x.GoOn == y.GoOn &&
		x.ByUser == y.ByUser &&
		x.Text == y.Text &&
		x.ToolStatus == y.ToolStatus &&
		x.Detail == y.Detail &&
		x.TurnDiff == y.TurnDiff &&
		x.TurnDurationMs == y.TurnDurationMs &&
		x.TurnToolCalls == y.TurnToolCalls &&
		x.ID == y.ID &&
		x.TurnID == y.TurnID &&
		x.ProviderMessageID == y.ProviderMessageID &&
		x.CallID == y.CallID &&
		x.ToolName == y.ToolName &&
		x.ErrorCode == y.ErrorCode &&
		x.Stall == y.Stall &&
		x.Repeat == y.Repeat &&
		x.Limit == y.Limit &&
		x.Retry == y.Retry &&
		x.RemoteStop == y.RemoteStop &&
		x.RemoteRuns == y.RemoteRuns &&
		x.ChatAnswer == y.ChatAnswer &&
		x.Severity == y.Severity &&
		x.Handover == y.Handover &&
		x.FromProvider == y.FromProvider &&
		x.ToProvider == y.ToProvider &&
		x.CheckpointRef == y.CheckpointRef &&
		x.EndCheckpointRef == y.EndCheckpointRef &&
		x.TurnModel == y.TurnModel &&
		x.TurnUsage == y.TurnUsage &&
		x.PluginID == y.PluginID &&
		x.Title == y.Title &&
		x.VisualID == y.VisualID &&
		x.VisualHeight == y.VisualHeight &&
		x.Goal == y.Goal &&
		x.AutoReview == y.AutoReview &&
		x.Compaction == y.Compaction &&
		x.Cancel == y.Cancel &&
		x.Restack == y.Restack &&
		x.Interrupted == y.Interrupted &&
		x.SentFor == y.SentFor &&
		x.Asked == y.Asked &&
		sameSliceHeader(x.Attachments, y.Attachments) &&
		sameSliceHeader(x.Todos, y.Todos) &&
		sameMapHeader(x.PluginData, y.PluginData)
}

// keepVisible is what a conversation shows of rows, without what the plan approval card presents instead. The app changes a held row in place as it streams, so what is shown are copies: with a view into rows, what was shown before would change along and the lists would see no difference. A row that did not change since the last projection keeps its copy, so a piece of a reply costs one row and not all the steps before it. The rows given last are the ones that are kept, so it is called only with what is really shown.
func keepVisible(rows []protocol.TimelineRow) []*protocol.TimelineRow {
	if len(rows) == 0 {
		return nil
	}
	session := rows[0].SessionID
	keptMu.Lock()
	slot := slices.IndexFunc(kept[:], func(k keptRows) bool { return k.session == session && k.rows != nil })
	var before []*protocol.TimelineRow
	if slot >= 0 {
		before = kept[slot].rows
	}
	keptMu.Unlock()

	out := make([]*protocol.TimelineRow, 0, len(rows))
	var copies []protocol.TimelineRow
	at := 0
	for i := range rows {
		r := &rows[i]
		if hiddenByApprovalPtr(r) {
			continue
		}
		if at < len(before) && before[at].Sequence < r.Sequence {
			at++
			if at < len(before) && before[at].Sequence < r.Sequence {
				n, _ := slices.BinarySearchFunc(before[at:], r.Sequence, func(k *protocol.TimelineRow, seq int64) int { return cmp.Compare(k.Sequence, seq) })
				at += n
			}
		}
		if at < len(before) && sameRow(before[at], r) {
			out = append(out, before[at])
			continue
		}
		if len(copies) == cap(copies) {
			// Past the rows that were shown all the others are new. A changed one between them comes alone.
			n := 1
			if at >= len(before) {
				n = len(rows) - i
			}
			copies = make([]protocol.TimelineRow, 0, n)
		}
		copies = append(copies, *r)
		out = append(out, &copies[len(copies)-1])
	}

	keptMu.Lock()
	// Another projection may have taken the slot in between.
	if slot < 0 || kept[slot].session != session {
		if slot = slices.IndexFunc(kept[:], func(k keptRows) bool { return k.session == session && k.rows != nil }); slot < 0 {
			slot, keptNext = keptNext, (keptNext+1)%keptSlots
		}
	}
	kept[slot] = keptRows{session: session, rows: out}
	keptMu.Unlock()
	return out[:len(out):len(out)]
}

// firstVisible is the first of rows that keepVisible keeps, nil without one.
func firstVisible(rows []protocol.TimelineRow) *protocol.TimelineRow {
	for i := range rows {
		if !hiddenByApprovalPtr(&rows[i]) {
			return &rows[i]
		}
	}
	return nil
}

// viewRows points to rows themselves, for a projection whose shown rows are copied afterwards.
func viewRows(rows []protocol.TimelineRow) []*protocol.TimelineRow {
	out := make([]*protocol.TimelineRow, len(rows))
	for i := range rows {
		out[i] = &rows[i]
	}
	return out
}

// ownEntries gives entries of a view into the timeline copies of the rows they show. The rows a folded turn hides are not copied.
func ownEntries(entries []Entry) {
	n := 0
	for i := range entries {
		n += len(entries[i].Calls)
		if entries[i].Row != nil {
			n++
		}
	}
	copies := make([]protocol.TimelineRow, 0, n)
	for i := range entries {
		e := &entries[i]
		if e.Row != nil {
			copies = append(copies, *e.Row)
			e.Row = &copies[len(copies)-1]
		}
		e.Calls, copies = ownRows(e.Calls, copies)
	}
}

func ownPhoneEntries(entries []PhoneEntry) {
	n := 0
	for i := range entries {
		n += len(entries[i].Steps)
		if entries[i].Row != nil {
			n++
		}
	}
	copies := make([]protocol.TimelineRow, 0, n)
	for i := range entries {
		e := &entries[i]
		if e.Row != nil {
			copies = append(copies, *e.Row)
			e.Row = &copies[len(copies)-1]
		}
		e.Steps, copies = ownRows(e.Steps, copies)
	}
}

func ownRows(rows []*protocol.TimelineRow, copies []protocol.TimelineRow) ([]*protocol.TimelineRow, []protocol.TimelineRow) {
	if len(rows) == 0 {
		return nil, copies
	}
	out := make([]*protocol.TimelineRow, len(rows))
	for i, r := range rows {
		copies = append(copies, *r)
		out[i] = &copies[len(copies)-1]
	}
	return out, copies
}
