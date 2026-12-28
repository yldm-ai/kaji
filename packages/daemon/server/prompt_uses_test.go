//go:build !js

package server

import (
	"strings"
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
		uses, err := cl.PromptUses(ctx, name)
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
	render.Fields = who(strings.Repeat("x", protocol.PromptBodyMaxChars-20))
	render.Selection = strings.Repeat("y", protocol.PromptUseMaxBytes)
	if _, err := cl.RenderPrompt(ctx, render); err != nil {
		t.Fatal(err)
	}
	if uses := history("greet"); len(uses) != 1 || uses[0].Fields["who"] != "Ada" || uses[0].SessionID != ada.Session.ID || uses[0].SessionTitle != ada.Session.Title || uses[0].WorkspaceID != wsID {
		t.Fatalf("history = %+v", uses)
	}
	if uses := history("plain"); len(uses) != 0 {
		t.Fatalf("history of a prompt without fields = %+v", uses)
	}
	render.Fields, render.Selection = who("Bob"), "about this"
	if _, err := cl.RenderPrompt(ctx, render); err != nil {
		t.Fatal(err)
	}
	uses := history("greet")
	if len(uses) != 2 || uses[0].Fields["who"] != "Bob" || uses[0].Selection != "about this" || uses[0].SessionID != "" {
		t.Fatalf("history = %+v", uses)
	}

	if seen, err := rt.viewer.PromptUses(ctx, "greet"); err != nil || len(seen) != 2 {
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
