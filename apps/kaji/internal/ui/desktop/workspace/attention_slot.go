package workspace

import (
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AttentionSlot is the one place above the composer where the selected workspace waits on the user (state.AttentionSlotState): a card at a time, naming the session that asks, with a stepper through the others. It takes the keyboard focus when AppState.OpenAttention or attention.focus asks for it, and while it has the focus its keys decide the card (state.ScopeSlot). Once the last card goes it offers the next workspace that needs the user.
func AttentionSlot(cx *core.Scope, app *state.AppState) core.Node {
	slot := app.Slot
	colors := ui.ColorsOf(cx)
	ref := &core.Ref{}
	focused, hovered := core.NewSignal(cx, false), core.NewSignal(cx, false)
	cx.Effect(func() { slot.AtHand.Set(focused.Get() || hovered.Get()) })
	cx.Cleanup(func() { slot.AtHand.Set(false) })
	// Open trails the cards by a step, so a card shows at once and the slot stays while its last card makes way for the offer.
	shown := func() bool { return len(slot.Cards.Get()) > 0 || slot.Open.Get() }
	// The slot takes the focus it was asked for once it shows; with nothing to show the request lapses.
	cx.Effect(func() {
		if !app.Shell.FocusAttentionSlot.Get() {
			return
		}
		show := shown()
		cx.Untrack(func() {
			app.Shell.FocusAttentionSlot.Set(false)
			if show {
				slot.TakeUp()
				cx.Post(ref.Focus)
			}
		})
	})
	current := core.NewMemo(cx, func() string {
		if c, _, ok := slot.Current(); ok {
			return c.Key
		}
		return ""
	})
	tone := func() core.Color {
		c, _, ok := slot.Current()
		if !ok {
			return colors.Border()
		}
		return slotCardTone(cx, c.Kind)
	}
	return core.Show{
		When: shown,
		Then: func(cx *core.Scope) core.Node {
			cx.Cleanup(func() { hovered.Set(false) })
			return core.View{
				TestID:       "attention-slot",
				Ref:          ref,
				Focusable:    func() bool { return true },
				OnFocus:      func() { focused.Set(true) },
				OnBlur:       func() { focused.Set(false) },
				OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
				OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
				Style: core.Style{
					Width:        core.Pct(100),
					MaxWidth:     app.Chat.MaxWidth(760),
					Padding:      core.All(12),
					CornerRadius: 10,
					BorderWidth:  1,
					Gap:          8,
					FlexShrink:   core.NoShrink,
					FocusVisible: ui.FocusRing(2),
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Raised(), BorderColor: tone()}
				},
				Children: []core.Node{
					core.Show{
						When: focused.Get,
						Then: func(cx *core.Scope) core.Node {
							return shortcuts.ScopedBindings(app, state.ScopeSlot, func(id string) {
								if a, ok := state.ShortcutActionByID(id); ok && a.Run != nil {
									a.Run(app)
								}
							})
						},
					},
					core.Show{
						When: func() bool { return current.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								slotHeader(cx, app),
								core.Each(func() []string {
									if k := current.Get(); k != "" {
										return []string{k}
									}
									return nil
								}, func(k string) string { return k }, func(cx *core.Scope, key func() string, _ func() int) core.Node {
									var card state.SlotCard
									for _, c := range slot.Cards.GetUntracked() {
										if c.Key == key() {
											card = c
										}
									}
									if card.Kind != state.SlotQuestion {
										return slotCardBody(cx, app, card, focused.Get)
									}
									return core.Show{
										When: func() bool { return slot.Aside(card.Key) },
										Then: func(cx *core.Scope) core.Node { return questionAsideLine(cx, app, card) },
										Else: func(cx *core.Scope) core.Node { return questionCard(cx, app, card, focused.Get, true) },
									}
								}),
							}
						},
						Else: func(cx *core.Scope) core.Node { return slotNextLine(cx, app, focused.Get) },
					},
				},
			}
		},
	}
}

