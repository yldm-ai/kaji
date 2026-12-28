package thread

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/apps/kaji/internal/chatview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// unreadPart is what arrived out of the user's sight: the entry it begins with, and how many messages it has.
type unreadPart struct {
	Key      string
	Messages int
	// Answered says that the user has written something since.
	Answered bool
}

// arrivals tells the user what came into the conversation while they were away, by a line above it and a way up to the line, and what comes in under the part they are reading.
type arrivals struct {
	away, below *core.Memo[unreadPart]
	starts      func(string) bool
	// line is where the line stands in the transcript, empty while there is none, and seen that it has been on screen.
	line *core.Signal[core.Bounds]
	ref  *core.Ref
	seen *core.Signal[bool]
}

func newArrivals(cx *core.Scope, t *phoneThread) *arrivals {
	a := &arrivals{line: core.NewSignal(cx, core.Bounds{}), ref: &core.Ref{}, seen: core.NewSignal(cx, false)}
	// Nothing is read while the app is in the background or without the host, whose news would come in under a conversation that counts as open.
	t.Reading.Follow(cx, "phone", func() bool {
		return t.onTop() && cx.Env().Lifecycle() != core.LifecycleBackground && phone.Online(t.App)
	})
	a.away = core.NewMemo(cx, func() unreadPart {
		read, opened := t.Reading.Since()
		if read == 0 {
			return unreadPart{}
		}
		entries := t.entries.Get()
		key, n := chatview.PhoneUnread(entries, read, opened)
		return unreadPart{key, n, slices.ContainsFunc(entries, func(e chatview.PhoneEntry) bool {
			return e.Kind == chatview.PhoneRow && e.Row.Sequence > opened && e.Row.Item.Type == protocol.TimelineUserMessage
		})}
	})
	start := core.NewMemo(cx, func() string { return a.away.Get().Key })
	a.starts = core.NewSelector(cx, start.Get)
	cx.Effect(func() {
		start.Get()
		a.seen.Set(false)
	})
	// left is the last row there was when the transcript was at its end.
	left := core.NewSignal(cx, int64(0))
	cx.Effect(func() {
		if rows := t.Timeline.Get(); t.Conv.AtLatest() && len(rows) > 0 {
			left.Set(rows[len(rows)-1].Sequence)
		}
	})
	a.below = core.NewMemo(cx, func() unreadPart {
		if t.Conv.AtLatest() {
			return unreadPart{}
		}
		key, n := chatview.PhoneUnread(t.entries.Get(), left.Get(), math.MaxInt64)
		return unreadPart{Key: key, Messages: n}
	})
	return a
}

// newLine is the line above what arrived while the user was away, shown in front of the entry it begins with.
func (t *phoneThread) newLine(cx *core.Scope, key func() string) core.Node {
	a := t.arrivals
	return core.Show{When: func() bool { return a.starts(key()) && key() != "" }, Then: func(cx *core.Scope) core.Node {
		cx.Cleanup(func() { a.line.Set(core.Bounds{}) })
		rule := func() core.Node {
			return core.View{Style: core.Style{Height: core.Pt(1), FlexGrow: 1, FlexBasis: core.Pt(0)}, StyleFunc: theme.Filled(t.colors.Line)}
		}
		return core.View{TestID: "unread-line", Ref: a.ref, OnLayout: func(b core.Bounds) { a.line.Set(b) }, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
			rule(), phone.Label(func() string { return locales.ChatUnreadLine(cx) }, phone.TypeMeta, t.colors.Muted, 1), rule(),
		}}
	}}
}

// toNew floats over the transcript while the line above the news is further up than the user has been, and leads there. content is the height of the transcript.
func (t *phoneThread) toNew(cx *core.Scope, content func() core.Points) core.Node {
	a := t.arrivals
	above := func() bool {
		top, line := t.offset.Get(), a.line.Get()
		if t.Conv.AtLatest() {
			top = content() - t.height.Get()
		}
		return line.Size.Height > 0 && t.height.Get() > 0 && line.Origin.Y < top
	}
	cx.Effect(func() {
		if a.line.Get().Size.Height > 0 && t.height.Get() > 0 && !above() {
			a.seen.Set(true)
		}
	})
	synced := func() bool { v := t.View.Get(); return v != nil && v.Status.Get() == state.TimelineSynced }
	return core.Show{When: func() bool {
		w := a.away.Get()
		return w.Messages > 0 && !w.Answered && !a.seen.Get() && above() && synced()
	}, Then: func(cx *core.Scope) core.Node {
		text := func() string { return locales.PhThreadNew(cx, a.away.Get().Messages) }
		return core.View{PointerEvents: core.PointerEventsBoxNone, Style: core.Style{Position: core.Absolute, Top: core.Pt(8), Left: core.Pt(phone.DeckInset), Right: core.Pt(phone.DeckInset), AlignItems: core.AlignCenter}, Children: []core.Node{
			t.floating(cx, "thread-new", lucide.ArrowUp, text, text, func() {
				t.Conv.StopFollowing()
				a.ref.Reveal(core.RevealOptions{Vertical: core.ScrollAlignStart, Animated: true, Margin: core.Edges{Top: 12}})
			}),
		}}
	}}
}

// floating is a round button over the transcript, which gets wider for a text.
func (t *phoneThread) floating(cx *core.Scope, id string, icon phone.Icon, label, text func() string, press func()) core.Node {
	kids := []core.Node{theme.Icon(icon, 20, t.colors.Text)}
	if text != nil {
		kids = append(kids, core.Show{When: func() bool { return text() != "" }, Then: func(cx *core.Scope) core.Node { return phone.Label(text, phone.TypeButton, t.colors.Text, 1) }})
	}
	return base.Button{TestID: id, LabelFunc: label, OnPress: func(core.PressEvent) { press() },
		Style: core.Style{Direction: core.Row, Gap: 6, MinWidth: core.Pt(phone.Target), Height: core.Pt(phone.Target), CornerRadius: phone.Target / 2, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		StyleFunc: func() core.Style {
			s := phone.Pressed(cx)().Merge(core.Style{Background: t.colors.Surface2(), BorderWidth: 1, BorderColor: t.colors.Line()})
			if text != nil && text() != "" {
				s.Padding = core.Edges{Left: 12, Right: 16}
			}
			return s
		}, Children: kids}
}
