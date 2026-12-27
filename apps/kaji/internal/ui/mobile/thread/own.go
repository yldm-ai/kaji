package thread

import (
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"

	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// own are the messages the user wrote in the part of the conversation that is loaded, newest first, without the ones the daemon wrote for them (tracked).
func (t *phoneThread) own() []protocol.TimelineRow {
	var out []protocol.TimelineRow
	for _, r := range slices.Backward(t.Prompts.Get()) {
		if !studioBrief(r.Item.Text) {
			out = append(out, r)
		}
	}
	return out
}

// reading is the message of the user's whose turn is at the top of the view, 0 before the first one.
func (t *phoneThread) reading() int64 {
	view, ok := t.Conv.Scroll().Bounds()
	if !ok {
		return 0
	}
	for _, r := range core.Untracked(t.App.Scope, t.own) {
		if ref := t.PromptRefs[r.Sequence]; ref != nil {
			if b, ok := ref.Bounds(); ok && b.Origin.Y <= view.Origin.Y+workspace.PromptMargin+2 {
				return r.Sequence
			}
		}
	}
	return 0
}

// ownSheet lists the user's messages, from which one goes back to the turn it began.
func (t *phoneThread) ownSheet(cx *core.Scope) core.Node {
	older := func() bool { v := t.View.Get(); return v != nil && v.HasOlder.Get() }
	return phone.Sheet{TestID: "thread-own", Open: t.owned.Get, OnClose: func() { t.owned.Set(false) }, Title: func() string { return locales.PhThreadYourMessages(cx) }, Children: []core.Node{core.Func(func(cx *core.Scope) core.Node {
		at := t.reading()
		return core.View{Children: []core.Node{
			core.EachFunc(t.own, func(r protocol.TimelineRow) int64 { return r.Sequence }, reviewdata.EqualTimelineRow, func(cx *core.Scope, row func() protocol.TimelineRow, _ func() int) core.Node {
				seq := core.Untracked(cx, row).Sequence
				return core.Group{
					phone.ActionRow{TestID: "thread-own-" + strconv.FormatInt(seq, 10), Text: func() string { return workspace.PromptPreview(row().Item.Text) }, Value: func() string { return workspace.MessageWhen(cx, t.App, row().Timestamp) }, ValueWhole: true, Checked: func() bool { return seq == at }, OnPress: func() {
						t.owned.Set(false)
						t.JumpToPrompt(seq)
					}},
					phone.Hairline(cx, phone.Inset),
				}
			}),
			core.Show{When: older, Then: func(cx *core.Scope) core.Node {
				return phone.ActionRow{TestID: "thread-own-older", Icon: lucide.RotateCcwClock, Text: func() string { return locales.TimelineLoadOlder(cx) }, Disabled: func() bool { v := t.View.Get(); return v == nil || v.LoadingOlder.Get() }, OnPress: func() { t.App.LoadOlderTimeline(core.Untracked(cx, t.SessionID)) }}
			}},
		}}
	})}}
}

// back is what leads through the conversation once the user has scrolled off its end: to a message of their own, and to the latest.
func (t *phoneThread) back(cx *core.Scope) core.Node {
	arrived := func() string {
		if n := t.arrivals.below.Get().Messages; n > 0 {
			return locales.PhThreadNew(cx, n)
		}
		return ""
	}
	return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Right: core.Pt(phone.DeckInset), Bottom: core.Pt(8), AlignItems: core.AlignEnd, Gap: 8}, Children: []core.Node{
		core.Show{When: func() bool { return len(t.own()) > 1 }, Then: func(cx *core.Scope) core.Node {
			return t.floating(cx, "thread-own-open", lucide.ListTree, func() string { return locales.PhThreadYourMessages(cx) }, nil, func() { t.owned.Set(true) })
		}},
		t.floating(cx, "thread-latest", lucide.ArrowDown, func() string {
			if n := arrived(); n != "" {
				return locales.ChatJumpToLatest(cx) + ", " + n
			}
			return locales.ChatJumpToLatest(cx)
		}, arrived, t.Conv.JumpToLatest),
	}}
}
