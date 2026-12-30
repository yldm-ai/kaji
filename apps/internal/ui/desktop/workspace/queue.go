package workspace

import (
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/handorder"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func queueRow(cx *core.Scope, app *state.AppState, sessionID func() string, queued func() []protocol.QueuedMessage, item func() protocol.QueuedMessage, index func() int) core.Node {
	owner := sessionID()
	key := app.Chat.SessionDraftKey(owner)
	disabled := func() bool {
		a := app.Session(owner)
		if a == nil || owner != sessionID() || key != app.Chat.SessionDraftKey(owner) {
			return true
		}
		_, _, _, moved := protocol.SessionMovedTo(*a)
		return moved || app.QueueMoving(owner)
	}
	colors := ui.ColorsOf(cx)
	cwd := ""
	if a := core.Untracked(cx, func() *protocol.SessionSnapshot { return app.Session(owner) }); a != nil {
		cwd = a.Cwd
	}
	expanded := core.NewSignal(cx, false)
	text := func() string {
		msg := item()
		parts := []string{}
		if msg.Text != "" {
			parts = append(parts, msg.Text)
		}
		for _, att := range msg.Attachments {
			parts = append(parts, att.Name)
		}
		return strings.Join(parts, " · ")
	}
	row := handorder.Row{List: "queue", Key: key, ID: item().ID, Text: text, Disabled: disabled,
		IDs: func() []string {
			rows := queued()
			ids := make([]string, len(rows))
			for i, q := range rows {
				ids[i] = q.ID
			}
			return ids
		},
		Move: func(id, to string) { app.MoveQueuedMessage(owner, id, to) },
	}
	line := &core.Ref{}
	motion.Fold(cx, line, expanded.Get)
	return row.Drop(cx, core.View{
		TestID: "queue-row-" + item().ID,
		Ref:    line,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, CornerRadius: 6},
		Children: []core.Node{
			row.Grip(cx, func() string { return locales.QueueOrder(cx) + " " + strconv.Itoa(index()+1) }, true),
			workspace.MessagePictures(cx, app, cwd, func() []protocol.SessionAttachment { return item().Attachments }, 24),
			motion.Button{
				TestID: "queue-preview-" + item().ID, Expanded: expanded.Get,
				LabelFunc: func() string {
					label := locales.QueueExpand(cx)
					if expanded.Get() {
						label = locales.QueueCollapse(cx)
					}
					return label + " · " + text()
				},
				Style:   core.Style{MinWidth: core.Pt(0), FlexGrow: 1, FlexShrink: core.Shrink(1), Padding: core.Symmetric(5, 4), CornerRadius: 5},
				OnPress: func(core.PressEvent) { expanded.Set(!expanded.GetUntracked()) },
				Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
					lines := 1
					if expanded.Get() {
						lines = 0
					}
					return core.Text{TestID: "queue-text-" + item().ID, ContentFunc: func() string { return strings.Join(workspace.WaitingText(item()), " · ") }, MaxLines: lines, Style: core.Style{FontSize: 12}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }}
				})},
			},
			queueActions(cx, app, owner, item, disabled),
		},
	})
}

func queueActions(cx *core.Scope, app *state.AppState, owner string, item func() protocol.QueuedMessage, disabled func() bool) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
		Children: []core.Node{
			motion.Action{
				TestID: "queue-edit", Disabled: disabled,
				TextFunc: func() string { return locales.QueueEdit(cx) },
				Icon:     lucide.Pencil,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress: func() {
					if !disabled() {
						app.EditQueuedMessage(owner, item())
					}
				},
			},
			motion.Action{
				TestID: "queue-promote", Disabled: disabled,
				TextFunc: func() string {
					if a := app.Session(owner); a != nil && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || a.ActiveTurnID != "") {
						return locales.QueueStopAndSend(cx)
					}
					return locales.QueueSendNow(cx)
				},
				Variant: ui.ButtonOutline,
				Size:    ui.SizeSmall,
				OnPress: func() {
					if !disabled() {
						app.SendQueuedMessageNow(owner, item().ID)
					}
				},
			},
			motion.IconButton{
				Icon:   lucide.X,
				Size:   22,
				TestID: "queue-withdraw", Disabled: disabled, LabelFunc: func() string { return locales.QueueRemoveMessage(cx) },
				OnPress: func() {
					if !disabled() {
						app.RemoveQueuedMessage(owner, item())
					}
				},
			},
		},
	}
}
