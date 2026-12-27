//go:build !js && !ios && !android

package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ade "github.com/yldm-ai/kaji/apps/kaji/internal/ui/desktop"
	"github.com/yldm-ai/kaji/packages/protocol"
	"go.yaml.in/yaml/v3"
)

// The independent Studio app owns a scheme and a signed update feed of its own.
func TestStudioProject(t *testing.T) {
	var cfg struct {
		Name, ID, Version string
		Schemes           []string `yaml:"url_schemes"`
		Release           struct {
			Prefix string `yaml:"tag_prefix"`
		}
		Updates struct{ Feed string }
	}
	data, err := os.ReadFile("nsgo.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err = yaml.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "Kaji Studio" || cfg.ID != protocol.StudioAppID || cfg.Version == "" || cfg.Release.Prefix != "studio-v" || !strings.HasSuffix(cfg.Updates.Feed, "/studio-feed/") {
		t.Fatalf("Studio lost its own identity or updates: %+v", cfg)
	}
	target, err := url.Parse(ade.StudioURL)
	if err != nil || len(cfg.Schemes) != 1 || target.Scheme != cfg.Schemes[0] || target.Host != "open" {
		t.Fatalf("Desktop opens %q but Studio handles %v", ade.StudioURL, cfg.Schemes)
	}
	sounds, err := filepath.Glob("../resources/sounds/*.wav")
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
			t.Errorf("the Studio's %s is not the desktop's: %v", filepath.Base(path), err)
		}
	}
}
