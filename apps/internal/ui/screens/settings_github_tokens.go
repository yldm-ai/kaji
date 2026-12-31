package screens

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func settingsGitHubTokens(cx *core.Scope, app *state.AppState) core.Node {
	list := core.NewSignalFunc(cx, []protocol.GitHubTokenInfo(nil), nil)
	label := core.NewSignal(cx, "")
	value := core.NewSignal(cx, "")
	adding := core.NewSignal(cx, false)
	load := func(ctx context.Context, cl *client.Client) ([]protocol.GitHubTokenInfo, error) {
		return cl.GitHubTokens(ctx)
	}
	reload := func() { hostRead(app, load, list.Set) }
	forget := func() {
		label.Set("")
		value.Set("")
		adding.Set(false)
	}
	hostLoad(cx, app, func() {
		list.Set(nil)
		// A token typed for one computer is not for the next.
		forget()
	}, load, list.Set)
	can := func() bool { return app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage) }
	return motion.FormSection{TestID: "settings-github-token-pool", TitleFunc: func() string { return locales.GithubTokensTitle(cx) }, FooterFunc: func() string {
		return locales.GithubTokensNote(cx)
	}, Children: []core.Node{
		core.Each(list.Get, func(t protocol.GitHubTokenInfo) string { return t.ID }, func(cx *core.Scope, item func() protocol.GitHubTokenInfo, _ func() int) core.Node {
			t := item()
			return motion.FormRow{TestID: "settings-github-token-" + t.ID, Icon: lucide.Lock, Title: t.ID, DetailFunc: func() string { return t.Label }, Control: core.Show{When: can, Then: func(cx *core.Scope) core.Node {
				return motion.IconButton{TestID: "settings-github-token-remove-" + t.ID, Icon: lucide.Trash, Size: 24, LabelFunc: func() string { return locales.GithubTokensRemove(cx) }, OnPress: func() { app.RemoveGitHubToken(t.ID, reload) }}
			}}}
		}),
		core.Show{When: func() bool { return adding.Get() && can() }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.Symmetric(10, 12), Gap: 8}, Children: []core.Node{motion.Input{TestID: "settings-github-token-label", Value: label.Get, OnChange: label.Set, PlaceholderFunc: func() string { return locales.GithubTokensLabel(cx) }, LabelFunc: func() string { return locales.GithubTokensLabel(cx) }}, motion.Input{NoAutoCorrect: true, AutoCapitalize: core.AutoCapitalizeNone, TestID: "settings-github-token-value", Value: value.Get, OnChange: value.Set, Masked: true, PlaceholderFunc: func() string { return locales.GithubTokensValue(cx) }, LabelFunc: func() string { return locales.GithubTokensValue(cx) }}, motion.Action{TestID: "settings-github-token-save", TextFunc: func() string { return locales.GithubTokensAdd(cx) }, OnPress: func() {
				app.AddGitHubToken(label.GetUntracked(), value.GetUntracked(), func() { forget(); reload() })
			}}, motion.Action{TestID: "settings-github-token-cancel", TextFunc: func() string { return locales.ActionCancel(cx) }, Variant: ui.ButtonOutline, OnPress: forget}}}
		}},
		core.Show{When: func() bool { return !adding.Get() && can() }, Then: func(cx *core.Scope) core.Node {
			return motion.FormRow{TestID: "settings-github-token-add", Icon: lucide.Plus, TitleFunc: func() string { return locales.GithubTokensAdd(cx) }, OnPress: func() { adding.Set(true) }}
		}},
	}}
}
