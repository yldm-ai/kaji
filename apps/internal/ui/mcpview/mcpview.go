// Package mcpview is the list of shared MCP servers in Settings (the daemon's) and in a project's settings: each with its command or URL, a switch, a test, and a form to add or change one, which a search of the directory of MCP servers can fill in.
package mcpview

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Options say which servers a Section lists and saves.
type Options struct {
	// TestID prefixes the section's test IDs.
	TestID string
	Title  func() string
	// Scope is the daemon's or a project's; ScopeID is the project, nil for the daemon.
	Scope   protocol.SecretScope
	ScopeID func() string
	Footer  func() string
}

type resultEntry struct {
	state.McpOutcome
	tested bool
}

func (e resultEntry) equal(o resultEntry) bool {
	return e.tested == o.tested && e.OK == o.OK && e.Text == o.Text && e.NeedsSignIn == o.NeedsSignIn && slices.Equal(e.Tools, o.Tools)
}

func equalMcpServerConfig(a, b protocol.McpServerConfig) bool {
	return a.Type == b.Type &&
		a.Command == b.Command &&
		a.URL == b.URL &&
		a.AlwaysLoad == b.AlwaysLoad &&
		slices.Equal(a.Args, b.Args) &&
		maps.Equal(a.Env, b.Env) &&
		maps.Equal(a.Headers, b.Headers)
}

func equalSharedMcpServer(a, b protocol.SharedMcpServer) bool {
	return a.Name == b.Name &&
		a.Scope == b.Scope &&
		a.ScopeID == b.ScopeID &&
		a.Disabled == b.Disabled &&
		a.SignedIn == b.SignedIn &&
		a.Problem == b.Problem &&
		a.SignInOver == b.SignInOver &&
		(a.UpdatedAt == b.UpdatedAt || a.UpdatedAt.Equal(b.UpdatedAt)) &&
		equalMcpServerConfig(a.Config, b.Config)
}

// toolList is what a server offers: each tool's name, and what the server says about it.
func toolList(cx *core.Scope, testID string, tools func() []protocol.McpTool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: testID, Style: core.Style{Gap: 8, Padding: core.Edges{Top: 8}}, Children: []core.Node{
		core.Each(tools, func(t protocol.McpTool) string { return t.Name }, func(cx *core.Scope, tool func() protocol.McpTool, _ func() int) core.Node {
			return core.View{Style: core.Style{Gap: 1}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return tool().Name }, Selectable: core.SelectableOn, Style: core.Style{FontSize: 12, FontFamily: ui.Mono}, StyleFunc: theme.Colored(colors.Text)},
				core.Show{When: func() bool { return tool().Description != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return tool().Description }, MaxLines: 3, Style: core.Style{FontSize: 12}, StyleFunc: theme.Colored(colors.Muted)}
				}},
			}}
		}),
	}}
}

