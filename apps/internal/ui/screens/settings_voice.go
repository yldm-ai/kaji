package screens

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsVoiceAndSpeech configures dictation on this device and speech services on the daemon.
func settingsVoiceAndSpeech(cx *core.Scope, app *state.AppState) core.Node {
	engines := []ui.Option[string]{
		{Value: state.DictationSystem, LabelFunc: func() string { return locales.VoiceSystem(cx) }},
		{Value: state.DictationServer, LabelFunc: func() string { return locales.VoiceServer(cx) }},
	}
	if state.LocalVoiceSupported {
		engines = append(engines, ui.Option[string]{TestID: "dictation-x-asr", Value: state.DictationLocal, LabelFunc: func() string { return locales.VoiceLocal(cx) }})
	}
	speech := func() protocol.SpeechConfig { return app.DaemonConfig.Get().Speech }
	sttEndpoint := newHostField(cx, app, func() string { return speech().STTEndpoint })
	ttsEndpoint := newHostField(cx, app, func() string { return speech().TTSEndpoint })
	voiceName := newHostField(cx, app, func() string { return speech().Voice })
	language := newHostField(cx, app, func() string { return speech().Language })
	assistantProvider := newHostField(cx, app, func() string {
		if vm := speech().VoiceMode; vm != nil && vm.LLM != nil {
			return vm.LLM.Provider
		}
		return ""
	})
	fields := []struct {
		hostField
		put func(*protocol.SpeechConfig, string)
	}{
		{sttEndpoint, func(c *protocol.SpeechConfig, v string) { c.STTEndpoint = v }},
		{ttsEndpoint, func(c *protocol.SpeechConfig, v string) { c.TTSEndpoint = v }},
		{voiceName, func(c *protocol.SpeechConfig, v string) { c.Voice = v }},
		{language, func(c *protocol.SpeechConfig, v string) { c.Language = v }},
		{assistantProvider, func(c *protocol.SpeechConfig, v string) {
			vm := protocol.SpeechFeatureConfig{}
			if c.VoiceMode != nil {
				vm = *c.VoiceMode
			}
			llm := protocol.VoiceLLMConfig{}
			if vm.LLM != nil {
				llm = *vm.LLM
			}
			llm.Provider = v
			vm.LLM = &llm
			c.VoiceMode = &vm
		}},
	}
	cx.Effect(func() {
		if app.ActiveHostID.Get(); app.Connected() {
			cx.Untrack(app.RefreshLocalSpeechModels)
		}
	})
	hasKey := func() bool { return app.ServerInfo.Get().Features.SpeechKey }
	key := newHostField(cx, app, func() string { return "" })
	// voices are those of the service that speaks, empty while it has not told any.
	voices := core.NewSignalFunc[[]protocol.SpeechVoice](cx, nil, nil)
	loadVoices := func() { app.LoadSpeechVoices(voices.Set) }
	onHostChange(cx, app, func() { voices.Set(nil) })
	cx.Effect(func() {
		if app.ActiveHostID.Get(); hasKey() && app.Connected() {
			cx.Untrack(loadVoices)
		}
	})
	// An address is longer than a field beside its title.
	address := core.Style{Width: core.Pct(100), Margin: core.Edges{Top: 6}}

	saveSpeechCfg := func() {
		edits := map[int]string{}
		for i, f := range fields {
			if text, changed := f.Edit(); changed {
				edits[i] = text
			}
		}
		app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
			cfg.Speech.Enabled = true
			for i, text := range edits {
				fields[i].put(&cfg.Speech, text)
			}
		}, func(protocol.DaemonConfig) {
			for i, text := range edits {
				fields[i].Saved(text)
			}
			// The key belongs to the addresses, so it follows them.
			if text, changed := key.Edit(); changed {
				app.SetSpeechKey(text, func() {
					key.Saved(text)
					app.NotifyInfo(locales.VoiceSettingsSaved(cx))
					loadVoices()
				})
				return
			}
			if hasKey() {
				loadVoices()
			}
			app.NotifyInfo(locales.VoiceSettingsSaved(cx))
			app.RefreshTunnelsAndHub()
		})
	}

	return core.Group{
		motion.FormSection{
			TitleFunc: func() string { return locales.VoiceTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "voice.mode", motion.FormRow{
					TitleFunc:  func() string { return locales.VoiceModeToggle(cx) },
					DetailFunc: func() string { return locales.VoiceSubtitle(cx) },
					Control: motion.Switch{
						TestID:   "settings-voice-mode-switch",
						Checked:  app.VoiceModeEnabled.Get,
						OnChange: app.VoiceModeEnabled.Set,
					},
				}),
				settingItem(cx, app, "voice.server-stt", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceRecognition(cx) },
					DetailFunc: func() string {
						if app.DictationEngine.Get() == state.DictationLocal {
							return locales.VoiceLocalDetail(cx)
						}
						return ""
					},
					Control: motion.Select[string]{
						TestID:   "settings-dictation-engine",
						Options:  engines,
						Value:    app.DictationEngine.Get,
						Disabled: app.VoiceRecording.Get,
						OnChange: func(engine string) {
							if err := app.DictationEngine.Set(engine); err != nil {
								app.NotifyError(err.Error())
							}
						},
					},
				}),
				settingItem(cx, app, "voice.assistant", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantToggle(cx) },
					Control: motion.Switch{
						TestID:   "settings-voice-session-switch",
						Checked:  app.Speech.UseSession.Get,
						OnChange: func(v bool) { _ = app.Speech.UseSession.Set(v) },
					},
				}),
				motion.FormRow{
					TitleFunc: func() string { return locales.VoiceSpeechToText(cx) },
					Value: func() string {
						if app.DictationEngine.Get() == state.DictationLocal {
							if status := app.Speech.LocalStatus.Get(); status != "" {
								return status
							}
							return "X-ASR · zh / en"
						}
						return speechSiteSummary(cx, app.SpeechStatus.Get())
					},
				},
				core.Show{When: func() bool { return app.SpeechStatus.Get().TTSProvider != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{
						TitleFunc: func() string { return locales.VoiceTextToSpeech(cx) },
						Value:     func() string { return speechEngineName(cx, app.SpeechStatus.Get().TTSProvider) },
					}
				}},
				motion.FormRow{
					TitleFunc: func() string { return locales.VoiceTestTTS(cx) },
					Control: core.View{
						Style: core.Style{Direction: core.Row, Gap: 6},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.VoiceTestTTS(cx) },
								Icon:     lucide.Volume2,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SpeakText(locales.VoiceTestPhrase(cx)) },
							},
							motion.Action{
								TextFunc: func() string { return locales.VoiceStopAudio(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  app.StopAudioPlayback,
							},
						},
					},
				},
			},
		},
		hostSettings(cx, app, motion.FormSection{
			TitleFunc: func() string { return locales.VoiceServiceTitle(cx) },
			Children: []core.Node{
				settingItem(cx, app, "voice.stt-endpoint", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceSTTEndpoint(cx) },
					Below:     motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "settings-voice-stt-endpoint", Value: sttEndpoint.Get, OnChange: sttEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/transcriptions", LabelFunc: func() string { return locales.VoiceSTTEndpoint(cx) }, Style: address},
				}),
				settingItem(cx, app, "voice.tts-endpoint", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceTTSEndpoint(cx) },
					Below:     motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "settings-voice-tts-endpoint", Value: ttsEndpoint.Get, OnChange: ttsEndpoint.Set, Placeholder: "https://api.openai.com/v1/audio/speech", LabelFunc: func() string { return locales.VoiceTTSEndpoint(cx) }, Style: address},
				}),
				core.Show{
					When: hasKey,
					Then: func(cx *core.Scope) core.Node {
						return settingItem(cx, app, "voice.key", motion.FormRow{
							TitleFunc: func() string { return locales.KajiAgentServiceKey(cx) },
							Control: core.View{
								Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
								StyleFunc: fieldWidth(cx, 290),
								Children: []core.Node{
									motion.Input{
										TestID:        "settings-voice-key",
										Value:         key.Get,
										OnChange:      key.Set,
										Masked:        true,
										NoAutoCorrect: true,
										PlaceholderFunc: func() string {
											if app.SpeechStatus.Get().KeySet {
												return locales.KajiAgentServiceKeyKept(cx)
											}
											return ""
										},
										LabelFunc: func() string { return locales.KajiAgentServiceKey(cx) },
										Style:     core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
									},
									core.Show{
										When: func() bool { return app.SpeechStatus.Get().KeySet },
										Then: func(cx *core.Scope) core.Node {
											return motion.IconButton{TestID: "settings-voice-key-remove", Icon: lucide.X, Size: 24, LabelFunc: func() string { return locales.ProviderRemove(cx) + " · " + locales.KajiAgentServiceKey(cx) }, OnPress: func() { app.SetSpeechKey("", loadVoices) }}
										},
									},
								},
							},
						})
					},
				},
				settingItem(cx, app, "voice.name", motion.FormRow{
					TitleFunc: func() string { return locales.SettingsVoice(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children: []core.Node{core.Show{
							When: func() bool { return len(voices.Get()) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return motion.Select[string]{
									TestID:      "settings-voice-choice",
									LabelFunc:   func() string { return locales.SettingsVoice(cx) },
									Placeholder: "alloy",
									OptionsFunc: func() []ui.Option[string] { return voiceOptions(voices.Get(), voiceName.Get()) },
									Value:       voiceName.Get,
									OnChange:    voiceName.Set,
									OnClear:     func() { voiceName.Set("") },
									Searchable:  true,
									Style:       core.Style{Width: core.Pct(100)},
								}
							},
							Else: func(cx *core.Scope) core.Node {
								return motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "settings-voice-name", Value: voiceName.Get, OnChange: voiceName.Set, Placeholder: "alloy / nova / shimmer", Label: locales.SettingsVoice(cx)}
							},
						}},
					},
				}),
				settingItem(cx, app, "voice.language", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceLanguage(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "settings-voice-language", Value: language.Get, OnChange: language.Set, Placeholder: "en / ja / zh", Label: locales.VoiceLanguage(cx)}},
					},
				}),
				settingItem(cx, app, "voice.assistant-provider", motion.FormRow{
					TitleFunc: func() string { return locales.VoiceAssistantProvider(cx) },
					Control: core.View{
						StyleFunc: fieldWidth(cx, 240),
						Children:  []core.Node{motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "settings-voice-session-provider", Value: assistantProvider.Get, OnChange: assistantProvider.Set, PlaceholderFunc: func() string { return app.DaemonConfig.Get().DefaultProvider }, Label: locales.VoiceAssistantProvider(cx)}},
					},
				}),
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Padding: core.All(12)},
					Children: []core.Node{
						motion.Action{TestID: "settings-voice-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, OnPress: saveSpeechCfg, Disabled: func() bool {
							if _, changed := key.Edit(); changed {
								return false
							}
							for _, f := range fields {
								if _, changed := f.Edit(); changed {
									return false
								}
							}
							return true
						}},
					},
				},
			},
		}),
		localSpeechModelsSection(cx, app),
	}
}

