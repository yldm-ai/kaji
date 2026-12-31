//go:build !js

package state

import (
	"bytes"
	"io"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// TestAppWordsItsOwnFailures has a waiting message whose workspace is gone and an app that is too large to send to a device, in Japanese.
func TestAppWordsItsOwnFailures(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.mu.Lock()
	s.clientHostID = s.ActiveHostID.GetUntracked()
	s.mu.Unlock()
	app.Post(func() {
		s.Scope.SetLocale("ja")
		s.Outbox.Enqueue(s.ActiveHostID.GetUntracked(), OutboxEntry{ID: "m1", WorkspaceID: "deleted", Text: "Look", Files: []OutboxFile{{Name: "photo.png", Path: "/nowhere/photo.png"}}})
	})
	app.WaitFor("text:送信待ちのメッセージを送信できませんでした: このメッセージの宛先のチャットまたはワークスペースはもうありません。", 5*time.Second)
	app.Post(func() {
		s.RemoteDesktop.InstallDeviceAPK(core.File{Name: "app.apk", Opener: func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(make([]byte, maxDeviceUploadAPKBytes+1))), nil
		}})
	})
	app.WaitFor("text:この APK は 10 MB を超えています。コンピューターで「kaji simulator install」を使ってインストールしてください。", 5*time.Second)
}
