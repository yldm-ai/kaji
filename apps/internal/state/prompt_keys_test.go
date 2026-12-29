package state

import (
	"maps"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPromptKeys(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Storage: core.NewStore(mapBackend{}), Post: func(func()) {}})
	app := &AppState{Scope: cx}
	sh := &ShellUIState{app: app, ShortcutOverrides: core.NewPersisted(cx, "kaji.shortcutOverrides", map[string]string(nil), core.PersistOptions{})}
	app.Shell = sh
	p := newPromptsState(cx, app)
	p.List.Set([]protocol.SavedPrompt{{Name: "greet", Title: "Say hello"}, {Name: "define"}})
	greet, elsewhere := PromptKeyID("greet"), PromptKeyID("elsewhere")

	if PromptOfKey(greet) != "greet" || PromptOfKey(ActionQuickTask) != "" {
		t.Fatalf("prompts of keys: %q, %q", PromptOfKey(greet), PromptOfKey(ActionQuickTask))
	}
	if a, ok := ShortcutActionByID(greet); !ok || a.Scope != ScopeSystem || a.Default != "" {
		t.Fatalf("action of a prompt's key = %+v, %v", a, ok)
	}
	if ids := sh.PromptKeyIDs(); len(ids) != 0 {
		t.Fatalf("keys nobody set: %v", ids)
	}
	sh.SetShortcut(greet, "mod+alt+g")
	sh.SetShortcut(elsewhere, "mod+alt+e")
	if ids := sh.PromptKeyIDs(); !slices.Equal(ids, []string{elsewhere, greet}) {
		t.Fatalf("keys = %v", ids)
	}
	if keys := p.Keys(); !maps.Equal(keys, map[string]string{greet: "mod+alt+g"}) {
		t.Fatalf("keys of the prompts the host has = %v", keys)
	}
	if a, b := p.KeyTitle(greet), p.KeyTitle(elsewhere); a != "Say hello" || b != "/elsewhere" {
		t.Fatalf("titles = %q, %q", a, b)
	}

	// Neither a prompt nor an action of Kaji gets a key that the other has.
	for _, c := range []struct{ id, combo, want string }{
		{PromptKeyID("define"), "mod+alt+g", greet},
		{greet, "mod+alt+g", ""},
		{"theme.cycle", "MOD+ALT+E", elsewhere},
		{greet, "mod+k", "command-center.toggle"},
	} {
		if got := sh.ShortcutConflict(c.id, c.combo); got != c.want {
			t.Errorf("%s with %s conflicts with %q, want %q", c.id, c.combo, got, c.want)
		}
	}
	sh.SetShortcut(greet, "")
	if ids := sh.PromptKeyIDs(); !slices.Equal(ids, []string{elsewhere}) {
		t.Fatalf("keys after one was taken away = %v", ids)
	}
}

func TestPromptUseValues(t *testing.T) {
	form := PromptForm{Prompt: protocol.SavedPrompt{Fields: []protocol.PromptField{{Name: "who", Default: "Ada"}, {Name: "tone", Default: "warm"}, {Name: "shots", Type: protocol.PromptFieldImage}}}}
	use := protocol.PromptUse{WorkspaceID: "w1", Fields: map[string]string{"who": "Bob", "shots": "a.png", "gone": "x"}}
	if got, want := form.UseValues(use, "w1"), map[string]string{"who": "Bob", "tone": "warm", "shots": "a.png"}; !maps.Equal(got, want) {
		t.Errorf("values = %v, want %v", got, want)
	}
	if got := form.UseValues(use, "w2")["shots"]; got != "" {
		t.Errorf("a file of another workspace = %q", got)
	}
}

func TestPromptUsesRequest(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	app := &AppState{Scope: cx, Workspaces: core.NewSignalFunc(cx, []protocol.Workspace{{ID: "w1", ProjectID: "p1"}, {ID: "w2", ProjectID: "p1"}, {ID: "w3"}}, nil)}
	p := &PromptsState{app: app}
	for _, c := range []struct {
		scope      protocol.PromptScope
		ws, wanted string
	}{
		{protocol.PromptScopeRepo, "w1", "p1"},
		{protocol.PromptScopeRepo, "w2", "p1"},
		{protocol.PromptScopeRepo, "w3", "w3"},
		{protocol.PromptScopeDaemon, "w1", ""},
	} {
		want := protocol.PromptUsesRequest{Name: "greet", Scope: c.scope, Repository: c.wanted}
		if got := p.usesRequest(protocol.SavedPrompt{Name: "greet", Scope: c.scope}, c.ws); got != want {
			t.Errorf("a %s prompt in %s = %+v, want %+v", c.scope, c.ws, got, want)
		}
	}
}
