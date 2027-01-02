package phone

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StatusLabel names a status of the task ledger, one of the protocol.Task constants or state.StatusBlocked, as the filters of the Control tab do.
func StatusLabel(cx *core.Scope, status string) string {
	switch status {
	case protocol.TaskNeedsInput:
		return locales.PhControlWaiting(cx)
	case state.StatusBlocked:
		return locales.TaskBoardBlocked(cx)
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
	case name == "" || state.IsContainerID(name):
		if resolved := app.RemoteHostName(id); resolved != "" && (!state.IsContainerID(resolved) || name == "") {
			name = resolved
		}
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
	// ShowStatus reports whether the status label is drawn beside Host; nil draws it whenever Status is set. Spoken always includes Status for assistive technology.
	ShowStatus func() bool
}

// rowSessionID is id without the name of its computer, which stands beside it in the line: a long name would leave no room for the host and the status.
func rowSessionID(id string) string {
	if !protocol.IsSessionID(id) {
		return id
	}
	return "se-" + protocol.ShortSessionID(id)
}

// Spoken is the line for assistive technology.
func (l StatusLine) Spoken(cx *core.Scope) string {
	var status string
	if l.Status != nil {
		status = StatusLabel(cx, l.Status())
	}
	return Spoken(status, strings.ReplaceAll(l.Host(), " · ", ", "), l.ID())
}

func (l StatusLine) Render(cx *core.Scope) core.Node {
	colors := ColorsOf(cx)
	showStatus := func() bool {
		return l.Status != nil && (l.ShowStatus == nil || l.ShowStatus())
	}
	return core.View{TestID: l.TestID, Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 8}, Children: []core.Node{
		core.Show{When: showStatus, Then: func(*core.Scope) core.Node {
			return Label(func() string { return StatusLabel(cx, l.Status()) }, TypeMeta.Merge(core.Style{FlexShrink: core.NoShrink, FontWeight: ui.Semibold}), func() core.Color {
				switch l.Status() {
				case protocol.TaskRunning:
					return colors.Up()
				case protocol.TaskNeedsInput, state.StatusBlocked:
					return colors.Waiting()
				case protocol.TaskFailed:
					return colors.Danger()
				case protocol.TaskArchived:
					return colors.Faint()
				}
				return colors.Muted()
			}, 1)
		}},
		Label(l.Host, TypeMeta.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}), colors.Muted, 1),
		core.Show{When: func() bool { return l.ID() != "" }, Then: func(*core.Scope) core.Node {
			return Label(func() string { return rowSessionID(l.ID()) }, TypeMonoLine.Merge(core.Style{LineHeight: 18, FlexShrink: core.NoShrink}), colors.Faint, 1)
		}},
	}}
}
