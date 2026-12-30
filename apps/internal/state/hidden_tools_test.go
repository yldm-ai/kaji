//go:build !js

package state

import "testing"

func TestPaneToolNamesThePane(t *testing.T) {
	for _, k := range []PaneKind{PaneChat, PaneDesign, PaneDiff, PaneGit, PaneEditor, PaneTerminal, PaneBrowser, PaneScripts, PaneRepository, PaneDeploy, PaneCanvas, PaneKind("custom")} {
		if got, want := PaneTool(k), "pane."+string(k); got != want {
			t.Errorf("PaneTool(%q) = %q, want %q", k, got, want)
		}
	}
}
