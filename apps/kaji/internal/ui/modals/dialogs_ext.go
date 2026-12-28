package modals

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func chatSearchDialog(cx *core.Scope, app *state.AppState) core.Node {
	if s := sheetViews.Use(cx); s != nil {
		return s.ChatSearch(cx, app)
	}
	colors := ui.ColorsOf(cx)
	return motion.Dialog{
		TestID:    "chat-search-dialog",
		Open:      app.ChatSearchOpen.Get,
		TitleFunc: func() string { return locales.SearchChatsTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.ChatSearchOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				StyleFunc: responsiveBodyStyle(cx, 10, core.Pt(380), core.Pt(560)),
				Children: []core.Node{
					motion.Input{
						TestID:          "chat-search-input",
						Value:           app.ChatSearchQuery.Get,
						OnChange:        app.SearchChats,
						PlaceholderFunc: func() string { return locales.SearchChatsPlaceholder(cx) },
						LabelFunc:       func() string { return locales.SearchChatsTitle(cx) },
					},
					chatSearchHints(cx, app),
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(320)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return len(app.ChatSearchResults.Get()) == 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
												Children: []core.Node{
													core.Show{When: app.ChatSearching.Get, Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, Tint: colors.Muted} }, Else: func(cx *core.Scope) core.Node {
														return theme.Textf(func() string {
															if strings.TrimSpace(app.ChatSearchQuery.Get()) == "" {
																return locales.SearchChatsEmpty(cx)
															}
															return locales.SearchChatsNoMatches(cx)
														}, 12.5, ui.Regular, colors.Muted)
													}},
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Each(app.ChatSearchResults.Get,
												func(m state.ChatMatch) string {
													return fmt.Sprintf("%s:%s:%d:%s:%s", m.HostID, m.SessionID, m.Sequence, m.MatchKind, m.Path)
												},
												func(cx *core.Scope, item func() state.ChatMatch, _ func() int) core.Node {
													m := item()
													host := core.Node(core.Group{})
													if m.HostName != "" {
														host = motion.Badge{TestID: "chat-search-host", Text: m.HostName}
													}
													archived := core.Node(core.Group{})
													if m.Archived {
														archived = motion.Badge{TestID: "chat-search-archived", Text: locales.SidebarArchived(cx)}
													}
													open := motion.Button{
														TestID:  "chat-search-result-" + m.SessionID + "-" + strconv.FormatInt(m.Sequence, 10),
														Label:   m.SessionTitle,
														OnPress: func(core.PressEvent) { app.OpenChatMatch(m) },
														Style: core.Style{
															Padding:      core.All(10),
															CornerRadius: 8,
															BorderWidth:  1,
															Gap:          4,
															FlexGrow:     1,
															FlexShrink:   core.Shrink(1),
															MinWidth:     core.Pt(0),
														},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																Children: []core.Node{
																	core.Text{Content: m.SessionTitle, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Text)},
																	host,
																	archived,
																	motion.Badge{Text: chatSearchKindLabel(cx, m.MatchKind), Variant: ui.BadgeAccent},
																	core.View{
																		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																		Children: []core.Node{theme.ProviderMark{Provider: m.Provider, Extends: app.ProviderExtends(m.Provider), Size: 14}, motion.Badge{Text: m.Provider}},
																	},
																},
															},
															core.Text{
																// The excerpt follows what is typed while the message stays in the list.
																ContentFunc: func() string { return item().Snippet },
																MaxLines:    2,
																Style:       core.Style{FontSize: 12},
																StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
															},
														},
													}
													return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
														open,
														core.Show{When: func() bool { return app.CanMentionChatMatch(m) }, Then: func(cx *core.Scope) core.Node {
															return motion.IconButton{TestID: "chat-search-mention-" + m.SessionID + "-" + strconv.FormatInt(m.Sequence, 10), Icon: lucide.MessageSquareQuote, Size: 28, LabelFunc: func() string { return locales.SearchChatsMention(cx) }, OnPress: func() { app.MentionChatMatch(core.Untracked(cx, item)) }}
														}},
													}}
												})
										},
									},
								},
							},
						},
					},
					core.Show{When: func() bool { return len(app.ChatSearchUnasked.Get()) > 0 }, Then: func(cx *core.Scope) core.Node {
						line := theme.Textf(func() string { return locales.SearchChatsUnasked(cx, strings.Join(app.ChatSearchUnasked.Get(), ", ")) }, 12, ui.Regular, colors.Muted)
						line.TestID = "chat-search-unasked"
						line.LiveRegion = core.LiveRegionPolite
						return line
					}},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "chat-search-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ChatSearchOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}

func labelManagerDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameIn := core.NewSignal(cx, "")
	colorIn := core.NewSignal(cx, "indigo")
	saving := core.NewSignal(cx, false)
	create := func() {
		typed := nameIn.GetUntracked()
		if strings.TrimSpace(typed) == "" || saving.GetUntracked() {
			return
		}
		saving.Set(true)
		app.CreateOrUpdateLabel("", typed, colorIn.GetUntracked(), func(saved bool) {
			saving.Set(false)
			// A name the host did not take stays, and so does one written meanwhile.
			if saved && nameIn.GetUntracked() == typed {
				nameIn.Set("")
			}
		})
	}
	if s := sheetViews.Use(cx); s != nil {
		return s.LabelManager(cx, app, nameIn, colorIn, saving.Get, create)
	}

	colorBtns := make([]core.Node, 0, len(formdata.LabelPalette))
	for _, cName := range formdata.LabelPalette {
		cn := cName
		colorBtns = append(colorBtns, motion.Button{
			Label:   cn,
			OnPress: func(core.PressEvent) { colorIn.Set(cn) },
			Style: core.Style{
				Width:        core.Pt(20),
				Height:       core.Pt(20),
				CornerRadius: 10,
				BorderWidth:  2,
			},
			StyleFunc: func() core.Style {
				bc := colors.Surface()
				if colorIn.Get() == cn {
					bc = colors.Text()
				}
				return core.Style{Background: theme.IdentityFill(cn), BorderColor: bc}
			},
		})
	}

	return motion.Dialog{
		TestID:    "label-manager-dialog",
		Open:      app.LabelManagerOpen.Get,
		TitleFunc: func() string { return locales.LabelsTitle(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			app.LabelManagerOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, MinWidth: core.Pt(340)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1},
								Children: []core.Node{
									motion.Input{
										TestID:          "label-name-input",
										Value:           nameIn.Get,
										OnChange:        nameIn.Set,
										PlaceholderFunc: func() string { return locales.LabelsNewPlaceholder(cx) },
										LabelFunc:       func() string { return locales.LabelsTitle(cx) },
									},
								},
							},
							motion.Action{
								TestID:   "label-create-btn",
								TextFunc: func() string { return locales.ActionCreate(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								Busy:     saving.Get,
								OnPress:  create,
							},
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: colorBtns,
					},
					core.Show{
						When: func() bool { return len(app.Labels.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.FormSection{
								TitleFunc: func() string { return locales.LabelsAssignCurrent(cx) },
								Children: []core.Node{
									core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID },
										func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
											return core.View{
												TestID: "label-row-" + item().Name,
												Children: []core.Node{
													motion.FormRow{
														TitleFunc: func() string { return item().Name },
														Control: core.View{
															Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
															Children: []core.Node{
																core.Show{
																	When: func() bool { return app.SelectedWorkspace() != nil },
																	Then: func(cx *core.Scope) core.Node {
																		return motion.Switch{
																			LabelFunc: func() string { return item().Name },
																			Checked: func() bool {
																				ws := app.SelectedWorkspace()
																				if ws == nil {
																					return false
																				}
																				lid := item().ID
																				for _, id := range ws.LabelIDs {
																					if id == lid {
																						return true
																					}
																				}
																				return false
																			},
																			OnChange: func(on bool) {
																				if ws := app.SelectedWorkspace(); ws != nil {
																					app.ToggleWorkspaceLabel(ws.ID, item().ID, on)
																				}
																			},
																		}
																	},
																},
																motion.IconButton{
																	Icon:      lucide.Trash,
																	Size:      24,
																	LabelFunc: func() string { return locales.LabelsDelete(cx) },
																	OnPress:   func() { app.DeleteLabel(item().ID) },
																},
															},
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
						Children: []core.Node{
							motion.Action{
								TestID:   "label-manager-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.LabelManagerOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}
