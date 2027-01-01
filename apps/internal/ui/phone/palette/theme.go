// Package palette supplies the color roles and themes used by the phone shell.
package palette

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// The compact layout's roles past the ones NSGo's components read. apps/internal/ui/phone/DESIGN.md describes the language and package phone holds its parts.
const (
	// PhoneAccentText is a text action, a caret and a check mark: the accent where it is text.
	PhoneAccentText = "phoneAccentText"
	// PhoneWaiting is orange text, and PhoneWaitingFill a dot's and a count's fill.
	PhoneWaiting     = "phoneWaiting"
	PhoneWaitingFill = "phoneWaitingFill"
	// PhoneDisabled is a disabled control's label where the control itself does not fade.
	PhoneDisabled = "phoneDisabled"

	// PhoneSurface2 is inline code, a choice's chip, the offline bar and a comment; PhoneSurface3 a progress track.
	PhoneSurface2 = "phoneSurface2"
	PhoneSurface3 = "phoneSurface3"
	// PhoneCode is the page a diff and a code block lie on, and PhoneCommand the box of a command in a card.
	PhoneCode    = "phoneCode"
	PhoneCommand = "phoneCommand"
	// PhoneChip is the selected filter chip and PhoneTab the selected tab.
	PhoneChip = "phoneChip"
	PhoneTab  = "phoneTab"
	// PhoneMine is the user's own bubble and PhoneOnMine its text.
	PhoneMine   = "phoneMine"
	PhoneOnMine = "phoneOnMine"
	// PhoneUnread is a new result's dot and time.
	PhoneUnread = "phoneUnread"
	// PhoneBar is the color in the glass of what floats where the system has no Liquid Glass, and PhoneSheet in a sheet's.
	PhoneBar   = "phoneBar"
	PhoneSheet = "phoneSheet"

	// The lines of a diff and the words of its code.
	PhoneAddFill  = "phoneAddFill"
	PhoneAddText  = "phoneAddText"
	PhoneDelFill  = "phoneDelFill"
	PhoneDelText  = "phoneDelText"
	PhoneKeyword  = "phoneKeyword"
	PhoneString   = "phoneString"
	PhoneComment  = "phoneComment"
	PhoneFunction = "phoneFunction"
)

// phoneTokens are the colors DESIGN.md names, for one appearance.
type phoneTokens struct {
	ground, surface1, surface2, surface3, button2, code, command, chip, tab uint32
	hairline, strong, text, muted, faint, disabled, knob                    uint32
	ink, onInk, inkPressed, link, mine, onMine                              uint32
	waiting, waitingFill, failed, ok, unread                                uint32
	addFill, addText, delFill, delText                                      uint32
	keyword, str, comment, function                                         uint32
	bar, sheet                                                              core.Color
}

var (
	phoneDark = phoneTokens{
		ground: 0x10151E, surface1: 0x1A212D, surface2: 0x252E3D, surface3: 0x354054, button2: 0x2E3848, code: 0x141A25, command: 0x141A25, chip: 0x354054, tab: 0x354054,
		hairline: 0x242C3A, strong: 0x465165, text: 0xF5F8FC, muted: 0xB8C3D3, faint: 0x94A1B5, disabled: 0x647085, knob: 0x8F9CB0,
		ink: 0x2F6DEB, onInk: 0xFFFFFF, inkPressed: 0x2459C6, link: 0x82B4FF, mine: 0x2F6DEB, onMine: 0xFFFFFF,
		waiting: 0xFF9248, waitingFill: 0xFF7A29, failed: 0xFF758B, ok: 0x45D69A, unread: 0x6CBBFF,
		addFill: 0x12342A, addText: 0x74E3B2, delFill: 0x3E1F2A, delText: 0xFF9DAE,
		keyword: 0xC9A4FF, str: 0x9FDCA0, comment: 0x8493A8, function: 0x82B9FF,
		bar: core.RGB(0x252E3D).Faded(.72), sheet: core.RGB(0x1A212D).Faded(.86),
	}
	phoneLight = phoneTokens{
		ground: 0xF3F6FB, surface1: 0xFFFFFF, surface2: 0xE4EAF3, surface3: 0xD7DFEB, button2: 0xE4EAF3, code: 0xF8FAFD, command: 0xF3F6FB, chip: 0xFFFFFF, tab: 0xDCE5F3,
		hairline: 0xE1E7F0, strong: 0xC0CAD9, text: 0x0F1620, muted: 0x465266, faint: 0x5B677C, disabled: 0x98A4B6, knob: 0xFFFFFF,
		ink: 0x2F6DEB, onInk: 0xFFFFFF, inkPressed: 0x2459C6, link: 0x1F5FDB, mine: 0x2F6DEB, onMine: 0xFFFFFF,
		waiting: 0xB54400, waitingFill: 0xEA5A00, failed: 0xC4243F, ok: 0x08754A, unread: 0x0B69B7,
		addFill: 0xDFF5EA, addText: 0x08754A, delFill: 0xFCE6EA, delText: 0xC4243F,
		keyword: 0x7A3FC4, str: 0x2A7A3C, comment: 0x66738A, function: 0x1A5FB4,
		bar: core.RGB(0xFFFFFF).Faded(.72), sheet: core.RGB(0xFFFFFF).Faded(.86),
	}
)

