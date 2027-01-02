package providerauth

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	phoneInset        core.Points = 16
	phoneTarget       core.Points = 44
	phoneButtonHeight core.Points = 46
	phoneRadiusCard   core.Points = 16
	phoneRadiusButton core.Points = 12
	phoneRadiusBadge  core.Points = 14
	phoneRadiusPill   core.Points = 22
	phoneMaxWidth     core.Points = 640
)

var (
	typeNavTitle = core.Style{FontSize: 17, LineHeight: 22, FontWeight: ui.Semibold}
	typeHero     = core.Style{FontSize: 22, LineHeight: 28, FontWeight: ui.Bold}
	typeLabel    = core.Style{FontSize: 16, LineHeight: 22, FontWeight: ui.Medium}
	typeBody     = core.Style{FontSize: 15, LineHeight: 22}
	typeButton   = core.Style{FontSize: 16, LineHeight: 22, FontWeight: ui.Semibold}
	typeMeta     = core.Style{FontSize: 13, LineHeight: 18}
	typeSection  = core.Style{FontSize: 14, LineHeight: 20, FontWeight: ui.Semibold}
	fillStyle    = core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0), MinWidth: core.Pt(0)}
	growStyle    = core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinWidth: core.Pt(0)}
)

// ConnectProps configures the OAuth-first provider sign-in view with collapsed API-token fallback.
type ConnectProps struct {
	Provider      string
	Status        func() protocol.ProviderAuthStatus
	Busy          func() bool
	Pending       func() bool
	Error         func() string
	Offline       func() bool
	ShowHeader    bool
	OnBack        func()
	OnConnect     func(clientID string)
	OnCancel      func()
	OnSaveToken   func(token string)
	OnDisconnect  func()
	OnOpenConsole func()
	OnOpenLink    func(url string)
	TestID        string
}

// AccountsListProps configures the Connected Accounts list rendered in Settings > Integrations.
type AccountsListProps struct {
	Providers  func() []protocol.ProviderAuthStatus
	ShowHeader bool
	OnBack     func()
	OnSelect   func(provider string)
	// Row places the row of a provider. Nil leaves it as it is.
	Row    func(cx *core.Scope, provider string, row core.Node) core.Node
	TestID string
}

// ProviderSummary returns the plain-language one-line description for provider.
func ProviderSummary(cx *core.Scope, provider string) string {
	switch provider {
	case protocol.ProviderAuthCloudflare:
		return locales.ProviderAuthCloudflareSummary(cx)
	case protocol.ProviderAuthGitHub:
		return locales.ProviderAuthGitHubSummary(cx)
	case protocol.ProviderAuthGoogle:
		return locales.ProviderAuthGoogleSummary(cx)
	case protocol.ProviderAuthLinear:
		return locales.ProviderAuthLinearSummary(cx)
	default:
		return ""
	}
}

// ProviderDisplayName returns the human-readable name for provider.
func ProviderDisplayName(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case protocol.ProviderAuthCloudflare:
		return "Cloudflare"
	case protocol.ProviderAuthGitHub:
		return "GitHub"
	case protocol.ProviderAuthGoogle:
		return "Google"
	case protocol.ProviderAuthLinear:
		return "Linear"
	default:
		return provider
	}
}

// ProviderStatusSummary returns a concise plain-language value for a settings row.
func ProviderStatusSummary(cx *core.Scope, st protocol.ProviderAuthStatus) string {
	switch {
	case st.Connected && strings.TrimSpace(st.Account) != "":
		return st.Account
	case st.Connected:
		return locales.ProviderAuthConnected(cx)
	case st.Pending:
		return locales.ProviderAuthWaitingShort(cx)
	default:
		return locales.ProviderAuthNotConnected(cx)
	}
}

func providerIcon(provider string) func() *core.SVG {
	switch provider {
	case protocol.ProviderAuthCloudflare:
		return lucide.Cloud
	case protocol.ProviderAuthGitHub:
		return lucide.GitBranch
	case protocol.ProviderAuthGoogle:
		return lucide.Globe
	case protocol.ProviderAuthLinear:
		return lucide.Layers
	default:
		return lucide.Globe
	}
}

