package sheets

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/changelog"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// ChangelogSheet is changelogDialog on a phone or a tablet. keys compares the changed default keys, for a tablet with a keyboard.
func ChangelogSheet(cx *core.Scope, app *state.AppState, visible func() []changelog.Release, hasMore func() bool, more func(), keys func(*core.Scope) core.Node) core.Node {
	sh, colors := app.Shell, phone.ColorsOf(cx)
	text := func(markdown string) core.Node {
		return ui.TextView{Markdown: markdown, Selectable: true, Styles: textview.Styles{textview.PartRoot: phone.TypeReading}}
	}
	return phone.Sheet{TestID: "changelog-dialog", Open: sh.ChangelogOpen.Get, OnClose: func() { sh.CloseChangelog(changelog.Latest()) }, Title: func() string { return locales.ShellWhatsNew(cx) }, Children: []core.Node{phone.Pad(20,
		core.Show{When: sh.KeymapNotice.Get, Then: keys},
		core.Each(visible, func(r changelog.Release) string { return r.Version }, func(cx *core.Scope, item func() changelog.Release, _ func() int) core.Node {
			r := core.Untracked(cx, item)
			kids := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
				core.Text{Role: core.RoleHeader, Content: r.Version, Style: phone.TypeName, StyleFunc: theme.Colored(colors.Text)},
				phone.Label(func() string { return r.Date }, phone.TypeMeta, colors.Muted, 1),
			}}}
			if r.Highlights != "" {
				kids = append(kids, text(r.Highlights))
			}
			if len(r.Sections) > 0 {
				groups := make([]core.Node, len(r.Sections))
				for i, s := range r.Sections {
					groups[i] = releaseGroup(cx, "changelog-group-"+strconv.Itoa(i), s, text)
				}
				kids = append(kids, core.View{Children: groups})
			}
			return core.View{TestID: "changelog-release-" + r.Version, Style: core.Style{Gap: 8}, Children: kids}
		}),
		core.Show{When: hasMore, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "changelog-more", Text: func() string { return locales.ShellShowMore(cx) }, OnPress: more}
		}},
	)}}
}

// releaseGroup is a heading of a release with the number of its entries, folded at first: a press on the row shows them.
func releaseGroup(cx *core.Scope, id string, s changelog.Section, text func(markdown string) core.Node) core.Node {
	colors, open := phone.ColorsOf(cx), core.NewSignal(cx, false)
	count := strconv.Itoa(s.Entries())
	return core.View{TestID: id, Children: []core.Node{
		base.Button{Label: phone.Spoken(s.Title, count), Expanded: open.Get, OnPress: func(core.PressEvent) { open.Set(!open.GetUntracked()) },
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				core.View{Style: phone.Grow, Children: []core.Node{phone.Label(func() string { return s.Title }, phone.TypeSection, colors.Text, 0)}},
				phone.Label(func() string { return count }, phone.TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink}), colors.Faint, 1),
				theme.Icon(func() *core.SVG {
					if open.Get() {
						return lucide.ChevronDown()
					}
					return lucide.ChevronRight()
				}, 18, colors.Faint),
			}},
		core.Show{When: open.Get, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Edges{Bottom: 12}}, Children: []core.Node{text(s.Body)}}
		}},
	}}
}
