//go:build !js

package modals

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPromptChoicesAreTypedLetterByLetter types the choices of a prompt's field with the comma and the space between them.
func TestPromptChoicesAreTypedLetterByLetter(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, promptEditorDialog)
	st.Prompts.Editor.Set(&protocol.SavedPrompt{Name: "deploy", Fields: []protocol.PromptField{{Name: "where", Type: protocol.PromptFieldSelect, Options: []string{"test"}}}})
	app.WaitFor("id:prompt-editor-field-options-0", 3*time.Second)
	for _, r := range ", live site" {
		app.Type("id:prompt-editor-field-options-0", string(r))
	}
	if got := app.Find("id:prompt-editor-field-options-0").Text; got != "test, live site" {
		t.Errorf("the field reads %q", got)
	}
}

// TestChatSearchSuggestionKeepsTheWordsBefore writes a word before the field that is completed, whose suggestion stays the same.
func TestChatSearchSuggestionKeepsTheWordsBefore(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, chatSearchDialog)
	st.ChatSearchOpen.Set(true)
	st.ChatSearchQuery.Set("status:ru")
	app.WaitFor("id:chat-search-suggest-status:running", 3*time.Second)
	st.ChatSearchQuery.Set("login status:ru")
	app.Settle()
	app.Press("id:chat-search-suggest-status:running")
	app.Settle()
	if got := st.ChatSearchQuery.GetUntracked(); got != "login status:running " {
		t.Errorf("the suggestion made the query %q", got)
	}
}

// TestSuggestionsAfterALetterWhoseLastByteLooksLikeASpace completes a value that ends in à, whose last byte alone is a no-break space.
func TestSuggestionsAfterALetterWhoseLastByteLooksLikeASpace(t *testing.T) {
	if got := formdata.ChatSearchSuggestions("label:à", nil, []string{"à revoir"}); len(got) != 1 {
		t.Errorf("suggestions = %+v, want the label", got)
	}
}

// TestArenaLaneShowsItsProvider switches a lane to another agent.
func TestArenaLaneShowsItsProvider(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, arenaLauncherDialog)
	st.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "demo", Label: "Demo", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "kaji-fast"}}},
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "gpt-6", IsDefault: true}}},
		{Provider: "claude", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "opus", IsDefault: true}}},
	})
	st.ArenaLauncherOpen.Set(true)
	app.WaitFor("id:arena-slot-slot-1 >> text:codex · gpt-6", 3*time.Second)
	if a, b := app.Find("id:arena-model-slot-1").Props.Label, app.Find("id:arena-model-slot-2").Props.Label; a == "" || a == b {
		t.Errorf("the models of two lanes are called %q and %q", a, b)
	}
	app.Press("id:arena-model-slot-1")
	app.WaitFor("id:arena-option-claude-opus", 3*time.Second)
	app.Press("id:arena-option-claude-opus")
	st.Providers.Set(append([]protocol.ProviderSnapshotEntry(nil), st.Providers.GetUntracked()...))
	app.Settle()
	if !app.Exists("id:arena-slot-slot-1 >> text:claude · opus") {
		t.Error("the lane does not name the agent it was switched to")
	}
	if !app.Exists("id:arena-slot-slot-2 >> text:codex · gpt-6") {
		t.Fatal("switching the first lane also changed the second")
	}
	if app.Exists("id:arena-setup-agent") {
		t.Fatal("a configured lane still needs setup")
	}

}

// TestArenaLanesKeepNamesOfTheirOwn removes the first of two lanes, adds one and switches its agent.
func TestArenaLanesKeepNamesOfTheirOwn(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, arenaLauncherDialog)
	st.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "codex", Enabled: true, Status: protocol.ProviderStatusReady},
		{Provider: "claude", Enabled: true, Status: protocol.ProviderStatusReady},
	})
	st.ArenaLauncherOpen.Set(true)
	app.WaitFor("id:arena-slot-slot-1", 3*time.Second)
	app.Press("id:arena-slot-slot-1 >> label:Remove lane")
	app.Settle()
	app.Press("id:btn-arena-add-slot")
	app.Settle()
	for range 2 {
		if !app.Exists("id:arena-slot-slot-2 >> text:/Lane B/") || !app.Exists("id:arena-slot-slot-3 >> text:/Lane A/") {
			t.Fatal("two lanes have the same name")
		}
		app.Press("id:arena-model-slot-2")
		app.Press("id:arena-option-claude-")
		app.Settle()
	}
}

