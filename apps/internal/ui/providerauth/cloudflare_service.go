package providerauth

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CloudflareServiceProps configures Kaji's native Cloudflare connected-service page.
// All upstream data is loaded on the connected daemon using its sealed credential.
type CloudflareServiceProps struct {
	Status          func() protocol.ProviderAuthStatus
	Overview        func() *protocol.CloudflareOverview
	Loading         func() bool
	Busy            func() bool
	Error           func() string
	Offline         func() bool
	ShowHeader      bool
	OnBack          func()
	OnRefresh       func()
	OnSelectAccount func(accountID string)
	OnAskAgent      func(prompt string)
	OnReconnect     func()
	OnDisconnect    func()
	TestID          string
}

// CloudflareServiceView renders Kaji's native Liquid Glass Connected Service page for Cloudflare:
// connected account status, agent actions, and live Domains & DNS (Zones), Workers, R2 Storage, and D1 Databases.
func CloudflareServiceView(cx *core.Scope, p CloudflareServiceProps) core.Node {
	if p.TestID == "" {
		p.TestID = "cloudflare-service"
	}
	colors := ui.ColorsOf(cx)
	getStatus := func() protocol.ProviderAuthStatus {
		if p.Status == nil {
			return protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare", Connected: true}
		}
		return p.Status()
	}
	getOverview := func() *protocol.CloudflareOverview {
		if p.Overview == nil {
			return nil
		}
		return p.Overview()
	}
	isLoading := func() bool { return p.Loading != nil && p.Loading() }
	isBusy := func() bool { return p.Busy != nil && p.Busy() }
	isOffline := func() bool { return p.Offline != nil && p.Offline() }
	getError := func() string {
		if p.Error == nil {
			return ""
		}
		return strings.TrimSpace(p.Error())
	}

	var header core.Node
	if p.ShowHeader {
		header = cloudflareGlassHeader(cx, p.OnBack, p.OnRefresh, isLoading, p.TestID)
	}

	content := core.View{
		Style: core.Style{
			Width:      core.Pct(100),
			MaxWidth:   core.Pt(phoneMaxWidth),
			AlignSelf:  core.AlignCenter,
			Gap:        14,
			Padding:    core.Edges{Left: phoneInset, Right: phoneInset, Top: 8, Bottom: 28},
			PaddingEnv: core.EnvEdges{Bottom: core.EnvSafeArea},
		},
		Children: []core.Node{
			// 1. Account status & connection controls
			cloudflareAccountCard(cx, p, getStatus, getOverview, isBusy, isOffline),

			// Optional error banner
			core.Show{
				When: func() bool { return getError() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: p.TestID + "-error",
						Role:   core.RoleAlert,
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignStart,
							Gap:        10,
							Padding:    core.All(14),
						}.Merge(rounded(phoneRadiusButton)),
						StyleFunc: func() core.Style {
							return core.Style{
								Background:  colors.Danger().Faded(0.11),
								BorderWidth: 1,
								BorderColor: colors.Danger().Faded(0.28),
							}
						},
						Children: []core.Node{
							iconNode(lucide.CircleAlert, 18, colors.Danger),
							core.Text{
								ContentFunc: getError,
								Style:       typeBody.Merge(growStyle),
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Danger()} },
							},
						},
					}
				},
			},

			// Initial loading card before first overview arrives
			core.Show{
				When: func() bool { return isLoading() && getOverview() == nil },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: p.TestID + "-loading",
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            10,
							Padding:        core.All(22),
						}.Merge(rounded(phoneRadiusCard)),
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface()}
						},
						Children: []core.Node{
							ui.Spinner{Size: 18, LineWidth: 2, Tint: colors.Accent},
							core.Text{
								ContentFunc: func() string { return locales.CloudflareServiceLoading(cx) },
								Style:       typeBody,
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					}
				},
			},

			// 2. What agents can do (one-tap Kaji agent actions backed by daemon MCP tools)
			cloudflareAgentActionsCard(cx, p, getOverview),

			// 3. Live resource status cards: Domains & DNS, Workers, R2 Storage, D1 Databases
			core.Dynamic(func(cx *core.Scope) core.Node {
				ov := getOverview()
				if ov == nil {
					return core.Group{}
				}
				return core.Group{
					cloudflareZonesCard(cx, p, ov),
					cloudflareWorkersCard(cx, p, ov),
					cloudflareR2Card(cx, p, ov),
					cloudflareD1Card(cx, p, ov),
				}
			}),
		},
	}

	return core.View{
		TestID: p.TestID,
		Style:  fillStyle,
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Background()}
		},
		Children: []core.Node{
			header,
			core.Scroll{
				TestID: p.TestID + "-scroll",
				Style:  fillStyle,
				Children: []core.Node{
					content,
				},
			},
		},
	}
}

