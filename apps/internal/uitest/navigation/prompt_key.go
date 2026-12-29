//go:build !js

package navigation

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// PromptKey covers a saved prompt that is opened from any app: it has no key until the user records one in its editor, which refuses a key that belongs to other apps; the key opens the prompt's form in the quick task panel, over the page the window is on, and closes it again; the panel runs it and shows the answer; the next time the form can be filled in as it was before; and the key goes with the prompt.
func PromptKey(t *testing.T) {
	view, opts, cl, repo := homeTestApp(t, 1440, 900, nil)
	ctx := t.Context()
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpsertPrompt(ctx, protocol.SavedPrompt{
		Name: "define", Title: "Explain a term", Description: "One sentence, no jargon", Body: "Explain {{term}} in one sentence.",
		Fields: []protocol.PromptField{{Name: "term", Label: "Term", Required: true}}, PromptRunSettings: protocol.PromptRunSettings{Provider: "demo"},
	}); err != nil {
		t.Fatal(err)
	}
	// On Linux and Windows a test sees the app's other windows only when it starts the app as main does.
	app := nsgotest.StartApp(t, func(root *core.Scope) { root.SetMainView(view) }, opts...)
	app.WaitFor("id:home-dispatch-input", 5*time.Second)
	panel := quickTaskSurface(t, app)

	app.Press("id:nav-settings")
	fixture.SelectSettingsSection(app, "prompts")
	app.WaitFor("id:settings-prompt-edit-define", 5*time.Second)
	app.Press("id:settings-prompt-edit-define")
	key := "id:prompt-editor-dialog >> id:shortcut-key-prompt.define"
	app.WaitFor(key, 3*time.Second)
	app.ScrollIntoView(key)
	app.WaitFor(key+" >> text:Unassigned", 3*time.Second)
	app.Press("id:shortcut-record-prompt.define")
	app.Key("mod+c")
	app.WaitFor("text:/belongs to the app in front/", 3*time.Second)
	app.WaitFor(key+" >> text:Press keys…", 3*time.Second)
	app.Key("mod+alt+shift+j")
	app.WaitForGone(key+" >> text:Press keys…", 3*time.Second)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("prompt-key/01-editor")
	app.Press("id:prompt-editor-dialog >> role:button >> text:Cancel")
	app.WaitForGone("id:prompt-editor-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("prompt-key/02-list")
	fixture.SelectSettingsSection(app, "shortcuts")
	row := "id:shortcut-scope-system >> id:shortcut-key-prompt.define"
	app.WaitFor(row, 3*time.Second)
	app.ScrollIntoView(row)
	app.WaitFor("id:shortcut-scope-system >> text:Explain a term", 3*time.Second)
	if panelShows(panel) {
		t.Fatal("the panel shows before anyone asked for it")
	}

	// Only the operating system presses such a key on a target.
	if fixture.Headless() {
		press := func() { t.Helper(); app.HotKey("mod+alt+shift+j") }
		press()
		if !panelShows(panel) {
			t.Fatal("the key did not show the panel")
		}
		panel.WaitFor("id:quick-prompt >> text:Explain a term", 3*time.Second)
		panel.WaitFor("id:quick-prompt-workspace >> text:Notes", 3*time.Second)
		if panel.Enabled("id:quick-prompt-run") || panel.Exists("id:prompt-form-used") {
			t.Fatal("the prompt can run without its term, or was used before")
		}
		panel.Type("id:prompt-form-field-term", "a mutex")
		press()
		if panelShows(panel) {
			t.Fatal("the key did not hide the panel again")
		}
		press()
		panel.WaitUntil(3*time.Second, func() bool { return panel.Enabled("id:quick-prompt-run") })
		panel.Settle()
		panel.Screenshot("prompt-key/03-panel")
		panel.Key("mod+enter")
		panel.WaitFor("id:quick-answer-text >> text:/Explain a mutex in one sentence/", 20*time.Second)
		panel.WaitForGone("id:quick-answer-running", 20*time.Second)
		panel.Settle()
		panel.Screenshot("prompt-key/04-answer")
		app.WaitFor("id:settings-shortcuts", 3*time.Second)
		uses, err := cl.PromptUses(ctx, protocol.PromptUsesRequest{Name: "define"})
		if err != nil || len(uses) != 1 || uses[0].Fields["term"] != "a mutex" || uses[0].WorkspaceID != res.Workspace.ID {
			t.Fatalf("history = %+v, %v", uses, err)
		}

		// The form is empty the next time, and takes what it had before.
		press()
		panel.WaitFor("id:prompt-form-used", 5*time.Second)
		if got := panel.Find("id:prompt-form-field-term").Text; got != "" {
			t.Fatalf("the form starts with %q", got)
		}
		panel.Press("id:prompt-form-used")
		panel.WaitFor("id:prompt-form-use >> text:a mutex", 3*time.Second)
		panel.Settle()
		panel.Screenshot("prompt-key/05-used")
		panel.Press("id:prompt-form-use")
		panel.WaitFor("id:prompt-form-field-term", 3*time.Second)
		if got := panel.Find("id:prompt-form-field-term").Text; got != "a mutex" {
			t.Fatalf("filled in as before = %q", got)
		}
		panel.Press("id:prompt-form-used")
		panel.WaitFor("id:prompt-form-use-open", 3*time.Second)
		panel.Press("id:prompt-form-use-open")
		if panelShows(panel) {
			t.Fatal("the panel still shows after opening the session in Kaji")
		}
		app.WaitFor("id:pane-chat >> text:/Explain a mutex/ >> nth=0", 10*time.Second)
		press()
		panel.WaitFor("id:prompt-form-use-forget", 3*time.Second)
		panel.Press("id:prompt-form-use-forget")
		panel.WaitFor("id:prompt-form-field-term", 5*time.Second)
		if uses, err := cl.PromptUses(ctx, protocol.PromptUsesRequest{Name: "define"}); err != nil || len(uses) != 0 {
			t.Fatalf("history after it was removed = %+v, %v", uses, err)
		}
		panel.Press("id:quick-prompt-close")
		app.Press("id:nav-settings")
	}

	fixture.SelectSettingsSection(app, "prompts")
	app.WaitFor("id:settings-prompt-delete-define", 5*time.Second)
	app.Press("id:settings-prompt-delete-define")
	app.WaitFor("id:prompt-delete-confirm", 3*time.Second)
	app.Press("id:prompt-delete-confirm")
	app.WaitForGone("id:settings-prompt-define", 5*time.Second)
	fixture.SelectSettingsSection(app, "shortcuts")
	app.WaitFor("id:shortcut-scope-system", 3*time.Second)
	app.WaitForGone(row, 3*time.Second)
}
