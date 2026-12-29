//go:build !js

package server

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPromptHistory keeps what a person ran a prompt with or put into a message, and nothing of what only reads or fails.
func TestPromptHistory(t *testing.T) {
	ctx, rt := newReadTest(t)
	cl := rt.owner
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "History"})
	if err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID
	for _, sp := range []protocol.SavedPrompt{
		{Name: "greet", Body: "Greet {{who}}.", Fields: []protocol.PromptField{{Name: "who", Required: true}}},
		{Name: "plain", Body: "Say hello."},
	} {
		if _, err := cl.UpsertPrompt(ctx, sp); err != nil {
			t.Fatal(err)
		}
	}
	history := func(name string) []protocol.PromptUse {
		t.Helper()
		uses, err := cl.PromptUses(ctx, protocol.PromptUsesRequest{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return uses
	}
	who := func(name string) map[string]string { return map[string]string{"who": name} }

	ada, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "greet", WorkspaceID: wsID, NewSession: true, Fields: who("Ada"), Defaults: protocol.PromptRunSettings{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "plain", SessionID: ada.Session.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "greet", SessionID: ada.Session.ID}); err == nil {
		t.Fatal("a run without a required field succeeded")
	}
	render := protocol.PromptRenderRequest{Name: "greet", WorkspaceID: wsID, Fields: who("Bob")}
	if _, err := cl.RenderPrompt(ctx, render); err != nil {
		t.Fatal(err)
	}
	render.Keep = true
	if _, err := rt.viewer.RenderPrompt(ctx, render); err != nil {
		t.Fatal(err)
	}
	if uses := history("greet"); len(uses) != 1 || uses[0].Fields["who"] != "Ada" || uses[0].SessionID != ada.Session.ID || uses[0].SessionTitle != ada.Session.Title || uses[0].WorkspaceID != wsID {
		t.Fatalf("history = %+v", uses)
	}
	if uses := history("plain"); len(uses) != 0 {
		t.Fatalf("history of a prompt without fields = %+v", uses)
	}
	if _, err := cl.RenderPrompt(ctx, render); err != nil {
		t.Fatal(err)
	}
	uses := history("greet")
	if len(uses) != 2 || uses[0].Fields["who"] != "Bob" || uses[0].SessionID != "" {
		t.Fatalf("history = %+v", uses)
	}

	if seen, err := rt.viewer.PromptUses(ctx, protocol.PromptUsesRequest{Name: "greet"}); err != nil || len(seen) != 2 {
		t.Fatalf("a viewer sees %+v, %v", seen, err)
	}
	if err := rt.viewer.ForgetPromptUses(ctx, "greet", ""); err == nil {
		t.Fatal("a viewer emptied the history")
	}
	if err := cl.ForgetPromptUses(ctx, "greet", uses[0].ID); err != nil {
		t.Fatal(err)
	}
	if left := history("greet"); len(left) != 1 || left[0].ID != uses[1].ID {
		t.Fatalf("history = %+v", left)
	}
	if err := cl.DeletePrompt(ctx, "greet"); err != nil {
		t.Fatal(err)
	}
	if left := history("greet"); len(left) != 0 {
		t.Fatalf("the history outlived its prompt: %+v", left)
	}
}

// TestPromptHistoryOfARepository keeps what a repository's prompt was filled in with to its repository. A client that does not say which prompt it means gets the uses of all prompts of the name, as before.
func TestPromptHistoryOfARepository(t *testing.T) {
	ctx, rt := newReadTest(t)
	cl := rt.owner
	workspace := func(title string, prompt bool) protocol.Workspace {
		t.Helper()
		dir := t.TempDir()
		if prompt {
			if err := os.MkdirAll(filepath.Join(dir, ".kaji", "prompts"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".kaji", "prompts", "greet.md"), []byte("---\nfields:\n  - name: who\n---\nGreet {{who}}.\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		return res.Workspace
	}
	shop, site, plain := workspace("Shop", true), workspace("Site", true), workspace("Plain", false)
	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{Name: "greet", Body: "Hello {{who}}.", Fields: []protocol.PromptField{{Name: "who"}}}); err != nil {
		t.Fatal(err)
	}
	// One from before scopes were kept, which only its workspace tells something about.
	if err := rt.d.store.KeepPromptUse(protocol.PromptUse{Prompt: "greet", WorkspaceID: shop.ID, Fields: map[string]string{"who": "old"}}); err != nil {
		t.Fatal(err)
	}
	for _, use := range []struct {
		ws  protocol.Workspace
		who string
	}{{shop, "Ada"}, {site, "Bob"}, {plain, "Eve"}} {
		if _, err := cl.RenderPrompt(ctx, protocol.PromptRenderRequest{Name: "greet", WorkspaceID: use.ws.ID, Fields: map[string]string{"who": use.who}, Keep: true}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cl.RunPrompt(ctx, protocol.PromptRunRequest{Name: "greet", WorkspaceID: shop.ID, NewSession: true, Fields: map[string]string{"who": "Kim"}, Defaults: protocol.PromptRunSettings{Provider: "demo"}}); err != nil {
		t.Fatal(err)
	}
	check := func(what string, req any, want ...string) {
		t.Helper()
		var resp protocol.PromptUsesResponse
		if err := cl.Call(ctx, protocol.MsgPromptUsesReq, req, &resp); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, u := range resp.Uses {
			got = append(got, u.Fields["who"])
		}
		if !slices.Equal(got, want) {
			t.Fatalf("history of %s = %v, want %v", what, got, want)
		}
	}
	of := func(ws protocol.Workspace) protocol.PromptUsesRequest {
		return protocol.PromptUsesRequest{Name: "greet", Scope: protocol.PromptScopeRepo, Repository: ws.PromptRepository()}
	}
	older := map[string]string{"name": "greet"}
	check("the shop's prompt", of(shop), "Kim", "Ada", "old")
	check("the site's prompt", of(site), "Bob")
	check("the host's prompt", protocol.PromptUsesRequest{Name: "greet", Scope: protocol.PromptScopeDaemon}, "Eve", "old")
	check("an older client", older, "Kim", "Eve", "Bob", "Ada", "old")
	if err := cl.DeletePrompt(ctx, "greet"); err != nil {
		t.Fatal(err)
	}
	check("the repositories after the host's prompt is gone", older, "Kim", "Bob", "Ada")
}
