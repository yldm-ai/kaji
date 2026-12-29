package thread

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// talkZone is what letting go of the held microphone does.
type talkZone int

const (
	talkSend talkZone = iota
	talkEdit
	talkCancel
)

// talkReach is how far around a button of the card a finger still counts as on it.
const talkReach core.Points = 14

// talk starts a held message, unless something else has the microphone.
func (c *phoneComposer) talk(cx *core.Scope) {
	c.zone.Set(talkSend)
	app := c.t.App
	take := func(words string, edit bool) {
		app.AppendDictated(words)
		if edit || core.Untracked(cx, c.holds) {
			app.Shell.FocusComposer.Set(true)
			return
		}
		c.send(cx)
	}
	if app.Talk.Begin(cx, take) {
		cx.PlayHaptic(core.HapticMedium)
	}
}

// held follows the finger that holds mic: up to a button of the card, whose action it takes when it lets go there. Without a finger, as after the system took the touch away, the buttons take presses.
func (c *phoneComposer) held(cx *core.Scope, mic core.Node) core.Node {
	talk := c.t.App.Talk
	return core.View{TouchPassive: true, OnTouch: func(e core.TouchEvent) {
		if talk.Phase.GetUntracked() != state.TalkHeld || len(e.Touches) == 0 {
			return
		}
		switch e.Phase {
		case core.TouchMove:
			if at := c.zoneAt(e.Touches[0].PagePosition); at != c.zone.GetUntracked() {
				c.zone.Set(at)
				cx.PlayHaptic(core.HapticSelection)
			}
		case core.TouchEnd:
			c.letGo(cx, c.zone.GetUntracked())
		}
	}, Children: []core.Node{mic}}
}

func (c *phoneComposer) zoneAt(p core.Point) talkZone {
	on := func(r *core.Ref) bool {
		b, ok := r.Bounds()
		return ok && p.X >= b.Origin.X && p.X <= b.Origin.X+b.Size.Width && p.Y >= b.Origin.Y-talkReach && p.Y <= b.Origin.Y+b.Size.Height+talkReach
	}
	switch {
	case on(c.talkDrop):
		return talkCancel
	case on(c.talkToEdit):
		return talkEdit
	}
	return talkSend
}

func (c *phoneComposer) letGo(cx *core.Scope, zone talkZone) {
	if zone == talkCancel {
		c.t.App.Talk.Cancel()
		return
	}
	c.t.App.Talk.Release(cx, zone == talkEdit)
}

// talkCard shows what was heard while the microphone is held, over what can become of it.
func (c *phoneComposer) talkCard(cx *core.Scope) core.Node {
	app, colors := c.t.App, c.t.colors
	talk := app.Talk
	ending := func() bool { return talk.Phase.Get() == state.TalkEnding }
	words := func() string {
		if said := talk.Words.Get(); said != "" {
			return said
		}
		if ending() {
			return locales.VoiceStateTranscribing(cx)
		}
		return locales.VoiceStateListening(cx)
	}
	button := func(id string, ref *core.Ref, zone talkZone, icon phone.Icon, text func(*core.Scope) string) core.Node {
		chosen := func() bool { return c.zone.Get() == zone }
		ink := func() core.Color {
			if chosen() {
				return colors.OnAccent()
			}
			return colors.Text()
		}
		return core.View{Ref: ref, Style: phone.Grow, Children: []core.Node{base.Button{TestID: id, LabelFunc: func() string { return text(cx) }, Pressed: chosen, Disabled: func() bool { return ending() && zone != talkCancel }, OnPress: func(core.PressEvent) { c.letGo(cx, zone) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 6, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(4, 6)}.Merge(phone.Rounded(phone.RadiusBox)), StyleFunc: func() core.Style {
				st := core.Style{Background: colors.Surface3(), Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(-2)}
				switch {
				case ending() && zone != talkCancel:
					st.Opacity = core.Alpha(.4)
				case chosen() && zone == talkCancel:
					st.Background = colors.Danger()
				case chosen():
					st.Background = colors.AccentFill()
				}
				return st
			}, Children: []core.Node{theme.Icon(icon, 17, ink), phone.Label(func() string { return text(cx) }, phone.TypeBody.Merge(core.Style{FontWeight: ui.Medium, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), ink, 1)}}}}
	}
	return core.View{TestID: "composer-talk", Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(phone.MaxWidth), Padding: core.All(10), Gap: 10, Margin: core.Edges{Bottom: 8}}.Merge(phone.Rounded(phone.RadiusCard)), StyleFunc: func() core.Style { return phone.SheetStyle(cx, colors) }, Children: []core.Node{
		// The newest words stay in view.
		core.View{Style: core.Style{MaxHeight: core.Pt(132), Overflow: core.Hidden, JustifyContent: core.JustifyEnd, Padding: core.Symmetric(2, 4)}, Children: []core.Node{
			core.Text{TestID: "composer-talk-words", ContentFunc: words, Style: phone.TypeComposer.Merge(core.Style{FlexShrink: core.NoShrink}), StyleFunc: func() core.Style {
				if talk.Words.Get() == "" {
					return core.Style{Color: colors.Muted()}
				}
				return core.Style{Color: colors.Text()}
			}},
		}},
		core.View{Style: core.Style{Direction: core.Row, Gap: 8}, Children: []core.Node{
			button("composer-talk-cancel", c.talkDrop, talkCancel, lucide.X, locales.ActionCancel),
			button("composer-talk-edit", c.talkToEdit, talkEdit, lucide.Pencil, locales.PhThreadTalkEdit),
			button("composer-talk-send", nil, talkSend, lucide.ArrowUp, locales.SessionSend),
		}},
	}}
}
