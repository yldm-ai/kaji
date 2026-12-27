//go:build !js

package mobile

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	mobileui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/mobile"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ApprovedActions reads a finished turn in auto mode on a phone: what was approved is one line that opens the decisions, and what was refused stands on its own.
func ApprovedActions(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: approvedHome(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return mobileui.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.RevealRow(app, "ws-harbor")
	app.Press("id:ws-row-ws-harbor")
	app.WaitFor("text:/^The totals are right now/", 10*time.Second)
	app.Settle()
	app.Screenshot("approved-actions/01-closed")
	app.WaitFor("id:thread-allowed >> text:5 actions approved automatically", 3*time.Second)
	app.WaitFor("text:/^Auto review blocked/", 3*time.Second)
	app.Press("id:thread-allowed")
	app.WaitUntil(3*time.Second, func() bool {
		return len(app.Query("id:thread-allowed-list >> text:/^Auto review approved/")) == 5
	})
	app.Settle()
	app.Screenshot("approved-actions/02-open")
	app.Press("id:thread-allowed")
	app.WaitForGone("id:thread-allowed-list", 3*time.Second)
}

// approvedHome writes a daemon home with one finished turn. The folder has a short neutral path for the pictures.
func approvedHome(t *testing.T) string {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.MkdirTemp("/tmp", "approved-")
	must(err)
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	home, dir := t.TempDir(), filepath.Join(root, "harbor")
	must(os.Mkdir(dir, 0o755))
	st, err := store.Open(home)
	must(err)
	defer st.Close()
	_, err = st.SaveProject(protocol.Project{ID: "proj-harbor", Name: "harbor", Path: dir})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-harbor", ProjectID: "proj-harbor", Title: "Order totals", Cwd: dir})
	must(err)
	a, err := st.SaveSession(protocol.SessionSnapshot{ID: "se-harbor", ProjectID: "proj-harbor", WorkspaceID: "ws-harbor", Cwd: dir, Title: "Order totals", Provider: "demo", Status: protocol.SessionStatusIdle})
	must(err)
	items := []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, Text: "Fix the order totals and check them"}}
	for i, c := range []struct {
		command, reason string
		decision        protocol.AutoReviewDecision
	}{
		{"git status --short", "Reads the state of the folder.", protocol.AutoReviewAllow},
		{"rg -n total orders/", "Searches the project.", protocol.AutoReviewAllow},
		{"npm test -- orders", "Runs the tests the user asked for.", protocol.AutoReviewAllow},
		{"npm test", "Runs the tests the user asked for.", protocol.AutoReviewAllow},
		{"git diff", "Reads the changes.", protocol.AutoReviewAllow},
		{"git push --force", "Would replace the history others work on.", protocol.AutoReviewBlock},
	} {
		status := protocol.ToolCallCompleted
		if c.decision == protocol.AutoReviewBlock {
			status = protocol.ToolCallFailed
		}
		items = append(items,
			protocol.TimelineItem{Type: protocol.TimelineAutoReview, AutoReview: &protocol.AutoReview{Decision: c.decision, Source: protocol.AutoReviewSourceModel, ToolName: "Bash", Target: c.command, Reason: c.reason}},
			protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: "call-" + string(rune('a'+i)), ToolName: "Bash", ToolStatus: status, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailShell, Command: c.command}})
	}
	items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: "The totals are right now, and all tests pass. The branch is not pushed."})
	for _, it := range items {
		it.TurnID = "turn-1"
		_, err := st.AppendTimelineRow(a.ID, a.Epoch, it)
		must(err)
	}
	return home
}