func cloudflareGlassHeader(cx *core.Scope, onBack, onRefresh func(), loading func() bool, testID string) core.Node {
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

	var rightSlot core.Node
	if onRefresh != nil {
		rightSlot = base.Button{
			TestID:    testID + "-refresh",
			LabelFunc: func() string { return locales.CloudflareServiceRefresh(cx) },
			Disabled:  loading,
			OnPress:   func(core.PressEvent) { onRefresh() },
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
			Children: []core.Node{
				core.Show{
					When: loading,
					Then: func(*core.Scope) core.Node { return ui.Spinner{Size: 17, LineWidth: 2, Tint: colors.Text} },
					Else: func(*core.Scope) core.Node { return iconNode(lucide.RefreshCw, 18, colors.Text) },
				},
			},
		}
	} else if onBack != nil {
		rightSlot = core.View{Style: core.Style{Width: core.Pt(phoneTarget), Height: core.Pt(1), FlexShrink: core.NoShrink}}
	}

	return core.View{
		TestID: testID + "-header",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        10,
			MinHeight:  core.Pt(56),
			Padding:    core.Edges{Left: phoneInset, Right: phoneInset, Top: 6, Bottom: 6},
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea},
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{
			backBtn,
			core.View{
				Style: growStyle.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}),
				Children: []core.Node{
					core.Text{
						Role:      core.RoleHeader,
						Content:   "Cloudflare",
						MaxLines:  1,
						Style:     typeNavTitle.Merge(core.Style{TextAlign: core.TextAlignCenter}),
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
				},
			},
			rightSlot,
		},
	}
}

