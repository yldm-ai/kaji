//go:build !js

package fixture

import (
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// ShowToolPane exercises the public document picker on desktop.
func ShowToolPane(app *nsgotest.App, kind string) {
	if app.Exists("id:tab-" + kind) {
		app.Press("id:tab-" + kind)
		return
	}
	if kind == "chat" {
		app.Key("mod+alt+1")
		return
	}
	switch kind {
	case "diff":
		if app.Exists("id:workbench-review") {
			app.Press("id:workbench-review")
			return
		}
	case "terminal":
		if app.Exists("id:workbench-terminal") {
			app.Press("id:workbench-terminal")
			return
		}
	}
	if app.Exists("id:desktop-tool-rail") {
		if app.Exists("id:rail-" + kind) {
			app.Press("id:rail-" + kind)
		} else {
			app.Press("id:rail-tools")
			app.WaitFor("id:rail-open-"+kind, 3*time.Second)
			app.Press("id:rail-open-" + kind)
		}
		return
	}
	if !app.Exists("id:ws-new-tab") && app.Exists("id:atelier-details") {
		app.Press("id:atelier-details")
		app.WaitFor("id:ws-new-tab", 3*time.Second)
	}
	app.Press("id:ws-new-tab")
	app.WaitFor("id:ws-more-pane-"+kind, 3*time.Second)
	app.Press("id:ws-more-pane-" + kind)
}

// ShowDocument switches directly to an open document or opens it from the picker.
func ShowDocument(app *nsgotest.App, kind string) {
	if app.Exists("id:tab-" + kind) {
		app.Press("id:tab-" + kind)
	} else if kind == "chat" && app.Exists("id:pane-chat") {
		return
	} else {
		ShowToolPane(app, kind)
	}
}

// ShowFiles shows the files of the workspace beside it, unless they show already.
func ShowFiles(app *nsgotest.App) {
	app.WaitFor("id:workspace-surface", 5*time.Second)
	if !app.Exists("id:desktop-explorer-panel") {
		app.Press("id:workbench-files")
	}
	app.WaitFor("id:desktop-explorer-panel", 3*time.Second)
}

func NewSessionDraft(app *nsgotest.App) {
	if app.Exists("id:workbench-new-chat") {
		app.Press("id:workbench-new-chat")
		return
	}
	if app.Exists("id:ws-new-tab") {
		app.Press("id:ws-new-tab")
	}
	app.Press("id:btn-new-session")
}

// ToggleReviewSplit also works before Review has been opened.
func ToggleReviewSplit(app *nsgotest.App) {
	if app.Exists("id:tab-diff") {
		app.RightClick("id:tab-diff")
		app.Press("id:split-review")
	} else {
		app.Key("mod+\\")
	}
}
