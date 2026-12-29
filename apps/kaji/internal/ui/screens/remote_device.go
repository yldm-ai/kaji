package screens

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// remoteDevice is the menu of the phone, tablet or simulator shown: a picture of its screen, the buttons it has, and ADB actions for Android devices.
func remoteDevice(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	button := func(name string, icon func() *core.SVG, text func(*core.Scope) string) core.Node {
		return core.Show{When: func() bool { return rd.HasDeviceButton(name) }, Then: func(*core.Scope) core.Node {
			return motion.MenuItem{TestID: "remote-device-" + name, Icon: icon, TextFunc: func() string { return text(cx) }, NoCloseOnSelect: true, OnSelect: func() { rd.PressDevice(name) }}
		}}
	}
	return core.Show{
		When: rd.HasDeviceButtons,
		Then: func(cx *core.Scope) core.Node {
			return core.View{Children: []core.Node{
				motion.Menu{
					TestID:    "remote-desktop-device",
					LabelFunc: func() string { return locales.RemoteDeviceMenu(cx) },
					Align:     core.AlignEnd,
					Face:      remoteRoundFace(cx, lucide.EllipsisVertical),
					Children: []core.Node{
						motion.MenuItem{TestID: "remote-device-shot", Icon: lucide.Camera, TextFunc: func() string { return locales.RemoteDeviceShot(cx) }, OnSelect: rd.SaveDeviceShot},
						core.Show{When: rd.HasDeviceADB, Then: func(cx *core.Scope) core.Node {
							return core.View{Children: []core.Node{
								motion.MenuItem{
									TestID:   "remote-device-install",
									Icon:     lucide.PackagePlus,
									TextFunc: func() string { return locales.RemoteDeviceInstallAPK(cx) },
									OnSelect: func() {
										cx.PickFiles(core.PickFilesOptions{Title: locales.RemoteDeviceInstallTitle(cx), Types: []string{".apk"}}, func(files []core.File, err error) {
											if err != nil {
												rd.NotifyDeviceError(err.Error())
												return
											}
											if len(files) > 0 {
												rd.InstallDeviceAPK(files[0])
											}
										})
									},
								},
								motion.MenuItem{
									TestID:   "remote-device-logcat",
									Icon:     lucide.ScrollText,
									TextFunc: func() string { return locales.RemoteDeviceLogcat(cx) },
									OnSelect: rd.OpenLogcat,
								},
							}}
						}},
						core.Show{When: func() bool { return rd.ActiveDeviceWebURL() != "" }, Then: func(cx *core.Scope) core.Node {
							return motion.MenuItem{
								TestID:   "remote-device-web-url",
								Icon:     lucide.Globe,
								TextFunc: func() string { return locales.RemoteDeviceWebUICopy(cx) },
								OnSelect: func() {
									url := core.Untracked(cx, rd.ActiveDeviceWebURL)
									if url != "" {
										cx.SetClipboard(url)
										rd.NotifyCopiedWebURL(url)
									}
								},
							}
						}},
						button(protocol.RemoteDeviceHome, lucide.House, locales.RemoteDeviceHome),
						button(protocol.RemoteDeviceBack, lucide.Undo2, locales.RemoteDeviceBack),
						button(protocol.RemoteDeviceRecents, lucide.SquareStack, locales.RemoteDeviceRecents),
						button(protocol.RemoteDevicePower, lucide.Power, locales.RemoteDevicePower),
						button(protocol.RemoteDeviceVolumeUp, lucide.Volume2, locales.RemoteDeviceVolumeUp),
						button(protocol.RemoteDeviceVolumeDown, lucide.Volume1, locales.RemoteDeviceVolumeDown),
						button(protocol.RemoteDeviceTurn, lucide.RotateCcwSquare, locales.RemoteDeviceTurn),
						button(protocol.RemoteDeviceShake, lucide.Vibrate, locales.RemoteDeviceShake),
					},
				},
				remoteDeviceLogcatDialog(cx, rd),
			}}
		},
	}
}

func remoteDeviceLogcatDialog(cx *core.Scope, rd *state.RemoteDesktopState) core.Node {
	colors := ui.ColorsOf(cx)
	return motion.Dialog{
		TestID:    "remote-device-logcat-dialog",
		Open:      rd.LogcatOpen.Get,
		TitleFunc: func() string { return locales.RemoteDeviceLogcat(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(600, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				rd.LogcatOpen.Set(false)
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1)},
								Children: []core.Node{
									motion.Input{
										TestID:          "remote-device-logcat-package",
										Value:           rd.LogcatPackage.Get,
										OnChange:        rd.LogcatPackage.Set,
										NoAutoCorrect:   true,
										PlaceholderFunc: func() string { return locales.RemoteDeviceLogcatPackage(cx) },
										LabelFunc:       func() string { return locales.RemoteDeviceLogcatPackage(cx) },
										OnSubmit:        func(string) { rd.RefreshLogcat() },
									},
								},
							},
							motion.Action{
								TestID:   "remote-device-logcat-refresh",
								Icon:     lucide.RefreshCw,
								TextFunc: func() string { return locales.RemoteDeviceLogcatRefresh(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								Disabled: rd.LogcatLoading.Get,
								OnPress:  rd.RefreshLogcat,
							},
							motion.IconButton{
								TestID:    "remote-device-logcat-clear",
								Icon:      lucide.Trash,
								Size:      28,
								LabelFunc: func() string { return locales.RemoteDeviceLogcatClear(cx) },
								Disabled:  rd.LogcatLoading.Get,
								OnPress:   rd.ClearLogcat,
							},
						},
					},
					core.Show{
						When: func() bool { return rd.LogcatError.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "remote-device-logcat-error",
								Children: []core.Node{
									theme.Textf(rd.LogcatError.Get, 12, ui.Regular, colors.Danger),
								},
							}
						},
					},
					core.Scroll{
						TestID:    "remote-device-logcat-output",
						Style:     core.Style{MaxHeight: core.Pt(340), MinHeight: core.Pt(160), FlexShrink: core.NoShrink, Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
						StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
						Children: []core.Node{
							core.Show{
								When: rd.LogcatLoading.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style:    core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
										Children: []core.Node{ui.Spinner{Size: 16}},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return rd.LogcatOutput.Get() != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.Text{
												ContentFunc: rd.LogcatOutput.Get,
												Selectable:  core.SelectableOn,
												Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
												StyleFunc:   theme.Colored(colors.Text),
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return theme.Textf(func() string { return locales.RemoteDeviceLogcatEmpty(cx) }, 12, ui.Regular, colors.Muted)
										},
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TestID:   "remote-device-logcat-copy",
								Icon:     lucide.Copy,
								TextFunc: func() string { return locales.ActionCopy(cx) },
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: func() bool { return rd.LogcatOutput.Get() == "" },
								OnPress:  func() { cx.SetClipboard(rd.LogcatOutput.GetUntracked()) },
							},
							motion.Action{
								TestID:   "remote-device-logcat-close",
								TextFunc: func() string { return locales.ActionClose(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { rd.LogcatOpen.Set(false) },
							},
						},
					},
				},
			},
		},
	}
}