func cloudflareAccountCard(
	cx *core.Scope,
	p CloudflareServiceProps,
	getStatus func() protocol.ProviderAuthStatus,
	getOverview func() *protocol.CloudflareOverview,
	isBusy, isOffline func() bool,
) core.Node {
	colors := ui.ColorsOf(cx)
	tint := providerTint(protocol.ProviderAuthCloudflare, colors)

	accountTitle := func() string {
		if ov := getOverview(); ov != nil {
			if strings.TrimSpace(ov.SelectedAccountName) != "" {
				return ov.SelectedAccountName
			}
			if strings.TrimSpace(ov.AccountLabel) != "" {
				return ov.AccountLabel
			}
		}
		if acct := strings.TrimSpace(getStatus().Account); acct != "" {
			return acct
		}
		return "Cloudflare"
	}

	accountSubtitle := func() string {
		var parts []string
		title := accountTitle()
		if ov := getOverview(); ov != nil && strings.TrimSpace(ov.AccountLabel) != "" && ov.AccountLabel != title {
			parts = append(parts, ov.AccountLabel)
		} else if acct := strings.TrimSpace(getStatus().Account); acct != "" && acct != title {
			parts = append(parts, acct)
		}
		method := getStatus().Method
		if ov := getOverview(); ov != nil && ov.Method != "" {
			method = ov.Method
		}
		switch method {
		case protocol.ProviderAuthMethodOAuth:
			parts = append(parts, locales.ProviderAuthSignedInBrowser(cx))
		case protocol.ProviderAuthMethodToken:
			parts = append(parts, locales.ProviderAuthSignedInToken(cx))
		}
		return strings.Join(parts, " · ")
	}

	return core.View{
		TestID: p.TestID + "-account-card",
		Style: core.Style{
			Padding: core.All(18),
			Gap:     14,
		}.Merge(rounded(phoneRadiusCard)),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface()}
		},
		Children: []core.Node{
			// Identity header row
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:          core.Pt(46),
							Height:         core.Pt(46),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							FlexShrink:     core.NoShrink,
						}.Merge(rounded(13)),
						StyleFunc: func() core.Style {
							return core.Style{Background: tint.Faded(0.14)}
						},
						Children: []core.Node{
							iconNode(lucide.Cloud, 24, func() core.Color { return tint }),
						},
					},
					core.View{
						Style: growStyle.Merge(core.Style{Gap: 2}),
						Children: []core.Node{
							core.Text{
								TestID:      p.TestID + "-account-name",
								ContentFunc: accountTitle,
								MaxLines:    1,
								Style:       core.Style{FontSize: 17, LineHeight: 22, FontWeight: ui.Bold},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
							core.Show{
								When: func() bool { return accountSubtitle() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: accountSubtitle,
										MaxLines:    2,
										Style:       typeMeta,
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
									}
								},
							},
						},
					},
					// Connected pill
					core.View{
						TestID: p.TestID + "-status-pill",
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        6,
							Padding:    core.Symmetric(5, 10),
							FlexShrink: core.NoShrink,
						}.Merge(rounded(phoneRadiusPill)),
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Up().Faded(0.14)}
						},
						Children: []core.Node{
							core.View{
								Style:     core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4},
								StyleFunc: func() core.Style { return core.Style{Background: colors.Up()} },
							},
							core.Text{
								ContentFunc: func() string { return locales.ProviderAuthConnected(cx) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Semibold},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Up()} },
							},
						},
					},
				},
			},

			// Multi-account switcher when the connected user has > 1 Cloudflare account
			core.Dynamic(func(cx *core.Scope) core.Node {
				ov := getOverview()
				if ov == nil || len(ov.Accounts) <= 1 || p.OnSelectAccount == nil {
					return core.Group{}
				}
				var pills []core.Node
				for _, acct := range ov.Accounts {
					a := acct
					selected := a.ID == ov.SelectedAccountID
					pills = append(pills, base.Button{
						TestID:  p.TestID + "-account-" + a.ID,
						Label:   a.Name,
						OnPress: func(core.PressEvent) { p.OnSelectAccount(a.ID) },
						Style: core.Style{
							MinHeight:      core.Pt(34),
							Padding:        core.Symmetric(6, 12),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}.Merge(rounded(phoneRadiusPill)),
						StyleFunc: func() core.Style {
							if selected {
								return core.Style{
									Background:  colors.Accent().Faded(0.14),
									BorderWidth: 1,
									BorderColor: colors.Accent().Faded(0.45),
								}
							}
							return core.Style{
								Background:  colors.Text().Faded(0.06),
								BorderWidth: 1,
								BorderColor: colors.Border().Faded(0.4),
							}
						},
						Children: []core.Node{
							core.Text{
								Content:  a.Name,
								MaxLines: 1,
								Style:    core.Style{FontSize: 13, LineHeight: 18, FontWeight: ui.Medium},
								StyleFunc: func() core.Style {
									if selected {
										return core.Style{Color: colors.Accent()}
									}
									return core.Style{Color: colors.Text()}
								},
							},
						},
					})
				}
				return core.View{
					TestID:   p.TestID + "-account-switcher",
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 8},
					Children: pills,
				}
			}),

			// Security & agent reassurance
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        10,
					Padding:    core.Symmetric(10, 12),
				}.Merge(rounded(phoneRadiusButton)),
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Text().Faded(0.04)}
				},
				Children: []core.Node{
					iconNode(lucide.ShieldCheck, 16, colors.Up),
					core.Text{
						ContentFunc: func() string { return locales.CloudflareServiceConnectedBody(cx) },
						Style:       typeMeta.Merge(growStyle),
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
				},
			},

			// Compact Reconnect / Disconnect row
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 10},
				Children: []core.Node{
					core.Show{
						When: func() bool { return p.OnReconnect != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: growStyle,
								Children: []core.Node{
									compactActionButton(cx, p.TestID+"-reconnect", lucide.RefreshCw, func() string { return locales.CloudflareServiceReconnect(cx) }, false, isBusy, isOffline, p.OnReconnect),
								},
							}
						},
					},
					core.Show{
						When: func() bool { return p.OnDisconnect != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: growStyle,
								Children: []core.Node{
									compactActionButton(cx, "cloudflare-sign-out", lucide.LogOut, func() string { return locales.ProviderAuthDisconnect(cx) }, true, isBusy, isOffline, p.OnDisconnect),
								},
							}
						},
					},
				},
			},
		},
	}
}

