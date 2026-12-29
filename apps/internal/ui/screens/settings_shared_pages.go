package screens

import (
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsSharedPages is Settings → Shared pages: everything the computer shares, with a way to stop it, and the server it is shared on.
func settingsSharedPages(cx *core.Scope, app *state.AppState) core.Node {
	server := func() string { return app.SharedPages.List.Get().Server }
	stopping := core.NewSignalFunc(cx, (*protocol.SharedPage)(nil), nil)
	// A question about a page of one computer must not be answered on the next.
	cx.Effect(func() {
		app.ActiveHostID.Get()
		cx.Untrack(func() { stopping.Set(nil) })
	})
	// Views change without a word from the server, so they are read again when the page opens.
	app.SharedPages.Refresh()
	return core.View{Style: core.Style{Gap: 20}, Children: []core.Node{
		core.Show{When: func() bool { return server() != "" }, Then: func(cx *core.Scope) core.Node { return sharedPageList(cx, app, stopping) }},
		sharedPageServer(cx, app, server),
		sharedPageStopDialog(cx, app, stopping),
	}}
}

func sharedPageTitle(cx *core.Scope, p protocol.SharedPage) string {
	if p.Title == "" {
		return locales.SharedPagesElsewhere(cx)
	}
	return p.Title
}

func sharedPageList(cx *core.Scope, app *state.AppState, stopping *core.Signal[*protocol.SharedPage]) core.Node {
	pages := func() []protocol.SharedPage { return app.SharedPages.List.Get().Pages }
	problem := func() string {
		if p := app.SharedPages.List.Get().Problem; p != nil {
			return state.SharedPageProblem(cx, p)
		}
		return ""
	}
	detail := func(p protocol.SharedPage) string {
		if p.Removed {
			return locales.SharedPagesTakenDown(cx)
		}
		var parts []string
		// What the daemon remembers has no views.
		if problem() == "" {
			parts = append(parts, locales.SharedPagesViews(cx, p.Views))
		}
		parts = append(parts, reviewdata.SharedUntil(cx, p.ExpiresAt))
		if p.Passcode {
			parts = append(parts, locales.SharedPagesPasscode(cx))
		}
		return strings.Join(parts, " · ")
	}
	return motion.FormSection{TestID: "shared-pages", TitleFunc: sectionTitle(cx, locales.SharedPagesTitle), Children: []core.Node{
		core.Show{When: func() bool { return problem() != "" }, Then: func(*core.Scope) core.Node {
			return motion.FormRow{TestID: "shared-pages-problem", Icon: lucide.CloudOff, TitleFunc: problem}
		}},
		core.Show{When: func() bool { return len(pages()) == 0 && problem() == "" }, Then: func(cx *core.Scope) core.Node {
			return motion.FormRow{TestID: "shared-pages-empty", Icon: lucide.Share2, TitleFunc: func() string { return locales.SharedPagesEmpty(cx) }}
		}},
		core.Each(pages, func(p protocol.SharedPage) string { return p.ID }, func(cx *core.Scope, item func() protocol.SharedPage, _ func() int) core.Node {
			id, now := core.Untracked(cx, item).ID, func() protocol.SharedPage { return core.Untracked(cx, item) }
			icon := func(name string, icon func() *core.SVG, label func(*core.Scope) string, press func()) core.Node {
				return motion.IconButton{TestID: "shared-page-" + name + "-" + id, Icon: icon, Size: 24, LabelFunc: func() string { return label(cx) }, OnPress: press}
			}
			return motion.FormRow{
				TestID:     "shared-page-" + id,
				Icon:       lucide.ChartColumn,
				TitleFunc:  func() string { return sharedPageTitle(cx, item()) },
				DetailFunc: func() string { return detail(item()) },
				Control: core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
					core.Show{When: func() bool { return !item().Removed }, Then: func(cx *core.Scope) core.Node {
						return core.Group{
							icon("copy", lucide.Copy, locales.SharedPagesCopy, func() { reviewdata.CopySharedAddress(cx, app, now().Address) }),
							icon("open", lucide.ExternalLink, locales.SharedPagesOpen, func() { app.OpenWebLink(now().Address) }),
						}
					}},
					icon("stop", lucide.Trash, locales.SharedPagesStop, func() { p := now(); stopping.Set(&p) }),
				}},
			}
		}),
	}}
}