func providerTint(provider string, colors ui.Colors) core.Color {
	switch provider {
	case protocol.ProviderAuthCloudflare:
		return core.RGB(0xF38020) // Cloudflare orange
	case protocol.ProviderAuthGitHub:
		return colors.Text()
	case protocol.ProviderAuthGoogle:
		return core.RGB(0x4285F4) // Google blue
	case protocol.ProviderAuthLinear:
		return core.RGB(0x5E6AD2) // Linear indigo
	default:
		return colors.Accent()
	}
}

func rounded(r core.Points) core.Style {
	return core.Style{CornerRadius: r, BorderCurve: core.BorderCurveContinuous}
}

func glassPillStyle(cx *core.Scope, colors ui.Colors) core.Style {
	if cx.Env().IncreaseContrast() {
		return core.Style{
			Background:  colors.Surface(),
			BorderWidth: 1,
			BorderColor: colors.Border(),
		}.Merge(rounded(phoneRadiusPill))
	}
	return core.Style{
		Background:       colors.Surface().Faded(0.76),
		BorderWidth:      1,
		BorderColor:      colors.Text().Faded(0.14),
		BackdropFilters:  []core.Filter{core.Blur(18)},
		GlassEffect:      core.GlassRegular,
		GlassInteractive: true,
	}.Merge(rounded(phoneRadiusPill))
}

func iconNode(fn func() *core.SVG, size core.Points, color func() core.Color) core.Node {
	return core.Icon{
		SVG:   fn(),
		Style: core.Style{Width: core.Pt(size), Height: core.Pt(size), FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			return core.Style{Color: color()}
		},
	}
}

// headerRoom is what a header keeps free around it. In a window on an iPad the window's own buttons lie over its start.
func headerRoom(cx *core.Scope) core.Style {
	window := desktop.TitleBar(cx)
	return core.Style{Padding: core.Edges{Left: phoneInset + window.Left, Right: phoneInset + window.Right, Top: 6, Bottom: 6}}
}

func glassHeader(cx *core.Scope, title func() string, onBack func(), testID string) core.Node {
	colors := ui.ColorsOf(cx)
	var backBtn core.Node
	if onBack != nil {
		backBtn = base.Button{
			TestID:    testID + "-back",
			LabelFunc: func() string { return locales.ShellBack(cx) },
			OnPress:   func(core.PressEvent) { onBack() },
			Style: core.Style{
				Width:          core.Pt(phoneTarget),
				Height:         core.Pt(phoneTarget),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			StyleFunc: func() core.Style {
				return glassPillStyle(cx, colors)
			},
			Children: []core.Node{iconNode(lucide.ChevronLeft, 22, colors.Text)},
		}
	}
	return core.View{
		TestID: testID + "-header",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        10,
			MinHeight:  core.Pt(56),
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea},
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style { return headerRoom(cx) },
		Children: []core.Node{
			backBtn,
			core.View{
				Style: growStyle.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
				Children: []core.Node{
					core.Text{
						Role:        core.RoleHeader,
						ContentFunc: title,
						MaxLines:    1,
						Style:       typeNavTitle.Merge(core.Style{TextAlign: core.TextAlignCenter}),
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
				},
			},
			// Symmetric spacer keeps the navigation title optically centered beside the glass Back button.
			core.Show{
				When: func() bool { return onBack != nil },
				Then: func(*core.Scope) core.Node {
					return core.View{Style: core.Style{Width: core.Pt(phoneTarget), Height: core.Pt(1), FlexShrink: core.NoShrink}}
				},
			},
		},
	}
}

func primaryButton(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, busy, disabled func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	isBusy := func() bool { return busy != nil && busy() }
	isOff := func() bool { return (disabled != nil && disabled()) || isBusy() }
	return base.Button{
		TestID:    testID,
		LabelFunc: text,
		Busy:      busy,
		Disabled:  isOff,
		OnPress:   func(core.PressEvent) { onPress() },
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            8,
			MinHeight:      core.Pt(phoneButtonHeight),
			Width:          core.Pct(100),
			Padding:        core.Symmetric(8, 16),
		}.Merge(rounded(phoneRadiusButton)),
		StyleFunc: func() core.Style {
			s := core.Style{Background: colors.AccentFill()}
			if isOff() {
				s.Opacity = core.Alpha(0.45)
			}
			return s
		},
		Children: []core.Node{
			core.Show{
				When: isBusy,
				Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.OnAccent} },
				Else: func(*core.Scope) core.Node {
					var kids core.Group
					if icon != nil {
						kids = append(kids, iconNode(icon, 18, colors.OnAccent))
					}
					kids = append(kids, core.Text{
						ContentFunc: text,
						MaxLines:    2,
						Style:       typeButton.Merge(core.Style{TextAlign: core.TextAlignCenter}),
						StyleFunc:   func() core.Style { return core.Style{Color: colors.OnAccent()} },
					})
					return kids
				},
			},
		},
	}
}

