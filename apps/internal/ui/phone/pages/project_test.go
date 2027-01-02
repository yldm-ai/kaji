//go:build !js

package pages

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func projectPageOf(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
	return PhoneTeamDetail(cx, app, s, teamProjectPrefix+"kaji")
}

// The sessions of a project stand under what they do, with their computer and whether it answers, also those in the clone of another computer.
func TestProjectPageGroupsItsSessions(t *testing.T) {
	for _, tag := range []string{"en", "zh-Hans", "ja"} {
		t.Run(tag, func(t *testing.T) {
			long := func(a *protocol.SessionSnapshot) {
				a.Title = "Sessions of a project stand under what they do and name the computer that they run on"
			}
			r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("done", 1), controlTalk("asks", 2, controlAsks("ls")), controlTalk("runs", 30, controlWorks, long), controlTalk("failed", 4, controlDone(protocol.AttentionError))}, nil, projectPageOf,
				nsgotest.Size(320, 640), nsgotest.Environment(core.Environment{Locale: tag}))
			const repo = "https://github.com/acme/kaji.git"
			r.Post(func() {
				ps := r.s.Projects.GetUntracked()
				ps[0].RemoteURL = repo
				r.s.Projects.Set(append([]protocol.Project{}, ps...))
				r.s.RemoteSessions.Set(map[string]state.RemoteHost{"studio": {ID: "studio", Name: "Studio", ServerID: "srv", Status: state.RemoteOffline,
					Projects:   []protocol.Project{{ID: "far", RemoteURL: "git@github.com:acme/kaji.git"}, {ID: "other", RemoteURL: "https://github.com/acme/other"}},
					Workspaces: []protocol.Workspace{{ID: "x", ProjectID: "far"}, {ID: "y", ProjectID: "other"}, {ID: "z", ProjectID: "far", Archived: true}},
					Sessions:   []protocol.SessionSnapshot{controlTalk("x", 9), controlTalk("y", 9), controlTalk("z", 9)}}})
			})
			row := func(id string) string { return "id:team-project-session-session-" + id }
			r.WaitFor("id:team-project-group-done >> "+row("x"), 5*time.Second)
			r.Settle()
			last := core.Points(-1)
			for _, g := range [][2]string{{"running", "runs"}, {"needs-input", "asks"}, {"done", "done"}, {"failed", "failed"}} {
				if !r.Exists("id:team-project-group-" + g[0] + " >> " + row(g[1])) {
					t.Fatalf("%s is not under %s", g[1], g[0])
				}
				if y := r.Find("id:team-project-group-" + g[0]).WindowFrame().Origin.Y; y <= last {
					t.Errorf("%s stands at %v, above the group before", g[0], y)
				} else {
					last = y
				}
			}
			for _, id := range []string{"y", "z"} {
				if r.Exists(row(id)) {
					t.Errorf("%s belongs to another project or the archive", id)
				}
			}
			if one, two := r.Find(row("done")).WindowFrame().Size.Height, r.Find(row("runs")).WindowFrame().Size.Height; two <= one {
				t.Errorf("the long title takes %v, no more than a short one with %v", two, one)
			}
			if tag == "en" {
				r.Find(row("x") + " >> text:Studio · Offline")
				r.Find(row("runs") + " >> text:" + r.s.ActiveHostName())
				r.Find("id:team-project-detail-kaji >> text:5 sessions")
			}
		})
	}
}

// Finished sessions do not push the rest of the page away, and all that runs shows.
func TestProjectPageFoldsWhatIsOver(t *testing.T) {
	var list []protocol.SessionSnapshot
	for i := range 20 {
		list = append(list, controlTalk(fmt.Sprintf("done-%02d", i), i+1))
	}
	for i := range 8 {
		list = append(list, controlTalk(fmt.Sprintf("runs-%02d", i), i+1, controlWorks))
	}
	r := startPhoneHost(t, list, nil, projectPageOf)
	r.WaitFor("id:team-project-group-running", 5*time.Second)
	count := func(kind string, n int) (shown int) {
		for i := range n {
			if r.Exists(fmt.Sprintf("id:team-project-session-session-%s-%02d", kind, i)) {
				shown++
			}
		}
		return shown
	}
	if runs, done := count("runs", 8), count("done", 20); runs != 8 || done != projectQuiet {
		t.Fatalf("%d running and %d finished sessions show", runs, done)
	}
	r.Press("id:team-project-more-done")
	r.Settle()
	if done := count("done", 20); done != 20 || r.Exists("id:team-project-more-done") {
		t.Errorf("%d finished sessions show after asking for all", done)
	}
	r.Press("id:team-project-session-session-runs-03")
	r.Settle()
	if got := r.s.SelectedSessionID.GetUntracked(); got != "session-runs-03" {
		t.Errorf("the row opened %q", got)
	}
}

// A part that has nothing in it takes no room, and a project without any work offers to start some.
func TestProjectPageLeavesOutWhatIsEmpty(t *testing.T) {
	r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 1)}, nil, projectPageOf)
	r.WaitFor("id:team-project-group-done", 5*time.Second)
	for _, none := range []string{"text:Tasks", "text:Groups", "text:Operations", "id:team-project-new-task-kaji"} {
		if r.Exists("id:team-project-list >> " + none) {
			t.Errorf("%s shows", none)
		}
	}
	r.Post(func() { r.s.Sessions.Set(nil) })
	r.WaitFor("id:team-project-new-task-kaji", 5*time.Second)
	if r.Exists("id:team-project-group-done") {
		t.Error("the group of a session that is gone shows")
	}
}
