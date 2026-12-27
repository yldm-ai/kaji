package workspace

import (
	"cmp"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TimelineErrorText is a timeline error row's message in the app's language: a turn the stall watchdog or the repeat guard stopped is described from its details, a failure of the sign-in or the model's service in plain words, any other error keeps the daemon's text.
func TimelineErrorText(cx *core.Scope, app *state.AppState, item protocol.TimelineItem) string {
	switch {
	case item.ErrorCode == protocol.ErrorCodeTurnStalled && item.Stall != nil:
		return locales.SessionTurnStalled(cx, strconv.Itoa(item.Stall.Minutes))
	case item.ErrorCode == protocol.ErrorCodeTurnRepeated && item.Repeat != nil:
		return locales.SessionTurnRepeated(cx)
	case item.ErrorCode == protocol.ErrorCodeTurnServiceAway:
		return locales.TurnServiceAway(cx)
	case item.ErrorCode == protocol.ErrorCodeTurnFolderHeld:
		return locales.TurnFolderHeld(cx)
	case aboutAgent(item):
		agent := item.FromProvider
		if p := app.ProviderByID(agent); p != nil {
			agent = cmp.Or(p.Label, agent)
		}
		if item.ErrorCode == protocol.ErrorCodeTurnNoCredit {
			return locales.TurnNoCredit(cx, agent)
		}
		return locales.TurnSignIn(cx, agent)
	case item.ErrorCode == protocol.ErrorCodeTurnRepeated:
		return locales.SessionTurnThoughtInCircles(cx)
	}
	return item.Text
}

// TimelineErrorDetail is the secondary line of a timeline error row: the tools a stalled turn left running the call a stuck turn repeated, or what the agent itself said about a failure told in plain words, or "" when there is none.
func TimelineErrorDetail(cx *core.Scope, item protocol.TimelineItem) string {
	switch {
	case item.ErrorCode == protocol.ErrorCodeTurnStalled && item.Stall != nil && len(item.Stall.InFlightTools) > 0:
		tools := make([]string, len(item.Stall.InFlightTools))
		for i, name := range item.Stall.InFlightTools {
			tools[i] = protocol.ToolLabel(name)
		}
		return locales.SessionTurnStalledTools(cx, strings.Join(tools, ", "))
	case item.ErrorCode == protocol.ErrorCodeTurnRepeated && item.Repeat != nil:
		return locales.SessionTurnRepeatedCall(cx, protocol.ToolLabel(item.Repeat.Tool), strconv.Itoa(item.Repeat.Calls))
	case item.ErrorCode == protocol.ErrorCodeTurnServiceAway, item.ErrorCode == protocol.ErrorCodeTurnFolderHeld, aboutAgent(item):
		return item.Text
	}
	return ""
}
