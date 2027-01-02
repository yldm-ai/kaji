//go:build !js && !ios && !android

package shell

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestEachComputerHasItsOwnWebView goes from the page of one computer to that of another, which must not find what the first one stored.
func TestEachComputerHasItsOwnWebView(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Secrets(map[string]string{}))
	publish := func(home, text string) {
		t.Helper()
		dir := t.TempDir()
		for name, data := range map[string]string{"index.html": "<head></head>" + text, "nsgo.json": `{"version":"1","wasm":"app.wasm"}`, "app.wasm.gzip": "app"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := phoneui.New(home).Publish(dir); err != nil {
			t.Fatal(err)
		}
	}
	const page = "id:computer-page"
	open := func(name string) (string, *nsgotest.View) {
		t.Helper()
		home := t.TempDir()
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		publish(home, name)
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
		if err != nil {
			t.Fatal(err)
		}
		app.Post(func() {
			if err := s.AddHostFromPairing(inv.Link, name); err != nil {
				t.Error(err)
			}
		})
		app.WaitUntil(20*time.Second, func() bool {
			return len(app.QueryMounted(page)) == 0 && core.Untracked(s.Scope, s.ComputerUI.Offered)
		})
		app.Post(func() { s.ComputerUI.SetOn(true) })
		app.WaitUntil(20*time.Second, func() bool { return len(app.QueryMounted(page)) == 1 })
		return home, app.FindMounted(page)
	}
	_, first := open("Studio")
	home, second := open("Colleague")
	// The first page was gone before the second came, so the second has a view of its own, which may have the ID of the first again.
	if first.Web.DataStore == second.Web.DataStore || first.Web.DataStore == "" || second.Web.DataStore == "" {
		t.Errorf("the stores of the pages are %q and %q", first.Web.DataStore, second.Web.DataStore)
	}

	// An update of the same computer keeps what its page stored.
	before := core.Untracked(s.Scope, s.ComputerUI.Source)
	app.Post(func() { s.ComputerUI.PageMessage("kaji-ui:ready") })
	publish(home, "newer")
	app.WaitFor("text:Load", 20*time.Second)
	app.Press("text:Load")
	app.WaitUntil(20*time.Second, func() bool { return core.Untracked(s.Scope, s.ComputerUI.Source) != before })
	if now := app.FindMounted(page).Web.DataStore; now != second.Web.DataStore {
		t.Errorf("after an update the store is %q, before %q", now, second.Web.DataStore)
	}
}
