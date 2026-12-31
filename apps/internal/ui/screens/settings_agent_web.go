package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// agentWebForm sets what the built-in agent, or a profile that extends it, may do on the web: with which service it searches, and whether it reads pages of its host's network.
func agentWebForm(cx *core.Scope, app *state.AppState, id string) core.Node {
	saved := func() protocol.ProviderUserConf { return app.DaemonConfig.Get().Providers[id] }
	// Unset until the user edits the field, so a config read that lands while the form is open still shows.
	serviceEdit, addressEdit := core.NewSignal[*string](cx, nil), core.NewSignal[*string](cx, nil)
	key := core.NewSignal(cx, "")
	service := func() string {
		if v := serviceEdit.Get(); v != nil {
			return *v
		}
		s, _ := protocol.KajiAgentSearch(saved().Options)
		return s
	}
	address := func() string {
		if v := addressEdit.Get(); v != nil {
			return *v
		}
		_, a := protocol.KajiAgentSearch(saved().Options)
		return a
	}
	localPages := func() bool {
		on, _ := saved().Options[protocol.KajiAgentOptionLocalPages].(bool)
		return on
	}
	ownService := func() bool { return service() == protocol.KajiAgentSearchSearXNG }
	keyKept := func() bool {
		s, _ := protocol.KajiAgentSearch(saved().Options)
		return saved().HasSearchKey && s == service()
	}
	complete := func() bool {
		a := strings.TrimSpace(address())
		switch {
		case service() == "":
			return true
		case ownService():
			return strings.HasPrefix(a, "http://") || strings.HasPrefix(a, "https://")
		}
		return strings.TrimSpace(key.Get()) != "" || keyKept()
	}
	edited := func() bool {
		s, a := protocol.KajiAgentSearch(saved().Options)
		return service() != s || ownService() && strings.TrimSpace(address()) != a || strings.TrimSpace(key.Get()) != ""
	}
	save := func() {
		var nextService, nextAddress, nextKey string
		var local bool
		cx.Untrack(func() {
			nextService, nextAddress, nextKey, local = service(), strings.TrimSpace(address()), strings.TrimSpace(key.Get()), localPages()
		})
		app.SaveProviderConfThen(id, func(c *protocol.ProviderUserConf) {
			c.Options = protocol.SetKajiAgentWeb(c.Options, nextService, nextAddress, local)
			if nextKey != "" {
				c.Env = map[string]string{protocol.KajiAgentSearchKeyEnv: nextKey}
			}
		}, func() {
			// The host never tells the key, so the field keeps it until the host has it.
			if strings.TrimSpace(key.GetUntracked()) == nextKey {
				key.Set("")
			}
		})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.KajiAgentWeb(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc: func() string { return locales.KajiAgentWebSearch(cx) },
				Control: motion.Select[string]{
					TestID:    "kaji-agent-search",
					LabelFunc: func() string { return locales.KajiAgentWebSearch(cx) },
					Value:     service,
					OnChange: func(v string) {
						serviceEdit.Set(&v)
						key.Set("")
					},
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{TestID: "kaji-agent-search-none", Value: "", Label: locales.KajiAgentWebSearchNone(cx)},
							{TestID: "kaji-agent-search-" + protocol.KajiAgentSearchBrave, Value: protocol.KajiAgentSearchBrave, Label: "Brave Search"},
							{TestID: "kaji-agent-search-" + protocol.KajiAgentSearchTavily, Value: protocol.KajiAgentSearchTavily, Label: "Tavily"},
							{TestID: "kaji-agent-search-" + protocol.KajiAgentSearchSearXNG, Value: protocol.KajiAgentSearchSearXNG, Label: "SearXNG"},
						}
					},
				},
			},
			core.Show{
				When: ownService,
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{
						TitleFunc: func() string { return locales.KajiAgentWebSearchUrl(cx) },
						Control: core.View{
							StyleFunc: fieldWidth(cx, 260),
							Children: []core.Node{motion.Input{
								TestID:        "kaji-agent-search-url",
								Value:         address,
								OnChange:      func(v string) { addressEdit.Set(&v) },
								NoAutoCorrect: true,
								Placeholder:   "https://",
								LabelFunc:     func() string { return locales.KajiAgentWebSearchUrl(cx) },
							}},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return service() != "" && !ownService() },
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{
						TitleFunc: func() string { return locales.KajiAgentServiceKey(cx) },
						Control: core.View{
							StyleFunc: fieldWidth(cx, 260),
							Children: []core.Node{motion.Input{
								TestID:        "kaji-agent-search-key",
								Value:         key.Get,
								OnChange:      key.Set,
								Masked:        true,
								NoAutoCorrect: true,
								PlaceholderFunc: func() string {
									if keyKept() {
										return locales.KajiAgentServiceKeyKept(cx)
									}
									return ""
								},
								LabelFunc: func() string { return locales.KajiAgentServiceKey(cx) },
							}},
						},
					}
				},
			},
			core.Show{
				When: edited,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
						Children: []core.Node{motion.Action{
							TestID:   "kaji-agent-search-save",
							TextFunc: func() string { return locales.ActionSave(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Disabled: func() bool { return !complete() },
							OnPress:  save,
						}},
					}
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.KajiAgentWebLocal(cx) },
				Control: motion.Switch{
					TestID:  "kaji-agent-local-pages",
					Checked: localPages,
					OnChange: func(on bool) {
						app.SaveProviderConf(id, func(c *protocol.ProviderUserConf) {
							s, a := protocol.KajiAgentSearch(c.Options)
							c.Options = protocol.SetKajiAgentWeb(c.Options, s, a, on)
						})
					},
				},
			},
		},
	}
}
