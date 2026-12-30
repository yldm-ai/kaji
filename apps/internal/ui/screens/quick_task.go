package screens

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/shortcuts"
)

const (
	quickTaskWidth = 720
	// quickTaskHeight leaves room below the bar for its menus and suggestions, which open inside the panel.
	quickTaskHeight = 520
)

// QuickPanel is what a view in the quick task panel does with the panel. Open shows a session in Kaji instead.
type QuickPanel struct {
	Show, Hide func()
	Open       func(sessionID string)
}

// QuickTask registers the key of state.ActionQuickTask with the operating system and opens the panel it shows over any app: Home's dispatch bar, with the same draft, project and settings. In background mode the panel hides on dispatch. Otherwise, once a task was sent the panel shows its answer and takes further questions, and leaves the window as it is; a task of several sessions has no single answer and hides the panel. A task that could not start brings the panel back with the reason and Retry. The key of a saved prompt opens the panel with prompt, the prompt's form, instead of the dispatch bar. reveal brings the window to the front, clear of what covers it.
func QuickTask(cx *core.Scope, app *state.AppState, background func() bool, prompt func(*core.Scope, QuickPanel) core.Node, reveal func(show func())) {
	h, sh := app.Home, app.Shell
	ref, answerRef := &core.Ref{}, &core.Ref{}
	answering := core.NewMemo(cx, func() bool { return h.QuickAnswer().Key != "" })
	// asked says that a saved prompt's key opened the panel, so that its form shows for as long as it is open.
	asked := core.NewSignal(cx, false)
	prompting := core.NewMemo(cx, func() bool { return asked.Get() && app.Prompts.QuickForm() != nil })
	started := core.NewSignalFunc(cx, []string(nil), slices.Equal)
	// left are the tasks whose answer the user gave up for the next task.
	left := map[string]bool{}
	var panel *desktop.Window
	focus := func() {
		if prompting.GetUntracked() {
			return
		}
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
						if answering.Get() || prompting.Get() {
							s.FlexGrow, s.FlexBasis, s.MinHeight, s.Overflow = 1, core.Pt(0), core.Pt(0), core.Hidden
						}
						return s
					},
					Children: []core.Node{core.Show{When: prompting.Get, Then: func(pcx *core.Scope) core.Node {
						return prompt(pcx, QuickPanel{Show: func() { panel.Show() }, Hide: func() { panel.Hide() }, Open: func(id string) {
							panel.Hide()
							reveal(func() { app.OpenSession(id) })
						}})
					}, Else: func(pcx *core.Scope) core.Node {
						return core.Show{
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
									if background != nil && background() {
										h.CloseQuickAnswer()
									}
									if core.Untracked(pcx, h.QuickAnswer).Key != key {
										panel.Hide()
									}
								})
							},
						}
					}}},
				},
			},
		}
	})
	if panel == nil {
		return
	}
	// The panel also hides by itself, when another window takes the focus.
	cx.Effect(func() { h.QuickShown.Set(panel.Visible() && !prompting.Get()) })
	toggle := func() {
		if panel.Visible() && !prompting.GetUntracked() {
			panel.Hide()
			return
		}
		asked.Set(false)
		panel.Show()
		cx.Post(focus)
	}
	sh.QuickTask.Set(toggle)
	cx.Cleanup(func() { sh.QuickTask.Set(nil) })

	systemKey(cx, app, state.ActionQuickTask, toggle)
	promptKeys(cx, app, func(name string) {
		if form := app.Prompts.QuickForm(); panel.Visible() && prompting.GetUntracked() && form.Prompt.Name == name {
			panel.Hide()
			return
		}
		if app.Prompts.OpenQuick(name) {
			asked.Set(true)
			panel.Show()
		}
	})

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
			} else if placed && !prompting.Get() {
				panel.Hide()
			}
		})
	})
}

// promptKeys keeps the keys of the saved prompts that the host on screen has registered with the operating system. The others stay free for other apps.
func promptKeys(cx *core.Scope, app *state.AppState, press func(name string)) {
	keys := core.NewMemoFunc(cx, app.Prompts.Keys, maps.Equal[map[string]string])
	cx.Effect(func() {
		for id, combo := range keys.Get() {
			app.Shell.SetSystemKey(id, desktop.RegisterHotKey(cx, combo, func() { cx.Untrack(func() { press(state.PromptOfKey(id)) }) }))
			cx.Cleanup(func() { app.Shell.SetSystemKey(id, nil) })
		}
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