func sharedPageStopDialog(cx *core.Scope, app *state.AppState, stopping *core.Signal[*protocol.SharedPage]) core.Node {
	// The title stays while the dialog closes.
	title := ""
	return motion.AlertDialog{
		TestID: "shared-page-stop-dialog",
		Open:   func() bool { return stopping.Get() != nil },
		TitleFunc: func() string {
			if p := stopping.Get(); p != nil {
				title = sharedPageTitle(cx, *p)
			}
			return locales.SharedPagesStopTitle(cx, title)
		},
		DescriptionFunc: func() string { return locales.SharedPagesStopDetail(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				stopping.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{TestID: "shared-page-stop-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { stopping.Set(nil) }},
			{TestID: "shared-page-stop-confirm", TextFunc: func() string { return locales.SharedPagesStop(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() {
				if p := stopping.GetUntracked(); p != nil {
					stopping.Set(nil)
					app.SharedPages.Stop(p.ID, func() {})
				}
			}},
		},
	}
}

// sharedPageServer sets the server and the key for it. The key is never shown again.
func sharedPageServer(cx *core.Scope, app *state.AppState, server func() string) core.Node {
	editing, busy := core.NewSignal(cx, false), core.NewSignal(cx, false)
	address, key := core.NewSignal(cx, ""), core.NewSignal(cx, "")
	// left is what to do again once the person lets the pages on the old server be.
	left := core.NewSignalFunc(cx, (*protocol.SharedPageServerRequest)(nil), nil)
	shut := func() {
		editing.Set(false)
		address.Set("")
		key.Set("")
	}
	// visit changes with the computer, whose late answer must not touch what the page has for the next.
	visit := 0
	// What was typed and asked for one computer does not belong to the next.
	cx.Effect(func() {
		app.ActiveHostID.Get()
		cx.Untrack(func() {
			visit++
			shut()
			left.Set(nil)
			busy.Set(false)
		})
	})
	send := func(req protocol.SharedPageServerRequest) {
		if busy.GetUntracked() {
			return
		}
		busy.Set(true)
		at := visit
		app.SharedPages.SetServer(req, func(err error) {
			if at != visit {
				if err != nil {
					app.NotifyError(state.SharedPageProblem(cx, err))
				}
				return
			}
			busy.Set(false)
			switch {
			case errors.Is(err, &protocol.SharedPageError{Code: protocol.SharedPageErrInUse}):
				left.Set(&req)
			case err != nil:
				app.NotifyError(state.SharedPageProblem(cx, err))
			default:
				shut()
			}
		})
	}
	edit := func() {
		address.Set(core.Untracked(cx, server))
		editing.Set(true)
	}
	// The key the computer has is good for the address it has.
	kept := func() bool { return server() != "" && strings.TrimSpace(address.Get()) == server() }
	notReady := func() bool {
		return busy.Get() || strings.TrimSpace(address.Get()) == "" || strings.TrimSpace(key.Get()) == "" && !kept()
	}
	save := func() {
		if !core.Untracked(cx, notReady) {
			send(protocol.SharedPageServerRequest{Address: strings.TrimSpace(address.GetUntracked()), Key: strings.TrimSpace(key.GetUntracked())})
		}
	}
	may := app.SharedPages.CanSetServer
	input := func(id string, value *core.Signal[string], masked bool, label func() string) core.Node {
		return motion.Input{TestID: "shared-pages-" + id, Value: value.Get, OnChange: value.Set, OnSubmit: func(string) { save() }, Masked: masked, NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, PlaceholderFunc: label, LabelFunc: label}
	}
	return core.Group{
		motion.FormSection{TestID: "shared-pages-server", TitleFunc: sectionTitle(cx, locales.SharedPagesServer), FooterFunc: func() string { return locales.SharedPagesFooter(cx) }, Children: []core.Node{
			core.Show{When: editing.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{TestID: "shared-pages-form", Style: core.Style{Padding: core.Symmetric(10, 12), Gap: 8}, Children: []core.Node{
					input("address", address, false, func() string { return locales.SharedPagesAddress(cx) }),
					input("key", key, true, func() string {
						if kept() {
							return locales.SharedPagesKeyKept(cx)
						}
						return locales.SharedPagesKey(cx)
					}),
					core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 6}, Children: []core.Node{
						motion.Action{TestID: "shared-pages-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: shut},
						motion.Action{TestID: "shared-pages-save", TextFunc: func() string { return locales.ActionSave(cx) }, Variant: ui.ButtonPrimary, Size: ui.SizeSmall, Disabled: notReady, OnPress: save},
					}},
				}}
			}, Else: func(cx *core.Scope) core.Node {
				return core.Show{When: func() bool { return server() != "" }, Then: func(cx *core.Scope) core.Node {
					return motion.FormRow{TestID: "shared-pages-address-row", Icon: lucide.Server, TitleFunc: server, Control: core.Show{When: may, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4}, Children: []core.Node{
							motion.IconButton{TestID: "shared-pages-edit", Icon: lucide.Pencil, Size: 24, LabelFunc: func() string { return locales.SharedPagesSetServer(cx) }, OnPress: edit},
							motion.IconButton{TestID: "shared-pages-remove", Icon: lucide.Trash, Size: 24, LabelFunc: func() string { return locales.ActionDelete(cx) }, OnPress: func() { send(protocol.SharedPageServerRequest{}) }},
						}}
					}}}
				}, Else: func(cx *core.Scope) core.Node {
					return core.Show{When: may, Then: func(cx *core.Scope) core.Node {
						return motion.FormRow{TestID: "shared-pages-add", Icon: lucide.Plus, TitleFunc: func() string { return locales.SharedPagesSetServer(cx) }, OnPress: edit}
					}, Else: func(cx *core.Scope) core.Node {
						return motion.FormRow{TestID: "shared-pages-none", Icon: lucide.Server, TitleFunc: func() string { return locales.SharedPagesNoServer(cx) }}
					}}
				}}
			}},
		}},
		motion.AlertDialog{TestID: "shared-pages-forget-dialog", Open: func() bool { return left.Get() != nil }, TitleFunc: func() string { return locales.SharedPagesForgetTitle(cx) }, DescriptionFunc: func() string { return locales.SharedPagesForgetDetail(cx) },
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					left.Set(nil)
				}
			},
			Actions: []ui.AlertAction{
				{TestID: "shared-pages-forget-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { left.Set(nil) }},
				{TestID: "shared-pages-forget-confirm", TextFunc: func() string { return locales.SharedPagesForget(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() {
					if req := left.GetUntracked(); req != nil {
						left.Set(nil)
						again := *req
						again.Forget = true
						send(again)
					}
				}},
			}},
	}
}
