package screens

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatKinds are the services in which people write to a bot.
var chatKinds = []ui.Option[string]{
	{Value: string(protocol.BotConnectorTelegram), Label: "Telegram"},
	{Value: string(protocol.BotConnectorDiscord), Label: "Discord"},
	{Value: string(protocol.BotConnectorFeishu), Label: "Feishu"},
	{Value: string(protocol.BotConnectorLark), Label: "Lark"},
	{Value: string(protocol.BotConnectorDingTalk), Label: "DingTalk"},
	{Value: string(protocol.BotConnectorPlugin), Label: "Plugin"},
}

func isPluginKind(kind string) bool { return kind == string(protocol.BotConnectorPlugin) }

// chatPlugins are the installed plugins that connect a chat service (tracked).
func chatPlugins(app *state.AppState) []ui.Option[string] {
	var out []ui.Option[string]
	for _, p := range app.Plugins.Get() {
		if p.Chat != nil {
			out = append(out, ui.Option[string]{Value: p.ID, Label: p.Name + " (" + p.Chat.Service + ")"})
		}
	}
	return out
}

// chatKindsOf leaves out the services that the daemon does not know yet.
func chatKindsOf(cx *core.Scope, app *state.AppState) []ui.Option[string] {
	return core.Untracked(cx, func() []ui.Option[string] {
		return slices.DeleteFunc(slices.Clone(chatKinds), func(k ui.Option[string]) bool { return !app.Bots.HasChatService(protocol.BotConnectorKind(k.Value)) })
	})
}

// ChatLogin is what one gives to connect a chat service: the ID of an app where the service has apps, and the token or the app's secret. Of a plugin it is only its ID.
type ChatLogin struct{ app, token, plugin *core.Signal[string] }

