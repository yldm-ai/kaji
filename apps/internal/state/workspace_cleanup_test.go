//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// What was found and picked for a clean-up on one computer is neither shown nor deleted on the next one.
func TestCleanUpStaysWithItsComputer(t *testing.T) {
	d, _ := startPairingDaemon(t)
	app, s, a := startSurfaceApp(t)
	c := s.Cleanup
	a.reply(protocol.MsgWorkspaceCleanupPreviewReq, protocol.WorkspaceCleanupPreview{Candidates: []protocol.WorkspaceCleanupCandidate{{WorkspaceID: "a", Title: "Login page"}}})
	a.reply(protocol.MsgWorkspaceCleanupReportReq, protocol.WorkspaceCleanupReport{Runs: []protocol.WorkspaceCleanupRun{{ID: "r1", Rows: []protocol.WorkspaceCleanupRunRow{{WorkspaceID: "old", Branch: "old", BranchKept: "old"}}}}})
	a.reply(protocol.MsgWorkspaceSpaceScanReq, protocol.WorkspaceSpaceScanResult{})
	c.Load()
	app.WaitUntil(5*time.Second, func() bool { return !c.Loading.GetUntracked() && len(c.KeptBranches.GetUntracked()) == 1 })
	c.SelectAllRows(true)
	c.BranchPicks.Set([]string{"old"})
	if got := c.Selected.GetUntracked(); len(got) != 1 {
		t.Fatalf("picked %q", got)
	}
	// Asked again on the way out, so that this answer never comes.
	a.hold(protocol.MsgWorkspaceCleanupPreviewReq)
	c.Load()

	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, func() bool {
		return s.ActiveHostID.GetUntracked() == "far" && s.ConnStatus.GetUntracked() == "connected"
	})
	if p := c.Preview.GetUntracked(); p != nil {
		t.Errorf("the next computer lists %+v", p.Candidates)
	}
	if got := c.Selected.GetUntracked(); len(got) != 0 {
		t.Errorf("%q would be cleaned up on the next computer", got)
	}
	if got, picks := c.KeptBranches.GetUntracked(), c.BranchPicks.GetUntracked(); len(got)+len(picks) != 0 {
		t.Errorf("the next computer kept %+v, of which %q are picked", got, picks)
	}
	c.Load()
	app.WaitUntil(20*time.Second, func() bool { return !c.Loading.GetUntracked() })
	if p, err := c.Preview.GetUntracked(), c.Err.GetUntracked(); p == nil || len(p.Candidates) != 0 || err != "" {
		t.Errorf("the next computer answers %+v, %q", p, err)
	}
}