// Section lists the servers of a scope and lets a client that may manage the scope change, test and remove them.
func Section(cx *core.Scope, app *state.AppState, opts Options) core.Node {
	colors := ui.ColorsOf(cx)
	listed := core.NewSignalFunc(cx, []protocol.SharedMcpServer(nil), nil)
	// results hold what the last test of a server, or sign-in to it, said; it runs while it has no text.
	results := core.NewSignalFunc(cx, map[string]state.McpOutcome{}, nil)
	// editing is the server the form changes or adds.
	editing := core.NewSignalFunc(cx, (*draft)(nil), nil)
	find := newFinder(cx, app)
	finding := core.NewSignal(cx, false)

	scopeID := func() string {
		if opts.ScopeID == nil {
			return ""
		}
		return opts.ScopeID()
	}
	// place is the computer and scope the section shows. The form and the answers of one do not belong to the next, and outlive a refresh of their own.
	place := ""
	reload := func() {
		asked := place
		app.ListMcpServers(opts.Scope, scopeID(), func(list []protocol.SharedMcpServer) {
			if place == asked {
				listed.Set(list)
			}
		})
	}
	cx.Effect(func() {
		id := scopeID()
		_ = app.ServerInfo.Get()
		now := app.ActiveHostID.Get() + "/" + id
		cx.Untrack(func() {
			if now != place {
				place = now
				listed.Set(nil)
				results.Set(map[string]state.McpOutcome{})
				editing.Set(nil)
				finding.Set(false)
				find.reset()
			}
			if opts.Scope == protocol.SecretScopeDaemon || id != "" {
				reload()
			}
		})
	})
	canManage := func() bool { return app.CanManageSecrets(opts.Scope) }
	note := func(name string, r state.McpOutcome) {
		results.Update(func(m map[string]state.McpOutcome) map[string]state.McpOutcome {
			m = maps.Clone(m)
			m[name] = r
			return m
		})
	}
	test := func(srv protocol.SharedMcpServer) {
		note(srv.Name, state.McpOutcome{})
		asked := place
		app.TestMcpServer(srv, func(o state.McpOutcome) {
			if place == asked {
				note(srv.Name, o)
			}
		})
	}
	// The browser of a phone cannot return to an address of the app.
	phone := func() bool {
		idiom := cx.Env().Idiom()
		return idiom == core.IdiomPhone || idiom == core.IdiomTablet
	}
	giveUp := func() {}
	signIn := func(srv protocol.SharedMcpServer) {
		// The browser may have been closed, so another press starts again.
		giveUp()
		asked := place
		giveUp = app.SignInMcpServer(srv, func(o state.McpOutcome) {
			if place != asked {
				return
			}
			note(srv.Name, o)
			reload()
		})
		note(srv.Name, state.McpOutcome{Text: locales.McpSigningIn(app.Scope), NeedsSignIn: true})
	}

	return motion.FormSection{
		TestID:     opts.TestID,
		TitleFunc:  opts.Title,
		FooterFunc: opts.Footer,
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(listed.Get()) == 0 && editing.Get() == nil && !finding.Get() },
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{TestID: opts.TestID + "-empty", Icon: lucide.Cable, TitleFunc: func() string { return locales.McpEmpty(cx) }}
				},
			},
			core.EachFunc(listed.Get, func(s protocol.SharedMcpServer) string { return s.Name }, equalSharedMcpServer,
				func(cx *core.Scope, item func() protocol.SharedMcpServer, _ func() int) core.Node {
					name := item().Name
					// Memoize per-row outcome so testing one server does not re-render unrelated rows.
					outcome := core.NewMemoFunc(cx, func() resultEntry {
						r, ok := results.Get()[name]
						return resultEntry{McpOutcome: r, tested: ok}
					}, resultEntry.equal).Get
					open := core.NewSignal(cx, false)
					// deleting asks before the server and its sign-in are gone.
					deleting := core.NewSignal(cx, false)
					return motion.FormRow{
						TestID:     opts.TestID + "-row-" + name,
						Icon:       lucide.Cable,
						Title:      name,
						TitleStyle: core.Style{FontFamily: ui.Mono},
						DetailFunc: func() string {
							e := outcome()
							switch {
							case !e.tested && item().Problem != "":
								return problemText(cx, item())
							case !e.tested:
								return state.McpTarget(item().Config)
							case e.Text == "":
								return locales.McpTesting(cx)
							}
							return e.Text
						},
						Below: core.Show{
							When: func() bool { return open.Get() && len(outcome().Tools) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return toolList(cx, opts.TestID+"-tool-list-"+name, func() []protocol.McpTool { return outcome().Tools })
							},
						},
						Control: core.Show{
							When: canManage,
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
									Children: []core.Node{
										core.Show{
											When: func() bool { return len(outcome().Tools) > 0 },
											Then: func(cx *core.Scope) core.Node {
												return motion.IconButton{
													TestID: opts.TestID + "-tools-" + name,
													Icon: func() *core.SVG {
														if open.Get() {
															return lucide.ChevronUp()
														}
														return lucide.ChevronDown()
													},
													Size:      24,
													Selected:  open.Get,
													LabelFunc: func() string { return locales.McpTools(cx) },
													OnPress:   func() { open.Set(!open.GetUntracked()) },
												}
											},
										},
										core.Show{
											When: func() bool { e := outcome(); return e.tested && e.Text != "" || !e.tested && item().Problem != "" },
											Then: func(cx *core.Scope) core.Node {
												return theme.Icon(func() *core.SVG {
													if !outcome().OK {
														return lucide.CircleAlert()
													}
													return lucide.CircleCheck()
												}, 15, func() core.Color {
													if !outcome().OK {
														return colors.Danger()
													}
													return theme.StatusSuccess(cx.Dark())
												})
											},
										},
										core.Show{
											When: func() bool {
												e := outcome()
												return (e.NeedsSignIn || !e.tested && item().SignInOver) && !phone()
											},
											Then: func(cx *core.Scope) core.Node {
												return motion.Action{
													TestID:   opts.TestID + "-sign-in-" + name,
													TextFunc: func() string { return locales.McpSignIn(cx) },
													Variant:  ui.ButtonPrimary,
													Size:     ui.SizeSmall,
													OnPress:  func() { signIn(item()) },
												}
											},
										},
										motion.Action{
											TestID:   opts.TestID + "-test-" + name,
											TextFunc: func() string { return locales.McpTest(cx) },
											Variant:  ui.ButtonOutline,
											Size:     ui.SizeSmall,
											Disabled: func() bool { e := outcome(); return e.tested && e.Text == "" },
											OnPress:  func() { test(item()) },
										},
										core.Show{
											When: func() bool { return item().SignedIn },
											Then: func(cx *core.Scope) core.Node {
												return motion.IconButton{
													TestID:    opts.TestID + "-sign-out-" + name,
													Icon:      lucide.LogOut,
													Size:      24,
													LabelFunc: func() string { return locales.McpSignOut(cx) },
													OnPress: func() {
														srv, asked := item(), place
														app.SignOutMcpServer(srv, func() {
															if place != asked {
																return
															}
															reload()
															test(srv)
														})
													},
												}
											},
										},
										motion.IconButton{
											TestID:    opts.TestID + "-edit-" + name,
											Icon:      lucide.Pencil,
											Size:      24,
											LabelFunc: func() string { return locales.McpEdit(cx) },
											OnPress:   func() { editing.Set(&draft{srv: item()}) },
										},
										core.Show{
											When: deleting.Get,
											Then: func(cx *core.Scope) core.Node {
												return core.Group{
													motion.Action{
														TestID:   opts.TestID + "-delete-confirm-" + name,
														TextFunc: func() string { return locales.StudioConfirmDelete(cx) },
														Variant:  ui.ButtonDanger,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.DeleteMcpServer(item(), reload) },
													},
													motion.IconButton{
														TestID:    opts.TestID + "-delete-cancel-" + name,
														Icon:      lucide.X,
														Size:      24,
														LabelFunc: func() string { return locales.ActionCancel(cx) },
														OnPress:   func() { deleting.Set(false) },
													},
												}
											},
											Else: func(cx *core.Scope) core.Node {
												return motion.IconButton{
													TestID:    opts.TestID + "-delete-" + name,
													Icon:      lucide.Trash,
													Size:      24,
													LabelFunc: func() string { return locales.ActionDelete(cx) },
													OnPress:   func() { deleting.Set(true) },
												}
											},
										},
										motion.Switch{
											TestID:    opts.TestID + "-on-" + name,
											LabelFunc: func() string { return name + " " + locales.ProviderEnabled(cx) },
											Checked:   func() bool { return !item().Disabled },
											OnChange: func(on bool) {
												s := item()
												s.Disabled = !on
												app.SaveMcpServer(s, reload)
											},
										},
									},
								}
							},
						},
					}
				}),
			core.Dynamic(func(cx *core.Scope) core.Node {
				sent := place
				if d := editing.Get(); d != nil {
					// The user may have cancelled this form and be writing the next one when its answer comes.
					open := func() bool { return editing.GetUntracked() == d }
					saved := func(list ...protocol.SharedMcpServer) {
						reload()
						for _, s := range list {
							if !s.Disabled {
								test(s)
							}
						}
					}
					finish := func() {
						if open() {
							editing.Set(nil)
							finding.Set(false)
							find.reset()
						}
					}
					taken := func(name string) bool {
						return slices.ContainsFunc(listed.GetUntracked(), func(s protocol.SharedMcpServer) bool { return s.Name == name })
					}
					return form(cx, opts.TestID, *d, taken, func() { editing.Set(nil) }, func(list []protocol.SharedMcpServer, keep func(refused []protocol.SharedMcpServer)) {
						app.SaveMcpServers(list, func(done, refused []protocol.SharedMcpServer) {
							if place != sent {
								return
							}
							if len(refused) == 0 {
								finish()
							} else if len(done) > 0 && open() {
								keep(refused)
							}
							if len(done) > 0 {
								saved(done...)
							}
						})
					}, func(s protocol.SharedMcpServer, text state.McpDraft, values map[string]string) error {
						return app.AddMcpServer(s, text, *d.setup, values, func(s protocol.SharedMcpServer) {
							if place == sent {
								finish()
								saved(s)
							}
						})
					})
				}
				if finding.Get() {
					return find.render(cx, opts.TestID, func() { finding.Set(false); find.reset() }, func(e protocol.McpDirectoryEntry, o protocol.McpDirectoryOption) {
						editing.Set(&draft{
							srv:   protocol.SharedMcpServer{Name: state.McpServerNameFor(e.Name, listed.GetUntracked()), Scope: opts.Scope, ScopeID: scopeID(), Config: o.Config},
							setup: &state.McpSetup{Entry: e, Inputs: o.Inputs},
						})
					})
				}
				return core.Show{
					When: canManage,
					Then: func(cx *core.Scope) core.Node {
						return core.Group{
							motion.FormRow{
								TestID:    opts.TestID + "-add",
								Icon:      lucide.Plus,
								TitleFunc: func() string { return locales.McpAdd(cx) },
								OnPress:   func() { editing.Set(&draft{srv: protocol.SharedMcpServer{Scope: opts.Scope, ScopeID: scopeID()}}) },
							},
							core.Show{
								When: app.CanFindMcpServers,
								Then: func(cx *core.Scope) core.Node {
									return motion.FormRow{
										TestID:    opts.TestID + "-find",
										Icon:      lucide.Search,
										TitleFunc: func() string { return locales.McpFind(cx) },
										OnPress:   func() { finding.Set(true) },
									}
								},
							},
						}
					},
				}
			}),
		},
	}
}

