package screens

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	quickTaskWidth = 720
	// quickTaskHeight leaves room below the bar for its menus and suggestions, which open inside the panel.
	quickTaskHeight = 520
)

// QuickTask registers the key of state.ActionQuickTask with the operating system and opens the panel it shows over any app: Home's dispatch bar, with the same draft, project and settings. Once a task was sent the panel shows its answer and takes further questions, and leaves the window as it is; a task of several sessions has no single answer and hides the panel. A task that could not start brings the panel back with the reason and Retry. reveal brings the window to the front, clear of what covers it.
func QuickTask(cx *core.Scope, app *state.AppState, reveal func(show func())) {
	h, sh := app.Home, app.Shell
	ref, answerRef := &core.Ref{}, &core.Ref{}
	answering := core.NewMemo(cx, func() bool { return h.QuickAnswer().Key != "" })
	started := core.NewSignalFunc(cx, []string(nil), slices.Equal)
	// left are the tasks whose answer the user gave up for the next task.
	left := map[string]bool{}
	var panel *desktop.Window
	focus := func() {
		if answering.GetUntracked() {
			answerRef.Focus()
		} else {
			ref.Focus()
		}
	}
	panel = desktop.OpenPanel(cx, desktop.PanelOptions{
		Key: "quick-task", Width: quickTaskWidth, Height: quickTaskHeight, Transparent: true, HideOnBlur: true,
	}, func(pcx *core.Scope) core.Node {
		colors := ui.ColorsOf(pcx)
		pcx.OnKey("escape", func() { panel.Hide() })
		return core.View{
			TestID: "quick-task",
			// The space around the bar is see-through, so a press there is one outside the panel.
			OnPress: func(core.PressEvent) { panel.Hide() },
			Style:   core.Style{FlexGrow: 1, Padding: core.All(16)},
			StyleFunc: func() core.Style {
				if desktop.Transparent(pcx) {
					return core.Style{}
				}
				// A Linux desktop without a compositor shows nothing through a window, and white where it has no background.
				return core.Style{Background: colors.Surface()}
			},
			Children: []core.Node{
				core.View{
					Role: core.RoleGroup, LabelFunc: func() string { return locales.QuickTask(pcx) },
					OnPress: func(core.PressEvent) { focus() },
					Style:   core.Style{CornerRadius: 20, Shadows: []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 14, Color: core.RGBA(0x000000, .28)}}},
					StyleFunc: func() core.Style {
						s := core.Style{Background: colors.Background()}
						if answering.Get() {
							s.FlexGrow, s.FlexBasis, s.MinHeight, s.Overflow = 1, core.Pt(0), core.Pt(0), core.Hidden
						}
						return s
					},
					Children: []core.Node{core.Show{
						When: answering.Get,
						Then: func(pcx *core.Scope) core.Node {
							return quickAnswer(pcx, app, answerRef, func(then func()) {
								id := core.Untracked(pcx, h.QuickAnswer).SessionID
								panel.Hide()
								h.CloseQuickAnswer()
								reveal(func() {
									app.OpenSession(id)
									if then != nil {
										then()
									}
								})
							}, func() {
								left[core.Untracked(pcx, h.QuickAnswer).Key] = true
								h.CloseQuickAnswer()
							})
						},
						Else: func(pcx *core.Scope) core.Node {
							return DispatchForm(pcx, app, ref, true, false, func(bool) {
								key, ok := h.DispatchQuick()
								if !ok {
									return
								}
								started.Set(append(slices.Clone(started.GetUntracked()), key))
								if core.Untracked(pcx, h.QuickAnswer).Key != key {
									panel.Hide()
								}
							})
						},
					}},
				},
			},
		}
	})
	if panel == nil {
		return
	}
	// The panel also hides by itself, when another window takes the focus.
	cx.Effect(func() { h.QuickShown.Set(panel.Visible()) })
	toggle := func() {
		if panel.Visible() {
			panel.Hide()
			return
		}
		panel.Show()
		cx.Post(focus)
	}
	sh.QuickTask.Set(toggle)
	cx.Cleanup(func() { sh.QuickTask.Set(nil) })

	systemKey(cx, app, state.ActionQuickTask, toggle)

	// A task the panel sent is off its mind once its record is gone, and back in view when it failed.
	cx.Effect(func() {
		keys := started.Get()
		if len(keys) == 0 {
			return
		}
		var pending []string
		failed, placed := false, false
		records := h.AllDispatches()
		for _, key := range keys {
			// It may have started where the panel cannot show its answer: on a computer the daemon chose.
			gone := !slices.ContainsFunc(records, func(r state.HomeDispatch) bool { return r.Key == key })
			placed = placed || gone && !left[key] && h.QuickAnswer().Key != key
		}
		for _, r := range records {
			if !slices.Contains(keys, r.Key) {
				continue
			}
			if h.Running(r.Key) {
				pending = append(pending, r.Key)
			} else {
				failed = true
			}
		}
		cx.Untrack(func() {
			started.Set(pending)
			if failed {
				panel.Show()
			} else if placed {
				panel.Hide()
			}
		})
	})
}

// systemShortcutProblem is why the key bound to a ScopeSystem action does not work, "" while it does.
func systemShortcutProblem(cx *core.Scope, app *state.AppState, id string) string {
	combo := app.Shell.ShortcutCombo(id)
	if combo == "" {
		return ""
	}
	switch app.Shell.SystemShortcutState(id) {
	case desktop.HotKeyTaken:
		return locales.ShortcutSystemTaken(cx, shortcuts.Display(cx, combo))
	case desktop.HotKeyUnsupported:
		return locales.ShortcutSystemUnsupported(cx, shortcuts.Display(cx, combo))
	}
	return ""
}