func NewChatLogin(cx *core.Scope) ChatLogin {
	return ChatLogin{core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")}
}

// Missing reports whether a connector of this kind needs more than was typed.
func (l ChatLogin) Missing(kind string) bool {
	if isPluginKind(kind) {
		return l.plugin.Get() == ""
	}
	return isChatKind(kind) && strings.TrimSpace(l.token.Get()) == "" || needsApp(kind) && strings.TrimSpace(l.app.Get()) == ""
}

// Fill gives a new connector what it needs of it.
func (l ChatLogin) Fill(c protocol.BotConnector) protocol.BotConnector {
	if c.Kind == protocol.BotConnectorPlugin {
		c.AppID = l.plugin.GetUntracked()
		return c
	}
	if c.Kind.ChatService() {
		c.SigningSecret = strings.TrimSpace(l.token.GetUntracked())
	}
	if c.Kind.NeedsApp() {
		c.AppID = strings.TrimSpace(l.app.GetUntracked())
	}
	return c
}

// Take empties the login and the other fields of a form that has been sent, as TakeDraft does.
func (l ChatLogin) Take(fields ...*core.Signal[string]) (putBack func()) {
	return TakeDraft(append(fields, l.app, l.token, l.plugin)...)
}

func needsApp(kind string) bool { return protocol.BotConnectorKind(kind).NeedsApp() }

func isChatKind(kind string) bool { return protocol.BotConnectorKind(kind).ChatService() }

func ConnectorTargetHint(cx *core.Scope, kind string) string {
	if isChatKind(kind) {
		return locales.BotsChatTarget(cx)
	}
	return locales.BotsConnectorTargetPlaceholder(cx)
}

func ChatLoginFields(app *state.AppState, kind *core.Signal[string], login ChatLogin, style core.Style) core.Node {
	return core.Group{
		core.Show{
			When: func() bool { return isPluginKind(kind.Get()) },
			Then: func(cx *core.Scope) core.Node {
				return core.View{Style: style, Children: []core.Node{
					core.Show{
						When: func() bool { return len(chatPlugins(app)) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.Select[string]{TestID: "bot-connector-plugin", LabelFunc: func() string { return locales.BotsPluginPick(cx) }, PlaceholderFunc: func() string { return locales.BotsPluginPick(cx) }, Value: login.plugin.Get, OnChange: login.plugin.Set, OptionsFunc: func() []ui.Option[string] { return chatPlugins(app) }}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Text{TestID: "bot-connector-no-plugin", ContentFunc: func() string { return locales.BotsPluginNone(cx) }, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}
						},
					},
				}}
			},
		},
		core.Show{
			When: func() bool { return needsApp(kind.Get()) },
			Then: func(cx *core.Scope) core.Node {
				label := func() string {
					if kind.Get() == string(protocol.BotConnectorDingTalk) {
						return "Client ID"
					}
					return "App ID"
				}
				return core.View{Style: style, Children: []core.Node{
					motion.Input{TestID: "bot-connector-app", Value: login.app.Get, OnChange: login.app.Set, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, PlaceholderFunc: label, LabelFunc: label},
				}}
			},
		},
		core.Show{
			When: func() bool { return isChatKind(kind.Get()) && !isPluginKind(kind.Get()) },
			Then: func(cx *core.Scope) core.Node {
				label := func() string {
					switch protocol.BotConnectorKind(kind.Get()) {
					case protocol.BotConnectorDiscord:
						return locales.BotsDiscordToken(cx)
					case protocol.BotConnectorFeishu, protocol.BotConnectorLark:
						return "App Secret"
					case protocol.BotConnectorDingTalk:
						return "Client Secret"
					}
					return locales.BotsTelegramToken(cx)
				}
				return core.View{Style: style, Children: []core.Node{
					motion.Input{TestID: "bot-connector-token", Value: login.token.Get, OnChange: login.token.Set, Masked: true, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, PlaceholderFunc: label, LabelFunc: label},
				}}
			},
		},
	}
}

// ChatAppNeeds says what must be switched on in the app, without which it connects and then receives nothing.
func ChatAppNeeds(cx *core.Scope, kind *core.Signal[string], style func() core.Style) core.Node {
	return core.Show{
		When: func() bool { return needsApp(kind.Get()) },
		Then: func(cx *core.Scope) core.Node {
			return core.Text{
				TestID: "bot-connector-app-needs",
				ContentFunc: func() string {
					if kind.Get() == string(protocol.BotConnectorDingTalk) {
						return locales.BotsDingtalkNeeds(cx)
					}
					return locales.BotsFeishuNeeds(cx)
				},
				Style: core.Style{FontSize: 12.5}, StyleFunc: style,
			}
		},
	}
}

// ChatConnectorState leads to the bot in a chat service, says why it receives nothing, and offers to let the people in that it did not answer.
func ChatConnectorState(cx *core.Scope, app *state.AppState, item func() protocol.BotConnector, button func(id string, text func() string, press func()) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Group{
		core.Show{
			When: func() bool { return item().Enabled && item().OpenURL != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
					button("bot-connector-open-"+item().ID, func() string { return locales.BotsChatOpen(cx, ConnectorName(item().Kind)) }, func() { cx.OpenURL(item().OpenURL, nil) }),
				}}
			},
		},
		core.Show{
			When: func() bool {
				return item().Problem != "" && (item().Enabled || item().Problem == protocol.BotConnectorProblemPluginGone)
			},
			Then: func(cx *core.Scope) core.Node {
				return core.Text{
					TestID: "bot-connector-problem-" + item().ID,
					ContentFunc: func() string {
						plugin := cmp.Or(item().AccountLabel, item().AppID)
						switch item().Problem {
						case protocol.BotConnectorProblemPluginGone:
							return locales.BotsPluginGone(cx, plugin)
						case protocol.BotConnectorProblemPluginOff:
							return locales.BotsPluginOff(cx, plugin)
						case protocol.BotConnectorProblemPluginChats:
							return locales.BotsPluginNoChats(cx, plugin)
						case protocol.BotConnectorProblemToken:
							if item().Kind.NeedsApp() {
								return locales.BotsChatAppRefused(cx, ConnectorName(item().Kind))
							}
							return locales.BotsChatTokenRefused(cx, ConnectorName(item().Kind))
						case protocol.BotConnectorProblemNoBot:
							return locales.BotsChatNoBot(cx)
						}
						return locales.BotsChatTaken(cx)
					},
					Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Danger),
				}
			},
		},
		core.Show{
			When: func() bool { return item().Enabled && item().Problem == protocol.BotConnectorProblemNoBot },
			Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
					button("bot-connector-switch-on-"+item().ID, func() string { return locales.BotsChatNoBotFix(cx) }, func() { cx.OpenURL(protocol.BotAppPage(item().Kind, item().AppID), nil) }),
				}}
			},
		},
		core.Show{
			// Until somebody wrote, the bot may be one that nobody can find yet.
			When: func() bool {
				c := item()
				if c.Kind != protocol.BotConnectorFeishu && c.Kind != protocol.BotConnectorLark || !c.Enabled || c.OpenURL == "" && c.Problem != protocol.BotConnectorProblemNoBot || len(c.Refused) > 0 {
					return false
				}
				return !slices.ContainsFunc(app.Bots.Chats.Get(), func(chat protocol.BotChat) bool { return strings.HasPrefix(chat.Address, c.ID+":") })
			},
			Then: func(cx *core.Scope) core.Node {
				return core.Text{TestID: "bot-connector-approval-" + item().ID, ContentFunc: func() string { return locales.BotsLarkApproval(cx) }, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Muted)}
			},
		},
		core.EachFunc(func() []protocol.BotConnectorCaller { return item().Refused }, func(c protocol.BotConnectorCaller) string { return c.ID }, func(a, b protocol.BotConnectorCaller) bool { return a == b },
			func(cx *core.Scope, caller func() protocol.BotConnectorCaller, _ func() int) core.Node {
				id := caller().ID
				return core.View{
					TestID: "bot-connector-refused-" + id,
					Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string {
								name := caller().Name
								if u := caller().Username; u != "" {
									name += " (@" + u + ")"
								}
								if _, chat, ok := protocol.CutPluginChat(caller().ID); ok && item().Kind == protocol.BotConnectorPlugin {
									name += " (" + cmp.Or(item().AccountLabel, item().AppID) + ", " + chat + ")"
								}
								return locales.BotsConnectorRefused(cx, name)
							},
							Style: core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted),
						},
						button("bot-connector-allow-"+id, func() string { return locales.BotsConnectorAllow(cx) }, func() {
							c, who := item(), caller()
							app.Bots.AddAccessRule(protocol.BotAccessRule{BotID: c.BotID, Source: c.Kind, Principal: who.ID, DisplayName: who.Name}, nil)
						}),
					},
				}
			}),
	}
}

