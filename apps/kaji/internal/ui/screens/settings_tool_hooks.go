package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// hookNamedTools is the choice of the form for tools the user names, which no list of tools is.
const hookNamedTools = "|"

// hookSeconds are the times a command can be given; one set in config.yaml joins them.
var hookSeconds = []int{10, 30, 60, 300, 600}

// settingsToolHooks is Settings → Hooks: the commands that the owner of the host runs before and after the tools of its sessions. Only who may manage the access to the host reads or changes them.
func settingsToolHooks(cx *core.Scope, app *state.AppState) core.Node {
	const testID = "settings-hooks"
	listed := core.NewSignalFunc(cx, []protocol.ToolHook(nil), nil)
	// editing is the hook that the form changes; one without an ID is new.
	editing := core.NewSignalFunc(cx, (*protocol.ToolHook)(nil), nil)
	served := func() bool { return app.ServerInfo.Get().Features.ToolHooks }
	owner := func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermAccessManage) }
	canEdit := core.NewMemo(cx, func() bool { return served() && owner() }).Get

	// host is the one the page shows. A form belongs to it and not to the next.
	host := ""
	cx.Effect(func() {
		now, ok := app.ActiveHostID.Get(), canEdit()
		cx.Untrack(func() {
			if now != host {
				host = now
				listed.Set(nil)
				editing.Set(nil)
			}
			if ok {
				hostRead(app, func(ctx context.Context, cl *client.Client) ([]protocol.ToolHook, error) { return cl.ToolHooks(ctx) }, listed.Set)
			}
		})
	})
	// change lets call change the hooks and shows what they are then.
	change := func(call func(context.Context, *client.Client) ([]protocol.ToolHook, error), done func()) {
		hostRead(app, call, func(list []protocol.ToolHook) {
			listed.Set(list)
			if done != nil {
				done()
			}
		})
	}
	save := func(h protocol.ToolHook, done func()) {
		change(func(ctx context.Context, cl *client.Client) ([]protocol.ToolHook, error) {
			return cl.SaveToolHook(ctx, h)
		}, done)
	}

	row := func(cx *core.Scope, item func() protocol.ToolHook, _ func() int) core.Node {
		id := item().ID
		deleting := core.NewSignal(cx, false)
		return motion.FormRow{
			TestID:     testID + "-row-" + id,
			Icon:       lucide.Terminal,
			TitleFunc:  func() string { return strings.TrimSpace(item().Command) },
			TitleStyle: core.Style{FontFamily: ui.Mono},
			DetailFunc: func() string { return hookSummary(cx, item()) },
			Control: core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					motion.IconButton{
						TestID:    testID + "-edit-" + id,
						Icon:      lucide.Pencil,
						Size:      24,
						LabelFunc: func() string { return locales.HooksEdit(cx) },
						OnPress: func() {
							h := item()
							editing.Set(&h)
						},
					},
					core.Show{
						When: deleting.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								motion.Action{
									TestID:   testID + "-delete-confirm-" + id,
									TextFunc: func() string { return locales.StudioConfirmDelete(cx) },
									Variant:  ui.ButtonDanger,
									Size:     ui.SizeSmall,
									OnPress: func() {
										change(func(ctx context.Context, cl *client.Client) ([]protocol.ToolHook, error) {
											return cl.DeleteToolHook(ctx, id)
										}, func() {
											if h := editing.GetUntracked(); h != nil && h.ID == id {
												editing.Set(nil)
											}
										})
									},
								},
								motion.IconButton{
									TestID:    testID + "-delete-cancel-" + id,
									Icon:      lucide.X,
									Size:      24,
									LabelFunc: func() string { return locales.ActionCancel(cx) },
									OnPress:   func() { deleting.Set(false) },
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return motion.IconButton{
								TestID:    testID + "-delete-" + id,
								Icon:      lucide.Trash,
								Size:      24,
								LabelFunc: func() string { return locales.ActionDelete(cx) },
								OnPress:   func() { deleting.Set(true) },
							}
						},
					},
					motion.Switch{
						TestID:    testID + "-on-" + id,
						LabelFunc: func() string { return item().Command + " " + locales.ProviderEnabled(cx) },
						Checked:   func() bool { return !item().Disabled },
						OnChange: func(on bool) {
							h := item()
							h.Disabled = !on
							save(h, nil)
						},
					},
				},
			},
		}
	}

	return motion.FormSection{
		TestID:     testID,
		TitleFunc:  sectionTitle(cx, locales.HooksTitle),
		FooterFunc: func() string { return locales.HooksFooter(cx) + "\n\n" + locales.HooksAgents(cx) },
		Children: []core.Node{
			core.Show{
				When: func() bool { return !canEdit() || len(listed.Get()) == 0 && editing.Get() == nil },
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{TestID: testID + "-empty", Icon: lucide.Terminal, TitleFunc: func() string {
						switch {
						case !owner():
							return locales.HooksOwnerOnly(cx)
						case !served():
							return locales.HooksOldHost(cx)
						}
						return locales.HooksEmpty(cx)
					}}
				},
			},
			core.Each(listed.Get, func(h protocol.ToolHook) string { return h.ID }, row),
			core.Dynamic(func(cx *core.Scope) core.Node {
				if h := editing.Get(); h != nil {
					closeForm := func() {
						// The user may have closed this form and be writing the next one when its answer comes.
						if editing.GetUntracked() == h {
							editing.Set(nil)
						}
					}
					return toolHookForm(cx, testID, *h, closeForm, func(h protocol.ToolHook) { save(h, closeForm) })
				}
				return core.Show{
					When: canEdit,
					Then: func(cx *core.Scope) core.Node {
						return motion.FormRow{
							TestID:    testID + "-add",
							Icon:      lucide.Plus,
							TitleFunc: func() string { return locales.HooksAdd(cx) },
							OnPress:   func() { editing.Set(&protocol.ToolHook{When: protocol.ToolHookAfter, Tools: protocol.ToolHookEdits}) },
						}
					},
				}
			}),
		},
	}
}