// voiceOptions are the voices to choose from. One that is set and that the service does not name stays in the list.
func voiceOptions(voices []protocol.SpeechVoice, set string) []ui.Option[string] {
	options := make([]ui.Option[string], 0, len(voices)+1)
	if set != "" && !slices.ContainsFunc(voices, func(v protocol.SpeechVoice) bool { return v.ID == set }) {
		options = append(options, ui.Option[string]{Value: set, Label: set})
	}
	for _, v := range voices {
		options = append(options, ui.Option[string]{TestID: "speech-voice-" + v.ID, Value: v.ID, Label: cmp.Or(v.Name, v.ID)})
	}
	return options
}

// speechEngineName is what people call the engine a daemon reports, or the engine's own name for one this app does not know.
func speechEngineName(cx *core.Scope, engine string) string {
	switch engine {
	case "openai":
		return "OpenAI"
	case "whisper-cli":
		return "whisper.cpp"
	case "macos-say":
		return "macOS"
	case "espeak":
		return "eSpeak"
	case "native":
		return locales.VoiceSystem(cx)
	}
	return engine
}

// speechSiteSummary describes the dictation STT engine: provider, model, and language.
func speechSiteSummary(cx *core.Scope, st protocol.SpeechStatus) string {
	if st.Dictation == nil {
		return speechEngineName(cx, st.STTProvider)
	}
	parts := []string{speechEngineName(cx, st.Dictation.STTProvider)}
	if st.Dictation.STTModel != "" && st.Dictation.STTModel != st.Dictation.STTProvider {
		parts = append(parts, st.Dictation.STTModel)
	}
	if st.Dictation.Language != "" {
		parts = append(parts, st.Dictation.Language)
	}
	return strings.Join(parts, " · ")
}