func secondaryButton(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, danger bool, busy, disabled func() bool, onPress func()) core.Node {
	colors := ui.ColorsOf(cx)
	isBusy := func() bool { return busy != nil && busy() }
	isOff := func() bool { return (disabled != nil && disabled()) || isBusy() }
	tint := func() core.Color {
		if danger {
			return colors.Danger()
		}
		return colors.Text()
	}
	return base.Button{
		TestID:    testID,
		LabelFunc: text,
		Busy:      busy,
		Disabled:  isOff,
		OnPress:   func(core.PressEvent) { onPress() },
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Gap:            8,
			MinHeight:      core.Pt(phoneButtonHeight),
			Width:          core.Pct(100),
			Padding:        core.Symmetric(8, 16),
		}.Merge(rounded(phoneRadiusButton)),
		StyleFunc: func() core.Style {
			bg := colors.Text().Faded(0.08)
			if danger {
				bg = colors.Danger().Faded(0.11)
			}
			s := core.Style{Background: bg}
			if isOff() {
				s.Opacity = core.Alpha(0.50)
			}
			return s
		},
		Children: []core.Node{
			core.Show{
				When: isBusy,
				Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 18, LineWidth: 2, Tint: tint} },
				Else: func(*core.Scope) core.Node {
					var kids core.Group
					if icon != nil {
						kids = append(kids, iconNode(icon, 17, tint))
					}
					kids = append(kids, core.Text{
						ContentFunc: text,
						MaxLines:    2,
						Style:       typeButton.Merge(core.Style{TextAlign: core.TextAlignCenter}),
						StyleFunc:   func() core.Style { return core.Style{Color: tint()} },
					})
					return kids
				},
			},
		},
	}
}

func hairline(cx *core.Scope, leftInset core.Points) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style: core.Style{
			Height: core.Pt(1),
			Margin: core.Edges{Left: leftInset},
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Line().Faded(0.65)}
		},
	}
}

