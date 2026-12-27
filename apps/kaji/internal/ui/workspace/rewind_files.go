package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RewindPrompt shows the message a rewind goes back to, with buttons to the ones before and after it.
func RewindPrompt(cx *core.Scope, app *state.AppState, size core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	said := func() string {
		row := app.RewindTargetRow.Get()
		if row == nil {
			return ""
		}
		return strings.Join(strings.Fields(state.SentText(*row)), " ")
	}
	step := func(testID string, icon func() *core.SVG, label func(*core.Scope) string, delta int) core.Node {
		return motion.IconButton{TestID: testID, Icon: icon, Size: 26, LabelFunc: func() string { return label(cx) }, Disabled: func() bool { return !app.CanStepRewind(delta) }, OnPress: func() { app.StepRewind(delta) }}
	}
	text := theme.Textf(said, size, ui.Medium, colors.Text)
	text.TestID, text.MaxLines = "rewind-prompt", 2
	text.Style = text.Style.Merge(core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)})
	return core.Show{When: func() bool { return said() != "" }, Then: func(cx *core.Scope) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
			text,
			core.Show{When: func() bool { return app.CanStepRewind(-1) || app.CanStepRewind(1) }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.NoShrink}, Children: []core.Node{
					step("rewind-earlier", lucide.ChevronUp, locales.RewindEarlier, -1),
					step("rewind-later", lucide.ChevronDown, locales.RewindLater, 1),
				}}
			}},
		}}
	}}
}

// RewindFiles says what going back to a message does to the files, why they cannot go back, or that the host could not tell. Nothing stands there until it answered.
func RewindFiles(cx *core.Scope, app *state.AppState, size core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: app.Rewind.Told, Then: func(cx *core.Scope) core.Node {
		preview := func() protocol.RewindPreview {
			if p := app.Rewind.Result.Get(); p != nil {
				return *p
			}
			return protocol.RewindPreview{}
		}
		line := theme.Textf(func() string {
			if app.Rewind.Unknown.Get() {
				return locales.RewindFilesUnknown(cx)
			}
			return rewindSummary(cx, preview())
		}, size, ui.Regular, colors.Muted)
		line.TestID = "rewind-files-summary"
		return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
			line,
			core.Show{When: func() bool { return len(preview().Files) > 0 }, Then: func(cx *core.Scope) core.Node {
				return core.Scroll{TestID: "rewind-files", Style: core.Style{MaxHeight: core.Pt(190), MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{Gap: 3}, Children: []core.Node{
						core.Each(func() []protocol.RewindFile { return preview().Files }, func(f protocol.RewindFile) string { return f.Path }, func(cx *core.Scope, item func() protocol.RewindFile, _ func() int) core.Node {
							name := theme.Textf(func() string { return item().Path }, size, ui.Regular, colors.Text)
							name.MaxLines, name.EllipsizeMode = 1, core.EllipsizeHead
							name.Style = name.Style.Merge(core.Style{FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)})
							restored := theme.Textf(func() string { return locales.RewindFileRestored(cx) }, size, ui.Regular, colors.Muted)
							restored.Style = restored.Style.Merge(core.Style{FlexShrink: core.NoShrink})
							return core.View{TestID: "rewind-file-" + item().Path, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
								name,
								core.Show{When: func() bool { return item().Restored }, Then: func(*core.Scope) core.Node { return restored }},
								core.Show{When: func() bool { return !item().Binary && !item().Restored }, Then: func(cx *core.Scope) core.Node {
									return diffCounts(cx, func() int { return item().Additions }, func() int { return item().Deletions })
								}},
							}}
						}),
						core.Show{When: func() bool { return preview().FileCount > len(preview().Files) }, Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string {
								p := preview()
								return locales.RewindFilesMore(cx, strconv.Itoa(p.FileCount-len(p.Files)))
							}, size, ui.Regular, colors.Muted)
						}},
					}},
				}}
			}},
		}}
	}}
}

// rewindSummary is p in a line.
func rewindSummary(cx *core.Scope, p protocol.RewindPreview) string {
	switch p.Unavailable {
	case "":
	case protocol.RewindInsideTurn:
		return locales.RewindFilesInsideTurn(cx)
	default:
		return locales.RewindFilesNoCheckpoint(cx)
	}
	parts := []string{locales.RewindFilesNone(cx)}
	if p.FileCount > 0 {
		parts[0] = locales.RewindFilesChange(cx, p.FileCount)
	}
	if p.Kept > 0 {
		parts = append(parts, locales.RewindFilesKept(cx, p.Kept))
	}
	return strings.Join(parts, " · ")
}
