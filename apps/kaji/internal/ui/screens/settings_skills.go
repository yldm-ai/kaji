package screens

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/reading"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// skillSource says where a discovered skill comes from.
func skillSource(cx *core.Scope, source string) string {
	switch source {
	case "workspace":
		return locales.SkillsFromProject(cx)
	case "user":
		return locales.SkillsFromUser(cx)
	case "builtin":
		return locales.SkillsFromKaji(cx)
	}
	return source
}

// skillWhere names the installed agents that read a discovered skill and its folder, "" for one of Kaji's own.
func skillWhere(app *state.AppState, sk protocol.AgentSkill) string {
	var parts []string
	for _, id := range sk.Agents {
		if p := app.ProviderByID(id); p != nil && p.Status == protocol.ProviderStatusReady {
			parts = append(parts, cmp.Or(p.Label, id))
		}
	}
	where := strings.Join(parts, ", ")
	if sk.Path == "" {
		return where
	}
	folder := tildePath(strings.TrimRight(strings.TrimSuffix(sk.Path, "SKILL.md"), "/\\"))
	if where == "" {
		return folder
	}
	return where + " · " + folder
}

// skillStillWith names the installed agents that find a skill although it is switched off, "" for none.
func skillStillWith(app *state.AppState, sk protocol.AgentSkill) string {
	sk.Agents = slices.DeleteFunc(slices.Clone(sk.Agents), func(id string) bool { return slices.Contains(protocol.SkillSwitchAgents, id) })
	sk.Path = ""
	return skillWhere(app, sk)
}

// manySkills is how many skills a list has before it offers a search.
const manySkills = 6

// skillsMatching are the skills whose name or description has every word of query.
func skillsMatching(skills []protocol.AgentSkill, query string) []protocol.AgentSkill {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return skills
	}
	var out []protocol.AgentSkill
	for _, sk := range skills {
		in := strings.ToLower(sk.Name + "\n" + sk.Description)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(in, w) }) {
			out = append(out, sk)
		}
	}
	return out
}

// skillText is a skill's instructions without the front matter, which has its name and description.
func skillText(content string) string {
	content = strings.ReplaceAll(strings.TrimPrefix(content, "\ufeff"), "\r\n", "\n")
	if head, body, ok := strings.Cut(content, "\n---\n"); ok && strings.HasPrefix(head, "---\n") {
		content = body
	}
	return strings.TrimSpace(content)
}

// settingsDiscoveredSkills lists the skills that agents find in the workspace and on its host, to search and to read.
func settingsDiscoveredSkills(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	query := core.NewSignal(cx, "")
	opened := core.NewSignal[*protocol.AgentSkill](cx, nil)
	shown := func() []protocol.AgentSkill { return skillsMatching(app.Skills.Get(), query.Get()) }
	switches := func() bool { return app.ServerInfo.Get().Features.DisabledSkills }
	many := core.NewMemo(cx, func() bool { return len(app.Skills.Get()) > manySkills }).Get
	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.SkillsTitle(cx) },
			Children: []core.Node{
				core.Show{When: many, Then: func(cx *core.Scope) core.Node {
					label := func() string { return locales.SkillsSearch(cx) }
					return core.View{Style: core.Style{Padding: core.Symmetric(8, 14)}, Children: []core.Node{
						motion.Input{TestID: "skills-search", Value: query.Get, OnChange: query.Set, LabelFunc: label, PlaceholderFunc: label},
					}}
				}},
				core.Show{
					When: func() bool { return len(shown()) == 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style: core.Style{Padding: core.All(14)},
							Children: []core.Node{theme.Textf(func() string {
								if len(app.Skills.Get()) > 0 {
									return locales.SkillsNoMatch(cx)
								}
								return locales.SkillsEmpty(cx)
							}, 12.5, ui.Regular, colors.Muted)},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Each(shown, func(sk protocol.AgentSkill) string { return sk.ID },
							func(cx *core.Scope, item func() protocol.AgentSkill, _ func() int) core.Node {
								on := func() bool { return app.DaemonConfig.Get().SkillEnabled(item()) }
								// Below says who finds the skill, and who still does while it is off.
								below := func() string {
									if on() {
										return skillWhere(app, item())
									}
									if with := skillStillWith(app, item()); with != "" {
										return locales.SkillsStillWith(cx, with)
									}
									return ""
								}
								return motion.FormRow{
									TitleFunc:  func() string { return item().Name },
									DetailFunc: func() string { return item().Description },
									Below: core.Show{When: func() bool { return below() != "" }, Then: func(cx *core.Scope) core.Node {
										return theme.Textf(below, 11.5, ui.Regular, colors.Muted)
									}},
									Control: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8}, Children: []core.Node{
										motion.State{TextFunc: func() string { return skillSource(cx, item().Source) }},
										core.Show{When: func() bool { return skillText(item().Content) != "" }, Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{TestID: "skill-read-" + core.Untracked(cx, item).ID, Icon: lucide.BookOpen, Size: 24, LabelFunc: func() string { return locales.SkillsRead(cx, item().Name) }, OnPress: func() {
												now := core.Untracked(cx, item)
												opened.Set(&now)
											}}
										}},
										core.Show{When: func() bool { return switches() && item().Path != "" }, Then: func(cx *core.Scope) core.Node {
											return motion.Switch{
												TestID:    "skill-on-" + core.Untracked(cx, item).ID,
												LabelFunc: func() string { return item().Name },
												Checked:   on,
												OnChange: func(on bool) {
													folder := core.Untracked(cx, item).Folder()
													app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.SetSkillEnabled(folder, on) }, nil)
												},
											}
										}},
									}},
								}
							})
					},
				},
			},
		},
		skillDialog(cx, app, opened),
	}
}