// localSpeechModelsSection lists downloadable whisper.cpp models for the whisper-cli provider with download progress and delete.
func localSpeechModelsSection(cx *core.Scope, app *state.AppState) core.Node {
	return motion.FormSection{
		TitleFunc: func() string { return locales.VoiceLocalModels(cx) },
		Children: []core.Node{
			core.Each(app.Speech.LocalModels.Get, func(m protocol.LocalSpeechModel) string { return m.ID },
				func(cx *core.Scope, item func() protocol.LocalSpeechModel, _ func() int) core.Node {
					return motion.FormRow{
						TestID:    "local-model-row-" + item().ID,
						TitleFunc: func() string { return item().Label },
						DetailFunc: func() string {
							m := item()
							size := locales.VoiceModelSize(cx, strconv.FormatInt(m.DownloadSizeBytes/1_000_000, 10))
							if m.Status == "failed" && m.Error != "" {
								return size + " · " + m.Error
							}
							return size
						},
						Control: core.View{
							Style: core.Style{Direction: core.Row, Gap: 6, AlignItems: core.AlignCenter},
							Children: []core.Node{
								core.Show{
									When: func() bool { return item().Status == "installed" },
									Then: func(cx *core.Scope) core.Node {
										return core.Group{
											motion.State{TextFunc: func() string {
												if item().InUse {
													return locales.VoiceModelInUse(cx)
												}
												return locales.VoiceModelInstalled(cx)
											}},
											motion.Action{
												TestID:   "local-model-delete-" + item().ID,
												TextFunc: func() string { return locales.VoiceModelDelete(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.DeleteLocalSpeechModel(item().ID) },
											},
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Show{
											When: func() bool { return item().Status == "downloading" },
											Then: func(cx *core.Scope) core.Node {
												return motion.State{TextFunc: func() string {
													m := item()
													pct := 0
													if m.TotalBytes > 0 {
														pct = int(m.ReceivedBytes * 100 / m.TotalBytes)
													}
													return locales.VoiceModelDownloading(cx, strconv.Itoa(pct))
												}}
											},
											Else: func(cx *core.Scope) core.Node {
												return motion.Action{
													TestID: "local-model-download-" + item().ID,
													TextFunc: func() string {
														if item().Status == "failed" {
															return locales.VoiceModelRetry(cx)
														}
														return locales.VoiceModelDownload(cx)
													},
													Icon:    lucide.Download,
													Variant: ui.ButtonOutline,
													Size:    ui.SizeSmall,
													OnPress: func() { app.DownloadLocalSpeechModel(item().ID) },
												}
											},
										}
									},
								},
							},
						},
					}
				}),
		},
	}
}