// ConnectorChats are the chats of a connector, or the connector itself when a service only sends to it, each with the project and the instructions that the owner gives the bot there. field sizes the two in the form.
func ConnectorChats(cx *core.Scope, app *state.AppState, item func() protocol.BotConnector, field core.Style, button func(id string, text func() string, press func()) core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	chats := func() []protocol.BotChat {
		if c := item(); c.Kind.Inbound() {
			return []protocol.BotChat{{Address: c.ID, BotID: c.BotID, Kind: c.Kind, Name: cmp.Or(c.ChannelOrRepo, ConnectorName(c.Kind)), Group: true, ProjectID: c.ProjectID, Prompt: c.Prompt}}
		}
		if !app.Bots.HasChatSettings() || !item().Kind.ChatService() {
			return nil
		}
		return slices.DeleteFunc(slices.Clone(app.Bots.Chats.Get()), func(c protocol.BotChat) bool { return !strings.HasPrefix(c.Address, item().ID+":") })
	}
	return core.EachFunc(chats, func(c protocol.BotChat) string { return c.Address }, func(a, b protocol.BotChat) bool { return a == b },
		func(cx *core.Scope, chat func() protocol.BotChat, _ func() int) core.Node {
			id := chat().Address
			inbound := chat().Kind.Inbound()
			open, project, prompt := core.NewSignal(cx, false), core.NewSignal(cx, ""), core.NewSignal(cx, "")
			projectName := func(id string) string {
				list := app.Projects.Get()
				if i := slices.IndexFunc(list, func(p protocol.Project) bool { return p.ID == id }); i >= 0 {
					return list[i].Name
				}
				return ""
			}
			return core.View{
				TestID: "bot-chat-" + id,
				Style:  core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									p := projectName(chat().ProjectID)
									if inbound && p == "" {
										p = connectorProject(cx, chat(), projectName(item().DefaultProjectID))
									}
									if p != "" {
										return chat().Name + " · " + p
									}
									return chat().Name
								},
								MaxLines: 1,
								Style:    core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted),
							},
							button("bot-chat-edit-"+id, func() string {
								if open.Get() {
									return locales.ActionCancel(cx)
								}
								return locales.BotsChatEdit(cx)
							}, func() {
								if !open.GetUntracked() {
									c := chat()
									project.Set(c.ProjectID)
									prompt.Set(c.Prompt)
								}
								open.Set(!open.GetUntracked())
							}),
						},
					},
					core.Show{
						When: open.Get,
						Then: func(cx *core.Scope) core.Node {
							label := func() string {
								if inbound {
									return locales.BotsConnectorPrompt(cx)
								}
								return locales.BotsChatPrompt(cx)
							}
							return core.View{
								Style: core.Style{Gap: 8, Padding: core.Edges{Bottom: 6}},
								Children: []core.Node{
									motion.Select[string]{
										TestID: "bot-chat-project-" + id, LabelFunc: func() string { return locales.HomeProject(cx) }, PlaceholderFunc: func() string { return locales.HomeProject(cx) },
										Value: project.Get, OnChange: project.Set, OnClear: func() { project.Set("") }, Searchable: true, Style: field,
										OptionsFunc: func() []ui.Option[string] {
											var out []ui.Option[string]
											if chat().Kind == protocol.BotConnectorGitHub {
												out = append(out, ui.Option[string]{Value: "", Label: repositoryProject(cx, projectName(item().DefaultProjectID))})
											}
											if inbound {
												out = append(out, ui.Option[string]{Value: protocol.BotOwnFolder, Label: locales.BotsConnectorOwnFolder(cx)})
											}
											for _, p := range app.Projects.Get() {
												out = append(out, ui.Option[string]{Value: p.ID, Label: p.Name})
											}
											return out
										},
									},
									motion.Input{TestID: "bot-chat-prompt-" + id, Value: prompt.Get, OnChange: prompt.Set, Multiline: true, PlaceholderFunc: label, LabelFunc: label},
									core.View{
										Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
										Children: []core.Node{
											button("bot-chat-save-"+id, func() string { return locales.ActionSave(cx) }, func() {
												open.Set(false)
												app.Bots.SetChat(protocol.BotChatSetRequest{Address: id, ProjectID: project.GetUntracked(), Prompt: prompt.GetUntracked()}, func() { open.Set(true) })
											}),
										},
									},
								},
							}
						},
					},
				},
			}
		})
}

