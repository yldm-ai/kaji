//go:build !js

package workspace

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

// TestGitChoicesHaveNames reads the choice of a branch and of the changes to review to a screen reader.
func TestGitChoicesHaveNames(t *testing.T) {
	for _, c := range []struct {
		pane     state.PaneKind
		id, want string
	}{
		{state.PaneGit, "id:git-branch-select", "Branch"},
		{state.PaneDiff, "id:diff-mode-select", "Changes to show"},
	} {
		r, _ := startAway(t, func(cx *core.Scope, app *state.AppState) core.Node { return toolPane(cx, app, c.pane) })
		if got := r.Find(c.id).Props.Label; got != c.want {
			t.Errorf("%s is called %q, want %q", c.id, got, c.want)
		}
	}
}