// problemText is why sessions get no tools from s, in the app's language where the daemon's answer has a name for it.
func problemText(cx *core.Scope, s protocol.SharedMcpServer) string {
	if s.SignInOver {
		return locales.McpSignInOver(cx)
	}
	return s.Problem
}

// draft is what the form works on. setup is set while it adds a server of the directory.
type draft struct {
	srv   protocol.SharedMcpServer
	setup *state.McpSetup
}

// form adds a server or changes one, whose name then stays: the command or URL on one line, its variables or headers below. For a server of the directory it also says who published it and asks for the values it needs, and add saves it. The servers of a pasted mcpServers object fill the form, or are saved together when there are several; save hands the ones the host refused to keep, which leaves them in the form. A new server never takes the place of the one that has its name, which taken tells.
func form(cx *core.Scope, testID string, d draft, taken func(name string) bool, cancel func(), save func(list []protocol.SharedMcpServer, keep func(refused []protocol.SharedMcpServer)), add func(protocol.SharedMcpServer, state.McpDraft, map[string]string) error) core.Node {
	colors := ui.ColorsOf(cx)
	srv, setup := d.srv, d.setup
	adding := setup != nil || srv.Name == ""
	draft := state.McpDraftOf(srv.Config)
	name := core.NewSignal(cx, srv.Name)
	target := core.NewSignal(cx, draft.Target)
	values := core.NewSignal(cx, draft.Values)
	problem := core.NewSignal(cx, "")
	var inputs map[string]*core.Signal[string]
	if setup != nil && len(setup.Inputs) > 0 {
		inputs = make(map[string]*core.Signal[string], len(setup.Inputs))
		for _, in := range setup.Inputs {
			inputs[in.Name] = core.NewSignal(cx, in.Default)
		}
	}
	changed := func(s *core.Signal[string]) func(string) {
		return func(v string) { s.Set(v); problem.Set("") }
	}
	// pasted are the servers of an mcpServers object in the target field when it has several.
	pasted := core.NewSignalFunc(cx, map[string]protocol.McpServerConfig(nil), nil)
	fill := func(servers map[string]protocol.McpServerConfig) {
		names := slices.Sorted(maps.Keys(servers))
		switch len(names) {
		case 0:
		case 1:
			srv.Config = servers[names[0]]
			text := state.McpDraftOf(srv.Config)
			name.Set(names[0])
			target.Set(text.Target)
			values.Set(text.Values)
		default:
			name.Set(strings.Join(names, ", "))
			pasted.Set(servers)
		}
	}
	setTarget := func(v string) {
		changed(target)(v)
		if len(pasted.GetUntracked()) > 0 {
			name.Set("")
			pasted.Set(nil)
		}
		if !adding || setup != nil || !strings.HasPrefix(strings.TrimSpace(v), "{") {
			return
		}
		servers, ok, err := protocol.ParseMcpServers([]byte(v))
		if !ok {
			return
		}
		if err != nil {
			problem.Set(err.Error())
			return
		}
		fill(servers)
	}
	// keep leaves only the refused ones of the servers sent, unless the user has written something else since.
	keep := func(sent string, refused []protocol.SharedMcpServer) {
		if target.GetUntracked() != sent {
			return
		}
		servers := make(map[string]protocol.McpServerConfig, len(refused))
		for _, s := range refused {
			servers[s.Name] = s.Config
		}
		pasted.Set(nil)
		if text, err := jsonv2.Marshal(map[string]any{"mcpServers": servers}, jsonv1.DefaultOptionsV1(), jsontext.WithIndent("  ")); err == nil {
			target.Set(string(text))
		}
		fill(servers)
	}
	isURL := core.NewMemo(cx, func() bool { return state.McpDraft{Target: target.Get()}.IsURL() }).Get
	submit := func() {
		if servers := pasted.GetUntracked(); len(servers) > 0 {
			var list []protocol.SharedMcpServer
			for _, n := range slices.Sorted(maps.Keys(servers)) {
				if !protocol.ValidMcpServerName(n) {
					problem.Set(n + ": " + locales.McpNameHint(cx))
					return
				}
				if taken(n) {
					problem.Set(locales.McpNameTaken(cx, n))
					return
				}
				next := srv
				next.Name, next.Config = n, servers[n]
				list = append(list, next)
			}
			sent := target.GetUntracked()
			save(list, func(refused []protocol.SharedMcpServer) { keep(sent, refused) })
			return
		}
		n := name.GetUntracked()
		if !protocol.ValidMcpServerName(n) {
			problem.Set(locales.McpNameHint(cx))
			return
		}
		if adding && taken(n) {
			problem.Set(locales.McpNameTaken(cx, n))
			return
		}
		text := state.McpDraft{Target: target.GetUntracked(), Values: values.GetUntracked()}
		next := srv
		next.Name = n
		var err error
		if setup != nil {
			given := make(map[string]string, len(inputs))
			for name, v := range inputs {
				given[name] = v.GetUntracked()
			}
			err = add(next, text, given)
		} else if next.Config, err = text.Config(srv.Config); err == nil {
			save([]protocol.SharedMcpServer{next}, func([]protocol.SharedMcpServer) {})
		}
		var input state.McpInputError
		switch {
		case err == nil:
		case errors.As(err, &input) && input.Short:
			problem.Set(input.Name + ": " + locales.SecretsTooShort(cx, strconv.Itoa(protocol.MinSecretValueLen)))
		case errors.As(err, &input):
			problem.Set(locales.McpInputMissing(cx, input.Name))
		case errors.Is(err, state.ErrMcpValues):
			problem.Set(locales.McpValuesHint(cx))
		default:
			problem.Set(locales.McpTargetHint(cx))
		}
	}
	field := func(title func() string, control core.Node) core.Node {
		return core.View{
			Style:    core.Style{Gap: 4},
			Children: []core.Node{theme.Textf(title, 12, ui.Medium, colors.Muted), control},
		}
	}
	targetTitle := func() string {
		if adding && setup == nil {
			return locales.McpTargetOrJSON(cx)
		}
		return locales.McpTarget(cx)
	}
	valuesTitle := func() string {
		if isURL() {
			return locales.McpHeaders(cx)
		}
		return locales.McpVariables(cx)
	}
	var origin, asked core.Group
	if setup != nil {
		e := setup.Entry
		about := []core.Node{theme.Textf(func() string { return locales.McpFindFrom(cx, entryTitle(e), e.Name) }, 12, ui.Regular, colors.Text)}
		if e.Website != "" {
			about = append(about, website(cx, testID+"-website", e.Website))
		}
		origin = core.Group{core.View{TestID: testID + "-origin", Style: core.Style{AlignItems: core.AlignStart, Gap: 2}, Children: about}}
		for _, in := range setup.Inputs {
			v := inputs[in.Name]
			asked = append(asked, inputField(cx, testID, in, v.Get, changed(v), submit))
		}
	}
	return core.View{
		TestID: testID + "-form",
		Style:  core.Style{Padding: core.Symmetric(10, 12), Gap: 10},
		Children: []core.Node{
			origin,
			field(func() string { return locales.McpName(cx) }, motion.Input{
				TestID:         testID + "-name",
				Value:          name.Get,
				OnChange:       changed(name),
				Disabled:       func() bool { return !adding || len(pasted.Get()) > 0 },
				AutoFocus:      adding,
				NoAutoCorrect:  true,
				AutoCapitalize: core.AutoCapitalizeNone,
				Placeholder:    "docs",
				LabelFunc:      func() string { return locales.McpName(cx) },
			}),
			field(targetTitle, motion.Input{
				TestID:         testID + "-target",
				Value:          target.Get,
				OnChange:       setTarget,
				OnSubmit:       func(string) { submit() },
				AutoFocus:      !adding,
				NoAutoCorrect:  true,
				AutoCapitalize: core.AutoCapitalizeNone,
				Style:          core.Style{FontFamily: ui.Mono},
				Placeholder:    "https://example.com/mcp",
				LabelFunc:      targetTitle,
			}),
			field(valuesTitle, motion.Input{
				TestID:         testID + "-values",
				Multiline:      true,
				Value:          values.Get,
				OnChange:       changed(values),
				NoAutoCorrect:  true,
				AutoCapitalize: core.AutoCapitalizeNone,
				Style:          core.Style{FontFamily: ui.Mono},
				PlaceholderFunc: func() string {
					if isURL() {
						return "Authorization: Bearer ${DOCS_TOKEN}"
					}
					return "TOKEN=${DOCS_TOKEN}"
				},
				LabelFunc: valuesTitle,
			}),
			asked,
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					core.Text{
						TestID:      testID + "-problem",
						ContentFunc: problem.Get,
						Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc:   theme.Colored(colors.Danger),
					},
					motion.Action{
						TestID:   testID + "-cancel",
						TextFunc: func() string { return locales.ActionCancel(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  cancel,
					},
					motion.Action{
						TestID:   testID + "-save",
						TextFunc: func() string { return locales.ActionSave(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						Disabled: func() bool { return name.Get() == "" || target.Get() == "" },
						OnPress:  submit,
					},
				},
			},
		},
	}
}
