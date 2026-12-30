package coordinator

import (
	"cmp"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (d *desk) taskDialog(cx *core.Scope) core.Node {
	return d.edit(cx, d.assigning, "coord-task", locales.CoordinatorNewSide, locales.CoordinatorSidePrompt, locales.CoordinatorNewSide, false)
}

func (d *desk) renameDialog(cx *core.Scope) core.Node {
	return d.edit(cx, d.renaming, "coord-name", locales.ActionRename, locales.CoordinatorLabel, locales.ActionSave, true)
}

func (d *desk) edit(cx *core.Scope, open *core.Signal[bool], id string, title, prompt, submit func(*core.Scope) string, rename bool) core.Node {
	page := cx
	return core.Show{When: open.Get, Then: func(cx *core.Scope) core.Node {
		target := d.mainID()
		initial := ""
		if rename {
			if a := d.SelectedSession(); a != nil {
				target, initial = a.ID, a.Title
			}
		}
		write := false
		if !rename && d.unsent.parent == target {
			initial, write = d.unsent.text, d.unsent.allow
			d.unsent = sideTask{}
		}
		value := core.NewSignal(cx, initial)
		allow := core.NewSignal(cx, write)
		var access core.Node = core.Group{}
		if !rename {
			label := func() string { return locales.SideChatAllowChanges(cx) }
			access = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
				motion.Switch{TestID: "coord-write", LabelFunc: label, Size: ui.SizeSmall, Checked: allow.Get, OnChange: allow.Set},
				line(label, ui.ColorsOf(cx).Text),
			}}
		}
		disabled := func() bool {
			if strings.TrimSpace(value.Get()) == "" || target == "" {
				return true
			}
			if rename {
				return !d.side() || d.SelectedSessionID.Get() != target
			}
			return d.mainID() != target
		}
		save := func() {
			if disabled() {
				return
			}
			text := strings.TrimSpace(value.GetUntracked())
			open.Set(false)
			if rename {
				d.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: target, Title: text})
			} else {
				task := sideTask{parent: target, text: text, allow: allow.GetUntracked()}
				d.StartSideTask(task.parent, task.text, task.allow, func() bool {
					// The dialog can only come back where it was: not after the user left the page or the chat, or began another task.
					if page.Disposed() || open.GetUntracked() || core.Untracked(d.Scope, d.mainID) != target {
						return false
					}
					d.unsent = task
					open.Set(true)
					return true
				})
			}
		}
		label := func() string { return prompt(cx) }
		return motion.Dialog{TestID: id + "-dialog", Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) }, TitleFunc: func() string { return title(cx) }, OnConfirm: save, Style: core.Style{Width: core.Pt(460)}, Children: []core.Node{
			motion.Input{TestID: id, Value: value.Get, OnChange: value.Set, AutoFocus: true, LabelFunc: label, PlaceholderFunc: label},
			access,
			motion.Action{TestID: id + "-submit", TextFunc: func() string { return submit(cx) }, Disabled: disabled, OnPress: save},
		}}
	}}
}

type choice struct{ workspace, session, title string }

func (d *desk) picker(cx *core.Scope) core.Node {
	return motion.Dialog{TestID: "coord-picker", Open: d.choosing.Get, OnOpenChange: func(v bool, _ base.Reason) { d.choosing.Set(v) }, TitleFunc: func() string { return locales.CoordinatorChoose(cx) }, Style: core.Style{Width: core.Pt(500)}, Children: []core.Node{
		core.Show{When: d.choosing.Get, Then: func(cx *core.Scope) core.Node {
			query := core.NewSignal(cx, "")
			label := func() string { return locales.CoordinatorSearchAll(cx) }
			choices := func() []choice {
				var result []choice
				sessions := map[string][]protocol.SessionSnapshot{}
				for _, a := range d.Sessions.Get() {
					if !a.Archived && a.ParentSessionID == "" && a.SideChatOf == "" {
						sessions[a.WorkspaceID] = append(sessions[a.WorkspaceID], a)
					}
				}
				for _, w := range d.Workspaces.Get() {
					if w.Archived {
						continue
					}
					name := d.WorkspaceChoice(w)
					if match(name, query.Get()) {
						result = append(result, choice{workspace: w.ID, title: name + " · " + locales.CoordinatorNewMain(cx)})
					}
					for _, a := range sessions[w.ID] {
						if match(name+" "+a.Title, query.Get()) {
							result = append(result, choice{w.ID, a.ID, cmp.Or(a.Title, locales.CoordinatorMain(cx)) + " · " + name})
						}
					}
				}
				return result
			}
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				motion.Input{TestID: "coord-find", Value: query.Get, OnChange: query.Set, PlaceholderFunc: label, LabelFunc: label, AutoFocus: true},
				core.Scroll{Style: core.Style{Height: core.Pt(280)}, Children: []core.Node{
					core.View{Children: []core.Node{
						core.EachFunc(choices, func(c choice) string { return c.workspace + "/" + c.session }, func(a, b choice) bool { return a == b }, func(cx *core.Scope, item func() choice, _ func() int) core.Node {
							c := item()
							icon, id := lucide.MessagesSquare, "coord-open-"+c.session
							if c.session == "" {
								icon, id = lucide.Plus, "coord-start-"+c.workspace
							}
							return row(cx, id, func() string { return item().title }, icon, func() bool { return c.session != "" && d.mainID() == c.session }, func() {
								d.choosing.Set(false)
								if c.session != "" {
									d.OpenSession(c.session)
									return
								}
								d.SelectWorkspace(c.workspace)
								d.StartNewSessionDraft()
								d.ActivePane.Set(state.PaneChat)
							})
						}),
					}},
				}},
				motion.Action{TestID: "coord-new-workspace", Icon: lucide.FolderPlus, TextFunc: func() string { return locales.NewWorkspace(cx) }, Variant: ui.ButtonOutline, OnPress: func() { d.choosing.Set(false); d.NewWorkspaceOpen.Set(true) }},
			}}
		}},
	}}
}