// repositoryProject is the choice that leaves the project to the repository of an event. byDefault is the name of the project that has the connector's repository, if there is one.
func repositoryProject(cx *core.Scope, byDefault string) string {
	if byDefault == "" {
		return locales.BotsConnectorByRepository(cx)
	}
	return locales.BotsConnectorByRepositoryNamed(cx, byDefault)
}

// connectorProject says where the events of a connector without a chosen project are taken up.
func connectorProject(cx *core.Scope, chat protocol.BotChat, byDefault string) string {
	switch {
	case chat.ProjectID == protocol.BotOwnFolder:
		return locales.BotsConnectorOwnFolder(cx)
	case chat.Kind == protocol.BotConnectorGitHub:
		return repositoryProject(cx, byDefault)
	}
	return locales.BotsConnectorNoProject(cx)
}

// hidesForwarding reports whether the messages that a service hands on do not say that somebody else wrote them first.
func hidesForwarding(kind protocol.BotConnectorKind) bool {
	return kind == protocol.BotConnectorFeishu || kind == protocol.BotConnectorLark || kind == protocol.BotConnectorDingTalk
}

func chatKindLabel(kind protocol.BotConnectorKind) string {
	i := slices.IndexFunc(chatKinds, func(o ui.Option[string]) bool { return o.Value == string(kind) })
	if i < 0 {
		return string(kind)
	}
	return chatKinds[i].Label
}

