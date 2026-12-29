//go:build !js && !ios && !android

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The phone's app and the desktop's are one app to the links and the user, although NSGo builds each from a project of its own, and each keeps the ID it is installed or in the store with.
func TestProjectMatchesTheDesktop(t *testing.T) {
	read := func(path string) (project struct {
		Name, ID, Version string
		URLSchemes        []string `yaml:"url_schemes"`
	}) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(data, &project); err != nil {
			t.Fatal(err)
		}
		return project
	}
	phone, desktop := read("nsgo.yaml"), read("../kaji/nsgo.yaml")
	if phone.ID != "ai.yldm.kaji" || desktop.ID != "dev.yldm.kaji" {
		t.Errorf("the phone's ID is %s and the desktop's %s, which their updates cannot follow", phone.ID, desktop.ID)
	}
	if phone.Name != desktop.Name || !slices.Equal(phone.URLSchemes, []string{"kaji"}) || !slices.Contains(desktop.URLSchemes, "kaji") {
		t.Errorf("mobile/nsgo.yaml has %+v, kaji/nsgo.yaml %+v", phone, desktop)
	}

	var listing struct {
		AppStore struct{ Version string } `yaml:"app_store"`
	}
	data, err := os.ReadFile("store/listing.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &listing); err != nil {
		t.Fatal(err)
	}
	if phone.Version == "" || strings.Count(phone.Version, ".") != 2 || listing.AppStore.Version != phone.Version {
		t.Errorf("nsgo.yaml has version %q and store/listing.yaml %q, want the same three numbers", phone.Version, listing.AppStore.Version)
	}

	// NSGo ships the resources beside each project and follows no link out of it, so the sounds of the notifications are here twice.
	sounds, err := filepath.Glob("../kaji/resources/sounds/*.wav")
	if err != nil || len(sounds) == 0 {
		t.Fatalf("no sounds: %v", err)
	}
	for _, path := range sounds {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join("resources", "sounds", filepath.Base(path)))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("the phone's %s is not the desktop's: %v", filepath.Base(path), err)
		}
	}
}
