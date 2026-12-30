//go:build !js

package state

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
)

func TestUserErrorTranslatesDaemonPermissionDenials(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.Post(func() {
		s.Hosts.Set([]HostEntry{{ID: "gcp-71bb020a86cc", Name: "gcp-71bb020a86cc"}})
		s.ActiveHostID.Set("gcp-71bb020a86cc")
	})
	app.Settle()
	userErr := func(raw string) string {
		var got string
		app.Post(func() { got = s.UserError(errors.New(raw)) })
		app.Settle()
		return got
	}

	for _, tc := range []struct {
		name      string
		raw       string
		wantSub   string
		forbidSub []string
	}{
		{
			name:      "remote desktop start",
			raw:       "permission denied: remote_desktop.start.request requires daemon.manage",
			wantSub:   "gcp-71bb020a86cc",
			forbidSub: []string{"remote_desktop.start.request", "daemon.manage", "permission denied:"},
		},
		{
			name:      "daemon config set",
			raw:       "permission denied: set_daemon_config_request requires daemon.manage",
			wantSub:   "Owner",
			forbidSub: []string{"set_daemon_config_request", "daemon.manage", "permission denied:"},
		},
		{
			name:      "labeled daemon config set",
			raw:       "Save failed: permission denied: set_daemon_config_request requires daemon.manage",
			wantSub:   "Owner",
			forbidSub: []string{"set_daemon_config_request", "daemon.manage", "permission denied:"},
		},
		{
			name:      "remote simulator set",
			raw:       "permission denied: remote_desktop.simulator.set.request requires daemon.manage",
			wantSub:   "Owner",
			forbidSub: []string{"remote_desktop.simulator.set.request", "daemon.manage"},
		},
		{
			name:      "generic daemon permission denial",
			raw:       "permission denied: create_project_request requires workspace.manage",
			wantSub:   "gcp-71bb020a86cc",
			forbidSub: []string{"create_project_request", "workspace.manage", "permission denied:"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := userErr(tc.raw)
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("UserError(%q) = %q, want substring %q", tc.raw, got, tc.wantSub)
			}
			for _, bad := range tc.forbidSub {
				if strings.Contains(got, bad) {
					t.Fatalf("UserError(%q) = %q, must not expose raw token %q", tc.raw, got, bad)
				}
			}
		})
	}

	// OS filesystem permission errors are not daemon RPC denials and stay verbatim.
	if got := userErr("sales.csv: permission denied"); got != "sales.csv: permission denied" {
		t.Fatalf("filesystem error was rewritten to %q", got)
	}
	if got := userErr("connection refused"); got != "connection refused" {
		t.Fatalf("ordinary error was rewritten to %q", got)
	}
}

func TestNotifyErrorDeduplicatesIdenticalCards(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})
		s.ActiveHostID.Set("gcp-71bb020a86cc")
		s.Hosts.Set([]HostEntry{{ID: "gcp-71bb020a86cc", Name: "gcp-71bb020a86cc"}})
		return ui.Toasts{Toaster: s.Toasts}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))

	app.Post(func() {
		s.Toasts.Limit = 1
		s.Toasts.Show(ui.ToastContent{Title: "sentinel", Duration: -1})
		// Repeated taps on Enable or identical errors must not stack duplicate toast cards.
		s.NotifyError("permission denied: set_daemon_config_request requires daemon.manage")
		s.NotifyError("permission denied: set_daemon_config_request requires daemon.manage")
		s.NotifyError("permission denied: set_daemon_config_request requires daemon.manage")
	})
	app.Settle()
	if waiting := core.Untracked(s.Scope, s.Toasts.Waiting); waiting != 1 {
		t.Fatalf("identical errors stacked %d waiting toasts, want 1", waiting)
	}
	// A distinct error still queues normally.
	app.Post(func() {
		s.NotifyError("connection refused")
	})
	app.Settle()
	if waiting := core.Untracked(s.Scope, s.Toasts.Waiting); waiting != 2 {
		t.Fatalf("distinct error waiting count = %d, want 2", waiting)
	}
}
