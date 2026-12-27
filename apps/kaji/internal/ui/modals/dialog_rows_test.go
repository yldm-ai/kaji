//go:build !js

package modals

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPromptChoicesAreTypedLetterByLetter types the choices of a prompt's field with the comma and the space between them.
func TestPromptChoicesAreTypedLetterByLetter(t *testing.T) {
	app, st, _, _ := startRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, promptEditorDialog)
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
	app, st, _, _ := startRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, chatSearchDialog)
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
	app, st, _, _ := startRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, arenaLauncherDialog)
	st.Providers.Set([]protocol.ProviderSnapshotEntry{
		{Provider: "demo", Label: "Demo", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "kaji-fast"}}},
		{Provider: "codex", Label: "Codex", Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "gpt-6"}}},
	})
	st.ArenaLauncherOpen.Set(true)
	app.WaitFor("id:arena-slot-slot-1 >> text:demo · kaji-fast", 3*time.Second)
	app.Press("id:arena-slot-slot-1 >> text:Switch Provider")
	app.Settle()
	if !app.Exists("id:arena-slot-slot-1 >> text:codex · gpt-6") {
		t.Error("the lane does not name the agent it was switched to")
	}
}

// TestArenaLanesKeepNamesOfTheirOwn removes the first of two lanes, adds one and switches its agent.
func TestArenaLanesKeepNamesOfTheirOwn(t *testing.T) {
	app, st, _, _ := startRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, arenaLauncherDialog)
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
		app.Press("id:arena-slot-slot-2 >> text:Switch Provider")
		app.Settle()
	}
}

// TestWrittenCommitMessageLeavesWhatWasTyped types a commit message while the one asked for is on its way.
func TestWrittenCommitMessageLeavesWhatWasTyped(t *testing.T) {
	for form, idiom := range map[string]core.Idiom{"desktop": core.IdiomDesktop, "phone": core.IdiomPhone} {
		t.Run(form, func(t *testing.T) {
			app, st, writing, written := startCommit(t, idiom)
			st.Ship.CommitOpen.Set(true)
			app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
			app.Press("id:ship-commit-generate")
			app.WaitUntil(5*time.Second, func() bool { return len(writing) == 1 })
			app.Type(commitMsg, "fix: my own words")
			written <- "feat: written"
			app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:ship-commit-generate") && app.Enabled("id:ship-commit-generate") })
			if got := app.Find(commitMsg).Text; got != "fix: my own words" {
				t.Errorf("the message reads %q", got)
			}
		})
	}
}

// TestNewBotGroupLeavesOutADeletedBot picks two bots, deletes one, and creates the group with the other.
func TestNewBotGroupLeavesOutADeletedBot(t *testing.T) {
	app, st, cl := startPhone(t, core.Size{Width: 390, Height: 844}, 1)
	// The lists the app reads when it connects come with the templates.
	app.WaitUntil(10*time.Second, func() bool { return len(st.Bots.Templates.GetUntracked()) > 0 })
	var ids []string
	for _, name := range []string{"Ada", "Ben"} {
		b, err := cl.CreateBot(t.Context(), protocol.BotCreateRequest{Handle: name, Name: name, Provider: "demo", Model: "kaji-fast"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, b.ID)
	}
	has := func(id string) bool {
		return slices.ContainsFunc(st.Bots.Bots.GetUntracked(), func(b protocol.Bot) bool { return b.ID == id })
	}
	app.WaitUntil(10*time.Second, func() bool { return has(ids[0]) && has(ids[1]) })
	app.Post(func() { st.Bots.NewBotGroupOpen.Set(true) })
	app.WaitFor("id:new-bot-group-name", 3*time.Second)
	app.Type("id:new-bot-group-name", "Reviewers")
	for _, b := range st.Bots.Bots.GetUntracked() {
		if slices.Contains(ids, b.ID) {
			app.Press("id:bot-group-member-" + b.Handle)
		}
	}
	if err := cl.DeleteBot(t.Context(), ids[1], false); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(10*time.Second, func() bool { return !has(ids[1]) })
	app.Settle()
	app.Press("id:new-bot-group-submit")
	app.WaitUntil(10*time.Second, func() bool { return !st.Bots.Busy.GetUntracked() })
	groups := st.Bots.Groups.GetUntracked()
	if i := slices.IndexFunc(groups, func(g protocol.BotGroup) bool { return g.Name == "Reviewers" }); i < 0 || !slices.Equal(groups[i].MemberBotIDs, ids[:1]) {
		t.Errorf("groups = %+v, want one with the bot that is left", groups)
	}
}

// TestSwitchedOffAgentsAreNotOffered has an agent that is installed and switched off, which the host starts no session with.
func TestSwitchedOffAgentsAreNotOffered(t *testing.T) {
	app, st, _, _ := startRefusing(t, core.IdiomDesktop, protocol.MsgCreateSessionReq, func(cx *core.Scope, st *state.AppState) core.Node {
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
	for range 2 {
		app.Press("id:arena-slot-slot-1 >> text:Switch Provider")
		app.Settle()
		if app.Exists("id:arena-slot-slot-1 >> text:/pi · /") {
			t.Fatal("a lane switches to the agent that is switched off")
		}
	}
}