// hookSummary says when a hook runs and for which tools.
func hookSummary(cx *core.Scope, h protocol.ToolHook) string {
	when := locales.HooksAfter(cx)
	if h.When == protocol.ToolHookBefore {
		when = locales.HooksBefore(cx)
	}
	return when + " · " + hookTools(cx, h.Tools)
}

func hookTools(cx *core.Scope, tools string) string {
	switch tools {
	case "":
		return locales.HooksEveryTool(cx)
	case protocol.ToolHookCommands:
		return locales.HooksCommands(cx)
	case protocol.ToolHookEdits:
		return locales.HooksEdits(cx)
	}
	return tools
}

// toolHookForm adds a hook or changes one.
func toolHookForm(cx *core.Scope, testID string, h protocol.ToolHook, cancel func(), save func(protocol.ToolHook)) core.Node {
	colors := ui.ColorsOf(cx)
	when := core.NewSignal(cx, h.When)
	tools, names := core.NewSignal(cx, h.Tools), core.NewSignal(cx, "")
	switch h.Tools {
	case "", protocol.ToolHookCommands, protocol.ToolHookEdits:
	default:
		tools.Set(hookNamedTools)
		names.Set(h.Tools)
	}
	command := core.NewSignal(cx, h.Command)
	seconds := core.NewSignal(cx, int(h.Timeout()/time.Second))
	named := func() bool { return tools.Get() == hookNamedTools }
	ready := func() bool {
		return strings.TrimSpace(command.Get()) != "" && (!named() || strings.TrimSpace(names.Get()) != "")
	}
	choice := func(label func() string, control core.Node) core.Node {
		return core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexBasis: core.Pt(150)}, Children: []core.Node{
			theme.Textf(label, 12, ui.Regular, colors.Muted), control,
		}}
	}
	whenLabel := func() string { return locales.HooksWhen(cx) }
	toolsLabel := func() string { return locales.HooksTools(cx) }
	timeLabel := func() string { return locales.HooksTime(cx) }
	commandLabel := func() string { return locales.HooksCommand(cx) }
	return core.View{
		TestID: testID + "-form",
		Style:  core.Style{Padding: core.Symmetric(10, 12), Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
				Children: []core.Node{
					choice(whenLabel, motion.Select[string]{
						TestID: testID + "-when", LabelFunc: whenLabel, Value: when.Get, OnChange: when.Set,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{{Value: protocol.ToolHookBefore, Label: locales.HooksBefore(cx)}, {Value: protocol.ToolHookAfter, Label: locales.HooksAfter(cx)}}
						},
					}),
					choice(toolsLabel, motion.Select[string]{
						TestID: testID + "-tools", LabelFunc: toolsLabel, Value: tools.Get, OnChange: tools.Set,
						OptionsFunc: func() []ui.Option[string] {
							var out []ui.Option[string]
							for _, t := range []string{"", protocol.ToolHookCommands, protocol.ToolHookEdits} {
								out = append(out, ui.Option[string]{Value: t, Label: hookTools(cx, t)})
							}
							return append(out, ui.Option[string]{Value: hookNamedTools, Label: locales.HooksNamed(cx)})
						},
					}),
					choice(timeLabel, motion.Select[int]{
						TestID: testID + "-time", LabelFunc: timeLabel, Value: seconds.Get, OnChange: seconds.Set,
						OptionsFunc: func() []ui.Option[int] {
							return limitOptions(hookSeconds, seconds.Get(), func(s int) string {
								if s%60 == 0 {
									return locales.SettingsLimitsMinutes(cx, s/60)
								}
								return locales.HooksSeconds(cx, s)
							})
						},
					}),
				},
			},
			core.Show{When: named, Then: func(cx *core.Scope) core.Node {
				return motion.Input{
					TestID: testID + "-names", Value: names.Get, OnChange: names.Set, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
					Style: core.Style{FontFamily: ui.Mono}, Placeholder: "WebFetch|mcp__github__*", LabelFunc: func() string { return locales.HooksNamed(cx) },
				}
			}},
			motion.Input{
				TestID: testID + "-command", Value: command.Get, OnChange: command.Set, Multiline: true, AutoFocus: true, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone,
				Style: core.Style{FontFamily: ui.Mono}, Placeholder: `gofmt -w "$KAJI_FILE"`, LabelFunc: commandLabel,
			},
			core.Text{
				TestID: testID + "-hint",
				ContentFunc: func() string {
					if when.Get() == protocol.ToolHookBefore {
						return locales.HooksBeforeHint(cx)
					}
					return locales.HooksAfterHint(cx)
				},
				Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted),
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6},
				Children: []core.Node{
					motion.Action{TestID: testID + "-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: cancel},
					motion.Action{TestID: testID + "-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: func() bool { return !ready() }, OnPress: func() {
						h.When, h.Command, h.Tools, h.TimeoutSec = when.GetUntracked(), strings.TrimSpace(command.GetUntracked()), tools.GetUntracked(), seconds.GetUntracked()
						if h.Tools == hookNamedTools {
							h.Tools = strings.TrimSpace(names.GetUntracked())
						}
						if h.Timeout() == protocol.DefaultToolHookTimeout {
							h.TimeoutSec = 0
						}
						save(h)
					}},
				},
			},
		},
	}
}