// ConnectView renders the OAuth browser login experience for a single provider,
// with raw API token paste tucked inside a collapsed Advanced disclosure card.
func ConnectView(cx *core.Scope, p ConnectProps) core.Node {
	colors := ui.ColorsOf(cx)
	id := strings.ToLower(strings.TrimSpace(p.Provider))
	if p.TestID == "" {
		p.TestID = "provider-auth-" + id
	}

	advancedOpen := core.NewSignal(cx, false)
	tokenDraft := core.NewSignal(cx, "")
	clientIDDraft := core.NewSignal(cx, "")

	status := func() protocol.ProviderAuthStatus {
		if p.Status != nil {
			st := p.Status()
			if st.Name == "" {
				st.Name = ProviderDisplayName(id)
			}
			if st.Provider == "" {
				st.Provider = id
			}
			return st
		}
		return protocol.ProviderAuthStatus{Provider: id, Name: ProviderDisplayName(id)}
	}
	name := func() string { return status().Name }
	cx.Effect(func() {
		if status().Connected {
			tokenDraft.Set("")
		}
	})
	isBusy := func() bool { return p.Busy != nil && p.Busy() }
	isPending := func() bool {
		if p.Pending != nil && p.Pending() {
			return true
		}
		return status().Pending
	}
	isOffline := func() bool { return p.Offline != nil && p.Offline() }
	errText := func() string {
		if p.Error != nil {
			if msg := strings.TrimSpace(p.Error()); msg != "" {
				return msg
			}
		}
		return strings.TrimSpace(status().Error)
	}
	device := func() *protocol.GitHubDeviceCode { return status().Device }
	// GitHub signs in with a code that the user enters there, so nothing comes back from the browser.
	byCode := id == protocol.ProviderAuthGitHub
	openURL := func(raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		if p.OnOpenLink != nil {
			p.OnOpenLink(raw)
			return
		}
		cx.OpenURL(raw, nil)
	}

	tint := func() core.Color { return providerTint(id, colors) }
	badge := core.View{
		Style: core.Style{
			Width:          core.Pt(56),
			Height:         core.Pt(56),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		}.Merge(rounded(phoneRadiusBadge)),
		StyleFunc: func() core.Style {
			return core.Style{Background: tint().Faded(0.14)}
		},
		Children: []core.Node{iconNode(providerIcon(id), 28, tint)},
	}

	securityNote := core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        8,
			Padding:    core.Edges{Top: 4},
		},
		Children: []core.Node{
			iconNode(lucide.ShieldCheck, 16, colors.Up),
			core.Text{
				ContentFunc: func() string { return locales.ProviderAuthStoredNote(cx) },
				Style:       typeMeta.Merge(growStyle),
				StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
			},
		},
	}

	errorCallout := core.Show{
		When: func() bool { return errText() != "" },
		Then: func(*core.Scope) core.Node {
			return core.View{
				Role:   core.RoleAlert,
				TestID: p.TestID + "-error",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Padding:    core.Symmetric(10, 12),
				}.Merge(rounded(10)),
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Danger().Faded(0.12)}
				},
				Children: []core.Node{
					iconNode(lucide.CircleAlert, 16, colors.Danger),
					core.Text{
						ContentFunc: errText,
						Style:       typeMeta.Merge(growStyle),
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Danger()} },
					},
				},
			}
		},
	}

	// Primary opaque card: OAuth browser login (disconnected) OR account summary (connected).
	heroCard := core.View{
		TestID: p.TestID + "-card",
		Style: core.Style{
			Gap:     14,
			Padding: core.All(20),
		}.Merge(rounded(phoneRadiusCard)),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface()}
		},
		Children: []core.Node{
			core.Show{
				// Signing in again shows its code in place of the account.
				When: func() bool { return status().Connected && device() == nil },
				Then: func(cx *core.Scope) core.Node {
					accountLabel := func() string {
						if acct := strings.TrimSpace(status().Account); acct != "" {
							return acct
						}
						return name()
					}
					methodLabel := func() string {
						if status().Method == protocol.ProviderAuthMethodToken {
							return locales.ProviderAuthSignedInToken(cx)
						}
						return locales.ProviderAuthSignedInBrowser(cx)
					}
					var actions []core.Node
					if p.OnOpenConsole != nil {
						actions = append(actions, primaryButton(cx, p.TestID+"-open-console", lucide.Cloud, func() string { return locales.ProviderAuthOpenConsole(cx) }, isBusy, nil, p.OnOpenConsole))
					}
					if p.OnConnect != nil {
						actions = append(actions, secondaryButton(cx, p.TestID+"-reconnect", lucide.RefreshCw, func() string { return locales.ProviderAuthReconnect(cx) }, false, isBusy, isOffline, func() {
							p.OnConnect(strings.TrimSpace(clientIDDraft.GetUntracked()))
						}))
					}
					if p.OnDisconnect != nil {
						actions = append(actions, secondaryButton(cx, p.TestID+"-disconnect", lucide.LogOut, func() string { return locales.ProviderAuthDisconnect(cx) }, true, isBusy, isOffline, p.OnDisconnect))
					}
					return core.View{
						TestID: p.TestID + "-connected",
						Style:  core.Style{Gap: 14},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 14},
								Children: []core.Node{
									badge,
									core.View{
										Style: growStyle.Merge(core.Style{Gap: 4}),
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        6,
													AlignSelf:  core.AlignStart,
													Padding:    core.Symmetric(3, 9),
												}.Merge(rounded(999)),
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Up().Faded(0.14)}
												},
												Children: []core.Node{
													iconNode(lucide.CircleCheck, 13, colors.Up),
													core.Text{
														ContentFunc: func() string { return locales.ProviderAuthConnected(cx) },
														Style:       core.Style{FontSize: 12.5, LineHeight: 16, FontWeight: ui.Semibold},
														StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
													},
												},
											},
											core.Text{
												TestID:      p.TestID + "-account",
												ContentFunc: accountLabel,
												Style:       core.Style{FontSize: 18, LineHeight: 24, FontWeight: ui.Semibold},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
											},
											core.Text{
												ContentFunc: methodLabel,
												Style:       typeMeta,
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
										},
									},
								},
							},
							errorCallout,
							core.View{Style: core.Style{Gap: 10}, Children: actions},
							securityNote,
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					canConnect := func() bool {
						if isOffline() || isBusy() {
							return false
						}
						if status().OAuthReady {
							return true
						}
						return strings.TrimSpace(clientIDDraft.Get()) != ""
					}
					return core.View{
						TestID: p.TestID + "-disconnected",
						Style:  core.Style{Gap: 14},
						Children: []core.Node{
							badge,
							core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.Text{
										Role:        core.RoleHeader,
										ContentFunc: func() string { return locales.ProviderAuthSignInTitle(cx, name()) },
										Style:       typeHero,
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									core.Text{
										ContentFunc: func() string {
											if byCode {
												return locales.ProviderAuthCodeBody(cx, name())
											}
											return locales.ProviderAuthSignInBody(cx, name())
										},
										Style:     typeBody,
										StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
									},
								},
							},
							core.Show{
								When: func() bool { return !status().OAuthReady && !isPending() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: p.TestID + "-client-id-wrap",
										Style:  core.Style{Gap: 6},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ProviderAuthClientIdLabel(cx) },
												Style:       core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Medium},
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
											ui.Input{
												TestID:          p.TestID + "-client-id",
												Value:           clientIDDraft.Get,
												OnChange:        clientIDDraft.Set,
												PlaceholderFunc: func() string { return locales.ProviderAuthClientIdLabel(cx) },
												NoAutoCorrect:   true,
												AutoCapitalize:  core.AutoCapitalizeNone,
												Style:           core.Style{MinHeight: core.Pt(44), FontFamily: ui.Mono, FontSize: 14}.Merge(rounded(10)),
											},
											core.Text{
												ContentFunc: func() string {
													if byCode {
														return locales.ShellGithubClientIdHint(cx)
													}
													return locales.ProviderAuthClientIdHint(cx, name())
												},
												Style:     typeMeta,
												StyleFunc: func() core.Style { return core.Style{Color: colors.Faint()} },
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return device() != nil },
								Then: func(cx *core.Scope) core.Node {
									return deviceCode(cx, p, device, isOffline, openURL)
								},
							},
							core.Show{
								When: func() bool { return isPending() && device() == nil },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: p.TestID + "-waiting",
										Style:  core.Style{Gap: 12},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        12,
													Padding:    core.All(14),
												}.Merge(rounded(12)),
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset()}
												},
												Children: []core.Node{
													ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Accent},
													core.View{
														Style: growStyle.Merge(core.Style{Gap: 2}),
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return locales.ProviderAuthWaitingTitle(cx) },
																Style:       core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Semibold},
																StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
															},
															core.Text{
																ContentFunc: func() string { return locales.ProviderAuthWaitingBody(cx) },
																Style:       typeMeta,
																StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
															},
														},
													},
												},
											},
											primaryButton(cx, p.TestID+"-open-again", lucide.ExternalLink, func() string { return locales.ProviderAuthOpenAgain(cx) }, isBusy, isOffline, func() {
												if p.OnConnect != nil {
													p.OnConnect(strings.TrimSpace(clientIDDraft.GetUntracked()))
												}
											}),
											secondaryButton(cx, p.TestID+"-cancel", nil, func() string { return locales.ActionCancel(cx) }, false, nil, nil, func() {
												if p.OnCancel != nil {
													p.OnCancel()
												}
											}),
										},
									}
								},
							},
							core.Show{
								When: func() bool { return !isPending() },
								Then: func(cx *core.Scope) core.Node {
									icon := lucide.ExternalLink
									if byCode {
										icon = lucide.LogIn
									}
									return primaryButton(cx, p.TestID+"-connect", icon, func() string { return locales.ProviderAuthConnectButton(cx, name()) }, isBusy, func() bool { return !canConnect() }, func() {
										if p.OnConnect != nil {
											p.OnConnect(strings.TrimSpace(clientIDDraft.GetUntracked()))
										}
									})
								},
							},
							core.Show{
								When: isOffline,
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return locales.ProviderAuthOfflineHint(cx) },
										Style:       typeMeta,
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Warn()} },
									}
								},
							},
							errorCallout,
							securityNote,
						},
					}
				},
			},
		},
	}

	// Advanced token paste fallback card: strictly COLLAPSED by default, only shown while disconnected.
	advancedCard := core.Show{
		When: func() bool { return !status().Connected && p.OnSaveToken != nil },
		Then: func(cx *core.Scope) core.Node {
			canSaveToken := func() bool {
				return !isOffline() && !isBusy() && strings.TrimSpace(tokenDraft.Get()) != ""
			}
			saveToken := func() {
				// A token that the service refuses stays in the field. It goes once the account is connected.
				if core.Untracked(cx, canSaveToken) {
					p.OnSaveToken(strings.TrimSpace(tokenDraft.GetUntracked()))
				}
			}
			return core.View{
				TestID: p.TestID + "-advanced-card",
				Style:  core.Style{Overflow: core.Hidden}.Merge(rounded(phoneRadiusCard)),
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface()}
				},
				Children: []core.Node{
					base.Button{
						TestID:    p.TestID + "-advanced-toggle",
						LabelFunc: func() string { return locales.ProviderAuthAdvancedTitle(cx) },
						OnPress:   func(core.PressEvent) { advancedOpen.Set(!advancedOpen.GetUntracked()) },
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        12,
							MinHeight:  core.Pt(56),
							Padding:    core.Symmetric(10, phoneInset),
						},
						Children: []core.Node{
							iconNode(lucide.KeyRound, 19, colors.Muted),
							core.View{
								Style: growStyle.Merge(core.Style{Gap: 2}),
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ProviderAuthAdvancedTitle(cx) },
										Style:       core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Medium},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									core.Text{
										ContentFunc: func() string { return locales.ProviderAuthAdvancedSubtitle(cx) },
										Style:       typeMeta,
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
									},
								},
							},
							core.Show{
								When: advancedOpen.Get,
								Then: func(*core.Scope) core.Node { return iconNode(lucide.ChevronDown, 17, colors.Faint) },
								Else: func(*core.Scope) core.Node { return iconNode(lucide.ChevronRight, 17, colors.Faint) },
							},
						},
					},
					core.Show{
						When: advancedOpen.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: p.TestID + "-advanced-body",
								Children: []core.Node{
									hairline(cx, phoneInset),
									core.View{
										Style: core.Style{Gap: 12, Padding: core.All(phoneInset)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ProviderAuthAdvancedBody(cx, name()) },
												Style:       typeMeta,
												StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
											},
											ui.Input{
												TestID:          p.TestID + "-token-input",
												Value:           tokenDraft.Get,
												OnChange:        tokenDraft.Set,
												OnSubmit:        func(string) { saveToken() },
												SubmitBehavior:  core.SubmitBehaviorSubmit,
												PlaceholderFunc: func() string { return locales.ProviderAuthTokenPlaceholder(cx) },
												Masked:          true,
												NoAutoCorrect:   true,
												AutoCapitalize:  core.AutoCapitalizeNone,
												Style:           core.Style{MinHeight: core.Pt(44), FontFamily: ui.Mono, FontSize: 14}.Merge(rounded(10)),
											},
											core.Show{
												When: func() bool { return strings.TrimSpace(status().TokenHelpURL) != "" },
												Then: func(cx *core.Scope) core.Node {
													return base.Button{
														TestID:    p.TestID + "-create-token",
														LabelFunc: func() string { return locales.ProviderAuthCreateTokenLink(cx) },
														OnPress:   func(core.PressEvent) { openURL(status().TokenHelpURL) },
														Style: core.Style{
															Direction:  core.Row,
															AlignItems: core.AlignCenter,
															Gap:        6,
															AlignSelf:  core.AlignStart,
															MinHeight:  core.Pt(32),
														},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return locales.ProviderAuthCreateTokenLink(cx) },
																Style:       core.Style{FontSize: 14, LineHeight: 19, FontWeight: ui.Medium},
																StyleFunc:   func() core.Style { return core.Style{Color: colors.Accent()} },
															},
															iconNode(lucide.ExternalLink, 13, colors.Accent),
														},
													}
												},
											},
											secondaryButton(cx, p.TestID+"-token-save", nil, func() string { return locales.ProviderAuthSaveToken(cx) }, false, isBusy, func() bool { return !canSaveToken() }, saveToken),
										},
									},
								},
							}
						},
					},
				},
			}
		},
	}

	body := core.Scroll{
		TestID: p.TestID + "-scroll",
		Style:  fillStyle,
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:      core.Pct(100),
					MaxWidth:   core.Pt(phoneMaxWidth),
					AlignSelf:  core.AlignCenter,
					Gap:        14,
					Padding:    core.Edges{Top: 12, Left: phoneInset, Right: phoneInset, Bottom: 28},
					PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea},
				},
				Children: []core.Node{
					heroCard,
					advancedCard,
				},
			},
		},
	}

	var children []core.Node
	if p.ShowHeader {
		children = append(children, glassHeader(cx, name, p.OnBack, p.TestID))
	}
	children = append(children, body)

	return core.View{
		TestID: p.TestID,
		Style:  fillStyle,
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background()}
		},
		Children: children,
	}
}

