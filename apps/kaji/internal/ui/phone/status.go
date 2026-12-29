package phone

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StatusLabel names a status of the task ledger, one of the protocol.Task constants, as the filters of the Control tab do.
func StatusLabel(cx *core.Scope, status string) string {
	switch status {
	case protocol.TaskNeedsInput:
		return locales.PhControlWaiting(cx)
	case protocol.TaskDone:
		return locales.PhControlFinished(cx)
	case protocol.TaskFailed:
		return locales.PhControlFailed(cx)
	case protocol.TaskArchived:
		return locales.PhSpaceArchived(cx)
	}
	return locales.PhControlRunning(cx)
}

// RowHost is the host of r's session (tracked), with a word when it is away, as r's status is the last known one then.
func RowHost(cx *core.Scope, app *state.AppState, r state.ControlRow) string {
	return HostLine(cx, app, r.HostID, r.HostName, r.Offline)
}

// HostLine is the host with ID id, "" for the active one, called name where that is known (tracked), with a word when it is away.
func HostLine(cx *core.Scope, app *state.AppState, id, name string, away bool) string {
	switch {
	case id == "":
		name, away = app.ActiveHostName(), app.Unreachable()
	case name == "":
		name = app.RemoteHostName(id)
	}
	if away {
		return name + " · " + locales.HomeHostOffline(cx)
	}
	return name
}

// StatusLine says which status a session has, on which host it is and its ID.
type StatusLine struct {
	TestID           string
	Status, Host, ID func() string
}

// Spoken is the line for assistive technology.
func (l StatusLine) Spoken(cx *core.Scope) string {
	return Spoken(StatusLabel(cx, l.Status()), strings.ReplaceAll(l.Host(), " · ", ", "), l.ID())
}

func (l StatusLine) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	return core.View{TestID: l.TestID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
		Label(func() string { return StatusLabel(cx, l.Status()) }, TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink, FontWeight: ui.Semibold}), func() core.Color {
			switch l.Status() {
			case protocol.TaskRunning:
				return colors.Up()
			case protocol.TaskNeedsInput:
				return colors.Waiting()
			case protocol.TaskFailed:
				return colors.Danger()
			case protocol.TaskArchived:
				return colors.Faint()
			}
			return colors.Muted()
		}, 1),
		Label(l.Host, TypeMeta.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1),
		core.Show{When: func() bool { return l.ID() != "" }, Then: func(*core.Scope) core.Node {
			return Label(l.ID, TypeMonoLine.Merge(core.Style{LineHeight: 18, FlexShrink: core.NoShrink}), colors.Faint, 1)
		}},
	}}
}
