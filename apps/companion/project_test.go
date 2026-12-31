//go:build !js && !ios && !android

package main

import (
	"context"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/widget"
	"github.com/yldm-ai/kaji/apps/internal/state"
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
	phone, desktop := read("nsgo.yaml"), read("../ade/nsgo.yaml")
	if phone.ID != "ai.yldm.kaji" || desktop.ID != "dev.yldm.kaji" {
		t.Errorf("the phone's ID is %s and the desktop's %s, which their updates cannot follow", phone.ID, desktop.ID)
	}
	if phone.Name != desktop.Name || !slices.Equal(phone.URLSchemes, []string{"kaji"}) || !slices.Contains(desktop.URLSchemes, "kaji") {
		t.Errorf("companion/nsgo.yaml has %+v, ade/nsgo.yaml %+v", phone, desktop)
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
}

// What nsgo.yaml lets Siri and the Shortcuts app ask reaches the app: a link opens a draft with the user's words, and state answers an intent without one. Shortcuts that users made name the intents, so their IDs and parameters stay.
func TestIntentsReachTheApp(t *testing.T) {
	data, err := os.ReadFile("nsgo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		Intents []struct {
			ID, Link   string
			Parameters []struct{ Name string }
		}
	}
	if err := yaml.Unmarshal(data, &project); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	var ids []string
	for _, in := range project.Intents {
		ids = append(ids, in.ID)
		if in.Link == "" {
			if _, err := state.AnswerIntent(gone, widget.Intent{ID: in.ID, Language: "en"}); err != nil {
				t.Errorf("%s: %v", in.ID, err)
			}
			continue
		}
		link := in.Link
		for _, p := range in.Parameters {
			link = strings.ReplaceAll(link, "{"+p.Name+"}", url.PathEscape("Fix the login"))
		}
		if got, err := state.ParsePromptLink(link); err != nil || got == nil || got.Prompt != "Fix the login" {
			t.Errorf("%s opens %s, read as %+v, %v", in.ID, link, got, err)
		}
	}
	if !slices.Equal(ids, []string{"start", "waiting"}) {
		t.Errorf("the intents are %q", ids)
	}
}