// deviceCode shows the code of a sign-in that waits, and takes it to the page that asks for it.
func deviceCode(cx *core.Scope, p ConnectProps, device func() *protocol.GitHubDeviceCode, isOffline func() bool, openURL func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: p.TestID + "-device",
		Style:  core.Style{Gap: 12},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 10, Padding: core.All(16)}.Merge(rounded(12)),
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset()}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ShellGithubCode(cx) },
						Style:       typeMeta,
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
					core.Text{
						TestID: p.TestID + "-device-code",
						ContentFunc: func() string {
							if d := device(); d != nil {
								return d.UserCode
							}
							return ""
						},
						Selectable: core.SelectableOn,
						Style:      core.Style{FontSize: 28, LineHeight: 36, FontFamily: ui.Mono, FontWeight: ui.Semibold},
						StyleFunc:  func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Spinner{Size: 14, LineWidth: 2, Tint: colors.Accent},
							core.Text{
								ContentFunc: func() string { return locales.ShellGithubWaiting(cx) },
								Style:       typeMeta,
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
				},
			},
			primaryButton(cx, p.TestID+"-device-open", lucide.ExternalLink, func() string { return locales.ShellGithubCopyOpen(cx) }, nil, isOffline, func() {
				d := core.Untracked(cx, device)
				if d == nil {
					return
				}
				cx.SetClipboard(d.UserCode)
				openURL(d.VerificationURL)
			}),
			secondaryButton(cx, p.TestID+"-cancel", nil, func() string { return locales.ShellGithubCancel(cx) }, false, nil, nil, func() {
				if p.OnCancel != nil {
					p.OnCancel()
				}
			}),
		},
	}
}

