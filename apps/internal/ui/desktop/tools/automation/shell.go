package automation

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop/focus"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

type step struct {
	Key            int
	Bot, Text      string
	Gate, Previous bool
}

func spec(name string, ws protocol.Workspace, steps []step) protocol.WorkflowSpec {
	w := protocol.WorkflowSpec{Name: strings.TrimSpace(name), Cwd: ws.Cwd, Trigger: "manual"}
	for i, v := range steps {
		p := strings.TrimSpace(v.Text)
		if v.Previous && i > 0 {
			p += "\n\n{{steps." + w.Steps[i-1].ID + ".output}}"
		}
		node := protocol.WorkflowStep{ID: "step_" + strconv.Itoa(i+1), Name: strings.SplitN(strings.TrimSpace(v.Text), "\n", 2)[0], Prompt: p}
		if v.Gate {
			node.Kind = "gate"
		} else {
			node.Kind = "bot"
			node.WorkspaceID = ws.ID
			node.BotID = v.Bot
		}
		w.Steps = append(w.Steps, node)
	}
	return w
}

type workflowDraft struct {
	ID, Workspace, Name string
	Steps               []step
}

// submission keeps the same workflow ID if the editor is reopened before the daemon replies.
func (d workflowDraft) submission() workflowDraft {
	if d.ID == "" {
		d.ID = "wf-" + uuid.NewString()
	}
	return d
}

type Automation struct {
	host string
	edit *core.Signal[bool]
}

func New(cx *core.Scope) *Automation {
	return &Automation{edit: core.NewSignal(cx, true)}
}

func (v *Automation) Page(cx *core.Scope, a *state.AppState) core.Node {
	host := core.NewMemo(cx, func() string { return a.ServerInfo.Get().ServerID })
	return core.Dynamic(func(cx *core.Scope) core.Node {
		id := host.Get()
		if id == "" {
			return core.Group{}
		}
		if v.host != id {
			v.host = id
			v.edit.Set(true)
		}
		return editor(cx, a, id, v.edit)
	})
}

