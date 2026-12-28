//go:build !js

package server

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWebAppIsOffUntilAsked: a daemon without a web build serves its own page, and web_ui.enabled takes effect while it runs, whatever a client saves.
func TestWebAppIsOffUntilAsked(t *testing.T) {
	home := t.TempDir()
	d := startMockDaemon(t, home, "127.0.0.1:0")
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL()}, client.EventHandlers{})
	page := func() string {
		t.Helper()
		resp, err := http.Get("http://" + d.Addr() + "/sessions/1")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if got := resp.Header.Get("Content-Security-Policy"); got != "frame-ancestors 'none'" {
			t.Errorf("another site can frame the page: %q", got)
		}
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if got := page(); !strings.Contains(got, "--web-ui-dir") || d.webAppStatus().State != "" {
		t.Fatalf("status %+v, page %s", d.webAppStatus(), got)
	}
	f, err := os.OpenFile(filepath.Join(home, "config.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("web_ui:\n  enabled: true\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, err := cl.ReloadDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); d.webAppStatus().State != protocol.WebUIMissing; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("status %+v", d.webAppStatus())
		}
	}
	// Tests are a development build, which has no release to fetch from.
	if got := page(); !strings.Contains(got, "development build") || !strings.Contains(got, "--web-ui-dir") {
		t.Fatalf("page %s", got)
	}
	cfg.KeepAwake = protocol.KeepAwakeOff
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if !d.cfgMgr.Config().WebUI.Enabled || d.webAppStatus().State == "" {
		t.Fatal("a client that saves the settings turned it off")
	}
}
