package modals

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newGitHubImport(cx *core.Scope, app *state.AppState, open ...func() bool) *formdata.GitHubImport {
	g := &formdata.GitHubImport{
		App: app, Cx: cx,
		Status:   core.NewSignalFunc(cx, protocol.GitHubStatus{}, nil),
		Loaded:   core.NewSignal(cx, false),
		Failed:   core.NewSignal(cx, ""),
		Busy:     core.NewSignal(cx, false),
		ClientID: core.NewSignal(cx, ""),
		Query:    core.NewSignal(cx, ""),
		Chose:    core.NewSignal(cx, ""),
		Owner:    core.NewSignal(cx, ""),
	}
	if len(open) > 0 {
		g.Open = open[0]
	}
	// Only a sign-in that begins or ends searches again: each error below reads the status anew, which would otherwise repeat the search that failed.
	g.Repos, g.SearchAgain = shellkit.SearchGitHubRepos(cx, app, g.Query.Get, g.Owner.Get, core.NewMemo(cx, func() bool { return g.Showing() && g.Status.Get().Connected }).Get)
	cx.Effect(func() {
		showing := g.Showing()
		app.ActiveHostID.Get()
		cx.Untrack(func() {
			g.Stop()
			if !showing {
				return
			}
			g.Loaded.Set(false)
			g.Status.Set(protocol.GitHubStatus{})
			g.Chose.Set("")
			g.Call(func(context.Context, *client.Client) error { return nil })
		})
	})
	// The host forgets a token that GitHub no longer accepts, so its sign-in has changed.
	cx.Effect(func() {
		if g.Repos().Err != nil {
			cx.Untrack(func() { g.Call(func(context.Context, *client.Client) error { return nil }) })
		}
	})
	// A host without the feature has no such tab.
	cx.Effect(func() {
		if app.ConnStatus.Get() == "connected" && !app.ServerInfo.Get().Features.ProjectImport && app.Shell.AddProjectTab.Get() == state.AddProjectGitHub {
			app.Shell.AddProjectTab.Set(state.AddProjectFolder)
		}
	})
	cx.Cleanup(g.Stop)
	return g
}
