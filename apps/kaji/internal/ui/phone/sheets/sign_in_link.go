package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// SignInLinkSheet is signInLinkDialog on a phone.
func SignInLinkSheet(cx *core.Scope, app *state.AppState, text func() string) core.Node {
	open := func() bool { return app.SignInLink.Get() != nil }
	text = whileOpen(cx, open, text)
	site := whileOpen(cx, open, func() string {
		if l := app.SignInLink.Get(); l != nil {
			return l.Site
		}
		return ""
	})
	return phone.Sheet{TestID: "sign-in-link", Open: open, OnClose: func() { app.SignInLink.Set(nil) }, Title: site, Children: []core.Node{phone.Pad(12,
		confirmText(cx, text),
		core.Show{When: func() bool { return cx.Env().HasWebView() && app.SelectedWorkspaceID.Get() != "" }, Then: func(cx *core.Scope) core.Node {
			return phone.Button{TestID: "sign-in-link-kaji", Kind: phone.Primary, Text: func() string { return locales.LinkOpenInKaji(cx) }, OnPress: func() { app.OpenSignIn(true) }}
		}},
		phone.Button{TestID: "sign-in-link-system", Text: func() string { return locales.LinkOpenInSystem(cx) }, OnPress: func() { app.OpenSignIn(false) }},
	)}}
}
