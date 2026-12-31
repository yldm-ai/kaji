package flow

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (f *flow) canPlan() bool {
	s := f.ServerInfo.Get()
	return s.Features.BoardPlanning && s.Access.Allows(protocol.PermWorkspaceWrite)
}

func (f *flow) planner(cx *core.Scope) core.Node {
	return core.Show{When: f.planning.Get, Then: func(cx *core.Scope) core.Node {
		board := f.board()
		goal := core.NewSignal(cx, "")
		busy := core.NewSignal(cx, false)
		saving := core.NewSignal(cx, false)
		tasks := core.NewSignalFunc(cx, []protocol.PlannedTask(nil), nil)
		selected := core.NewSignal(cx, uint(0))
		message := core.NewSignal(cx, "")
		ctx, cancel := context.WithCancel(context.Background())
		cx.Cleanup(cancel)
		// Each request takes the connection of its time, because a restart of the daemon replaces it while the dialog is open.
		current := func() bool { return ctx.Err() == nil && board.ID == f.board().ID }
		// The keys of the proposals: a card whose answer got lost is asked for again with the same one.
		var keys []string
		generate := func() {
			text := strings.TrimSpace(goal.GetUntracked())
			if !current() || text == "" || busy.GetUntracked() {
				return
			}
			client := f.Client()
			if client == nil {
				message.Set(locales.DaemonNotConnected(cx))
				return
			}
			busy.Set(true)
			message.Set("")
			go func() {
				req, stop := context.WithTimeout(ctx, 2*time.Minute)
				defer stop()
				list, err := client.PlanBoard(req, board.ProjectID, text)
				f.Scope.Post(func() {
					if !current() {
						return
					}
					busy.Set(false)
					if err != nil {
						message.Set(f.UserError(err))
						return
					}
					if len(list) == 0 {
						message.Set(locales.FlowNoPlan(cx))
						return
					}
					keys = make([]string, len(list))
					for i := range keys {
						keys[i] = state.NewCardKey()
					}
					selected.Set(1<<len(list) - 1)
					tasks.Set(list)
				})
			}()
		}
		// A successful insert leaves the selection before the next request. A partial failure keeps only the unsaved work selected.
		var save func()
		saved := core.NewSignal(cx, uint(0))
		save = func() {
			if !current() {
				return
			}
			for i, t := range tasks.GetUntracked() {
				bit := uint(1) << i
				if selected.GetUntracked()&bit == 0 {
					continue
				}
				saving.Set(true)
				f.Boards.EditCard(protocol.BoardCard{Key: keys[i], BoardID: board.ID, Title: t.Title, Prompt: t.Prompt}, func(ok bool) {
					if !current() {
						return
					}
					if !ok {
						saving.Set(false)
						return
					}
					saved.Set(saved.GetUntracked() | bit)
					selected.Set(selected.GetUntracked() &^ bit)
					save()
				})
				return
			}
			f.clearFilters()
			f.planning.Set(false)
		}
		proposals := func() bool { return len(tasks.Get()) > 0 }
		label := func() string { return locales.FlowGoal(cx) }
		colors := ui.ColorsOf(cx)
		return motion.Dialog{TestID: "flow-planner", Open: f.planning.Get, OnOpenChange: func(v bool, _ base.Reason) {
			if !saving.GetUntracked() {
				f.planning.Set(v)
			}
		}, TitleFunc: func() string {
			if proposals() {
				return locales.FlowProposals(cx)
			}
			return locales.FlowPlan(cx)
		}, Style: core.Style{Width: core.Pt(590)}, Children: []core.Node{
			core.Show{When: proposals, Then: func(cx *core.Scope) core.Node {
				rows := []core.Node{}
				for i, t := range tasks.Get() {
					bit := uint(1) << i
					row := &core.Ref{}
					rows = append(rows, core.View{LabelFor: row, Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 10, Padding: core.All(8)}, Children: []core.Node{
						motion.Checkbox{Ref: row, TestID: "flow-proposal-" + strconv.Itoa(i), Checked: func() bool { return selected.Get()&bit != 0 || saved.Get()&bit != 0 }, OnChange: func(v bool) {
							mask := selected.GetUntracked() &^ bit
							if v {
								mask |= bit
							}
							selected.Set(mask)
						}, Disabled: func() bool { return saving.Get() || saved.Get()&bit != 0 }, LabelFunc: func() string { return t.Title }},
						core.View{Style: core.Style{Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
							theme.Textf(func() string { return t.Title }, 14, ui.Semibold, colors.Text),
							theme.Textf(func() string { return t.Prompt }, 13, ui.Regular, colors.Muted),
						}},
					}})
				}
				return core.Group{
					core.Scroll{Style: core.Style{Height: core.Pt(320)}, Children: []core.Node{core.View{Children: rows}}},
					f.warning(cx),
					motion.Action{TestID: "flow-create-selected", TextFunc: func() string { return locales.FlowCreateSelected(cx) }, Disabled: func() bool { return saving.Get() || selected.Get() == 0 }, OnPress: save},
				}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Group{
					motion.Input{TestID: "flow-goal", Value: goal.Get, OnChange: goal.Set, AutoFocus: true, Multiline: true, Disabled: busy.Get, PlaceholderFunc: label, LabelFunc: label},
					core.Show{When: func() bool { return message.Get() != "" }, Then: func(cx *core.Scope) core.Node { return theme.Textf(message.Get, 13, ui.Regular, colors.Danger) }},
					core.Show{When: busy.Get, Then: func(cx *core.Scope) core.Node { return center(ui.Spinner{Size: 18}) }, Else: func(cx *core.Scope) core.Node {
						return motion.Action{TestID: "flow-generate", Icon: lucide.Sparkles, TextFunc: func() string {
							if message.Get() != "" {
								return locales.FlowTryAgain(cx)
							}
							return locales.FlowRunPlan(cx)
						}, Disabled: func() bool { return strings.TrimSpace(goal.Get()) == "" }, OnPress: generate}
					}},
				}
			}},
		}}
	}}
}