// slotHeader names the session the card on show comes from and, with the count of cards, steps through them.
func slotHeader(cx *core.Scope, app *state.AppState) core.Node {
	slot := app.Slot
	colors := ui.ColorsOf(cx)
	count := func() int { return len(slot.Cards.Get()) }
	return core.View{
		TestID: "attention-header",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Text{
				TestID: "attention-source",
				ContentFunc: func() string {
					c, _, _ := slot.Current()
					if c.Kind == state.SlotGitRecovery {
						return "Git"
					}
					return reviewdata.NonEmpty(c.Session.Title, c.Session.Provider, c.Session.ID)
				},
				MaxLines:  1,
				Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.Text{
				TestID: "attention-counter",
				ContentFunc: func() string {
					_, i, _ := slot.Current()
					return strconv.Itoa(i+1) + "/" + strconv.Itoa(count())
				},
				Style:     core.Style{FontSize: 12, FontFamily: ui.Mono, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
			core.Show{
				When: func() bool { return count() > 1 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
						Children: []core.Node{
							motion.IconButton{
								TestID:    "attention-step-prev",
								Icon:      lucide.ChevronLeft,
								Size:      22,
								LabelFunc: shortcuts.Tooltip(cx, app, "attention.prev"),
								OnPress:   func() { slot.Step(-1) },
							},
							motion.IconButton{
								TestID:    "attention-step-next",
								Icon:      lucide.ChevronRight,
								Size:      22,
								LabelFunc: shortcuts.Tooltip(cx, app, "attention.next"),
								OnPress:   func() { slot.Step(1) },
							},
						},
					}
				},
			},
		},
	}
}

// cardTitle has a line at the head of a card go on in the next one where the conversation is narrow.
func cardTitle(t core.Text) core.Text {
	t.Style.FlexShrink, t.Style.MinWidth = core.Shrink(1), core.Pt(0)
	return t
}

// AttentionCard is card c as the attention slot shows it, for Home's detail pane, which decides the selected row's card with the same buttons.
func AttentionCard(cx *core.Scope, app *state.AppState, c state.SlotCard) core.Node {
	return slotCardBody(cx, app, c, func() bool { return false })
}

// slotCardBody is the card of c's kind, which reads what may change while it waits live.
func slotCardBody(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	switch c.Kind {
	case state.SlotPermission:
		return permissionCard(cx, app, c, focused)
	case state.SlotQuestion:
		return questionCard(cx, app, c, focused, false)
	case state.SlotTurnLimit:
		return turnLimitCard(cx, app, c.Session.ID)
	case state.SlotGitRecovery:
		return gitRecoveryCard(cx, app)
	case state.SlotUsageLimit:
		return usageLimitCard(cx, app, c.Session.ID)
	case state.SlotCompactHandoff:
		return compactHandoffCard(cx, app, c.Session.ID)
	case state.SlotMoveProposal:
		return sessionMoveProposalCard(cx, app, c.Session.ID)
	case state.SlotMoved:
		return sessionMovedCard(cx, app, c.Session.ID)
	case state.SlotRuleProposal:
		return ruleProposalCard(cx, app, c.Session.ID, strings.TrimPrefix(c.Key, "rule:"))
	case state.SlotSkillProposal:
		return skillProposalCard(cx, app, c.Session.ID, strings.TrimPrefix(c.Key, "skill:"))
	}
	return core.Group{}
}

// slotCardTone is the color of a card's edge: amber for what the user must decide or continue, red for a git failure, the accent for an offer and the border for a moved session.
func slotCardTone(cx *core.Scope, k state.SlotCardKind) core.Color {
	colors := ui.ColorsOf(cx)
	switch k {
	case state.SlotPermission, state.SlotTurnLimit, state.SlotUsageLimit:
		return theme.StatusWarning(cx.Dark())
	case state.SlotGitRecovery:
		return theme.StatusDanger(cx.Dark())
	case state.SlotMoved:
		return colors.Border()
	}
	return colors.Accent()
}

// permissionCard is a permission request of session sessionID, with the decision buttons answering it.
func permissionCard(cx *core.Scope, app *state.AppState, c state.SlotCard, focused func() bool) core.Node {
	p := c.Permission
	colors := ui.ColorsOf(cx)
	guarded := state.GuardCard(cx, func() string { return c.Key })
	decide := func(dec protocol.PermissionDecision) func() {
		return guarded(func() { app.DecidePermission(c, dec, "") })
	}
	// In a narrow conversation such a button cuts what it covers, which the tip says in full.
	always := func(id string, text func() string, press func()) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MaxWidth: core.Pct(100)}, Children: []core.Node{ui.Tooltip{
			TextFunc: text,
			Style:    core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			Trigger: motion.Action{
				TestID: id, TextFunc: text, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: press,
				Style:     core.Style{MaxWidth: core.Pct(100), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				TextStyle: core.Style{NumberOfLines: 1, TextOverflow: core.EllipsizeTail, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
			},
		}}}
	}
	// An agent that puts the command into the tool's name has no tool-wide answer worth offering beside the command's.
	toolWide := core.Node(core.Group{})
	if len(p.AlwaysRules) > 0 && p.ToolName != "" && !strings.Contains(p.ToolName, " ") {
		toolWide = always("perm-allow-always-tool", func() string {
			return locales.PermissionAllowAlwaysAny(cx, workspace.ClipLabel(protocol.ToolLabel(p.ToolName), 40))
		}, decide(protocol.PermissionAllowAlways))
	}
	asked := core.Node(core.Text{
		Content:   reviewdata.NonEmpty(p.Command, p.Description),
		Style:     core.Style{FontFamily: ui.Mono, FontSize: 12},
		StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
	})
	once := locales.PermissionAllowOnce
	if p.App != nil {
		asked = theme.Textf(func() string { return locales.ComputerAppUse(cx, p.App.Name) }, 13, ui.Regular, colors.Muted)
		once = locales.ComputerAppAllowSession
	}
	return core.View{
		TestID: "permission-card",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					theme.Icon(lucide.ShieldAlert, 16, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
					cardTitle(theme.Textf(func() string { return locales.PermissionTitle(cx) + " · " + protocol.ToolLabel(p.ToolName) }, 13, ui.Medium, colors.Text)),
				},
			},
			asked,
			autoReviewNoteRow(cx, p.AutoReview),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					slotKeyed(cx, app, focused, "attention.approve", motion.Action{
						TestID:   "perm-allow-once",
						TextFunc: func() string { return once(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress:  decide(protocol.PermissionAllowOnce),
					}),
					slotKeyed(cx, app, focused, "attention.approve_always", always("perm-allow-always", func() string { return alwaysAllowText(cx, p) }, guarded(func() { app.AlwaysAllowCard(c) }))),
					toolWide,
					slotKeyed(cx, app, focused, "attention.deny", motion.Action{
						TestID:   "perm-deny",
						TextFunc: func() string { return locales.PermissionDeny(cx) },
						Variant:  ui.ButtonOutline,
						Size:     ui.SizeSmall,
						OnPress:  decide(protocol.PermissionDeny),
					}),
				},
			},
		},
	}
}

