//go:build !js

package state

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWhatBelongsToAComputerGoesWithIt has a label filter, a selection, an archive that is being checked and connected accounts on one computer, and goes to another one that does not answer.
func TestWhatBelongsToAComputerGoesWithIt(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	release := d.hold(protocol.MsgWorkspaceArchiveInspectReq)
	defer release()
	tree := protocol.Workspace{ID: "tree", Cwd: "/tree", Kind: protocol.WorkspaceKindWorktree, CheckoutStatus: &protocol.CheckoutStatus{Dirty: true}}
	app.Post(func() {
		s.Workspaces.Set([]protocol.Workspace{tree})
		s.RemoteSessions.Set(map[string]RemoteHost{"far": {ID: "far", Workspaces: []protocol.Workspace{{ID: "there", Title: "There", Cwd: "/there"}}}})
		s.FilterByLabel("urgent-here")
		s.Shell.SelectedWorkspaceIDs.Set([]string{"tree"})
		s.ProviderAuth.ApplyChanged(protocol.ProviderAuthChangedEvent{Status: protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", Connected: true, Account: "account-here"}})
		s.ListeningPorts.Set([]protocol.ListeningPort{{Port: 3000, Process: "vite"}})
		s.Cloudflare.Overview.Set(&protocol.CloudflareOverview{SelectedAccountID: "zone-here"})
		s.Shell.ConfirmArchiveWorkspace(tree, true)
	})
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgWorkspaceArchiveInspectReq) == 1 })

	go s.ConnectHost(HostEntry{ID: "far", Name: "Far", URL: "ws://127.0.0.1:1/ws"})
	app.WaitUntil(5*time.Second, func() bool { return s.ActiveHostID.GetUntracked() == "far" })
	for range 20 {
		time.Sleep(10 * time.Millisecond)
		app.Settle()
	}
	var shown []string
	app.Post(func() {
		for _, sec := range core.Untracked(s.Scope, s.Shell.SidebarSections) {
			for _, w := range sec.Workspaces {
				shown = append(shown, w.ID)
			}
		}
	})
	app.Settle()
	if len(shown) != 1 || shown[0] != "there" {
		t.Errorf("the sidebar shows %q of the next computer", shown)
	}
	if ids := s.Shell.SelectedWorkspaceIDs.GetUntracked(); len(ids) > 0 {
		t.Errorf("%q are still selected", ids)
	}
	if w := s.ArchiveConfirmWS.GetUntracked(); w != nil {
		t.Errorf("asks whether to archive %s, which is on the computer before", w.ID)
	}
	if st := core.Untracked(s.Scope, func() protocol.ProviderAuthStatus { return s.ProviderAuth.StatusOf(protocol.ProviderAuthGitHub) }); st.Connected {
		t.Errorf("shows the account %q of the computer before", st.Account)
	}
	if ports := s.ListeningPorts.GetUntracked(); len(ports) > 0 {
		t.Errorf("lists the ports %v of the computer before", ports)
	}
	if s.Cloudflare.Overview.GetUntracked() != nil {
		t.Error("shows the Cloudflare account of the computer before")
	}
}

// The ports of a host are read again for the next connection and the next workspace while a view lists them, and not for a view that hides them.
func TestListedPortsAreReadAgain(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	shown := core.NewSignal(s.Scope, false)
	app.Post(func() { s.ConnStatus.Set("connected"); s.FollowListeningPorts(s.Scope, shown.Get) })
	app.Settle()
	if n := d.times(protocol.MsgPortsListReq); n != 0 {
		t.Fatalf("a hidden list was read %d times", n)
	}
	for i, change := range []func(){
		func() { shown.Set(true) },
		func() { s.SelectedWorkspaceID.Set("b") },
		func() { s.ConnStatus.Set("connected") },
	} {
		if i == 2 {
			app.Post(func() { s.ConnStatus.Set("connecting") })
			app.Settle()
		}
		app.Post(change)
		app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgPortsListReq) == i+1 })
	}
}

// The checks that were picked for a review in one workspace are not picked in the next one, also where that has a check of the same name.
func TestPickedChecksBelongToTheirWorkspace(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	d.reply(protocol.MsgReviewChecksReq, protocol.ReviewChecksResponse{Checks: []protocol.ReviewCheck{{Name: "general"}, {Name: "security"}}})
	app.Post(func() { s.SelectedWorkspaceID.Set("a"); s.Reviews.LoadChecks() })
	app.WaitUntil(5*time.Second, func() bool { return len(s.Reviews.Checks.GetUntracked()) == 2 })
	app.Post(func() { s.Reviews.TogglePicked("general"); s.Reviews.LoadChecks() })
	app.WaitUntil(5*time.Second, func() bool { return d.times(protocol.MsgReviewChecksReq) == 2 })
	app.Settle()
	if got := s.Reviews.Picked.GetUntracked(); len(got) != 1 {
		t.Fatalf("opening the menu again left %q picked", got)
	}
	app.Post(func() { s.SelectedWorkspaceID.Set("b"); s.Reviews.LoadChecks() })
	app.WaitUntil(5*time.Second, func() bool {
		return d.times(protocol.MsgReviewChecksReq) == 3 && len(s.Reviews.Checks.GetUntracked()) == 2
	})
	if got := s.Reviews.Picked.GetUntracked(); len(got) > 0 {
		t.Errorf("a review of the next workspace starts with only %q", got)
	}
}
