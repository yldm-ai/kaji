//go:build !js

package sessions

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

// SessionReasons covers what a conversation says about itself: what it waits for and how often Kaji asked it again, and why the daemon archived it.
func SessionReasons(t *testing.T) {
	const waits = "Waiting for you: May I run the deploy again? · Kaji asked 2 times whether this still applies"
	start := func(t *testing.T) *server.Daemon {
		t.Helper()
		d, err := server.Start(server.Options{HomeDir: reasonsHome(t), ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		return d
	}
	t.Run("desktop", func(t *testing.T) {
		d := start(t)
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
			return fixture.RootOf(cx, st)
		}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
		fixture.RevealRow(app, "ws-harbor")
		app.Press("id:ws-row-ws-harbor")
		app.WaitFor("id:session-needs-callout >> text:"+waits, 10*time.Second)
		app.Settle()
		app.Screenshot("session-reasons/01-waits")
		app.Key("mod+shift+f")
		app.WaitFor("id:chat-search-dialog", 3*time.Second)
		app.Type("id:chat-search-input", "Round the totals")
		app.WaitFor("id:chat-search-result-se-merged-0", 10*time.Second)
		app.Press("id:chat-search-result-se-merged-0")
		app.WaitFor("id:session-archived-callout >> text:This conversation is archived: pull request #7 is merged", 8*time.Second)
		if app.Exists("id:session-needs-callout") {
			t.Error("a conversation that needs nothing says that it waits")
		}
		app.Settle()
		app.Screenshot("session-reasons/02-merged")
	})
	t.Run("phone", func(t *testing.T) {
		d := start(t)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return mobileui.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), fixture.EnglishStorage(nil))
		fixture.PressMobileTab(app, "tab-spaces")
		fixture.RevealRow(app, "ws-harbor")
		app.Press("id:ws-row-ws-harbor")
		app.WaitFor("text:"+waits, 10*time.Second)
		app.Settle()
		app.Screenshot("session-reasons/03-phone")
	})
}

func reasonsHome(t *testing.T) string {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home, dir := t.TempDir(), filepath.Join(t.TempDir(), "harbor")
	must(os.Mkdir(dir, 0o755))
	st, err := store.Open(home)
	must(err)
	defer st.Close()
	_, err = st.SaveProject(protocol.Project{ID: "proj-harbor", Name: "harbor", Path: dir})
	must(err)
	_, err = st.SaveWorkspace(protocol.Workspace{ID: "ws-harbor", ProjectID: "proj-harbor", Title: "Deploy", Cwd: dir})
	must(err)
	at := time.Now().Add(-7 * time.Hour).UTC()
	for _, a := range []protocol.SessionSnapshot{
		{ID: "se-waits", Title: "Deploy the totals", Progress: &protocol.SessionProgress{
			Phase: protocol.PhaseBlocked, ReportedAt: &at, Needs: []protocol.SessionNeed{{Kind: protocol.NeedApproval, Text: "May I run the deploy again?", Since: at}}, Recheck: &protocol.SessionRecheck{Times: 2, At: at.Add(6 * time.Hour)},
		}},
		{ID: "se-merged", Title: "Round the totals", Archived: true, Finish: &protocol.SessionFinish{At: at, AutoArchived: true, MergedPR: 7}},
	} {
		a.ProjectID, a.WorkspaceID, a.Cwd, a.Provider, a.Status = "proj-harbor", "ws-harbor", dir, "demo", protocol.SessionStatusIdle
		saved, err := st.SaveSession(a)
		must(err)
		for _, it := range []protocol.TimelineItem{{Type: protocol.TimelineUserMessage, Text: a.Title}, {Type: protocol.TimelineAssistantMessage, Text: "The totals are rounded once, at the end."}} {
			it.TurnID = "turn-1"
			row, err := st.AppendTimelineRow(saved.ID, saved.Epoch, it)
			must(err)
			saved.LastSequence = row.Sequence
		}
		_, err = st.SaveSession(saved)
		must(err)
	}
	return home
}
