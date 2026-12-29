package state

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The projects of another computer follow what happens there, whether the app has a session of its own with it or reaches it through the active daemon.
func TestProjectsOfOtherComputersFollowThem(t *testing.T) {
	l := startLiveTest(t, nil)
	far, linked := startLiveDaemon(t), startLiveDaemon(t)
	before := func(at *liveTest) protocol.Project {
		t.Helper()
		p, err := at.cl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	onFar, onLinked, here := before(far), before(linked), before(l)
	hub, err := l.cl.AddHubHost(t.Context(), protocol.ConnectedHost{Name: "Linked", URL: linked.d.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	l.app.Post(func() {
		l.state.Hosts.Set(append(slices.Clone(l.state.Hosts.GetUntracked()), HostEntry{ID: "far", Name: "Build box", URL: far.d.WSURL()}))
		l.state.SyncBackgroundHosts()
	})
	has := func(host, project string) func() bool {
		return func() bool {
			list := l.state.Projects.GetUntracked()
			if host != "" {
				list = l.state.RemoteSessions.GetUntracked()[host].Projects
			}
			return slices.ContainsFunc(list, func(p protocol.Project) bool { return p.ID == project })
		}
	}
	gone := func(host, project string) func() bool {
		there := has(host, project)
		return func() bool { return !there() }
	}
	l.app.WaitUntil(20*time.Second, has("far", onFar.ID))
	l.app.WaitUntil(20*time.Second, has("", here.ID))
	// The link is up some time after the host was added, and the poll that lists its projects waits for that.
	for range 10 {
		if has(hub.ID, onLinked.ID)() {
			break
		}
		l.app.Advance(remoteSessionsPoll)
		time.Sleep(200 * time.Millisecond)
	}
	l.app.WaitUntil(10*time.Second, has(hub.ID, onLinked.ID))

	added := before(far)
	l.app.WaitUntil(10*time.Second, has("far", added.ID))

	for host, c := range map[string]struct {
		at *liveTest
		id string
	}{"far": {far, onFar.ID}, hub.ID: {linked, onLinked.ID}, "": {l, here.ID}} {
		if err := c.at.cl.RemoveProject(t.Context(), c.id); err != nil {
			t.Fatal(err)
		}
		l.app.WaitUntil(10*time.Second, gone(host, c.id))
	}
	if !has("far", added.ID)() {
		t.Error("the project that is still there went too")
	}
}
