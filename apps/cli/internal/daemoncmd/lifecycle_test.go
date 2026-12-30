//go:build !js

package daemoncmd

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/system/control"
)

func TestDiffConfigPaths(t *testing.T) {
	before := config.DefaultConfig()
	after := before
	after.ServeWebUI = !before.ServeWebUI
	after.ListenAddr = "127.0.0.1:7777"
	after.PasswordHash = "changed"
	applied, restart := diffConfigPaths(before, after)
	if !reflect.DeepEqual(applied, []string{"serve_web_ui"}) {
		t.Fatalf("applied = %v", applied)
	}
	if !reflect.DeepEqual(restart, []string{"listen_addr"}) {
		t.Fatalf("restart = %v", restart)
	}
	if a, r := diffConfigPaths(before, before); len(a)+len(r) != 0 {
		t.Fatalf("identical configs reported changes: %v %v", a, r)
	}
}

// Setup over SSH reads the web app of the daemon it replaces here.
func TestProcessStatusTellsTheWebApp(t *testing.T) {
	for _, c := range []struct {
		name string
		rec  config.PIDRecord
		web  any
		dir  any
	}{
		{name: "none"},
		{name: "a flag", rec: config.PIDRecord{WebUI: true}, web: true, dir: ""},
		{name: "a folder without a web build", rec: config.PIDRecord{WebUIDir: t.TempDir()}},
	} {
		got := processStatus(control.Instance{PIDRecord: c.rec}, true)
		if got["webUI"] != c.web || got["webUIDir"] != c.dir || got["running"] != true {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
