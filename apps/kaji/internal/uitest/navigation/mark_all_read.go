//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MarkAllRead reads every finished workspace at once, from the list's options and from the command center. A snoozed one stays as it is, and with nothing left to read the entries are gone.
func MarkAllRead(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820, fixture.ByStatus())
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var ws []protocol.CreateWorkspaceResponse
	for _, title := range []string{"Release notes", "Checkout test", "Docs refresh"} {
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: title, InitialSession: &protocol.SessionConfig{Provider: "demo"}, InitialPrompt: "Look at " + title})
		if err != nil || res.Session == nil {
			t.Fatalf("create %s: %v", title, err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 15000); err != nil {
			t.Fatal(err)
		}
		app.WaitFor("id:sidebar-group-inbox:ready >> id:ws-row-"+res.Workspace.ID, 5*time.Second)
		ws = append(ws, res)
	}
	unread := func(w protocol.CreateWorkspaceResponse) bool {
		return fixture.SessionAttention(t, cl, w.Session.ID).AttentionRequired
	}
	snoozed := ws[2]
	until := time.Now().Add(24 * time.Hour)
	if _, err := cl.SetWorkspaceSnooze(ctx, protocol.WorkspaceSnoozeRequest{WorkspaceID: snoozed.Workspace.ID, Until: &until}); err != nil {
		t.Fatal(err)
	}
	app.WaitForGone("id:sidebar-group-inbox:ready >> id:ws-row-"+snoozed.Workspace.ID, 5*time.Second)

	app.Press("id:sidebar-options")
	app.WaitFor("id:sidebar-read-all", 3*time.Second)
	app.Settle()
	app.Screenshot("mark-all-read-menu")
	app.Press("id:sidebar-read-all")
	app.WaitUntil(5*time.Second, func() bool { return !unread(ws[0]) && !unread(ws[1]) })
	if !unread(snoozed) {
		t.Fatal("a snoozed workspace was read")
	}
	// The sidebar keeps what was read among the finished ones until it is done; Home shows only what is new.
	app.WaitForGone("id:home-section-ready", 5*time.Second)
	app.Press("id:sidebar-options")
	app.WaitFor("id:sidebar-show-filter", 3*time.Second)
	if app.Exists("id:sidebar-read-all") {
		t.Fatal("the menu offers to read all with nothing unread")
	}
	app.Key("escape")

	if _, err := cl.MarkWorkspaceUnread(ctx, ws[0].Workspace.ID); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:home-section-ready", 5*time.Second)
	app.Key("mod+k")
	app.WaitFor("id:command-center-palette", 3*time.Second)
	app.Type("id:command-center-palette >> role:textbox", "all as read")
	app.WaitFor("id:command-center-palette >> role:option Mark all as read", 5*time.Second)
	app.Key("enter")
	app.WaitUntil(5*time.Second, func() bool { return !unread(ws[0]) })
}