func compactActionButton(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, danger bool, busy, disabled func() bool, onPress func()) core.Node {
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
			Gap:            6,
			MinHeight:      core.Pt(phoneTarget),
			Width:          core.Pct(100),
			Padding:        core.Symmetric(8, 12),
		}.Merge(rounded(phoneRadiusButton)),
		StyleFunc: func() core.Style {
			bg := colors.Text().Faded(0.07)
			if danger {
				bg = colors.Danger().Faded(0.11)
			}
			s := core.Style{Background: bg}
			if isOff() {
				s.Opacity = core.Alpha(0.5)
			}
			return s
		},
		Children: []core.Node{
			iconNode(icon, 16, tint),
			core.Text{
				ContentFunc: text,
				MaxLines:    1,
				Style:       core.Style{FontSize: 14, LineHeight: 19, FontWeight: ui.Semibold},
				StyleFunc:   func() core.Style { return core.Style{Color: tint()} },
			},
		},
	}
}

func cloudflareAgentActionsCard(cx *core.Scope, p CloudflareServiceProps, getOverview func() *protocol.CloudflareOverview) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: p.TestID + "-actions",
		Style: core.Style{
			Padding: core.All(16),
			Gap:     12,
		}.Merge(rounded(phoneRadiusCard)),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 3},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							iconNode(lucide.Sparkles, 17, colors.Accent),
							core.Text{
								ContentFunc: func() string { return locales.CloudflareServiceAgentsSection(cx) },
								MaxLines:    1,
								Style:       core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Semibold},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
							},
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.CloudflareServiceAgentsSubtitle(cx) },
						Style:       typeMeta,
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				actions := fallbackCloudflareActions()
				if ov := getOverview(); ov != nil && len(ov.AgentActions) > 0 {
					actions = ov.AgentActions
				}
				var rows []core.Node
				for i, act := range actions {
					a := act
					if i > 0 {
						rows = append(rows, hairlineDivider(colors))
					}
					rows = append(rows, cloudflareActionRow(cx, p.TestID+"-action-"+a.ID, a, p.OnAskAgent))
				}
				return core.View{Style: core.Style{Gap: 0}, Children: rows}
			}),
		},
	}
}

func fallbackCloudflareActions() []protocol.CloudflareAgentAction {
	return []protocol.CloudflareAgentAction{
		{
			ID:     "status",
			Tool:   "cloudflare_status",
			Prompt: "Check my Cloudflare account status and summarize my domains, Workers, R2 buckets, and D1 databases.",
		},
		{
			ID:     "dns",
			Tool:   "cloudflare_dns_records",
			Prompt: "Inspect the DNS records for my Cloudflare domains and flag any issues.",
		},
		{
			ID:     "purge",
			Tool:   "cloudflare_purge_cache",
			Prompt: "Purge the Cloudflare cache for my site and confirm once it completes.",
		},
		{
			ID:     "d1",
			Tool:   "cloudflare_d1_query",
			Prompt: "Check my Cloudflare D1 databases and Workers, and summarize their current state.",
		},
	}
}

