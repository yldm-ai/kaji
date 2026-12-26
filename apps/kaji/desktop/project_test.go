//go:build !js && !ios && !android

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/project"
)

// The two apps are installed side by side, show the changelog of the version they are, and trust the same key for the daemon's releases.
func TestProjectBesideKajiStudio(t *testing.T) {
	studio, err := project.Load("..")
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := project.Load(".")
	if err != nil {
		t.Fatal(err)
	}
	if desktop.ID == studio.ID || desktop.Name == studio.Name {
		t.Errorf("both apps are %s (%s)", desktop.Name, desktop.ID)
	}
	if desktop.Version != studio.Version || desktop.Updates.Key != studio.Updates.Key {
		t.Errorf("version %s and key %s, Kaji Studio has %s and %s", desktop.Version, desktop.Updates.Key, studio.Version, studio.Updates.Key)
	}
}

// NSGo packages only what lies in resources beside nsgo.yaml and refuses links there, so the notification sounds are copies.
func TestSoundsAreKajiStudios(t *testing.T) {
	sounds, err := filepath.Glob("../resources/sounds/*")
	if err != nil || len(sounds) == 0 {
		t.Fatalf("no sounds: %v", err)
	}
	for _, from := range sounds {
		want, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("resources", "sounds", filepath.Base(from)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s differs from Kaji Studio's: %v", filepath.Base(from), err)
		}
	}
}