func editor(cx *core.Scope, a *state.AppState, host string, edit *core.Signal[bool]) core.Node {
	c := ui.ColorsOf(cx)
	saving := core.NewSignal(cx, false)
	storage := core.NewPersisted(cx, "kaji.automation.draft."+host, workflowDraft{}, core.PersistOptions{})
	initial := storage.GetUntracked()
	hasDraft := len(initial.Steps) != 0
	if len(initial.Steps) == 0 {
		initial = workflowDraft{Workspace: a.SelectedWorkspaceID.GetUntracked(), Steps: []step{{Key: 1}}}
	}
	wsID := core.NewSignal(cx, initial.Workspace)
	name := core.NewSignal(cx, initial.Name)
	nodes := core.NewSignalFunc(cx, initial.Steps, slices.Equal[[]step])
	next := 0
	for _, v := range initial.Steps {
		next = max(next, v.Key)
	}
	available := func() []protocol.Workspace {
		var out []protocol.Workspace
		for _, w := range a.Workspaces.Get() {
			if !w.Archived && w.ProjectID != "" {
				out = append(out, w)
			}
		}
		return out
	}
	current := func() protocol.Workspace {
		all := available()
		for _, w := range all {
			if wsID.Get() == w.ID {
				return w
			}
		}
		if wsID.Get() == "" && len(all) == 1 {
			return all[0]
		}
		return protocol.Workspace{}
	}
	// Save edits locally without writing on every keystroke. Leaving the builder flushes the last edit.
	var timer *time.Timer
	var pending workflowDraft
	flush := func() {
		if timer == nil {
			return
		}
		timer.Stop()
		timer = nil
		if err := storage.Set(pending); err != nil {
			a.NotifyError(err.Error())
		}
	}
	cx.Cleanup(flush)
	cx.Effect(func() {
		draft := workflowDraft{Workspace: wsID.Get(), Name: name.Get(), Steps: nodes.Get()}
		changed := draft.Name != initial.Name || draft.Workspace != initial.Workspace || !slices.Equal(draft.Steps, initial.Steps)
		// Pin the sole destination once editing begins, even if the host sends its workspace list late.
		if draft.Workspace == "" && (changed || hasDraft) {
			if id := current().ID; id != "" {
				draft.Workspace = id
				changed = true
				wsID.Set(id)
			}
		}
		if !changed {
			return
		}
		hasDraft = true
		initial = draft
		pending = draft
		if timer == nil {
			timer = time.AfterFunc(300*time.Millisecond, func() { cx.Post(flush) })
		}
	})
	bots := func() []protocol.Bot { return a.Bots.ProjectBots(current().ProjectID) }
	// Let the daemon resolve the project lead at execution, even when the roster is still loading.
	target := func(v step) string { return cmp.Or(v.Bot, protocol.PrimaryBotTarget) }
	steps := func() []step {
		out := slices.Clone(nodes.Get())
		for i, v := range out {
			if !v.Gate {
				out[i].Bot = target(v)
			}
		}
		return out
	}
	// missing says what the workflow needs before the host can take it, "" for nothing.
	missing := func() string {
		if current().ID == "" {
			return locales.FocusMissing(cx, locales.CleanupColWorkspace(cx))
		}
		if strings.TrimSpace(name.Get()) == "" {
			return locales.FocusMissing(cx, locales.FocusName(cx))
		}
		for i, v := range steps() {
			step := " (" + strconv.Itoa(i+1) + ")"
			switch {
			case strings.TrimSpace(v.Text) == "":
				return locales.FocusMissing(cx, locales.FocusInstructions(cx)+step)
			case v.Gate:
			case !a.ServerInfo.Get().Features.WorkflowBots:
				return locales.ConnDaemonOutdated(cx, a.ActiveHostName())
			case v.Bot != protocol.PrimaryBotTarget && !slices.ContainsFunc(bots(), func(b protocol.Bot) bool { return b.ID == v.Bot && !b.Paused }):
				return locales.FocusMissing(cx, locales.SchedulesTargetBot(cx)+step)
			}
		}
		return ""
	}
	begun := func() bool {
		return strings.TrimSpace(name.Get()) != "" || slices.ContainsFunc(nodes.Get(), func(v step) bool { return strings.TrimSpace(v.Text) != "" })
	}
	ready := func() bool { return !saving.Get() && a.ConnStatus.Get() == "connected" && missing() == "" }
	add := func(gate bool) {
		next++
		nodes.Set(append(slices.Clone(nodes.GetUntracked()), step{Key: next, Gate: gate, Previous: true}))
	}
	// Keep deleted steps separately so undo never rewinds edits to the remaining steps.
	type removedStep struct {
		step  step
		index int
	}
	removed := core.NewSignalFunc(cx, []removedStep(nil), slices.Equal[[]removedStep])
	duplicate := func(i int) {
		list := slices.Clone(nodes.GetUntracked())
		clone := list[i]
		next++
		clone.Key = next
		nodes.Set(slices.Insert(list, i+1, clone))
	}
	remove := func(i int) {
		list := slices.Clone(nodes.GetUntracked())
		if len(list) <= 1 {
			return
		}
		history := removed.GetUntracked()
		if len(history) == 32 {
			history = history[1:]
		}
		removed.Set(append(slices.Clone(history), removedStep{step: list[i], index: i}))
		nodes.Set(slices.Delete(list, i, i+1))
	}
	restore := func() {
		history := removed.GetUntracked()
		if len(history) == 0 {
			return
		}
		last := history[len(history)-1]
		list := slices.Clone(nodes.GetUntracked())
		nodes.Set(slices.Insert(list, min(last.index, len(list)), last.step))
		removed.Set(history[:len(history)-1])
	}
	finish := func() {
		removed.Set(nil)
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		next++
		hasDraft = false
		initial = workflowDraft{Workspace: wsID.GetUntracked(), Steps: []step{{Key: next}}}
		if err := storage.Set(workflowDraft{}); err != nil {
			a.NotifyError(err.Error())
		}
		name.Set("")
		nodes.Set(initial.Steps)
		a.AutomationsTab.Set(state.AutomationsWorkflows)
		edit.Set(false)
	}
	if id := initial.ID; id != "" {
		a.RefreshWorkflows()
		cx.Effect(func() {
			if initial.ID == id && a.ServerInfo.Get().ServerID == host && slices.ContainsFunc(a.Workflows.Get(), func(w protocol.WorkflowSpec) bool { return w.ID == id }) {
				cx.Untrack(finish)
			}
		})
	}
	save := func() {
		if !ready() {
			return
		}
		submission := initial.submission()
		wf := spec(name.GetUntracked(), current(), steps())
		wf.ID = submission.ID
		data, err := yaml.Marshal(wf)
		if err != nil {
			a.NotifyError(err.Error())
			return
		}
		cl := a.Client()
		if cl == nil {
			return
		}
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		submission.Workspace = current().ID
		if err := storage.Set(submission); err != nil {
			a.NotifyError(err.Error())
			return
		}
		initial.ID = submission.ID
		saving.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			saved, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{ID: wf.ID, Cwd: wf.Cwd, YAMLSource: string(data)})
			a.Scope.Post(func() {
				if !cx.Disposed() {
					saving.Set(false)
				}
				if err != nil {
					a.NotifyError(err.Error())
				} else {
					a.RefreshWorkflows()
					a.NotifyInfo(locales.FileSaved(a.Scope, saved.Name))
				}
				if err == nil && !cx.Disposed() && initial.ID == saved.ID {
					finish()
				}
			})
		}()
	}
	builder := func(cx *core.Scope) core.Node {
		return core.Scroll{Style: ui.FillRest, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(790), AlignSelf: core.AlignCenter, Padding: core.All(20), Gap: 10}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
					motion.Input{TestID: "automation-name", Value: name.Get, OnChange: name.Set, PlaceholderFunc: func() string { return locales.FocusName(cx) }, LabelFunc: func() string { return locales.FocusName(cx) }, Style: core.Style{FlexGrow: 1}},
					motion.Select[string]{TestID: "automation-workspace", OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, w := range available() {
							out = append(out, ui.Option[string]{Value: w.ID, Label: a.WorkspaceChoice(w)})
						}
						return out
					}, Value: func() string { return current().ID }, OnChange: wsID.Set, LabelFunc: func() string { return locales.FocusChooseWorkspace(cx) }, PlaceholderFunc: func() string { return locales.FocusChooseWorkspace(cx) }, Style: core.Style{Width: core.Pt(240)}},
					motion.IconButton{TestID: "automation-add-workspace", Icon: lucide.FolderPlus, Size: 26, LabelFunc: func() string { return locales.FlowProjects(cx) }, OnPress: func() { a.NewWorkspaceOpen.Set(true) }},
				}},
				core.Each(nodes.Get, func(v step) string { return strconv.Itoa(v.Key) }, func(cx *core.Scope, item func() step, index func() int) core.Node {
					id := "step-" + strconv.Itoa(item().Key)
					change := func(fn func(*step)) { list := slices.Clone(nodes.GetUntracked()); fn(&list[index()]); nodes.Set(list) }
					move := func(d int) {
						list := slices.Clone(nodes.GetUntracked())
						i := index()
						j := i + d
						if j >= 0 && j < len(list) {
							list[i], list[j] = list[j], list[i]
							nodes.Set(list)
						}
					}
					var kind core.Node = motion.Select[string]{TestID: id + "-bot", Value: func() string { return target(item()) }, OptionsFunc: func() []ui.Option[string] {
						out := []ui.Option[string]{{Value: protocol.PrimaryBotTarget, Label: locales.BotsSettingsPrimaryBot(cx)}}
						for _, b := range bots() {
							if !b.Paused {
								out = append(out, ui.Option[string]{Value: b.ID, Label: b.Name})
							}
						}
						return out
					}, OnChange: func(bot string) { change(func(v *step) { v.Bot = bot }) }, LabelFunc: func() string { return locales.SchedulesTargetBot(cx) }, Style: core.Style{Width: core.Pt(185)}}
					if item().Gate {
						kind = theme.Textf(func() string { return locales.FocusApproval(cx) }, 14, ui.Semibold, c.Text)
					}
					return core.View{Style: core.Style{Gap: 8}, Children: []core.Node{
						core.Show{When: func() bool { return index() > 0 }, Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{AlignSelf: core.AlignCenter, Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{theme.Icon(lucide.ArrowDown, 17, c.Accent), motion.Action{TestID: id + "-previous", Size: ui.SizeSmall, Variant: ui.ButtonGhost, TextFunc: func() string {
								if item().Previous {
									return locales.FocusPrevious(cx) + "  ✓"
								}
								return locales.FocusPrevious(cx)
							}, OnPress: func() { change(func(s *step) { s.Previous = !s.Previous }) }}}}
						}},
						core.View{Style: core.Style{CornerRadius: 12, Padding: core.All(14), BorderWidth: 1, Gap: 12}, StyleFunc: func() core.Style { return core.Style{Background: c.Inset(), BorderColor: c.Line()} }, Children: []core.Node{
							core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
								theme.Textf(func() string { return strconv.Itoa(index() + 1) }, 15, ui.Semibold, c.Accent), kind, core.View{Style: ui.FillRest},
								motion.IconButton{TestID: id + "-up", Icon: lucide.ArrowUp, Size: 24, Disabled: func() bool { return index() == 0 }, LabelFunc: func() string { return locales.FocusEarlier(cx) }, OnPress: func() { move(-1) }},
								motion.IconButton{TestID: id + "-down", Icon: lucide.ArrowDown, Size: 24, Disabled: func() bool { return index() == len(nodes.Get())-1 }, LabelFunc: func() string { return locales.FocusLater(cx) }, OnPress: func() { move(1) }},
								motion.IconButton{TestID: id + "-duplicate", Icon: lucide.CopyPlus, Size: 24, LabelFunc: func() string { return locales.ExplorerDuplicate(cx) }, OnPress: func() { duplicate(index()) }},
								motion.IconButton{TestID: id + "-remove", Icon: lucide.X, Size: 24, Disabled: func() bool { return len(nodes.Get()) <= 1 }, LabelFunc: func() string { return locales.FocusRemove(cx) }, OnPress: func() { remove(index()) }},
							}},
							motion.Input{TestID: id + "-text", Multiline: true, Value: func() string { return item().Text }, OnChange: func(text string) { change(func(v *step) { v.Text = text }) }, LabelFunc: func() string { return locales.FocusInstructions(cx) }, PlaceholderFunc: func() string { return locales.FocusInstructions(cx) }, Style: core.Style{Height: core.Pt(78)}},
						}},
					}}
				}),
				focus.Bar(
					motion.Action{TestID: "automation-bot", Icon: lucide.Bot, TextFunc: func() string { return locales.SchedulesTargetBot(cx) }, OnPress: func() { add(false) }},
					motion.Action{TestID: "automation-gate", Icon: lucide.UserCheck, TextFunc: func() string { return locales.FocusApproval(cx) }, OnPress: func() { add(true) }},
					motion.IconButton{TestID: "automation-undo-remove", Icon: lucide.Undo2, Size: 26, LabelFunc: func() string { return locales.ActionUndo(cx) + " · " + locales.FocusRemove(cx) }, Disabled: func() bool { return len(removed.Get()) == 0 }, OnPress: restore},
					core.View{Style: ui.FillRest},
					core.Show{When: func() bool { return a.ConnStatus.Get() == "connected" && begun() && missing() != "" }, Then: func(cx *core.Scope) core.Node {
						text := theme.Textf(missing, 12, ui.Regular, c.Muted)
						text.TestID = "automation-missing"
						return text
					}},
					motion.Action{TestID: "automation-save", Variant: ui.ButtonPrimary, TextFunc: func() string { return locales.FocusSave(cx) }, Busy: saving.Get, Disabled: func() bool { return !ready() }, OnPress: save},
				),
			}},
		}}
	}
	return core.View{Style: ui.FillRest, Children: []core.Node{
		focus.Bar(motion.Tabs[string]{TestID: "automation-mode", OptionsFunc: func() []ui.Option[string] {
			return []ui.Option[string]{{Value: "build", TestID: "automation-build", Label: locales.FocusBuilder(cx)}, {Value: "runs", TestID: "automation-runs", Label: locales.FocusSchedules(cx)}}
		}, Value: func() string {
			if edit.Get() {
				return "build"
			}
			return "runs"
		}, OnChange: func(v string) { edit.Set(v == "build") }}),
		core.Show{When: edit.Get, Then: builder, Else: func(cx *core.Scope) core.Node { return screens.AutomationsScreen(cx, a) }},
	}}
}
