//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSearchShowsOnlyItsWorkspace searches in one workspace and opens the search again in the next one, which takes a while to answer.
func TestSearchShowsOnlyItsWorkspace(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	cs := s.ContentSearch
	found := func() int { return len(cs.Result.GetUntracked().Matches) }
	d.reply(protocol.MsgFileContentSearchReq, protocol.FileContentSearchResponse{Matches: []protocol.FileContentMatch{{Path: "a.go", Line: 3}}})
	app.Post(func() { s.SelectedWorkspaceID.Set("a"); cs.Open.Set(true); cs.SetQuery("engine") })
	app.WaitUntil(5*time.Second, func() bool { return found() == 1 })

	// Closed and opened again where it was, it still shows what it found.
	release := d.hold(protocol.MsgFileContentSearchReq)
	app.Post(func() { cs.Open.Set(false) })
	app.Settle()
	app.Post(func() { cs.Open.Set(true) })
	app.Settle()
	if found() != 1 {
		t.Error("the search forgets what it found in the workspace on screen")
	}
	app.Post(func() { cs.Open.Set(false); s.SelectedWorkspaceID.Set("b") })
	app.Settle()
	app.Post(func() { cs.Open.Set(true) })
	app.Settle()
	if found() != 0 || !cs.Searching.GetUntracked() {
		t.Errorf("the search of the next workspace starts with %d lines of the one before", found())
	}
	release()
	app.WaitUntil(5*time.Second, func() bool { return found() == 1 })
}
