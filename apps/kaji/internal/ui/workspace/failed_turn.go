package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// aboutAgent reports whether a failed turn's error is about the sign-in or the account of the agent it names.
func aboutAgent(item protocol.TimelineItem) bool {
	return item.FromProvider != "" && (item.ErrorCode == protocol.ErrorCodeTurnSignIn || item.ErrorCode == protocol.ErrorCodeTurnNoCredit)
}

// FailedTurnWayOut is the button that gets somebody past the failed turn of row: its test ID, its text and what it does. run is nil when there is none. Only the last turn can be tried again.
func FailedTurnWayOut(cx *core.Scope, app *state.AppState, sessionID string, row protocol.TimelineRow) (testID string, text func() string, run func()) {
	item := row.Item
	switch {
	case item.ErrorCode == protocol.ErrorCodeTurnServiceAway:
		return "chat-try-again", func() string { return locales.SessionMoveRetry(cx) }, func() { app.RetryFailedTurn(sessionID, row.Sequence) }
	case item.ErrorCode == protocol.ErrorCodeTurnSignIn && item.FromProvider != "":
		return "chat-sign-in", func() string { return locales.ShellAgentLogin(cx) }, func() { app.OpenProviderDetails(item.FromProvider) }
	case aboutAgent(item):
		return "chat-agent-account", func() string { return locales.TaskRepair(cx) }, func() { app.OpenProviderDetails(item.FromProvider) }
	}
	target := state.FailedTurnRepair(item, core.Untracked(cx, func() string { return TimelineErrorText(cx, app, item) + " " + TimelineErrorDetail(cx, item) }))
	if target == "" {
		return "", nil, nil
	}
	return "chat-repair", func() string { return locales.TaskRepair(cx) }, func() { app.OpenSetting(target) }
}

// failedTurnAction is the way out of a failed turn in its row.
func failedTurnAction(app *state.AppState, sessionID func() string, row protocol.TimelineRow) core.Node {
	shown := func() bool {
		return row.Item.ErrorCode != protocol.ErrorCodeTurnServiceAway || app.TurnEndedAt(sessionID(), row.Sequence)
	}
	return core.Show{When: shown, Then: func(cx *core.Scope) core.Node {
		id, text, run := FailedTurnWayOut(cx, app, core.Untracked(cx, sessionID), row)
		if run == nil {
			return core.Group{}
		}
		return motion.Action{TestID: id, TextFunc: text, Size: ui.SizeSmall, Variant: ui.ButtonOutline, OnPress: run}
	}}
}
