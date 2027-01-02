//go:build !js && !ios && !android

package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-onegit/gitview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnotherRepositoryHasAViewOfItsOwn goes to the repository of another workspace, whose view takes over nothing of the last one's.
func TestAnotherRepositoryHasAViewOfItsOwn(t *testing.T) {
	var show func(id string)
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		p := newRepositoryPane(cx, s)
		show = func(id string) {
			p.open.Set(&openRepository{workspace: protocol.Workspace{ID: id}, view: gitview.New(gitview.Options{Dispatch: s.Scope.Post})})
		}
		show("a")
		return p.node(cx)
	})
	r.WaitFor("id:pane-repository >> role:button >> nth=0", 3*time.Second)
	r.Settle()
	first := map[any]bool{}
	for _, v := range r.Query("id:pane-repository >> role:button") {
		first[v.ID] = true
	}
	if len(first) == 0 {
		t.Fatal("the view has no buttons")
	}
	r.Post(func() { show("b") })
	r.Settle()
	for _, v := range r.Query("id:pane-repository >> role:button") {
		if first[v.ID] {
			t.Errorf("the button at %v is the last repository's", v.Frame)
		}
	}
}

// TestTheRepositoryIsInTheLanguageOfTheApp opens a repository while the app follows the language of the computer, and then picks another one in the settings.
func TestTheRepositoryIsInTheLanguageOfTheApp(t *testing.T) {
	var p *repositoryPane
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		cx.Effect(func() { cx.SetLocale(s.LanguagePref.Get()) })
		p = newRepositoryPane(cx, s)
		p.start(cx, protocol.Workspace{ID: "ws", Cwd: "/kaji"})
		return p.node(cx)
	}, nsgotest.Locale("ja"))
	// The host has no repository to answer with, so of the view only its menu shows.
	r.WaitFor(`label:"リポジトリの操作"`, 3*time.Second)
	language := func() string { return *p.open.GetUntracked().host.language.Load() }
	if got := language(); got != "ja" {
		t.Errorf("the host's own errors are in %q, want ja", got)
	}
	r.Post(func() { _ = r.State.LanguagePref.Set("en") })
	r.Settle()
	// The menu takes its name as it is built.
	open := p.open.GetUntracked()
	r.Post(func() { p.open.Set(nil) })
	r.Settle()
	r.Post(func() { p.open.Set(open) })
	r.WaitFor(`label:"Repository Actions"`, 3*time.Second)
	if got := language(); got != "en" {
		t.Errorf("the host's own errors are in %q, want en", got)
	}
}
