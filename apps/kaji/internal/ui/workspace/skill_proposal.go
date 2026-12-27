package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SkillView replaces the dialog of a proposed skill, as with the sheet of a phone.
var SkillView = core.NewKey[func(cx *core.Scope, f *reviewdata.SkillForm) core.Node]("kaji.workspace.skill", nil)

// DeclineSkill takes the skill a session offers off it without installing it.
func DeclineSkill(app *state.AppState, sessionID, proposalID string) {
	app.ResolveSkillProposal(protocol.SessionSkillProposalResolveRequest{SessionID: sessionID, ProposalID: proposalID}, func(err error) {
		if err != nil {
			app.NotifyError(err.Error())
		}
	})
}

// SkillProposalReview shows the whole proposed skill while reviewing is on, to change and to install.
func SkillProposalReview(app *state.AppState, sessionID, proposalID string, reviewing *core.Signal[bool]) core.Node {
	return core.Show{When: reviewing.Get, Then: func(cx *core.Scope) core.Node {
		p := core.Untracked(cx, func() protocol.SkillProposal { return app.SkillProposal(sessionID, proposalID) })
		if p.ID == "" {
			return core.Group(nil)
		}
		f := reviewdata.NewSkillForm(cx, app, sessionID, p, func() { reviewing.Set(false) })
		if sheet := SkillView.Use(cx); sheet != nil {
			return sheet(cx, f)
		}
		return skillDialog(cx, f)
	}}
}

func skillDialog(cx *core.Scope, f *reviewdata.SkillForm) core.Node {
	colors := ui.ColorsOf(cx)
	label := func(text func(*core.Scope) string) core.Node {
		return theme.Textf(func() string { return text(cx) }, 12, ui.Medium, colors.Muted)
	}
	input := func(id string, s *core.Signal[string], text func(*core.Scope) string) core.Node {
		return motion.Input{TestID: id, Value: s.Get, OnChange: s.Set, LabelFunc: func() string { return text(cx) }}
	}
	return motion.Dialog{
		TestID: "skill-dialog", Open: func() bool { return true }, TitleFunc: func() string { return locales.SkillProposalTitle(cx) },
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(620), MaxWidth: core.Pct(100), MinWidth: core.Pt(0)}
		},
		OnOpenChange: func(on bool, _ base.Reason) {
			if !on {
				f.Close()
			}
		},
		Children: []core.Node{core.View{Style: core.Style{Gap: 8, Width: core.Pct(100)}, Children: []core.Node{
			label(locales.SkillProposalName), input("skill-name", f.Name, locales.SkillProposalName),
			label(locales.SkillProposalWhen), input("skill-description", f.Description, locales.SkillProposalWhen),
			label(locales.SkillProposalInstructions),
			core.Input{TestID: "skill-instructions", Value: f.Instructions.Get, OnChange: f.Instructions.Set, LabelFunc: func() string { return locales.SkillProposalInstructions(cx) }, Multiline: true, Style: core.Style{Height: core.Pt(300), Padding: core.All(10), CornerRadius: 7, FontFamily: ui.Mono, FontSize: 12.5, LineHeight: 18, TextAlignVertical: core.TextAlignVerticalTop}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text(), Background: colors.Inset()} }},
			core.Show{When: func() bool { return f.Err.Get() != "" }, Then: func(*core.Scope) core.Node {
				return core.Text{TestID: "skill-error", ContentFunc: f.Err.Get, Style: core.Style{FontSize: 12.5}, StyleFunc: func() core.Style { return core.Style{Color: colors.Danger()} }}
			}},
		}}},
		Footer: []core.Node{
			motion.Action{TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, OnPress: f.Close},
			motion.Action{TestID: "skill-install", TextFunc: func() string { return locales.SkillsBundleInstall(cx) }, Variant: ui.ButtonPrimary, Busy: f.Busy.Get, Disabled: f.Incomplete, OnPress: f.Install},
		},
	}
}