// skillDialog shows the instructions of the skill in open.
func skillDialog(cx *core.Scope, app *state.AppState, open *core.Signal[*protocol.AgentSkill]) core.Node {
	var last protocol.AgentSkill
	skill := func() protocol.AgentSkill {
		if sk := open.Get(); sk != nil {
			last = *sk
		}
		return last
	}
	return motion.Dialog{
		TestID:    "skill-dialog",
		Open:      func() bool { return open.Get() != nil },
		TitleFunc: func() string { return skill().Name },
		OnOpenChange: func(o bool, _ base.Reason) {
			if !o {
				open.Set(nil)
			}
		},
		StyleFunc: func() core.Style {
			w := cx.Env().Window().Width
			if w < theme.CompactBreakpoint {
				return core.Style{}
			}
			return core.Style{Width: core.Pt(min(720, w-48))}
		},
		Children: []core.Node{
			core.Scroll{
				StyleFunc: func() core.Style { return core.Style{MaxHeight: core.Pt(cx.Env().Window().Height * 0.6)} },
				Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
					// A picture would be fetched from wherever the skill says, so its description stands for it.
					return reading.Text(cx, app, ui.TextView{Markdown: skillText(skill().Content), Selectable: true, RenderImage: func(_ *core.Scope, img textview.Image) core.Node {
						return core.Text{Content: img.Alt}
					}})
				})},
			},
			core.Show{When: func() bool { return skill().Path != "" && app.FilesOnThisDevice() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{motion.Action{
					TestID:   "skill-reveal",
					TextFunc: func() string { return locales.ShellRevealInFiles(cx) },
					Icon:     lucide.FolderOpen,
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					OnPress: func() {
						file := core.Untracked(cx, skill).Path
						app.Scope.RevealFile(file, func(err error) {
							if err != nil {
								app.NotifyError(locales.ExplorerRevealFailed(app.Scope, filepath.Base(file), err.Error()))
							}
						})
					},
				}}}
			}},
		},
	}
}