// cloudflareActionWords are the title and the description of an action in the language of the app. The host words its actions in English, so an action that this app does not know is shown as the host words it.
func cloudflareActionWords(cx *core.Scope, act protocol.CloudflareAgentAction) (title, description string) {
	switch act.ID {
	case "status":
		return locales.CloudflareActionStatus(cx), locales.CloudflareActionStatusHint(cx)
	case "dns":
		return locales.CloudflareActionDns(cx), locales.CloudflareActionDnsHint(cx)
	case "purge":
		return locales.CloudflareActionPurge(cx), locales.CloudflareActionPurgeHint(cx)
	case "d1":
		return locales.CloudflareActionD1(cx), locales.CloudflareActionD1Hint(cx)
	}
	return act.Title, act.Description
}

func actionIconFor(id string) func() *core.SVG {
	switch id {
	case "dns":
		return lucide.Globe
	case "purge":
		return lucide.RefreshCw
	case "d1":
		return lucide.Server
	default:
		return lucide.Cloud
	}
}

func cloudflareActionRow(cx *core.Scope, testID string, act protocol.CloudflareAgentAction, onAsk func(string)) core.Node {
	colors := ui.ColorsOf(cx)
	title := func() string { t, _ := cloudflareActionWords(cx, act); return t }
	return base.Button{
		TestID:    testID,
		LabelFunc: title,
		Disabled:  func() bool { return onAsk == nil },
		OnPress: func(core.PressEvent) {
			if onAsk != nil {
				onAsk(act.Prompt)
			}
		},
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        12,
			MinHeight:  core.Pt(56),
			Padding:    core.Symmetric(10, 2),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:          core.Pt(34),
					Height:         core.Pt(34),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.NoShrink,
				}.Merge(rounded(10)),
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Accent().Faded(0.12)}
				},
				Children: []core.Node{iconNode(actionIconFor(act.ID), 17, colors.Accent)},
			},
			core.View{
				Style: growStyle.Merge(core.Style{Gap: 2}),
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						Style:       core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Semibold},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.Text{
						ContentFunc: func() string { _, d := cloudflareActionWords(cx, act); return d },
						MaxLines:    2,
						Style:       typeMeta,
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
					},
				},
			},
			iconNode(lucide.ChevronRight, 16, colors.Faint),
		},
	}
}

func cloudflareResourceCard(
	cx *core.Scope,
	testID string,
	icon func() *core.SVG,
	title string,
	count int,
	sectionErr string,
	emptyText string,
	rows []core.Node,
) core.Node {
	colors := ui.ColorsOf(cx)
	var body core.Node
	switch {
	case strings.TrimSpace(sectionErr) != "":
		body = core.View{
			TestID: testID + "-notice",
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignStart,
				Gap:        8,
				Padding:    core.Symmetric(10, 12),
			}.Merge(rounded(phoneRadiusButton)),
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Warn().Faded(0.10)}
			},
			Children: []core.Node{
				iconNode(lucide.CircleAlert, 15, colors.Warn),
				core.Text{
					Content:   sectionErr,
					Style:     typeMeta.Merge(growStyle),
					StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
				},
			},
		}
	case len(rows) == 0:
		body = core.Text{
			TestID:    testID + "-empty",
			Content:   emptyText,
			Style:     typeMeta.Merge(core.Style{Padding: core.Symmetric(4, 2)}),
			StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
		}
	default:
		body = core.View{Style: core.Style{Gap: 0}, Children: rows}
	}

	return core.View{
		TestID: testID,
		Style: core.Style{
			Padding: core.All(16),
			Gap:     10,
		}.Merge(rounded(phoneRadiusCard)),
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					iconNode(icon, 17, colors.Muted),
					core.Text{
						Content:   title,
						MaxLines:  1,
						Style:     core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Semibold}.Merge(growStyle),
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.View{
						Style: core.Style{
							MinWidth:       core.Pt(24),
							Padding:        core.Symmetric(2, 8),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}.Merge(rounded(phoneRadiusPill)),
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Text().Faded(0.07)}
						},
						Children: []core.Node{
							core.Text{
								Content:   strconv.Itoa(count),
								MaxLines:  1,
								Style:     core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Semibold},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
				},
			},
			body,
		},
	}
}

