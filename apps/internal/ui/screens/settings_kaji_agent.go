package screens

import (
	"maps"
	"net/url"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/theme"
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

// KajiAgentServiceForm sets the model service of the built-in agent, or of a profile that extends it. The saved key never comes back from the daemon, so its field starts empty. opened returns whether what shows the form still shows it for this provider, as a late answer says nothing about the next one.
func KajiAgentServiceForm(cx *core.Scope, app *state.AppState, id string, saving *core.Signal[string], opened func() (still func() bool), failed func(string)) core.Node {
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
	// other keeps the choice of a service without a name while its address is still empty, which else stands for the vendor of the API.
	other := core.NewSignal(cx, false)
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
	service := func() protocol.ModelService {
		if other.Get() {
			return protocol.ModelService{}
		}
		s, _ := protocol.ModelServiceAt(api(), baseURL())
		return s
	}
	choose := func(id string) {
		s, named := protocol.ModelServiceByID(id)
		other.Set(!named)
		urlEdit.Set(&s.BaseURL)
		if named {
			apiEdit.Set(&s.API)
		}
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
		still := opened()
		nextAPI, nextURL, nextKey := core.Untracked(cx, api), strings.TrimSpace(core.Untracked(cx, baseURL)), strings.TrimSpace(key.GetUntracked())
		// The saved key belongs to the service it was entered for, so another service does not get it.
		replaceKey := nextKey != "" || !core.Untracked(cx, sameService)
		failed("")
		sentAPI, sentURL := apiEdit.GetUntracked(), urlEdit.GetUntracked()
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
			// What the user went on to change while the host saved stays to be saved next.
			if apiEdit.GetUntracked() == sentAPI {
				apiEdit.Set(nil)
			}
			if urlEdit.GetUntracked() == sentURL {
				urlEdit.Set(nil)
				other.Set(false)
			}
			if headersEdit.GetUntracked() == nextHeaders {
				headersEdit.Set(nil)
			}
			emptySent(key, nextKey)
			if still() {
				saving.Set("refresh")
			}
			app.RefreshProviderCatalog(id, func(err error) {
				if !still() {
					return
				}
				saving.Set("")
				if err != nil {
					failed(refusedText(cx, app, id, err))
				}
			})
		})
	}
	return motion.FormSection{
		TitleFunc: func() string { return locales.KajiAgentService(cx) },
		Children: []core.Node{
			motion.FormRow{
				TitleFunc: func() string { return locales.KajiAgentServiceName(cx) },
				Control: motion.Select[string]{
					TestID:    "kaji-agent-service",
					LabelFunc: func() string { return locales.KajiAgentServiceName(cx) },
					Value:     func() string { return service().ID },
					OnChange:  choose,
					OptionsFunc: func() []ui.Option[string] {
						var out []ui.Option[string]
						for _, s := range protocol.ModelServices {
							name := s.Name
							if s.Mainland {
								name = locales.KajiAgentServiceMainland(cx, s.Name)
							}
							out = append(out, ui.Option[string]{TestID: "kaji-agent-service-" + s.ID, Value: s.ID, Label: name, Icon: theme.ProviderIcon(cx, s.Logo(), "")})
						}
						return append(out, ui.Option[string]{TestID: "kaji-agent-service-other", Label: locales.KajiAgentServiceOther(cx), Icon: lucide.Server})
					},
				},
			},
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
				Below: core.Show{When: func() bool { return service().KeyURL != "" }, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{AlignItems: core.AlignStart, Margin: core.Edges{Top: 6}}, Children: []core.Node{
						motion.Action{TestID: "kaji-agent-get-key", TextFunc: func() string { return locales.KajiAgentServiceGetKey(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { cx.OpenURL(core.Untracked(cx, service).KeyURL, nil) }},
					}}
				}},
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
						return saving.Get() != "" || !configured() && strings.TrimSpace(key.Get()) == "" && (service().KeyURL != "" || strings.TrimSpace(baseURL()) == "")
					},
					OnPress: save,
				}},
			},
		},
	}
}
