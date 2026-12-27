package screens

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// takesModels reports whether the provider p may run a model that it does not list.
func takesModels(p protocol.ProviderSnapshotEntry) bool { return !p.ModelsComplete && !p.IsNSGoBot() }

// providerModelForm lists a model of a provider by its ID, for a service that does not report it.
func providerModelForm(cx *core.Scope, app *state.AppState, entry func() *protocol.ProviderSnapshotEntry) core.Node {
	model := core.NewSignal(cx, "")
	usable := func() bool {
		id, p := strings.TrimSpace(model.Get()), entry()
		return id != "" && p != nil && !slices.ContainsFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return m.ID == id })
	}
	// The field keeps the ID until the provider has it, as the host may refuse it.
	adding := core.NewSignal(cx, "")
	cx.Effect(func() {
		id, p := adding.Get(), entry()
		if id == "" || p == nil || !slices.ContainsFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return m.ID == id }) {
			return
		}
		cx.Untrack(func() {
			adding.Set("")
			if strings.TrimSpace(model.GetUntracked()) == id {
				model.Set("")
			}
		})
	})
	add := func() {
		p := core.Untracked(cx, entry)
		if p == nil || !core.Untracked(cx, usable) {
			return
		}
		id := strings.TrimSpace(model.GetUntracked())
		adding.Set(id)
		app.SaveProviderConf(p.Provider, func(c *protocol.ProviderUserConf) { c.AddModel(id, "") })
	}
	return motion.FormRow{
		TitleFunc: func() string { return locales.ProviderModelAdd(cx) },
		Control: core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
			Children: []core.Node{
				core.View{
					StyleFunc: fieldWidth(cx, 200),
					Children: []core.Node{motion.Input{
						TestID:          "provider-model-id",
						Value:           model.Get,
						OnChange:        model.Set,
						OnSubmit:        func(string) { add() },
						NoAutoCorrect:   true,
						PlaceholderFunc: func() string { return locales.ProviderModelId(cx) },
						LabelFunc:       func() string { return locales.ProviderModelAdd(cx) },
					}},
				},
				motion.Action{
					TestID:   "provider-model-add",
					TextFunc: func() string { return locales.AgentAccountAdd(cx) },
					Variant:  ui.ButtonOutline,
					Size:     ui.SizeSmall,
					Disabled: func() bool { return !usable() },
					OnPress:  add,
				},
			},
		},
	}
}
