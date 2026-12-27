package screens

import (
	"maps"
	"net/url"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// kajiAgentDefaultURL is where requests go when the user leaves the service URL empty.
func kajiAgentDefaultURL(api string) string {
	if api == protocol.KajiAgentAPIAnthropic {
		return "https://api.anthropic.com"
	}
	return "https://api.openai.com/v1"
}

// sameKajiAgentService reports whether two settings send the API key to the same place.
func sameKajiAgentService(apiA, urlA, apiB, urlB string) bool {
	origin := func(api, raw string) string {
		if raw == "" {
			raw = kajiAgentDefaultURL(api)
		}
		u, err := url.Parse(raw)
		if err != nil {
			return raw
		}
		return strings.ToLower(u.Scheme + "://" + u.Host)
	}
	return origin(apiA, urlA) == origin(apiB, urlB)
}

// kajiAgentServiceForm sets the model service of the built-in agent, or of a profile that extends it. The saved key never comes back from the daemon, so its field starts empty.
func kajiAgentServiceForm(cx *core.Scope, app *state.AppState, id string, saving *core.Signal[string], failed func(string)) core.Node {
	option := func(name string) string {
		value, _ := app.DaemonConfig.Get().Providers[id].Options[name].(string)
		return strings.TrimSpace(value)
	}
	savedAPI := func() string {
		if api := option(protocol.KajiAgentOptionAPI); api != "" {
			return api
		}
		return protocol.KajiAgentAPIChat
	}
	savedURL := func() string { return option(protocol.KajiAgentOptionBaseURL) }
	configured := func() bool {
		p := app.ProviderByID(id)
		return p != nil && p.Status == protocol.ProviderStatusReady
	}
	// Unset until the user edits the field, so a config read that lands while the form is open still shows.
	apiEdit := core.NewSignal[*string](cx, nil)
	urlEdit := core.NewSignal[*string](cx, nil)
	headersEdit := core.NewSignal[*string](cx, nil)
	key := core.NewSignal(cx, "")
	takesHeaders := func() bool { return app.ServerInfo.Get().Features.ModelHeaders }
	api := func() string {
		if v := apiEdit.Get(); v != nil {
			return *v
		}
		return savedAPI()
	}
	baseURL := func() string {
		if v := urlEdit.Get(); v != nil {
			return *v
		}
		return savedURL()
	}
	sameService := func() bool {
		return sameKajiAgentService(savedAPI(), savedURL(), api(), strings.TrimSpace(baseURL()))
	}
	headers := func() string {
		if v := headersEdit.Get(); v != nil {
			return *v
		}
		if !sameService() {
			return ""
		}
		return strings.TrimSpace(protocol.KeptHeaderLines(app.DaemonConfig.Get().Providers[id].HeaderNames))
	}
	save := func() {
		nextAPI, nextURL, nextKey := core.Untracked(cx, api), strings.TrimSpace(core.Untracked(cx, baseURL)), strings.TrimSpace(key.GetUntracked())
		// The saved key belongs to the service it was entered for, so another service does not get it.
		replaceKey := nextKey != "" || !core.Untracked(cx, sameService)
		failed("")
		nextHeaders := headersEdit.GetUntracked()
		if nextHeaders != nil {
			if _, err := protocol.ParseHeaderLines(*nextHeaders); err != nil {
				failed(locales.KajiAgentServiceHeadersWrong(cx))
				return
			}
		}
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			cfg.Providers = maps.Clone(cfg.Providers)
			if cfg.Providers == nil {
				cfg.Providers = make(map[string]protocol.ProviderUserConf)
			}
			conf := cfg.Providers[id]
			conf.Options = maps.Clone(conf.Options)
			if conf.Options == nil {
				conf.Options = make(map[string]any)
			}
			conf.Options[protocol.KajiAgentOptionAPI] = nextAPI
			delete(conf.Options, protocol.KajiAgentOptionBaseURL)
			if nextURL != "" {
				conf.Options[protocol.KajiAgentOptionBaseURL] = nextURL
			}
			if replaceKey {
				conf.Env = map[string]string{protocol.KajiAgentAPIKeyEnv: nextKey}
			}
			if nextHeaders != nil {
				if conf.Env == nil {
					conf.Env = make(map[string]string)
				}
				conf.Env[protocol.KajiAgentHeadersEnv] = *nextHeaders
			}
			cfg.Providers[id] = conf
		}, func(protocol.DaemonConfig) {
			apiEdit.Set(nil)
			urlEdit.Set(nil)
			headersEdit.Set(nil)
			key.Set("")
			saving.Set("refresh")
			app.RefreshProviderCatalog(id, func(err error) {
				saving.Set("")
				if err != nil {
					failed(err.Error())
				}
			})
		})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.KajiAgentService(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc: func() string { return locales.KajiAgentServiceApi(cx) },
				Control: motion.Select[string]{
					TestID:    "kaji-agent-api",
					LabelFunc: func() string { return locales.KajiAgentServiceApi(cx) },
					Value:     api,
					OnChange:  func(v string) { apiEdit.Set(&v) },
					OptionsFunc: func() []ui.Option[string] {
						return []ui.Option[string]{
							{TestID: "kaji-agent-api-" + protocol.KajiAgentAPIChat, Value: protocol.KajiAgentAPIChat, Label: "OpenAI Chat Completions"},
							{TestID: "kaji-agent-api-" + protocol.KajiAgentAPIResponses, Value: protocol.KajiAgentAPIResponses, Label: "OpenAI Responses"},
							{TestID: "kaji-agent-api-" + protocol.KajiAgentAPIAnthropic, Value: protocol.KajiAgentAPIAnthropic, Label: "Anthropic Messages"},
							{TestID: "kaji-agent-api-" + protocol.KajiAgentAPIGateway, Value: protocol.KajiAgentAPIGateway, Label: locales.KajiAgentServiceApiByModel(cx)},
						}
					},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.KajiAgentServiceUrl(cx) },
				Control: core.View{
					StyleFunc: fieldWidth(cx, 260),
					Children: []core.Node{motion.Input{
						TestID:          "kaji-agent-url",
						Value:           baseURL,
						OnChange:        func(v string) { urlEdit.Set(&v) },
						NoAutoCorrect:   true,
						PlaceholderFunc: func() string { return kajiAgentDefaultURL(api()) },
						LabelFunc:       func() string { return locales.KajiAgentServiceUrl(cx) },
					}},
				},
			},
			motion.FormRow{
				TitleFunc: func() string { return locales.KajiAgentServiceKey(cx) },
				Control: core.View{
					StyleFunc: fieldWidth(cx, 260),
					Children: []core.Node{motion.Input{
						TestID:        "kaji-agent-key",
						Value:         key.Get,
						OnChange:      key.Set,
						Masked:        true,
						NoAutoCorrect: true,
						PlaceholderFunc: func() string {
							switch {
							case !configured():
								return ""
							case sameService():
								return locales.KajiAgentServiceKeyKept(cx)
							default:
								return locales.KajiAgentServiceKeyAgain(cx)
							}
						},
						LabelFunc: func() string { return locales.KajiAgentServiceKey(cx) },
					}},
				},
			},
			core.Show{
				When: takesHeaders,
				Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{
						TitleFunc: func() string { return locales.KajiAgentServiceHeaders(cx) },
						Control: core.View{
							StyleFunc: fieldWidth(cx, 260),
							Children: []core.Node{motion.Input{
								TestID:          "kaji-agent-headers",
								Value:           headers,
								OnChange:        func(v string) { headersEdit.Set(&v) },
								Multiline:       true,
								NoAutoCorrect:   true,
								PlaceholderFunc: func() string { return locales.KajiAgentServiceHeadersForm(cx) },
								LabelFunc:       func() string { return locales.KajiAgentServiceHeaders(cx) },
							}},
						},
					}
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
				Children: []core.Node{motion.Action{
					TestID:   "kaji-agent-save",
					TextFunc: func() string { return locales.ActionSave(cx) },
					Variant:  ui.ButtonPrimary,
					Size:     ui.SizeSmall,
					Disabled: func() bool {
						return saving.Get() != "" || !configured() && strings.TrimSpace(key.Get()) == "" && strings.TrimSpace(baseURL()) == ""
					},
					OnPress: save,
				}},
			},
		},
	}
}