func (k phoneTokens) fill(p *core.Palette) {
	p.Background, p.Surface = core.RGB(k.ground), core.RGB(k.surface1)
	p.SurfaceHover, p.SurfacePressed = core.RGB(k.surface2), core.RGB(k.surface3)
	p.Border, p.Text, p.TextMuted = core.RGB(k.strong), core.RGB(k.text), core.RGB(k.muted)
	p.Accent, p.AccentHover, p.AccentPressed, p.AccentText = core.RGB(k.ink), core.RGB(k.ink), core.RGB(k.inkPressed), core.RGB(k.onInk)
	p.Danger, p.Warning, p.Success = core.RGB(k.failed), core.RGB(k.waiting), core.RGB(k.ok)
	p.Focus, p.Selection, p.Scrollbar = core.RGB(k.unread), core.RGB(k.unread).Faded(.3), core.RGB(k.strong)
	p.SetColor("inset", core.RGB(k.surface2))
	p.SetColor("raised", core.RGB(k.button2))
	p.SetColor("field", core.RGB(k.surface1))
	p.SetColor("fieldBorder", core.RGB(k.strong))
	p.SetColor("line", core.RGB(k.hairline))
	p.SetColor("faint", core.RGB(k.faint))
	p.SetColor("accentFill", core.RGB(k.ink))
	p.SetColor("light", core.RGB(k.text))
	p.SetColor("onLight", core.RGB(k.ground))
	p.SetColor("track", core.RGB(k.surface3))
	p.SetColor("knob", core.RGB(k.knob))
	p.SetColor("down", core.RGB(k.failed))
	p.SetColor(theme.SidebarRole, core.RGB(k.ground))
	p.SetColor(PhoneAccentText, core.RGB(k.link))
	p.SetColor(PhoneWaiting, core.RGB(k.waiting))
	p.SetColor(PhoneWaitingFill, core.RGB(k.waitingFill))
	p.SetColor(PhoneDisabled, core.RGB(k.disabled))
	p.SetColor(PhoneSurface2, core.RGB(k.surface2))
	p.SetColor(PhoneSurface3, core.RGB(k.surface3))
	p.SetColor(PhoneCode, core.RGB(k.code))
	p.SetColor(PhoneCommand, core.RGB(k.command))
	p.SetColor(PhoneChip, core.RGB(k.chip))
	p.SetColor(PhoneTab, core.RGB(k.tab))
	p.SetColor(PhoneMine, core.RGB(k.mine))
	p.SetColor(PhoneOnMine, core.RGB(k.onMine))
	p.SetColor(PhoneUnread, core.RGB(k.unread))
	p.SetColor(PhoneAddFill, core.RGB(k.addFill))
	p.SetColor(PhoneAddText, core.RGB(k.addText))
	p.SetColor(PhoneDelFill, core.RGB(k.delFill))
	p.SetColor(PhoneDelText, core.RGB(k.delText))
	p.SetColor(PhoneKeyword, core.RGB(k.keyword))
	p.SetColor(PhoneString, core.RGB(k.str))
	p.SetColor(PhoneComment, core.RGB(k.comment))
	p.SetColor(PhoneFunction, core.RGB(k.function))
	p.SetColor(PhoneBar, k.bar)
	p.SetColor(PhoneSheet, k.sheet)
}

var (
	phoneThemesOnce sync.Once
	phoneBaseTheme  *core.Theme
	phoneCache      map[string]*core.Theme
)

func buildPhoneBase() *core.Theme {
	t := core.DefaultTheme().Clone()
	t.Radius = 12
	phoneLight.fill(&t.Light)
	phoneDark.fill(&t.Dark)
	return t
}

// PhoneTheme is the compact layout's look: cool neutral surfaces and a blue for what is yours and the action that moves work forward, with orange, rose, green and sky for status alone. An explicit dark variant still wins.
func PhoneTheme(variant string) *core.Theme {
	phoneThemesOnce.Do(func() {
		phoneBaseTheme = buildPhoneBase()
		names := theme.DarkNames()
		phoneCache = make(map[string]*core.Theme, len(names))
		for _, name := range names {
			t := phoneBaseTheme.Clone()
			t.Dark = theme.VariantTheme(name).Dark
			phoneCache[name] = t
		}
	})
	if t := phoneCache[variant]; t != nil {
		return t
	}
	return phoneBaseTheme
}
