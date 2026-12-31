package modals

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// arenaLauncherDialog launches competing worktrees from a common base and prompt.
func arenaLauncherDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	selectedWSID := core.NewSignal(cx, "")
	prompt := core.NewSignal(cx, "")
	check := core.NewSignal(cx, "")
	initial := []formdata.ArenaSlotDraft{{ID: "slot-1", Label: "Lane A"}, {ID: "slot-2", Label: "Lane B"}}
	slots := core.NewSignalFunc(cx, initial, nil)
	slotSeq := 2
	var session uint64
	host := app.ActiveHostID.GetUntracked()
	cx.Cleanup(func() { session++ })

	activeWorkspaces := func() []protocol.Workspace {
		var out []protocol.Workspace
		for _, w := range app.Workspaces.Get() {
			if !w.Archived && w.ArenaGroupID == "" {
				out = append(out, w)
			}
		}
		if len(out) == 0 {
			for _, w := range app.Workspaces.Get() {
				if !w.Archived {
					out = append(out, w)
				}
			}
		}
		return out
	}

	validBase := func() bool {
		id := selectedWSID.Get()
		return id != "" && slices.ContainsFunc(activeWorkspaces(), func(w protocol.Workspace) bool { return w.ID == id })
	}
	// An empty draft means the user cleared the command. Only an unseen base inherits the project's last check.
	drafts := make(map[string]string)
	var checkBase string
	// Keep every draft and pending reply scoped to the host that owns it.
	cx.Effect(func() {
		session++
		if current := app.ActiveHostID.Get(); current != host {
			host = current
			clear(drafts)
			checkBase = ""
			slots.Set(initial)
			selectedWSID.Set("")
			prompt.Set("")
			check.Set("")
		}
		if app.ArenaLauncherOpen.Get() {
			cx.Untrack(app.LoadArenaStandings)
		}
	})
	cx.Effect(func() {
		if !app.ArenaLauncherOpen.Get() {
			return
		}
		id := selectedWSID.Get()
		if id == "" {
			bases := activeWorkspaces()
			if len(bases) == 0 {
				return
			}
			id = app.SelectedWorkspaceID.GetUntracked()
			if !slices.ContainsFunc(bases, func(w protocol.Workspace) bool { return w.ID == id }) {
				id = bases[0].ID
			}
			selectedWSID.Set(id)
		}
		if checkBase == id {
			return
		}
		if checkBase != "" {
			drafts[checkBase] = check.GetUntracked()
		}
		checkBase = id
		if command, ok := drafts[id]; ok {
			check.Set(command)
			return
		}
		check.Set(app.LastArenaCheck(id))
		cx.Untrack(func() {
			if req, ok := app.PendingArena(id); ok && prompt.GetUntracked() == "" {
				prompt.Set(req.Prompt)
				check.Set(req.Check)
				var restore []formdata.ArenaSlotDraft
				for _, slot := range req.Slots {
					slotSeq++
					restore = append(restore, formdata.ArenaSlotDraft{ID: fmt.Sprintf("slot-%d", slotSeq), Label: slot.Label, Model: slot.Model, Provider: slot.Provider})
				}
				slots.Set(restore)
			}
		})
	})

	// The demo agent is opt-in. Opening a real project must never manufacture a provider.
	sample := func() bool {
		active := app.SelectedSession()
		return active != nil && active.Provider == "demo" && active.WorkspaceID != "" && active.WorkspaceID == selectedWSID.Get()
	}
	availableProviders := func() []protocol.ProviderSnapshotEntry {
		allowDemo := sample() || app.Chat.Preferences.Get().Provider == "demo"
		var out []protocol.ProviderSnapshotEntry
		for _, p := range app.Providers.Get() {
			if p.Enabled && p.Status == protocol.ProviderStatusReady && (p.Provider != "demo" || allowDemo) {
				out = append(out, p)
			}
		}
		return out
	}
	agentModel := func(p protocol.ProviderSnapshotEntry) string {
		cfg := app.NewSessionConfig(p.Provider, protocol.ProjectAgent{})
		if cfg.Model != "" || len(p.Models) == 0 {
			return cfg.Model
		}
		for _, m := range p.Models {
			if m.IsDefault {
				return m.ID
			}
		}
		return ""
	}
	// Providers can arrive after the dialog. Do not overwrite a lane the user chose or a retry restored.
	cx.Effect(func() {
		if !app.ArenaLauncherOpen.Get() {
			return
		}
		providers := availableProviders()
		if len(providers) == 0 {
			return
		}
		preferred := app.DefaultNewSessionProvider()
		if sample() {
			preferred = "demo"
		}
		p := providers[0]
		for _, entry := range providers {
			if entry.Provider == preferred {
				p = entry
				break
			}
		}
		list := slices.Clone(slots.GetUntracked())
		changed := false
		for i := range list {
			if list[i].Provider == "" {
				list[i].Provider = p.Provider
				list[i].Model = agentModel(p)
				changed = true
			}
		}
		if changed {
			slots.Set(list)
		}
	})
	unavailable := func() bool {
		providers := availableProviders()
		for _, slot := range slots.Get() {
			if !slices.ContainsFunc(providers, func(p protocol.ProviderSnapshotEntry) bool { return p.Provider == slot.Provider }) {
				return true
			}
		}
		return false
	}

	type choice struct{ Provider, Model string }
	setChoice := func(id string, v choice) {
		slots.Update(func(list []formdata.ArenaSlotDraft) []formdata.ArenaSlotDraft {
			out := slices.Clone(list)
			for i := range out {
				if out[i].ID == id {
					out[i].Provider = v.Provider
					out[i].Model = v.Model
					break
				}
			}
			return out
		})
	}
	choices := func() []ui.Option[choice] {
		var out []ui.Option[choice]
		for _, p := range availableProviders() {
			add := func(model string) {
				name := model
				if name == "" {
					name = locales.ComposerModelDefault(cx)
				}
				out = append(out, ui.Option[choice]{TestID: "arena-option-" + p.Provider + "-" + model, Value: choice{p.Provider, model}, Label: p.Provider + " · " + name, Leading: theme.ProviderMark{Provider: p.Provider, Extends: p.Extends, Size: 14}})
			}
			add("")
			for _, m := range p.Models {
				if m.ID != "" {
					add(m.ID)
				}
			}
		}
		return out
	}
	addSlot := func() {
		if len(slots.GetUntracked()) >= 4 {
			return
		}
		provs := core.Untracked(cx, availableProviders)
		if len(provs) == 0 {
			return
		}
		slotSeq++
		p := provs[len(slots.GetUntracked())%len(provs)]
		model := agentModel(p)
		slots.Update(func(list []formdata.ArenaSlotDraft) []formdata.ArenaSlotDraft {
			// A lane removed before leaves its letter free, and the workspaces of two lanes of one name could not be told apart.
			letter := 'A'
			for slices.ContainsFunc(list, func(s formdata.ArenaSlotDraft) bool {
				return strings.SplitN(s.Label, " · ", 2)[0] == fmt.Sprintf("Lane %c", letter)
			}) {
				letter++
			}
			return append(append([]formdata.ArenaSlotDraft(nil), list...), formdata.ArenaSlotDraft{
				ID:       fmt.Sprintf("slot-%d", slotSeq),
				Provider: p.Provider,
				Model:    model,
				Label:    fmt.Sprintf("Lane %c", letter),
			})
		})
	}

	removeSlot := func(id string) {
		if len(slots.GetUntracked()) <= 1 {
			return
		}
		slots.Update(func(list []formdata.ArenaSlotDraft) []formdata.ArenaSlotDraft {
			out := make([]formdata.ArenaSlotDraft, 0, len(list))
			for _, s := range list {
				if s.ID != id {
					out = append(out, s)
				}
			}
			return out
		})
	}

	checks := func() bool { return app.ServerInfo.Get().Features.ArenaChecks }
	launch := func() {
		if core.Untracked(cx, unavailable) {
			app.NotifyError(locales.SettingsProviderNotSetUp(cx))
			return
		}
		txt := strings.TrimSpace(prompt.GetUntracked())
		if txt == "" {
			app.NotifyError(locales.ArenaPromptRequired(cx))
			return
		}
		wsID := selectedWSID.GetUntracked()
		if !core.Untracked(cx, validBase) {
			app.NotifyError(locales.ArenaWorkspaceRequired(cx))
			return
		}
		var reqSlots []protocol.ArenaSlot
		for _, s := range slots.GetUntracked() {
			reqSlots = append(reqSlots, protocol.ArenaSlot{
				Provider: s.Provider,
				Model:    s.Model,
				Label:    s.Label,
			})
		}
		checkCommand := ""
		if checks() {
			checkCommand = strings.TrimSpace(check.GetUntracked())
		}
		sentCheck := check.GetUntracked()
		generation := session
		sentSlots := slices.Clone(slots.GetUntracked())
		app.LaunchArena(protocol.ArenaLaunchRequest{
			BaseWorkspaceID: wsID,
			Prompt:          txt,
			Slots:           reqSlots,
			Check:           checkCommand,
		}, func() bool {
			if generation != session || !app.ArenaLauncherOpen.GetUntracked() || selectedWSID.GetUntracked() != wsID || check.GetUntracked() != sentCheck || strings.TrimSpace(prompt.GetUntracked()) != txt || !slices.Equal(slots.GetUntracked(), sentSlots) {
				return false
			}
			prompt.Set("")
			app.ArenaLauncherOpen.Set(false)
			return true
		})
	}

	baseLabel := func(w protocol.Workspace) string {
		name := app.WorkspaceChoice(w)
		if w.Branch != "" && w.Branch != w.Title {
			name += " · " + w.Branch
		}
		return name
	}

	if s := sheetViews.Use(cx); s != nil {
		return s.Arena(cx, app, formdata.ArenaForm{
			Base: selectedWSID, Prompt: prompt, Check: check, Checks: checks, Slots: slots.Get, Workspaces: activeWorkspaces, Providers: availableProviders, Unavailable: func() bool { return unavailable() || !validBase() },
			SetProvider: func(slotID string, p protocol.ProviderSnapshotEntry) {
				setChoice(slotID, choice{p.Provider, agentModel(p)})
			},
			Add: addSlot, Remove: removeSlot, Launch: launch,
		})
	}
	return motion.Dialog{
		TestID:    "arena-launcher-dialog",
		Open:      app.ArenaLauncherOpen.Get,
		TitleFunc: func() string { return locales.ArenaTitle(cx) },
		StyleFunc: responsiveDialogStyle(cx, core.Pt(560), core.Pt(620)),
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ArenaLauncherOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100)},
				Children: []core.Node{
					theme.Textf(func() string { return locales.ArenaSubtitle(cx) }, 12.5, ui.Regular, colors.Muted),

					// Base workspace selector pills
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							theme.Textf(func() string { return locales.ArenaBaseRepo(cx) }, 12, ui.Medium, colors.Text),
							core.Show{When: func() bool { return len(activeWorkspaces()) > 3 }, Then: func(cx *core.Scope) core.Node {
								return motion.Select[string]{
									TestID: "arena-base-picker", Searchable: true, Value: selectedWSID.Get, OnChange: selectedWSID.Set,
									LabelFunc: func() string { return locales.ArenaBaseRepo(cx) },
									OptionsFunc: func() []ui.Option[string] {
										var options []ui.Option[string]
										for _, w := range activeWorkspaces() {
											options = append(options, ui.Option[string]{TestID: "arena-base-" + w.ID, Value: w.ID, Label: baseLabel(w)})
										}
										return options
									},
								}
							}, Else: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
									Children: []core.Node{
										core.Each(activeWorkspaces, func(w protocol.Workspace) string { return w.ID },
											func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
												w := item()
												selected := func() bool { return selectedWSID.Get() == w.ID }
												return motion.Button{
													TestID:    "arena-base-" + w.ID,
													LabelFunc: func() string { return baseLabel(item()) },
													OnPress:   func(core.PressEvent) { selectedWSID.Set(w.ID) },
													Style: core.Style{
														Direction:    core.Row,
														AlignItems:   core.AlignCenter,
														Gap:          5,
														Padding:      core.Symmetric(4, 10),
														MaxWidth:     core.Pct(100),
														CornerRadius: 999,
														BorderWidth:  1,
													},
													StyleFunc: func() core.Style {
														if selected() {
															return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
														}
														return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
													},
													Children: []core.Node{
														theme.Icon(lucide.FolderGit2, 12, theme.Inherited),
														core.Text{ContentFunc: func() string { return baseLabel(item()) }, MaxLines: 1, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1)}},
													},
												}
											}),
									},
								}
							}},
						},
					},

					// Shared broadcast prompt
					motion.Input{
						TestID:          "arena-prompt-input",
						Value:           prompt.Get,
						OnChange:        prompt.Set,
						Multiline:       true,
						PlaceholderFunc: func() string { return locales.ArenaPromptPlaceholder(cx) },
						LabelFunc:       func() string { return locales.ArenaTitle(cx) },
						Style:           core.Style{MinHeight: core.Pt(78)},
					},

					core.Show{When: checks, Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Gap: 6},
							Children: []core.Node{
								theme.Textf(func() string { return locales.ArenaCheck(cx) }, 12, ui.Medium, colors.Text),
								motion.Input{
									TestID:          "arena-check-input",
									Value:           check.Get,
									OnChange:        check.Set,
									NoAutoCorrect:   true,
									PlaceholderFunc: func() string { return locales.ArenaCheckPlaceholder(cx) },
									LabelFunc:       func() string { return locales.ArenaCheck(cx) },
								},
							},
						}
					}},

					// Competing worktree lane slots
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string { return locales.ArenaLanesHeading(cx, fmt.Sprint(len(slots.Get())), "4") }, 12, ui.Medium, colors.Text),
									motion.Action{
										TestID:   "btn-arena-add-slot",
										Disabled: func() bool { return len(slots.Get()) >= 4 || len(availableProviders()) == 0 },
										TextFunc: func() string { return locales.ArenaAddSlot(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  addSlot,
									},
								},
							},
							core.Each(slots.Get, func(s formdata.ArenaSlotDraft) string { return s.ID },
								func(cx *core.Scope, item func() formdata.ArenaSlotDraft, _ func() int) core.Node {
									s := item()
									return core.View{
										TestID: "arena-slot-" + s.ID,
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Wrap:           core.Wrap,
											Padding:        core.Symmetric(7, 10),
											CornerRadius:   8,
											BorderWidth:    1,
											Gap:            8,
										},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													theme.Icon(lucide.GitBranch, 13, colors.Accent),
													theme.Textf(func() string { return item().Label }, 12.5, ui.Medium, colors.Text),
													motion.Select[choice]{
														TestID: "arena-model-" + s.ID, Style: core.Style{Width: core.Pt(254), MaxWidth: core.Pct(100)}, OptionsFunc: choices, Searchable: true,
														LabelFunc: func() string { return item().Label + ", " + locales.ComposerModel(cx) },
														Value:     func() choice { return choice{item().Provider, item().Model} },
														OnChange:  func(v choice) { setChoice(s.ID, v) },
														Disabled:  func() bool { return len(availableProviders()) == 0 },
													},
													core.Show{
														When: func() bool { _, ok := app.ArenaStanding(item().Provider, item().Model); return ok },
														Then: func(cx *core.Scope) core.Node {
															return theme.Textf(func() string {
																st, _ := app.ArenaStanding(item().Provider, item().Model)
																return locales.ArenaKept(cx, fmt.Sprint(st.Kept), fmt.Sprint(st.Entered))
															}, 11.5, ui.Regular, colors.Muted)
														},
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 4, FlexShrink: core.NoShrink},
												Children: []core.Node{
													motion.IconButton{
														Icon:      lucide.X,
														Size:      24,
														LabelFunc: func() string { return locales.ArenaRemoveLane(cx) },
														OnPress:   func() { removeSlot(s.ID) },
													},
												},
											},
										},
									}
								}),
						},
					},

					// Footer actions
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8, Margin: core.Edges{Top: 4}},
						Children: []core.Node{
							core.Show{When: unavailable, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "arena-setup-agent", Icon: lucide.Settings, Size: ui.SizeSmall, TextFunc: func() string { return locales.AgentSetUp(cx) }, OnPress: func() {
									app.ArenaLauncherOpen.Set(false)
									app.OpenSetting(state.SettingsProviders)
								}}
							}},
							motion.Action{
								TestID:   "arena-launch-cancel",
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ArenaLauncherOpen.Set(false) },
							},
							motion.Action{
								TestID:   "arena-launch-submit",
								Disabled: func() bool { return unavailable() || !validBase() || strings.TrimSpace(prompt.Get()) == "" },
								TextFunc: func() string { return locales.ArenaLaunchBtn(cx) },
								Icon:     lucide.GitFork,
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  launch,
							},
						},
					},
				},
			},
		},
	}
}
