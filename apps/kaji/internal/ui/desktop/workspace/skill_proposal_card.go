package workspace

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// skillProposalCard is the attention slot's card of a skill that a session offers for later sessions: the user reads the whole of it in a dialog, where it can be changed and installed, or declines it here.
func skillProposalCard(cx *core.Scope, app *state.AppState, sessionID, proposalID string) core.Node {
	colors := ui.ColorsOf(cx)
	reviewing := core.NewSignal(cx, false)
	p := func() protocol.SkillProposal { return app.SkillProposal(sessionID, proposalID) }
	return core.View{
		TestID: "skill-proposal",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 8},
				Children: []core.Node{
					core.View{Style: core.Style{Padding: core.Edges{Top: 1}, FlexShrink: core.NoShrink}, Children: []core.Node{theme.Icon(lucide.GraduationCap, 16, colors.Accent)}},
					core.View{Style: core.Style{Gap: 4, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
						cardTitle(theme.Textf(func() string { return locales.SkillProposalTitle(cx) }, 13, ui.Medium, colors.Text)),
						core.Text{TestID: "skill-proposal-text", ContentFunc: func() string { return p().Name + ": " + p().Description }, MaxLines: 4, Style: core.Style{FontSize: 13, LineHeight: 18}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
						core.Text{TestID: "skill-proposal-reason", ContentFunc: func() string { return p().Reason }, MaxLines: 2, Style: core.Style{FontSize: 12, LineHeight: 17}, StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} }},
					}},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Wrap: core.Wrap, Gap: 8},
				Children: []core.Node{
					motion.Action{TestID: "skill-proposal-decline", TextFunc: func() string { return locales.RuleProposalDecline(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { workspace.DeclineSkill(app, sessionID, proposalID) }},
					motion.Action{TestID: "skill-proposal-review", TextFunc: func() string { return locales.SkillProposalReview(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: func() { reviewing.Set(true) }},
				},
			},
			workspace.SkillProposalReview(app, sessionID, proposalID, reviewing),
		},
	}
}
