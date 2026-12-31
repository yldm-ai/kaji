package screens

import (
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
)

// deviceOption marks the options of the video session's display menu that are devices.
const deviceOption = "device:"

// remoteDisplays chooses which display or device of the host the view shows, where it has several. In a narrow window it is a round button like those beside it, so that the bar keeps room for the host's name.
func remoteDisplays(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	options := func() []ui.Option[string] { return remoteDisplayOptions(cx, rd) }
	shown := func() string {
		if rd.Video.Get() != 0 {
			return rd.VideoDisplays.Get().Shown
		}
		return strconv.Itoa(rd.DisplayID.Get())
	}
	show := func(id string) {
		if rd.Video.GetUntracked() != 0 && !strings.HasPrefix(id, deviceOption) {
			if rd.SelectVideoDisplay != nil {
				rd.SelectVideoDisplay(id)
			}
			return
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(id, deviceOption)); err == nil {
			rd.ShowDisplay(n)
		}
	}
	return core.Show{
		When: func() bool { return len(options()) > 1 },
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { w := cx.Env().Window().Width; return w > 0 && w < theme.CompactBreakpoint },
				Then: func(cx *core.Scope) core.Node {
					return motion.Menu{
						TestID: "remote-desktop-display",
						LabelFunc: func() string {
							list := options()
							if i := slices.IndexFunc(list, func(o ui.Option[string]) bool { return o.Value == shown() }); i >= 0 {
								return list[i].Label
							}
							return ""
						},
						Align:     core.AlignEnd,
						MaxHeight: 420,
						Face:      remoteRoundFace(cx, lucide.Monitor),
						Children: []core.Node{
							core.Each(options, func(o ui.Option[string]) string { return o.Value }, func(cx *core.Scope, o func() ui.Option[string], at func() int) core.Node {
								return motion.MenuItem{
									TestID:   "remote-display-" + strconv.Itoa(core.Untracked(cx, at)),
									TextFunc: func() string { return o().Label },
									Checked:  func() bool { return o().Value == shown() },
									OnSelect: func() { show(o().Value) },
								}
							}),
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return motion.Select[string]{TestID: "remote-desktop-display", LabelFunc: func() string { return locales.RemoteDesktopDisplays(cx) }, OptionsFunc: options, Value: shown, OnChange: show}
				},
			}
		},
	}
}

// remoteDisplayOptions are the host's displays by number and its devices by name. A video session has names of its own for the displays, and the devices beside them.
func remoteDisplayOptions(cx *core.Scope, rd *state.RemoteDesktopState) []ui.Option[string] {
	var out []ui.Option[string]
	number := func(i int) string { return locales.RemoteDesktopDisplay(cx, strconv.Itoa(i+1)) }
	if rd.Video.Get() != 0 {
		displays := rd.VideoDisplays.Get().IDs
		for i, id := range displays {
			out = append(out, ui.Option[string]{Value: id, Label: number(i)})
		}
		if len(displays) > 0 {
			for _, d := range rd.Devices() {
				out = append(out, ui.Option[string]{Value: deviceOption + strconv.Itoa(d.ID), Label: d.Name})
			}
		}
		return out
	}
	if status := st(rd); status != nil {
		for i, d := range status.Displays {
			label := d.Name
			if !d.IsDevice() {
				label = number(i)
			}
			out = append(out, ui.Option[string]{Value: strconv.Itoa(d.ID), Label: label})
		}
	}
	return out
}
