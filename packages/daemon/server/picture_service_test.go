//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The key of the service for pictures reaches that service alone: not config.yaml, not a client, not another server.
func TestPictureKeyStaysOnTheHost(t *testing.T) {
	const key = "picture-key-7341"
	home := t.TempDir()
	d := startTestDaemon(t, home)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	set := func(edit func(*protocol.PictureService)) (protocol.PictureService, error) {
		t.Helper()
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		edit(&cfg.Pictures)
		cfg, err = cl.SetDaemonConfig(ctx, cfg)
		return cfg.Pictures, err
	}
	used := func() string {
		s, err := d.pictureService()
		if err != nil {
			t.Fatal(err)
		}
		return s.Key
	}
	if _, err := d.pictureService(); err == nil {
		t.Fatal("there is a service before the user named one")
	}
	if _, err := set(func(p *protocol.PictureService) { p.Key = key }); err == nil {
		t.Fatal("a key without a service was taken")
	}
	if _, err := set(func(p *protocol.PictureService) { p.URL = "https://user:pass@pictures.example.com/v1" }); err == nil {
		t.Fatal("an address with a password was taken")
	}

	got, err := set(func(p *protocol.PictureService) {
		*p = protocol.PictureService{URL: " https://pictures.example.com/v1/ ", Model: "painter-1", Key: key}
	})
	if want := (protocol.PictureService{URL: "https://pictures.example.com/v1", Model: "painter-1", KeySet: true}); err != nil || got != want {
		t.Fatalf("saved %+v (%v), want %+v", got, err, want)
	}
	if used() != key {
		t.Fatal("the key is not used")
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), key) || !strings.Contains(string(raw), "pictures.example.com") {
		t.Fatalf("config.yaml:\n%s", raw)
	}

	// Another version of the API on the same server keeps the key, another server does not get it.
	if got, err := set(func(p *protocol.PictureService) { p.URL = "https://pictures.example.com/v2" }); err != nil || !got.KeySet || used() != key {
		t.Fatalf("%+v %v", got, err)
	}
	if got, err := set(func(p *protocol.PictureService) { p.URL = "https://elsewhere.example.com/v1" }); err != nil || got.KeySet || used() != "" {
		t.Fatalf("the key went along to another server: %+v %v", got, err)
	}
	if got, err := set(func(p *protocol.PictureService) { p.URL = "https://pictures.example.com/v1" }); err != nil || got.KeySet {
		t.Fatalf("a dropped key came back: %+v %v", got, err)
	}

	// An app that does not know the setting leaves it alone.
	if err := cl.Call(ctx, protocol.MsgDaemonConfigSetReq, map[string]any{"defaultProvider": "claude"}, nil); err != nil {
		t.Fatal(err)
	}
	if s, err := d.pictureService(); err != nil || s.Model != "painter-1" {
		t.Fatalf("%+v %v", s, err)
	}
}
