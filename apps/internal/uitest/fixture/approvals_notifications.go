//go:build !js

package fixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StartApprovalsTestApp starts the demo workspace in English, so selectors and screenshots stay stable, and returns a client of its daemon and the demo agent.
func StartApprovalsTestApp(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *client.Client, protocol.SessionSnapshot) {
	t.Helper()
	return StartApprovalsTestAppWith(t, state.BootOptions{}, opts...)
}

// StartApprovalsTestAppWith is StartApprovalsTestApp with boot options of the test's own.
func StartApprovalsTestAppWith(t *testing.T, boot state.BootOptions, opts ...nsgotest.Option) (*nsgotest.App, *client.Client, protocol.SessionSnapshot) {
	t.Helper()
	// The demo agent asks before it runs tests, which subagents may do without an answer unless auto_approve is off.
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("auto_approve: off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	boot.DaemonURL, boot.SkipFirstRun = d.WSURL(), true
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root(cx, boot)
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), EnglishStorage(nil)}, opts...)...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 5*time.Second)

	cl := DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("demo agent: %v %+v", err, sessions)
	}
	return app, cl, sessions[0]
}

// FocusingViews starts a headless app on macOS, whose views other than text fields take the keyboard focus, as the attention slot does; under -target the platform's focus holds.
func FocusingViews() nsgotest.Option {
	return nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})
}

// Headless reports whether the test runs headless, where it sees the OS notifications the app shows and toasts leave at once; a platform target over SSH has no notification center to read and animates toasts out on its own clock.
func Headless() bool { return nsgotest.Target() == "" }
