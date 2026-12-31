//go:build !js && !ios && !android

package state

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFolderPictureStaysWithItsFile asks for a picture of a folder that takes a while to list: it opens over its own file, and not over what the user went to meanwhile.
func TestFolderPictureStaysWithItsFile(t *testing.T) {
	app, s, d := startSurfaceApp(t)
	open := func() { s.OpenFolderPicture("shots/one.png", []byte{1}) }
	at := func(ws, file string) func() {
		return func() {
			app.Post(func() { s.SelectedWorkspaceID.Set(ws); s.OpenFilePath.Set(file) })
			app.Settle()
		}
	}
	at("a", "shots/one.png")()
	answerAfter(app, d, protocol.MsgFileListReq, func() { app.Post(open) }, func() {})
	app.WaitUntil(5*time.Second, func() bool { return s.PictureShow.GetUntracked() != nil })
	for where, leave := range map[string]func(){"another file": at("a", "notes.md"), "another workspace": at("b", "shots/one.png"), "the bots": func() {
		app.Post(func() { s.ActiveNav.Set(NavBotHub) })
		app.Settle()
	}} {
		at("a", "shots/one.png")()
		app.Post(func() { s.ActiveNav.Set(NavWorkspace); s.PictureShow.Set(nil) })
		app.Settle()
		answerAfter(app, d, protocol.MsgFileListReq, func() { app.Post(open) }, leave)
		if s.PictureShow.GetUntracked() != nil {
			t.Errorf("the picture opens over %s", where)
		}
	}
}
