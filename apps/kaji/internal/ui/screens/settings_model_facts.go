package screens

import (
	"maps"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/usageview"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// usesModelFacts reports whether the price and the context of p's models can be entered, as for Kaji's own agent, which works out its cost itself (tracked).
func usesModelFacts(app *state.AppState, p protocol.ProviderSnapshotEntry) bool {
	return p.IsKajiAgent() && app.ServerInfo.Get().Features.ModelFacts
}

// modelFactsText is what is known of a model beside its name.
func modelFactsText(cx *core.Scope, m protocol.AgentModelDefinition) string {
	parts := []string{m.ID}
	if m.ContextWindowMaxTokens > 0 {
		parts = append(parts, locales.ModelContext(cx, usageview.CompactTokens(int64(m.ContextWindowMaxTokens))))
	}
	switch {
	case m.Price == nil:
		parts = append(parts, locales.ModelPriceUnknown(cx))
	case m.Price.Input == 0 && m.Price.Output == 0:
		parts = append(parts, locales.ModelPriceFree(cx))
	default:
		parts = append(parts, locales.ModelPrice(cx, "$"+factNumber(m.Price.Input), "$"+factNumber(m.Price.Output)))
	}
	if m.Pictures != nil && !*m.Pictures {
		parts = append(parts, locales.ModelNoPictures(cx))
	}
	return strings.Join(parts, " · ")
}

func factNumber(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// modelFactsForm edits the context and the price of model, and whether it takes pictures, which the provider does not know or has wrong. Fields left empty leave both to the provider.
func modelFactsForm(cx *core.Scope, app *state.AppState, providerID string, model protocol.AgentModelDefinition, done func()) core.Node {
	facts := core.Untracked(cx, func() protocol.ModelFacts { return app.DaemonConfig.Get().Providers[providerID].ModelFacts[model.ID] })
	context, input, output, cached := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, "")
	pictures := core.NewSignal(cx, "")
	if facts.Pictures != nil {
		pictures.Set(strconv.FormatBool(*facts.Pictures))
	}
	if facts.ContextWindow > 0 {
		context.Set(strconv.Itoa(facts.ContextWindow))
	}
	if p := facts.Price; p != nil {
		input.Set(factNumber(p.Input))
		output.Set(factNumber(p.Output))
		if p.CachedInput > 0 {
			cached.Set(factNumber(p.CachedInput))
		}
	}
	entered := func() (f protocol.ModelFacts, ok bool) {
		if takes, err := strconv.ParseBool(pictures.Get()); err == nil {
			f.Pictures = &takes
		}
		size := strings.TrimSpace(context.Get())
		in, out, hit := strings.TrimSpace(input.Get()), strings.TrimSpace(output.Get()), strings.TrimSpace(cached.Get())
		if size != "" {
			n, err := strconv.Atoi(strings.ReplaceAll(size, ",", ""))
			if err != nil || n <= 0 {
				return f, false
			}
			f.ContextWindow = n
		}
		if in == "" && out == "" && hit == "" {
			return f, true
		}
		var price protocol.ModelPrice
		var err error
		if price.Input, err = strconv.ParseFloat(in, 64); err != nil {
			return f, false
		}
		if price.Output, err = strconv.ParseFloat(out, 64); err != nil {
			return f, false
		}
		if hit != "" {
			if price.CachedInput, err = strconv.ParseFloat(hit, 64); err != nil {
				return f, false
			}
		}
		f.Price = &price
		return f, price.Validate() == nil
	}
	save := func() {
		var f protocol.ModelFacts
		var ok bool
		cx.Untrack(func() { f, ok = entered() })
		if !ok {
			return
		}
		app.SaveProviderConf(providerID, func(c *protocol.ProviderUserConf) { c.SetModelFacts(model.ID, f) })
		done()
	}
	colors := ui.ColorsOf(cx)
	field := func(id string, value *core.Signal[string], known string, label func() string) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(132), Gap: 3},
			Children: []core.Node{
				theme.Textf(label, 11, ui.Regular, colors.Muted),
				motion.Input{TestID: "model-facts-" + id, Value: value.Get, OnChange: value.Set, OnSubmit: func(string) { save() }, Placeholder: known, LabelFunc: label, NoAutoCorrect: true},
			},
		}
	}
	// What the provider knows stands in the empty fields.
	var size, in, out, hit string
	if model.ContextWindowMaxTokens > 0 && facts.ContextWindow == 0 {
		size = strconv.Itoa(model.ContextWindowMaxTokens)
	}
	if p := model.Price; p != nil && facts.Price == nil {
		in, out, hit = factNumber(p.Input), factNumber(p.Output), factNumber(p.CachedInput)
	}
	return core.View{
		TestID: "model-facts",
		Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignEnd, Gap: 8, Padding: core.Edges{Top: 6, Bottom: 4}},
		Children: []core.Node{
			field("context", context, size, func() string { return locales.ModelContextTokens(cx) }),
			field("input", input, in, func() string { return locales.ModelPriceInput(cx) }),
			field("output", output, out, func() string { return locales.ModelPriceOutput(cx) }),
			field("cached", cached, hit, func() string { return locales.ModelPriceCached(cx) }),
			core.Show{
				When: func() bool { return app.ServerInfo.Get().Features.ModelPictures },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 3},
						Children: []core.Node{
							theme.Textf(func() string { return locales.ModelPictures(cx) }, 11, ui.Regular, colors.Muted),
							motion.Select[string]{
								TestID:    "model-facts-pictures",
								LabelFunc: func() string { return locales.ModelPictures(cx) },
								Value:     pictures.Get,
								OnChange:  pictures.Set,
								OptionsFunc: func() []ui.Option[string] {
									return []ui.Option[string]{
										{TestID: "model-facts-pictures-listed", Value: "", Label: locales.ModelPicturesListed(cx)},
										{TestID: "model-facts-pictures-true", Value: "true", Label: locales.ModelPicturesSeen(cx)},
										{TestID: "model-facts-pictures-false", Value: "false", Label: locales.ModelPicturesNot(cx)},
									}
								},
							},
						},
					}
				},
			},
			motion.Action{
				TestID:   "model-facts-save",
				TextFunc: func() string { return locales.ActionSave(cx) },
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				Disabled: func() bool { _, ok := entered(); return !ok },
				OnPress:  save,
			},
		},
	}
}

