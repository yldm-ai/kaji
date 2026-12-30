package state

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// notificationSoundDir is the folder of the app's data with the sound file the user picked, where the system hands the app only a temporary copy of it.
const notificationSoundDir = "notification-sound"

// UseNotificationSoundFile makes f the sound of the notifications. A phone gives the app a copy in a folder that the system empties when it needs the space, so that one is moved into the app's data first.
func (s *AppState) UseNotificationSoundFile(f core.File) {
	if f.Path == "" {
		return
	}
	use := func(path string) {
		s.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Sound = path })
	}
	if !f.Temporary {
		use(f.Path)
		return
	}
	dir := filepath.Join(s.Scope.DataDir(), notificationSoundDir)
	go func() {
		path, err := keepSoundFile(dir, f)
		_ = os.Remove(f.Path)
		s.Scope.Post(func() {
			switch {
			case errors.Is(err, errSoundTooLarge):
				s.NotifyError(locales.ComposerAttachmentTooLarge(s.Scope, f.Name, formatMegabytes(ShareMaxFileBytes)))
			case err != nil:
				s.NotifyError(err.Error())
			default:
				use(path)
			}
		})
	}()
}

var errSoundTooLarge = errors.New("the sound file is too large")

// keepSoundFile copies f into dir and removes the sound that was there. The copy never has the name of that one: the app keeps a loaded sound by its path.
func keepSoundFile(dir string, f core.File) (string, error) {
	src, err := os.Open(f.Path)
	if err != nil {
		return "", err
	}
	defer src.Close()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	earlier, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	name := filepath.Base(f.Path)
	if f.Name != "" {
		name = filepath.Base(f.Name)
	}
	path := filepath.Join(dir, uniqueFileName(dir, name))
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(src, ShareMaxFileBytes+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > ShareMaxFileBytes {
		err = errSoundTooLarge
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	for _, e := range earlier {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
	return path, nil
}

// soundFilePath is where the picked sound file path is now. iOS may give the app's data another path with an update, so a sound kept there is looked up by its name.
func (s *AppState) soundFilePath(path string) string {
	if filepath.Base(filepath.Dir(path)) != notificationSoundDir {
		return path
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return filepath.Join(s.Scope.DataDir(), notificationSoundDir, filepath.Base(path))
}
