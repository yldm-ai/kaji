package state

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDesignPickCutsHTMLBetweenCharacters sends an element whose HTML is over the limit in the middle of a character.
func TestDesignPickCutsHTMLBetweenCharacters(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.BrowserPickedElement, s.BrowserDesignMode, s.ActivePane = core.NewSignal[*BrowserElementPick](s.Scope, nil), core.NewSignal(s.Scope, true), core.NewSignal(s.Scope, PaneBrowser)
	s.SendDesignPickToSession(BrowserElementPick{Tag: "button", Selector: "#pay", HTML: "x" + strings.Repeat("字", 400)}, "make it bigger")
	var req protocol.SendSessionMessageRequest
	d.next(t, &req)
	if !strings.Contains(req.Text, "#pay") || !utf8.ValidString(req.Text) || strings.ContainsRune(req.Text, utf8.RuneError) {
		t.Fatalf("sent %q", req.Text)
	}
}