func cloudflareZonesCard(cx *core.Scope, p CloudflareServiceProps, ov *protocol.CloudflareOverview) core.Node {
	colors := ui.ColorsOf(cx)
	var rows []core.Node
	for i, z := range ov.Zones {
		zone := z
		if i > 0 {
			rows = append(rows, hairlineDivider(colors))
		}
		badgeText, badgeColor := zoneBadge(cx, zone, colors)
		rows = append(rows, resourceItemRow(
			cx,
			p.TestID+"-zone-"+zone.ID,
			zone.Name,
			zone.Plan,
			badgeText,
			badgeColor,
			func() {
				if p.OnAskAgent != nil {
					p.OnAskAgent("Inspect the DNS records and status for " + zone.Name + " on Cloudflare.")
				}
			},
		))
	}
	return cloudflareResourceCard(
		cx,
		p.TestID+"-zones",
		lucide.Globe,
		locales.CloudflareServiceZonesSection(cx),
		len(ov.Zones),
		ov.SectionErrors["zones"],
		locales.CloudflareServiceZonesEmpty(cx),
		rows,
	)
}

func cloudflareWorkersCard(cx *core.Scope, p CloudflareServiceProps, ov *protocol.CloudflareOverview) core.Node {
	colors := ui.ColorsOf(cx)
	var rows []core.Node
	for i, w := range ov.Workers {
		worker := w
		if i > 0 {
			rows = append(rows, hairlineDivider(colors))
		}
		meta := formatShortDate(worker.ModifiedOn)
		if meta == "" && worker.UsageModel != "" {
			meta = worker.UsageModel
		}
		rows = append(rows, resourceItemRow(
			cx,
			p.TestID+"-worker-"+worker.Name,
			worker.Name,
			meta,
			"",
			nil,
			func() {
				if p.OnAskAgent != nil {
					p.OnAskAgent("Check the " + worker.Name + " Cloudflare Worker and summarize its status.")
				}
			},
		))
	}
	return cloudflareResourceCard(
		cx,
		p.TestID+"-workers",
		lucide.Layers,
		locales.CloudflareServiceWorkersSection(cx),
		len(ov.Workers),
		ov.SectionErrors["workers"],
		locales.CloudflareServiceWorkersEmpty(cx),
		rows,
	)
}

func cloudflareR2Card(cx *core.Scope, p CloudflareServiceProps, ov *protocol.CloudflareOverview) core.Node {
	colors := ui.ColorsOf(cx)
	var rows []core.Node
	for i, b := range ov.R2Buckets {
		bucket := b
		if i > 0 {
			rows = append(rows, hairlineDivider(colors))
		}
		meta := formatShortDate(bucket.CreationDate)
		rows = append(rows, resourceItemRow(
			cx,
			p.TestID+"-r2-"+bucket.Name,
			bucket.Name,
			meta,
			strings.ToUpper(strings.TrimSpace(bucket.Location)),
			colors.Muted,
			func() {
				if p.OnAskAgent != nil {
					p.OnAskAgent("Inspect my Cloudflare R2 bucket " + bucket.Name + " and summarize its setup.")
				}
			},
		))
	}
	return cloudflareResourceCard(
		cx,
		p.TestID+"-r2",
		lucide.Box,
		locales.CloudflareServiceR2Section(cx),
		len(ov.R2Buckets),
		ov.SectionErrors["r2"],
		locales.CloudflareServiceR2Empty(cx),
		rows,
	)
}