// settingsBundledSkills manages the orchestration skills the daemon installs into agent provider skill folders (Paseo's Settings > Skills).
func settingsBundledSkills(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	// The snapshot is not comparable, so the signal holds a pointer; every update stores a fresh copy.
	snap := core.NewSignal(cx, (*protocol.AgentSkillsSnapshot)(nil))
	current := func() protocol.AgentSkillsSnapshot {
		if p := snap.Get(); p != nil {
			return *p
		}
		return protocol.AgentSkillsSnapshot{}
	}
	currentUntracked := func() protocol.AgentSkillsSnapshot {
		if p := snap.GetUntracked(); p != nil {
			return *p
		}
		return protocol.AgentSkillsSnapshot{}
	}
	busy := core.NewSignal(cx, false)
	// pending holds a selection whose save would delete installed skills until the user confirms it.
	type pendingSave struct {
		selection protocol.AgentSkillSelection
		removals  []string
	}
	pending := core.NewSignal(cx, (*pendingSave)(nil))

	run := func(op func(ctx context.Context) (protocol.AgentSkillsSnapshot, error), onDone func(protocol.AgentSkillsSnapshot)) {
		if app.Client() == nil || busy.GetUntracked() {
			return
		}
		busy.Set(true)
		host := app.ActiveHostID.GetUntracked()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			res, err := op(ctx)
			app.Scope.Post(func() {
				busy.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				if app.ActiveHostID.GetUntracked() != host {
					return
				}
				snap.Set(&res)
				if onDone != nil {
					onDone(res)
				}
			})
		}()
	}
	hostLoad(cx, app, func() {
		snap.Set(nil)
		pending.Set(nil)
	}, func(ctx context.Context, cl *client.Client) (protocol.AgentSkillsSnapshot, error) {
		return cl.AgentSkillsStatus(ctx)
	}, func(res protocol.AgentSkillsSnapshot) { snap.Set(&res) })
	save := func(sel protocol.AgentSkillSelection, confirmed []string) {
		cl := app.Client()
		if cl == nil {
			return
		}
		run(func(ctx context.Context) (protocol.AgentSkillsSnapshot, error) {
			return cl.SaveAgentSkillSelection(ctx, sel, confirmed)
		}, func(res protocol.AgentSkillsSnapshot) {
			if res.ConfirmationRequired != nil {
				pending.Set(&pendingSave{selection: sel, removals: res.ConfirmationRequired.Removals})
				return
			}
			pending.Set(nil)
		})
	}

	selected := func(name string) bool {
		s := current().Selection
		if s.Mode != protocol.SkillSelectionCustom {
			return true
		}
		for _, n := range s.Skills {
			if n == name {
				return true
			}
		}
		return false
	}
	toggle := func(name string, on bool) {
		cur := currentUntracked()
		var names []string
		for _, n := range cur.Available {
			keep := n == name && on
			if n != name {
				keep = cur.Selection.Mode != protocol.SkillSelectionCustom || containsString(cur.Selection.Skills, n)
			}
			if keep {
				names = append(names, n)
			}
		}
		sel := protocol.AgentSkillSelection{Mode: protocol.SkillSelectionCustom, Skills: names}
		if len(names) == len(cur.Available) {
			sel = protocol.AgentSkillSelection{Mode: protocol.SkillSelectionAll}
		}
		save(sel, nil)
	}
	stateText := func() string {
		switch current().State {
		case protocol.SkillsStateUpToDate:
			return locales.SkillsBundleUpToDate(cx)
		case protocol.SkillsStateDrift:
			return locales.SkillsBundleDrift(cx)
		default:
			return locales.SkillsBundleNotInstalled(cx)
		}
	}
	stateVariant := func() ui.BadgeVariant {
		switch current().State {
		case protocol.SkillsStateUpToDate:
			return ui.BadgeSuccess
		case protocol.SkillsStateDrift:
			return ui.BadgeWarn
		default:
			return ui.BadgeNeutral
		}
	}

	return motion.FormSection{
		TitleFunc: func() string { return locales.SkillsBundleTitle(cx) },
		Children: []core.Node{
			settingItem(cx, app, "skills.bundle", core.View{
				TestID: "settings-bundled-skills",
				Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), Gap: 8},
				Children: []core.Node{
					motion.State{TextFunc: stateText, VariantFunc: stateVariant},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(current().Installed) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "skills-bundle-uninstall",
										TextFunc: func() string { return locales.SkillsBundleUninstall(cx) },
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										Disabled: busy.Get,
										OnPress: func() {
											if cl := app.Client(); cl != nil {
												run(cl.UninstallAgentSkills, nil)
											}
										},
									}
								},
							},
							core.Show{
								When: func() bool { return len(current().Ops) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID: "skills-bundle-install",
										TextFunc: func() string {
											if current().State == protocol.SkillsStateNotInstalled {
												return locales.SkillsBundleInstall(cx)
											}
											return locales.SkillsBundleUpdate(cx)
										},
										Icon:     lucide.Download,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										Disabled: busy.Get,
										OnPress: func() {
											if cl := app.Client(); cl != nil {
												run(cl.ReconcileAgentSkills, nil)
											}
										},
									}
								},
							},
						},
					},
				},
			}),
			core.Show{
				When: func() bool { return pending.Get() != nil },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "skills-bundle-confirm",
						Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 12), Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{theme.Textf(func() string {
									if p := pending.Get(); p != nil {
										return locales.SkillsBundleConfirmRemove(cx, strings.Join(p.removals, ", "))
									}
									return ""
								}, 12.5, ui.Medium, colors.Text)},
							},
							motion.Action{
								TextFunc: func() string { return locales.SkillsBundleKeep(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { pending.Set(nil) },
							},
							motion.Action{
								TestID:   "skills-bundle-confirm-remove",
								TextFunc: func() string { return locales.SkillsBundleRemove(cx) },
								Variant:  ui.ButtonDanger,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if p := pending.GetUntracked(); p != nil {
										save(p.selection, p.removals)
									}
								},
							},
						},
					}
				},
			},
			core.Each(func() []protocol.BundledSkill { return current().Catalog }, func(sk protocol.BundledSkill) string { return sk.Name },
				func(cx *core.Scope, item func() protocol.BundledSkill, _ func() int) core.Node {
					name := item().Name
					return motion.FormRow{
						TitleFunc:  func() string { return item().Name },
						DetailFunc: func() string { return item().Description },
						Control: motion.Switch{
							TestID:   "skills-bundle-toggle-" + name,
							Label:    name,
							Checked:  func() bool { return selected(name) },
							Disabled: busy.Get,
							OnChange: func(on bool) { toggle(name, on) },
						},
					}
				}),
			core.Show{
				When: func() bool { return len(current().InstallDirs) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Symmetric(8, 12)},
						Children: []core.Node{theme.Textf(func() string {
							dirs := make([]string, 0, len(current().InstallDirs))
							for _, d := range current().InstallDirs {
								dirs = append(dirs, homeRelative(d))
							}
							return locales.SkillsBundleFolders(cx, strings.Join(dirs, ", "))
						}, 11.5, ui.Regular, colors.Muted)},
					}
				},
			},
		},
	}
}

// homeRelative shortens a provider skill root to its dot-directory form (~/.claude/skills); the daemon may run on another machine, so the client cannot know its home.
func homeRelative(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.Index(p, "/."); i >= 0 {
		return "~" + p[i:]
	}
	return p
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