// modelFactsButton opens and closes the form of a model.
func modelFactsButton(cx *core.Scope, editing *core.Signal[string], item func() protocol.AgentModelDefinition) core.Node {
	return motion.IconButton{
		TestID:    "provider-model-facts-" + core.Untracked(cx, item).ID,
		Icon:      lucide.Pencil,
		Size:      24,
		LabelFunc: func() string { return locales.ModelFactsEdit(cx, item().Label) },
		OnPress: func() {
			id := core.Untracked(cx, item).ID
			if editing.GetUntracked() == id {
				id = ""
			}
			editing.Set(id)
		},
	}
}

// pictureModelForm chooses the model that describes pictures for the models of the built-in agent that take none.
func pictureModelForm(cx *core.Scope, app *state.AppState, id string) core.Node {
	chosen := func() string {
		model, _ := app.DaemonConfig.Get().Providers[id].Options[protocol.KajiAgentOptionPictureModel].(string)
		return model
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.ModelPictures(cx) },
		Children: []core.Node{motion.FormRow{
			TitleFunc: func() string { return locales.KajiAgentPictureModel(cx) },
			Control: motion.Select[string]{
				TestID:    "kaji-agent-picture-model",
				LabelFunc: func() string { return locales.KajiAgentPictureModel(cx) },
				Value:     chosen,
				OnChange: func(model string) {
					app.SaveProviderConf(id, func(c *protocol.ProviderUserConf) {
						c.Options = maps.Clone(c.Options)
						if c.Options == nil {
							c.Options = make(map[string]any)
						}
						c.Options[protocol.KajiAgentOptionPictureModel] = model
						if model == "" {
							delete(c.Options, protocol.KajiAgentOptionPictureModel)
						}
					})
				},
				OptionsFunc: func() []ui.Option[string] {
					options := []ui.Option[string]{{TestID: "kaji-agent-picture-model-none", Value: "", Label: locales.KajiAgentWebSearchNone(cx)}}
					listed := false
					if p := app.ProviderByID(id); p != nil {
						for _, m := range p.Models {
							if m.Pictures == nil || *m.Pictures {
								options = append(options, ui.Option[string]{TestID: "kaji-agent-picture-model-" + m.ID, Value: m.ID, Label: m.Label})
								listed = listed || m.ID == chosen()
							}
						}
					}
					if now := chosen(); now != "" && !listed {
						options = append(options, ui.Option[string]{Value: now, Label: now})
					}
					return options
				},
			},
		}},
	}
}
