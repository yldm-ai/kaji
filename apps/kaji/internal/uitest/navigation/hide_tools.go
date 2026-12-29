//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HideTools covers the tools the user hides, in Settings and in Kaji Studio with a right-click on the tool bar: two go at once, one of them stays while it is open, the command center still opens it, a pane leaves the menu of a new tab, and Settings counts them and puts one back.
func HideTools(t *testing.T) { fixture.InShells(t, hideTools) }

func hideTools(t *testing.T, studio bool) {
	app, cl, repo := startHomeTestApp(t, 1280, 900, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: "tools"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:nav-fleet", 5*time.Second)
	app.Settle()
	app.Screenshot(fixture.ShotName("hide-tools/before"))

	bots := "id:sidebar-bots-section"
	if studio {
		bots = "id:rail-bots"
		app.RightClick("id:tool-stripe")
	} else {
		app.WaitFor(bots, 3*time.Second)
		fixture.OpenSettingsSection(app, "appearance")
		app.ScrollIntoView("id:settings-tools")
		app.Settle()
		app.Press("id:settings-tools")
	}
	app.WaitFor("id:tool-check-fleet", 3*time.Second)
	app.Settle()
	app.Screenshot(fixture.ShotName("hide-tools/menu"))
	app.Press("id:tool-check-fleet")
	app.Press("id:tool-check-bot_hub")
	app.Press("id:tool-check-pane.design")
	app.Key("escape")
	app.WaitForGone("id:tool-check-fleet", 3*time.Second)
	fixture.LeaveSettings(app)
	app.WaitFor("id:left-sidebar", 3*time.Second)
	app.WaitForGone("id:nav-fleet", 3*time.Second)
	app.WaitForGone(bots, 3*time.Second)
	app.Settle()
	app.Screenshot(fixture.ShotName("hide-tools/after"))

	// A hidden place still opens from the command center, and its button shows as long as it is open.
	fixture.RunPaletteCommand(app, "Session Fleet")
	app.WaitFor("id:screen-fleet", 3*time.Second)
	app.WaitFor("id:nav-fleet", 3*time.Second)

	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitForGone("id:nav-fleet", 3*time.Second)
	if studio {
		app.WaitFor("id:ws-new-tab", 5*time.Second)
		app.Press("id:ws-new-tab")
		app.WaitFor("id:ws-more-pane-diff", 3*time.Second)
	} else {
		app.WaitFor("id:rail-tools", 5*time.Second)
		app.Press("id:rail-tools")
		app.WaitFor("id:rail-pin-git", 3*time.Second)
	}
	if app.Exists("id:ws-more-pane-design") || app.Exists("id:rail-pin-design") || app.Exists("id:rail-design") {
		t.Error("a hidden pane is still offered for a new tab")
	}
	app.Key("escape")

	fixture.OpenSettingsSection(app, "appearance")
	app.WaitFor("id:settings-tools >> text:3 hidden", 5*time.Second)
	app.ScrollIntoView("id:settings-tools")
	app.Settle()
	app.Screenshot(fixture.ShotName("hide-tools/settings"))
	app.Press("id:settings-tools")
	app.WaitFor("id:tool-check-fleet", 3*time.Second)
	app.Press("id:tool-check-fleet")
	app.WaitFor("id:settings-tools >> text:2 hidden", 3*time.Second)
	if studio {
		app.WaitFor("id:nav-fleet", 3*time.Second)
		return
	}
	if app.Exists("id:tool-check-focus-mode") {
		t.Error("Settings offers to hide a button that Kaji Desktop does not have")
	}
	// The panels of the title bar.
	app.Press("id:tool-check-terminal-dock")
	app.Press("id:tool-check-pane.diff")
	app.Key("escape")
	fixture.LeaveSettings(app)
	app.WaitFor("id:nav-fleet", 3*time.Second)
	app.Press("id:ws-row-" + ws.Workspace.ID)
	app.WaitFor("id:workbench-files", 3*time.Second)
	if app.Exists("id:workbench-terminal") || app.Exists("id:workbench-review") {
		t.Error("the title bar shows a hidden panel")
	}
	fixture.ShowToolPane(app, "terminal")
	app.WaitFor("id:workbench-terminal", 5*time.Second)
}