func cloudflareD1Card(cx *core.Scope, p CloudflareServiceProps, ov *protocol.CloudflareOverview) core.Node {
	colors := ui.ColorsOf(cx)
	var rows []core.Node
	for i, d := range ov.D1Databases {
		db := d
		if i > 0 {
			rows = append(rows, hairlineDivider(colors))
		}
		var metaParts []string
		if db.NumTables > 0 {
			metaParts = append(metaParts, locales.CloudflareServiceTablesCount(cx, db.NumTables))
		}
		if db.FileSizeBytes > 0 {
			metaParts = append(metaParts, formatBytes(db.FileSizeBytes))
		}
		rows = append(rows, resourceItemRow(
			cx,
			p.TestID+"-d1-"+db.Name,
			db.Name,
			strings.Join(metaParts, " · "),
			"",
			nil,
			func() {
				if p.OnAskAgent != nil {
					p.OnAskAgent("Inspect the tables and schema in my Cloudflare D1 database " + db.Name + ".")
				}
			},
		))
	}
	return cloudflareResourceCard(
		cx,
		p.TestID+"-d1",
		lucide.Server,
		locales.CloudflareServiceD1Section(cx),
		len(ov.D1Databases),
		ov.SectionErrors["d1"],
		locales.CloudflareServiceD1Empty(cx),
		rows,
	)
}

func resourceItemRow(
	cx *core.Scope,
	testID string,
	title string,
	subtitle string,
	badge string,
	badgeColor func() core.Color,
	onPress func(),
) core.Node {
	colors := ui.ColorsOf(cx)
	var badgeNode core.Node
	if strings.TrimSpace(badge) != "" && badgeColor != nil {
		badgeNode = core.View{
			Style: core.Style{
				Padding:    core.Symmetric(3, 10),
				FlexShrink: core.NoShrink,
			}.Merge(rounded(phoneRadiusPill)),
			StyleFunc: func() core.Style {
				return core.Style{Background: badgeColor().Faded(0.13)}
			},
			Children: []core.Node{
				core.Text{
					Content:   badge,
					MaxLines:  1,
					Style:     core.Style{FontSize: 12, LineHeight: 16, FontWeight: ui.Semibold},
					StyleFunc: func() core.Style { return core.Style{Color: badgeColor()} },
				},
			},
		}
	}
	return base.Button{
		TestID:  testID,
		Label:   title,
		OnPress: func(core.PressEvent) { onPress() },
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        10,
			MinHeight:  core.Pt(phoneTarget),
			Padding:    core.Symmetric(8, 2),
		},
		Children: []core.Node{
			core.View{
				Style: growStyle.Merge(core.Style{Gap: 2}),
				Children: []core.Node{
					core.Text{
						Content:   title,
						MaxLines:  1,
						Style:     core.Style{FontSize: 15, LineHeight: 20, FontWeight: ui.Medium},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.Show{
						When: func() bool { return strings.TrimSpace(subtitle) != "" },
						Then: func(*core.Scope) core.Node {
							return core.Text{
								Content:   subtitle,
								MaxLines:  1,
								Style:     typeMeta,
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							}
						},
					},
				},
			},
			badgeNode,
			iconNode(lucide.ChevronRight, 15, colors.Faint),
		},
	}
}

func zoneBadge(cx *core.Scope, z protocol.CloudflareZoneSummary, colors ui.Colors) (string, func() core.Color) {
	if z.Paused {
		return locales.CloudflareServiceStatusPaused(cx), colors.Warn
	}
	switch strings.ToLower(strings.TrimSpace(z.Status)) {
	case "active":
		return locales.CloudflareServiceStatusActive(cx), colors.Up
	case "pending", "initializing":
		return locales.CloudflareServiceStatusPending(cx), colors.Warn
	default:
		if strings.TrimSpace(z.Status) == "" {
			return "", nil
		}
		return z.Status, colors.Muted
	}
}

func hairlineDivider(colors ui.Colors) core.Node {
	return core.View{
		Style: core.Style{Height: core.Pt(1), Width: core.Pct(100)},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Line()}
		},
	}
}

func formatShortDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts.Format("Jan 2, 2006")
		}
	}
	return ""
}

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.0f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
