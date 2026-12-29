//go:build !js

package modals

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/ui/modals/modalstest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestAnEarlierSignInDoesNotShowInANewDialog closes the dialog while it signs in a client and opens it again before the host answers.
func TestAnEarlierSignInDoesNotShowInANewDialog(t *testing.T) {
	data, err := json.Marshal(protocol.CreateMCPClientResponse{URL: "http://127.0.0.1:1/mcp", Token: "first", Commands: protocol.MCPClientCommands{Claude: "claude first"}})
	if err != nil {
		t.Fatal(err)
	}
	app, st, release, asked := modalstest.StartAnswering(t, core.IdiomDesktop, protocol.MsgAccessMCPClientCreateReq, protocol.SessionMessage{Type: protocol.MsgAccessMCPClientCreateResp, Data: data}, mcpClientDialog)
	app.Post(func() { st.MCPClientDialogOpen.Set(true) })
	app.WaitFor("id:mcp-client-create", 3*time.Second)
	app.Press("id:mcp-client-create")
	app.WaitUntil(5*time.Second, func() bool { return asked.Load() == 1 })
	app.Key("Escape")
	app.WaitForGone("id:mcp-client-dialog", 3*time.Second)
	app.Post(func() { st.MCPClientDialogOpen.Set(true) })
	app.WaitFor("id:mcp-client-name", 3*time.Second)
	app.Type("id:mcp-client-name", "second")
	release <- struct{}{}
	for end := time.Now().Add(time.Second); time.Now().Before(end) && !app.Exists("id:mcp-client-result"); {
		app.Settle()
		time.Sleep(20 * time.Millisecond)
	}
	if app.Exists("id:mcp-client-result") {
		t.Fatal("the sign-in asked for before shows in the new dialog")
	}
	// The new dialog still signs in its own.
	app.Press("id:mcp-client-create")
	app.WaitUntil(5*time.Second, func() bool { return asked.Load() == 2 })
	release <- struct{}{}
	app.WaitFor("id:mcp-client-result", 5*time.Second)
}
