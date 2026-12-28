package chat

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CodeInReplies copies the table of a reply, opens its table and its diagram large, opens the address it has in code, and reads a document with front matter.
func CodeInReplies(t *testing.T) {
	t.Run("desktop", func(t *testing.T) {
		app, d := fixture.StartTestApp(t, 1280, 900)
		app.WaitFor("id:welcome-start-demo", 3*time.Second)
		ws := codedConversation(t, fixture.DialTestDaemon(t, d))
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:assistant-message >> id:diagram-expand", 10*time.Second)
		app.Settle()
		app.Hover("id:assistant-message >> text:Oslo")
		app.Screenshot("code-in-replies/desktop")

		if fixture.Headless() {
			app.Press("id:assistant-message >> id:table-copy")
			if !strings.Contains(app.Clipboard, "Oslo\t12") {
				t.Errorf("the table copied is %q", app.Clipboard)
			}
		}
		app.Press("id:assistant-message >> id:table-expand")
		app.WaitFor("id:picture-viewer >> text:Oslo", 5*time.Second)
		app.Settle()
		app.Screenshot("code-in-replies/table")
		app.Key("escape")
		app.WaitForGone("id:picture-viewer", 3*time.Second)
		app.Press("id:assistant-message >> id:diagram-expand")
		app.WaitFor("id:picture-viewer >> id:picture-scale", 5*time.Second)
		app.Settle()
		app.Screenshot("code-in-replies/diagram")
		app.Press("id:picture-save")
		app.WaitFor("id:picture-save-svg", 3*time.Second)
		app.Settle()
		app.Screenshot("code-in-replies/diagram-save")
		if fixture.Headless() {
			app.Press("id:picture-save-svg")
			app.WaitUntil(3*time.Second, func() bool { return len(app.Saves) > 0 })
			if f := app.Saves[0]; f.Name != "Diagram.svg" || !strings.Contains(string(f.Data), "<svg") {
				t.Errorf("saved %s with %d bytes", f.Name, len(f.Data))
			}
		} else {
			app.Key("escape")
			app.WaitForGone("id:picture-save-svg", 3*time.Second)
		}
		app.Key("escape")
		app.WaitForGone("id:picture-viewer", 3*time.Second)

		app.Press("id:assistant-message >> text:http://192.0.2.20:8788")
		app.WaitUntil(3*time.Second, func() bool { return slices.Contains(app.OpenedURLs, "http://192.0.2.20:8788") })
		app.Press("id:assistant-message >> text:the guide")
		app.WaitFor("id:document-properties >> text:Harbor guide", 5*time.Second)
		app.Settle()
		app.Screenshot("code-in-replies/document")
	})
	t.Run("phone", func(t *testing.T) {
		app, cl, _ := fixture.AcceptI18nApp(t, "en", 390, 844, core.IdiomPhone)
		ws := codedConversation(t, cl)
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, ws)
		app.Press("id:ws-row-" + ws)
		app.WaitFor("id:assistant-message >> id:table-expand", 10*time.Second)
		app.Settle()
		app.Screenshot("code-in-replies/phone")
		app.Press("id:assistant-message >> text:http://192.0.2.20:8788")
		app.WaitUntil(3*time.Second, func() bool { return slices.Contains(app.OpenedURLs, "http://192.0.2.20:8788") })
		app.Press("id:assistant-message >> id:diagram-expand")
		app.WaitFor("id:picture-viewer", 5*time.Second)
		app.Settle()
		app.Screenshot("code-in-replies/phone-diagram")
		if fixture.Headless() {
			app.Press("id:picture-share")
			app.WaitFor("id:picture-share-svg", 3*time.Second)
			app.Settle()
			app.Screenshot("code-in-replies/phone-diagram-share")
			app.Press("id:picture-share-svg")
			app.WaitUntil(3*time.Second, func() bool { return len(app.Shares) > 0 })
			if f := app.Shares[0].Files[0]; f.Name != "Diagram.svg" || f.MIME != "image/svg+xml" {
				t.Errorf("shared %s as %s", f.Name, f.MIME)
			}
		}
		app.Press("id:picture-close")
		app.WaitForGone("id:picture-viewer", 3*time.Second)
		// A window has a pointer and no fingers, so it lacks the line with the table's button.
		if fixture.Headless() {
			app.Press("id:assistant-message >> id:table-expand")
			app.WaitFor("id:picture-viewer >> text:Oslo", 5*time.Second)
			app.Settle()
			app.Screenshot("code-in-replies/phone-table")
			app.Press("id:picture-close")
			app.WaitForGone("id:picture-viewer", 3*time.Second)
		}
	})
}

// codedConversation makes a conversation whose reply has code, an address in code, a table, a diagram and a link to a document with front matter. It returns its workspace.
func codedConversation(t *testing.T, cl *client.Client) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	root, err := os.MkdirTemp("/tmp", "code-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "harbor")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	guide := "---\ntitle: Harbor guide\nowner: Port office\ntags: [ferry, pier]\n---\n# Guide\n\nShips keep $v = \\frac{d}{t}$ below the limit.\n\n```mermaid\nflowchart LR\n  Sea --> Pier --> Town\n```\n"
	if err := os.WriteFile(filepath.Join(dir, "guide.md"), []byte(guide), 0o644); err != nil {
		t.Fatal(err)
	}
	// The demo agent puts the prompt between asterisks, so it ends with text rather than with a fence they would leave open.
	prompt := "As [the guide](guide.md) says, live at `http://192.0.2.20:8788`:\n\n```go\n// Wait returns how long a ferry waits at the pier.\nfunc Wait(load int) time.Duration {\n\treturn time.Duration(load) * time.Minute\n}\n```\n\n| Port | Load | Pier | Last arrival | Next departure |\n| --- | --- | --- | --- | --- |\n| Oslo | 12 | North | 08:15 | 09:00 |\n| Bergen | 7 | South | 08:40 | 09:20 |\n\n```mermaid\nflowchart LR\n  Arrive --> Unload --> Load --> Leave\n```\n\nEvery ferry does so."
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Ferry times", InitialSession: &protocol.SessionConfig{Provider: "demo", Title: "Ferry times"}, InitialPrompt: prompt})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	fixture.WaitSessionIdle(t, ctx, cl, res.Session.ID)
	return res.Workspace.ID
}