// alwaysAllowText names what "always allow" covers from then on, so the user sees it before pressing.
func alwaysAllowText(cx *core.Scope, p protocol.SessionPermissionRequest) string {
	switch {
	case p.App != nil:
		return locales.PhoneAlwaysAllow(cx, workspace.ClipLabel(p.App.Name, 40))
	case len(p.AlwaysRules) == 0:
		return locales.PermissionAllowAlways(cx)
	case p.AlwaysRules[0].Exact:
		return locales.PermissionAllowAlwaysExact(cx)
	}
	return locales.PermissionAllowAlwaysCommand(cx, workspace.ClipLabel(protocol.PermissionRulesText(p.AlwaysRules), 48))
}

// slotNextLine is what the emptied slot shows for a few seconds: the next workspace that needs the user, which Enter or Open opens where it waits.
func slotNextLine(cx *core.Scope, app *state.AppState, focused func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	type nextInfo struct {
		title string
		kind  state.AttentionKind
	}
	next := core.NewMemo(cx, func() nextInfo {
		id := app.Slot.Next.Get()
		ws := app.Workspaces.Get()
		for i := range ws {
			if ws[i].ID == id {
				kind, _, _ := state.WorkspaceAttention(ws[i], app.Sessions.Get(), time.Now())
				return nextInfo{title: reviewdata.NonEmpty(ws[i].Title, ws[i].Branch), kind: kind}
			}
		}
		return nextInfo{kind: state.AttentionIdle}
	}).Get
	kind := func() state.AttentionKind { return next().kind }
	return core.View{
		TestID: "attention-next",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				k := kind()
				return theme.Icon(theme.AttentionGlyph(k), 15, func() core.Color { return theme.AttentionColor(k, cx.Dark(), colors.Faint()) })
			}),
			core.Text{
				ContentFunc: func() string {
					return locales.AttentionNextWorkspace(cx, next().title)
				},
				MaxLines:  1,
				Style:     core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
			},
			slotKeyed(cx, app, focused, "attention.primary", motion.Action{
				TestID:   "attention-next-open",
				TextFunc: func() string { return locales.AttentionOpenNext(cx) },
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				OnPress:  func() { app.Slot.Primary() },
			}),
		},
	}
}

// slotKeyed puts the key of slot action id before button while the slot has the keyboard focus, where the key works.
func slotKeyed(cx *core.Scope, app *state.AppState, focused func() bool, id string, button core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	key := func() string { return shortcuts.Display(cx, app.Shell.ShortcutCombo(id)) }
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MaxWidth: core.Pct(100)},
		Children: []core.Node{
			core.Show{
				When: func() bool { return focused() && key() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:    "attention-key-" + id,
						Style:     core.Style{Padding: core.Symmetric(1, 5), CornerRadius: 4, BorderWidth: 1},
						StyleFunc: func() core.Style { return core.Style{BorderColor: colors.Line(), Background: colors.Inset()} },
						Children: []core.Node{
							core.Text{
								ContentFunc: key,
								Style:       core.Style{FontSize: 11, FontFamily: ui.Mono},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					}
				},
			},
			button,
		},
	}
}
