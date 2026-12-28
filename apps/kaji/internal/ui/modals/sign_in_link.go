package modals

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// signInLinkDialog says where a sign-in returns to and asks for the browser to open it in.
func signInLinkDialog(cx *core.Scope, app *state.AppState) core.Node {
	text := func() string {
		if l := app.SignInLink.Get(); l != nil {
			return locales.SignInReturns(cx, strconv.Itoa(l.Port), l.Computer)
		}
		return ""
	}
	if s := sheetViews.Use(cx); s != nil {
		return s.SignInLink(cx, app, text)
	}
	return motion.AlertDialog{
		TestID: "sign-in-link",
		Open:   func() bool { return app.SignInLink.Get() != nil },
		TitleFunc: func() string {
			if l := app.SignInLink.Get(); l != nil {
				return l.Site
			}
			return ""
		},
		DescriptionFunc: text,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				app.SignInLink.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { app.SignInLink.Set(nil) }},
			{TestID: "sign-in-link-system", TextFunc: func() string { return locales.LinkOpenInSystem(cx) }, Variant: ui.ButtonOutline, OnPress: func() { app.OpenSignIn(false) }},
			{TestID: "sign-in-link-kaji", TextFunc: func() string { return locales.LinkOpenInKaji(cx) }, Variant: ui.ButtonPrimary, OnPress: func() { app.OpenSignIn(true) }},
		},
	}
}
