//go:build !js

package automation

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// ScriptsConfig covers a kaji.yaml that cannot be used: the Scripts pane says why instead of guessing, a script that failed goes to a session, and so does the setup of a workspace without scripts.
func ScriptsConfig(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("id:workspace-surface >> text:Analysis for", 8*time.Second)
	dir := fixture.DemoWorkspaceCwd(t, d)
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("scripts:\n  - id: web\n    command: npm run dev\n    servicePort: web\n")
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("id:scripts-config-error", 8*time.Second)
	app.WaitFor("text:/line 4: cannot unmarshal/", 3*time.Second)
	if app.Exists("id:script-run-test") {
		t.Fatal("the scripts guessed from go.mod show although kaji.yaml is broken")
	}
	app.Settle()
	app.Screenshot("scripts-config/desktop-error")

	// The corrected file has as many lines, so only Reload tells the pane about it, unless the pane reads the file again by itself first.
	write("scripts:\n  - id: web\n    command: npm run dev\n    servicePort: 5173\n")
	if app.Exists("id:scripts-reload") {
		app.Press("id:scripts-reload")
	}
	app.WaitForGone("id:scripts-config-error", 8*time.Second)
	app.WaitFor("id:script-run-web", 3*time.Second)

	// A script that ends with an error goes to a session with the end of its output.
	write("scripts:\n  - id: check\n    command: \"echo missing module && exit 3\"\n")
	app.WaitFor("id:script-run-check", 8*time.Second)
	if app.Exists("id:script-fix-check") {
		t.Fatal("a script that never ran is to be fixed")
	}
	app.Press("id:script-run-check")
	app.WaitFor("id:script-fix-check", 15*time.Second)
	app.Settle()
	app.Screenshot("scripts-config/desktop-failed")
	app.Press("id:script-fix-check")
	app.WaitFor("text:/ended with exit code 3/ >> nth=0", 8*time.Second)
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:script-run-check", 8*time.Second)

	// Nothing to guess from either.
	for _, name := range []string{"kaji.yaml", "go.mod"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("id:btn-scripts-configure", 10*time.Second)
	app.Settle()
	app.Screenshot("scripts-config/desktop-empty")
	app.Press("id:btn-scripts-configure")
	// The demo agent quotes the prompt it was given.
	app.WaitFor("text:/Set up this workspace.s run commands/ >> nth=0", 8*time.Second)
}
