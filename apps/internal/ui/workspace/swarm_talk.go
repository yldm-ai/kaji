package workspace

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// swarmTalkShown is how many messages of a swarm are on screen.
const swarmTalkShown = 6

// SwarmTalk shows the last messages in a swarm and takes one of the user for its workers.
func SwarmTalk(cx *core.Scope, app *state.AppState, sw func() protocol.SwarmInfo) core.Node {
	colors := ui.ColorsOf(cx)
	text := core.NewSignal(cx, "")
	to := core.NewSignal(cx, protocol.SwarmAll)
	sending := core.NewSignal(cx, false)
	open := func() []protocol.SwarmTaskState {
		var out []protocol.SwarmTaskState
		for _, t := range SwarmTasks(sw()) {
			if t.State != protocol.SwarmStateDone {
				out = append(out, t)
			}
		}
		return out
	}
	// The one chosen may be done by now.
	recipient := func() string {
		for _, t := range open() {
			if t.TaskID == to.Get() {
				return t.TaskID
			}
		}
		return protocol.SwarmAll
	}
	send := func() {
		sent := strings.TrimSpace(text.GetUntracked())
		if sent == "" || sending.GetUntracked() {
			return
		}
		sending.Set(true)
		app.TellSwarm(core.Untracked(cx, sw).ID, core.Untracked(cx, recipient), sent, func(ok bool) {
			sending.Set(false)
			if ok && strings.TrimSpace(text.GetUntracked()) == sent {
				text.Set("")
			}
		})
	}
	return core.Group{
		core.EachFunc(func() []protocol.SwarmMessage {
			all := sw().Messages
			return all[max(0, len(all)-swarmTalkShown):]
		}, func(m protocol.SwarmMessage) int64 { return m.ID }, equalSwarmMessage, func(cx *core.Scope, m func() protocol.SwarmMessage, _ func() int) core.Node {
			return core.View{TestID: "swarm-message", Style: core.Style{Gap: 2}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return SwarmMessageRoute(cx, m()) }, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Muted)},
				core.Text{ContentFunc: func() string { return m().Text }, MaxLines: 6, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Text)},
			}}
		}),
		core.Show{When: func() bool { return app.ServerInfo.Get().Features.SwarmMessages && sw().Budget.Stop == nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				motion.Select[string]{
					TestID: "swarm-message-to",
					OptionsFunc: func() []ui.Option[string] {
						options := []ui.Option[string]{{Value: protocol.SwarmAll, Label: locales.SwarmEveryWorker(cx)}}
						for _, t := range open() {
							options = append(options, ui.Option[string]{TestID: "swarm-message-to-" + t.TaskID, Value: t.TaskID, Label: t.Title})
						}
						return options
					},
					Value:     recipient,
					OnChange:  to.Set,
					LabelFunc: func() string { return locales.SwarmMessageTo(cx) },
					Style:     core.Style{Width: core.Pt(130)},
				},
				motion.Input{
					TestID:          "swarm-message-text",
					Value:           text.Get,
					OnChange:        text.Set,
					OnSubmit:        func(string) { send() },
					PlaceholderFunc: func() string { return locales.SwarmMessage(cx) },
					LabelFunc:       func() string { return locales.SwarmMessage(cx) },
					Style:           core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				},
				motion.IconButton{TestID: "swarm-message-send", Icon: lucide.Send, Size: 28, LabelFunc: func() string { return locales.SessionSend(cx) }, Disabled: func() bool { return sending.Get() || strings.TrimSpace(text.Get()) == "" }, OnPress: send},
			}}
		}},
	}
}

// SwarmMessageRoute says from whom a message is and who got it.
func SwarmMessageRoute(cx *core.Scope, m protocol.SwarmMessage) string {
	name := func(s string) string {
		switch s {
		case protocol.SwarmLead:
			return locales.StudioTeamLeader(cx)
		case protocol.SwarmUser:
			return locales.SwarmMessageYou(cx)
		}
		return s
	}
	// A message to all names every worker.
	const named = 3
	more := ""
	if n := len(m.To) - named; n > 1 {
		m.To, more = m.To[:named], fmt.Sprintf(" +%d", n)
	}
	to := make([]string, len(m.To))
	for i, s := range m.To {
		to[i] = name(s)
	}
	return name(m.From) + " → " + strings.Join(to, ", ") + more
}
