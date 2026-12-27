package review

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SkillSheet is the review of a proposed skill on a phone.
func SkillSheet(cx *core.Scope, f *reviewdata.SkillForm) core.Node {
	colors := phone.ColorsOf(cx)
	return phone.Sheet{TestID: "skill-dialog", Open: func() bool { return true }, OnClose: f.Close, Title: reviewdata.Saying(cx, locales.SkillProposalTitle), Children: []core.Node{
		core.View{Style: core.Style{Gap: 16, Padding: core.Edges{Top: 4, Left: phone.Inset, Right: phone.Inset}}, Children: []core.Node{
			phone.OrderField{TestID: "skill-name", Label: reviewdata.Saying(cx, locales.SkillProposalName), Value: f.Name.Get, OnChange: f.Name.Set},
			phone.OrderField{TestID: "skill-description", Label: reviewdata.Saying(cx, locales.SkillProposalWhen), Value: f.Description.Get, OnChange: f.Description.Set, Multiline: true},
			phone.OrderField{TestID: "skill-instructions", Label: reviewdata.Saying(cx, locales.SkillProposalInstructions), Value: f.Instructions.Get, OnChange: f.Instructions.Set, Multiline: true},
			core.Show{When: func() bool { return f.Err.Get() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(f.Err.Get, phone.TypeBody, colors.Danger, 0) }},
			phone.Button{TestID: "skill-install", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.SkillsBundleInstall), Disabled: f.Incomplete, OnPress: f.Install},
		}},
	}}
}