// AccountsListView renders the plain-language Connected Accounts list for phone Settings / Integrations.
func AccountsListView(cx *core.Scope, p AccountsListProps) core.Node {
	colors := ui.ColorsOf(cx)
	if p.TestID == "" {
		p.TestID = "provider-auth-list"
	}

	rows := func() []protocol.ProviderAuthStatus {
		if p.Providers != nil {
			if list := p.Providers(); len(list) > 0 {
				return list
			}
		}
		return []protocol.ProviderAuthStatus{
			{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare", OAuthReady: true},
			{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", OAuthReady: true},
			{Provider: protocol.ProviderAuthGoogle, Name: "Google", OAuthReady: true},
			{Provider: protocol.ProviderAuthLinear, Name: "Linear", OAuthReady: true},
		}
	}

	card := core.View{
		TestID: p.TestID + "-card",
		Style:  core.Style{Overflow: core.Hidden}.Merge(rounded(phoneRadiusCard)),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface()}
		},
		Children: []core.Node{
			core.Each(rows, func(st protocol.ProviderAuthStatus) string { return st.Provider }, func(cx *core.Scope, item func() protocol.ProviderAuthStatus, idx func() int) core.Node {
				first := core.Untracked(cx, item)
				id := first.Provider
				tint := func() core.Color { return providerTint(id, colors) }
				place := p.Row
				if place == nil {
					place = func(_ *core.Scope, _ string, row core.Node) core.Node { return row }
				}
				return core.Group{
					core.Show{
						When: func() bool { return idx() > 0 },
						Then: func(cx *core.Scope) core.Node { return hairline(cx, 62) },
					},
					place(cx, id, base.Button{
						TestID: "provider-row-" + id,
						LabelFunc: func() string {
							st := item()
							return st.Name + ", " + ProviderStatusSummary(cx, st)
						},
						OnPress: func(core.PressEvent) {
							if p.OnSelect != nil {
								p.OnSelect(id)
							}
						},
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        12,
							MinHeight:  core.Pt(66),
							Padding:    core.Symmetric(12, phoneInset),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(34),
									Height:         core.Pt(34),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								}.Merge(rounded(9)),
								StyleFunc: func() core.Style {
									return core.Style{Background: tint().Faded(0.14)}
								},
								Children: []core.Node{iconNode(providerIcon(id), 18, tint)},
							},
							core.View{
								Style: growStyle.Merge(core.Style{Gap: 2}),
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().Name },
										Style:       typeLabel,
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									core.Text{
										ContentFunc: func() string { return ProviderSummary(cx, id) },
										MaxLines:    1,
										Style:       typeMeta,
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink, MaxWidth: core.Pct(42)},
								Children: []core.Node{
									core.Show{
										When: func() bool { return item().Connected },
										Then: func(*core.Scope) core.Node {
											return core.View{
												Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4, FlexShrink: core.NoShrink},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Up()}
												},
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return ProviderStatusSummary(cx, item()) },
										MaxLines:    1,
										Style:       typeMeta.Merge(core.Style{TextAlign: core.TextAlignRight}),
										StyleFunc: func() core.Style {
											if item().Connected {
												return core.Style{Color: colors.Muted()}
											}
											return core.Style{Color: colors.Faint()}
										},
									},
									iconNode(lucide.ChevronRight, 16, colors.Faint),
								},
							},
						},
					}),
				}
			}),
		},
	}

	inset := core.Points(0)
	if motion.Look.Use(cx) != nil {
		// The other sections of a settings page on the phone have their titles there.
		inset = phoneInset
	}
	var sectionChildren []core.Node
	if !p.ShowHeader {
		sectionChildren = append(sectionChildren, core.Text{
			Role:        core.RoleHeader,
			ContentFunc: func() string { return locales.ProviderAuthSectionTitle(cx) },
			Style:       typeSection.Merge(core.Style{Margin: core.Symmetric(0, inset)}),
			StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
		})
	}
	sectionChildren = append(sectionChildren,
		card,
		core.Text{
			ContentFunc: func() string { return locales.ProviderAuthSectionFooter(cx) },
			Style:       typeMeta.Merge(core.Style{Margin: core.Symmetric(0, inset)}),
			StyleFunc:   func() core.Style { return core.Style{Color: colors.Faint()} },
		},
	)

	style := core.Style{Width: core.Pct(100), Gap: 10}
	if p.ShowHeader {
		style.MaxWidth, style.AlignSelf = core.Pt(phoneMaxWidth), core.AlignCenter
	}
	section := core.View{Style: style, Children: sectionChildren}

	// Below the title of a settings page it is as wide as the sections beside it.
	if !p.ShowHeader {
		return core.View{
			TestID:   p.TestID,
			Style:    core.Style{Width: core.Pct(100)},
			Children: []core.Node{section},
		}
	}

	return core.View{
		TestID: p.TestID,
		Style:  fillStyle,
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background()}
		},
		Children: []core.Node{
			glassHeader(cx, func() string { return locales.ProviderAuthSectionTitle(cx) }, p.OnBack, p.TestID),
			core.Scroll{
				Style: fillStyle,
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Padding:    core.Edges{Top: 10, Left: phoneInset, Right: phoneInset, Bottom: 28},
							PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea},
						},
						Children: []core.Node{section},
					},
				},
			},
		},
	}
}