// TestSwitchedOffAgentsAreNotOffered has an agent that is installed and switched off, which the host starts no session with.
func TestSwitchedOffAgentsAreNotOffered(t *testing.T) {
	app, st, _, _ := modalstest.StartRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, func(cx *core.Scope, st *state.AppState) core.Node {
		return core.Group{newWorkspaceDialog(cx, st), arenaLauncherDialog(cx, st), promptEditorDialog(cx, st)}
	})
	models := []protocol.AgentModelDefinition{{ID: "one", Label: "One"}}
	st.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, Models: models},
		{Provider: "pi", Label: "Pi agent", Status: protocol.ProviderStatusReady, Models: models},
	})
	app.Settle()
	core.Untracked(st.Scope, func() bool {
		if got := formdata.ShareProviders(st); len(got) != 1 || got[0].Value != "codex" {
			t.Errorf("sharing offers %+v", got)
		}
		if got := formdata.ModelBrowserEntries(st, ""); len(got) != 1 || got[0].ProviderID != "codex" {
			t.Errorf("the model browser offers %+v", got)
		}
		if ready, all := formdata.ReadyProviders(st); ready != 1 || all != 2 {
			t.Errorf("%d of %d agents are ready", ready, all)
		}
		return true
	})
	offered := func(field string) {
		t.Helper()
		app.WaitFor(field, 3*time.Second)
		before := len(app.Query("text:/Codex/"))
		app.Press(field)
		app.WaitUntil(3*time.Second, func() bool { return len(app.Query("text:/Codex/")) > before })
		if app.Exists("text:/Pi agent/") {
			t.Errorf("%s offers the agent that is switched off", field)
		}
		app.Key("Escape")
	}
	st.NewWorkspaceOpen.Set(true)
	offered("id:new-ws-provider")
	st.NewWorkspaceOpen.Set(false)
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	st.Prompts.Editor.Set(&protocol.SavedPrompt{Name: "deploy"})
	offered("id:prompt-editor-provider")
	st.Prompts.Editor.Set(nil)
	app.WaitForGone("id:prompt-editor-dialog", 3*time.Second)

	st.ArenaLauncherOpen.Set(true)
	app.WaitFor("id:arena-slot-slot-1", 3*time.Second)
	app.Press("id:arena-model-slot-1")
	app.WaitFor("id:arena-option-codex-one", 3*time.Second)
	if app.Exists("id:arena-option-pi-one") {
		t.Fatal("the lane offers a switched-off agent")
	}
	app.Press("id:arena-option-codex-one")
	app.WaitFor("id:arena-slot-slot-1 >> text:codex · one", 3*time.Second)

}

func TestArenaNeedsAReadyAgent(t *testing.T) {
	app := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFetchWorkspacesReq, []protocol.Workspace{{ID: "api", Title: "API"}})
	}, arenaLauncherDialog)
	st := app.State
	st.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "demo", Enabled: true, Status: protocol.ProviderStatusReady}})
	st.ArenaLauncherOpen.Set(true)
	app.WaitFor("id:arena-launch-submit", 3*time.Second)
	app.WaitFor("id:arena-setup-agent", 3*time.Second)
	app.WaitFor("id:arena-base-api", 3*time.Second)
	app.Type("id:arena-prompt-input", "Check the build")
	if app.Enabled("id:arena-launch-submit") {
		t.Fatal("dispatched without a configured agent")
	}
	st.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Enabled: true, Status: protocol.ProviderStatusReady}})
	app.WaitFor("id:arena-slot-slot-2 >> text:/codex/", 3*time.Second)
	if !app.Enabled("id:arena-launch-submit") {
		t.Fatal("available agent did not enable launch")
	}
}

