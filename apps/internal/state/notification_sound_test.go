package state

import (
	"os"
	"path/filepath"
	"testing"
)

// TestKeptSoundIsFoundInAMovedDataFolder has the preferences name the sound where the app's data was before an update.
func TestKeptSoundIsFoundInAMovedDataFolder(t *testing.T) {
	data := t.TempDir()
	s, _ := newShareTestState(t, mapBackend{}, data)
	kept := filepath.Join(data, notificationSoundDir, "ding.wav")
	if err := os.MkdirAll(filepath.Dir(kept), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("ding"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.soundFilePath(filepath.Join("/old", notificationSoundDir, "ding.wav")); got != kept {
		t.Errorf("the sound is looked for at %s", got)
	}
	if own := filepath.Join("/music", "ding.wav"); s.soundFilePath(own) != own {
		t.Errorf("a file of the user is looked for at %s", s.soundFilePath(own))
	}
}
