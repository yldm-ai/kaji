//go:build !js

package phone

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileSpokenTask opens the link that Siri makes of a spoken task: the words wait in a new conversation of the project, and no session starts until the user sends them.
func MobileSpokenTask(t *testing.T) {
	app, cl, repo := startMobileShellApp(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "Parser"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:team-primary", 8*time.Second)
	app.OpenLinks("kaji://new?prompt=Fix%20the%20login%20%26%20logout%20pages")
	app.WaitFor("id:session-composer", 10*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		return app.Find("id:session-composer-input").Text == "Fix the login & logout pages"
	})
	app.Settle()
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 0 {
		t.Fatalf("a spoken task started %d sessions before it was sent", len(sessions))
	}
}