func TestArenaChecksStayWithTheirBase(t *testing.T) {
	const wait = 5 * time.Second
	bases := []protocol.Workspace{
		{ID: "api", ProjectID: "a", Title: "API"},
		{ID: "web", ProjectID: "b", Title: "Web"},
		{ID: "lane", ProjectID: "a", Title: "Trial", ArenaGroupID: "trial", CreatedAt: time.Now(), ArenaCheck: &protocol.ArenaCheck{Command: "go test ./..."}},
	}
	a := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgFetchWorkspacesReq, bases) }, arenaLauncherDialog)
	st := a.State
	a.WaitUntil(wait, func() bool { return len(st.Workspaces.GetUntracked()) == len(bases) })
	info := st.ServerInfo.GetUntracked()
	info.Features.ArenaChecks = true
	st.ServerInfo.Set(info)
	st.SelectedWorkspaceID.Set("lane")
	st.ArenaLauncherOpen.Set(true)
	a.WaitFor("id:arena-base-api", wait)
	a.Press("id:arena-base-api")
	a.WaitFor("id:arena-check-input", wait)
	if got := a.Find("id:arena-check-input").Text; got != "go test ./..." {
		t.Fatalf("project default = %q", got)
	}
	a.Type("id:arena-prompt-input", "Check the build")
	a.Press("id:arena-base-web")
	if got := a.Find("id:arena-check-input").Text; got != "" {
		t.Fatalf("API command leaked into Web: %q", got)
	}
	a.Type("id:arena-check-input", "npm test")
	a.Press("id:arena-base-api")
	a.Clear("id:arena-check-input")
	a.Press("id:arena-launch-cancel")
	a.WaitForGone("id:arena-check-input", wait)
	st.ArenaLauncherOpen.Set(true)
	a.WaitFor("id:arena-check-input", wait)
	if got := a.Find("id:arena-check-input").Text; got != "" {
		t.Fatalf("an explicitly cleared command came back: %q", got)
	}
	a.Press("id:arena-base-web")
	if got := a.Find("id:arena-check-input").Text; got != "npm test" {
		t.Fatalf("lost the Web command: %q", got)
	}
	st.Workspaces.Set(bases[:1])
	a.WaitForGone("id:arena-base-web", wait)
	if a.Enabled("id:arena-launch-submit") {
		t.Fatal("a missing base silently retargeted the draft")
	}
	a.Press("id:arena-base-api")
	if !a.Enabled("id:arena-launch-submit") {
		t.Fatal("launch stayed disabled after choosing a valid base")
	}
}

func TestArenaFindsBasesByBranch(t *testing.T) {
	const wait = 5 * time.Second
	bases := []protocol.Workspace{
		{ID: "main", Title: "API", Branch: "main"}, {ID: "fix", Title: "API", Branch: "fix/checkout"},
		{ID: "web", Title: "Web"}, {ID: "docs", Title: "Docs"},
	}
	a := fakehost.Start(t, func(h *fakehost.Host) { h.Always(protocol.MsgFetchWorkspacesReq, bases) }, arenaLauncherDialog)
	a.State.ArenaLauncherOpen.Set(true)
	a.WaitFor("id:arena-base-picker", wait)
	a.Press("id:arena-base-picker")
	a.WaitFor("id:arena-base-main", wait)
	a.Type("label:Search", "checkout")
	a.WaitForGone("id:arena-base-main", wait)
	a.WaitFor("id:arena-base-fix", wait)
	a.Press("id:arena-base-fix")
	a.WaitFor("id:arena-base-picker >> text:/fix.checkout/", wait)
	if a.Enabled("id:arena-launch-submit") {
		t.Fatal("empty prompt allowed a launch")
	}
}