// PersonSwitches are what the owner allows a person who writes to the bot, besides asking.
func PersonSwitches(cx *core.Scope, app *state.AppState, rule func() protocol.BotAccessRule, disabled func() bool) core.Node {
	return core.View{Style: core.Style{Gap: 2}, Children: []core.Node{reachesAll(cx, app, rule, disabled), mayDecide(cx, app, rule, disabled)}}
}

func personSwitch(cx *core.Scope, label func() string, on *core.Ref, toggle motion.Switch) core.Node {
	toggle.Ref, toggle.LabelFunc = on, label
	return core.View{
		LabelFor: on,
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(4, 0)},
		Children: []core.Node{core.Text{ContentFunc: label, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Muted)}, toggle},
	}
}

// reachesAll is the switch that lets a person who is alone with the bot have it work in every project and read every conversation.
func reachesAll(cx *core.Scope, app *state.AppState, rule func() protocol.BotAccessRule, disabled func() bool) core.Node {
	checked, pressed, failed := PressedSwitch(cx, func() bool { return rule().Reach == protocol.BotReachAll })
	return core.Show{
		When: func() bool { return rule().AloneWithBot() },
		Then: func(cx *core.Scope) core.Node {
			return personSwitch(cx, func() string { return locales.BotsReachesAll(cx) }, &core.Ref{}, motion.Switch{TestID: "bot-access-rule-reach-" + rule().ID, Checked: checked, Disabled: disabled, OnChange: func(v bool) {
				r := rule()
				r.Reach = protocol.BotReachChat
				if v {
					r.Reach = protocol.BotReachAll
				}
				pressed(v)
				app.Bots.AddAccessRule(r, failed)
			}})
		},
	}
}

// mayDecide is the switch that lets a person answer in chats what the bot asks its owner. Rules that do not name a person by ID have none.
func mayDecide(cx *core.Scope, app *state.AppState, rule func() protocol.BotAccessRule, disabled func() bool) core.Node {
	checked, pressed, failed := PressedSwitch(cx, func() bool { return rule().MayDecide })
	return core.Show{
		When: func() bool { return rule().NamesPerson() },
		Then: func(cx *core.Scope) core.Node {
			label := func() string { return locales.BotsMayDecide(cx) }
			on := &core.Ref{}
			row := personSwitch(cx, label, on, motion.Switch{TestID: "bot-access-rule-decides-" + rule().ID, Checked: checked, Disabled: disabled, OnChange: func(v bool) {
				r := rule()
				r.MayDecide = v
				pressed(v)
				app.Bots.AddAccessRule(r, failed)
			}})
			return core.View{Style: core.Style{Gap: 2}, Children: []core.Node{row, core.Show{
				When: func() bool { return hidesForwarding(rule().Source) },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						TestID:      "bot-access-rule-forwarded-" + rule().ID,
						ContentFunc: func() string { return locales.BotsMayDecideForwarded(cx, chatKindLabel(rule().Source)) },
						Style:       core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(ui.ColorsOf(cx).Faint),
					}
				},
			}}}
		},
	}
}
