//go:build !js

package modals

import (
	"net"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/palette"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// TestDiagnosticsSayWhyTheComputerIsAway opens the diagnostics while nothing listens at the computer's address: the view and the copied report both have what the system said about it.
func TestDiagnosticsSayWhyTheComputerIsAway(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	for _, idiom := range []core.Idiom{core.IdiomPhone, core.IdiomDesktop} {
		var st *state.AppState
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			cx.SetTheme(palette.PhoneTheme(""))
			st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://" + addr + "/ws", SkipFirstRun: true})
			return diagnosticsDialog(cx, st)
		}, nsgotest.Size(800, 640), nsgotest.Idiom(idiom))
		app.WaitUntil(20*time.Second, func() bool { return st.ConnStatus.GetUntracked() == "error" })
		app.Post(func() { st.DiagnosticsOpen.Set(true) })
		app.WaitFor("id:diagnostics-reason >> text:"+addr, 3*time.Second)
		app.Press("id:btn-copy-diagnostics")
		app.WaitUntil(3*time.Second, func() bool {
			return strings.Contains(app.Clipboard, `"connectionError": "dial tcp `+addr)
		})
	}
}
