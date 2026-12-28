package theme

import "github.com/nsgo-dev/nsgo/core"

// The roles that a plugin's theme may name for what the user wrote: the bubble of a message, and its text, which is the theme's text unless the theme says otherwise.
const (
	MessageRole     = "message"
	MessageTextRole = "messageText"
)

// MessageLook is how a message of the user's looks. Selection is 0 where the page's own is right.
type MessageLook struct{ Fill, Text, Selection core.Color }

// MessageLookOf is what the theme says about the user's messages, or a bubble of fill with the page's text (tracked).
func MessageLookOf(cx *core.Scope, fill core.Color) MessageLook {
	p := cx.Palette()
	if own, ok := p.Colors[MessageRole]; ok {
		text := p.Colors[MessageTextRole]
		return MessageLook{Fill: own, Text: text, Selection: text.Faded(.3)}
	}
	return MessageLook{Fill: fill, Text: p.Text}
}

// settleMessage makes the bubble that p names opaque, and its text readable there: one that the theme names moves toward black or white as far as it has to, and the theme's own text gives way to black or white. A text without a bubble is left out.
func settleMessage(p *core.Palette) {
	fill, ok := p.Colors[MessageRole]
	if !ok {
		delete(p.Colors, MessageTextRole)
		return
	}
	fill = Over(fill, p.Background)
	end := core.RGB(0xffffff)
	if black := core.RGB(0); Contrast(black, fill) > Contrast(end, fill) {
		end = black
	}
	text, ok := p.Colors[MessageTextRole]
	switch {
	case ok:
		text = legible(Over(text, fill), end, readable, fill)
	case Contrast(p.Text, fill) >= readable:
		text = p.Text
	default:
		text = end
	}
	p.SetColor(MessageRole, fill)
	p.SetColor(MessageTextRole, text)
}

// insideMessage is t for what stands in a bubble, such as the buttons of the files a message carries; nil when t does not set the bubble.
func insideMessage(t *core.Theme) *core.Theme {
	inside := t.Clone()
	set := false
	for _, p := range []*core.Palette{&inside.Light, &inside.Dark} {
		fill, ok := p.Colors[MessageRole]
		if !ok {
			continue
		}
		set = true
		text := p.Colors[MessageTextRole]
		hover, line, muted := mix(fill, text, .08), mix(fill, text, .35), legible(mix(text, fill, .3), text, readable, fill)
		p.Background, p.Surface, p.SurfaceHover, p.SurfacePressed = fill, fill, hover, mix(fill, text, .14)
		p.Border, p.Text, p.TextMuted = line, text, muted
		p.Accent, p.AccentText, p.Focus, p.Selection = text, fill, text, text.Faded(.3)
		for _, name := range []string{"inset", "raised", "field"} {
			p.SetColor(name, hover)
		}
		for _, name := range []string{"line", "fieldBorder"} {
			p.SetColor(name, line)
		}
		p.SetColor("faint", muted)
	}
	if !set {
		return nil
	}
	return inside
}
