package workspace

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// TestScriptsPaneMarksUnusedVariables: a variable that the project's .env may not set is listed, and says that no process gets it.
func TestScriptsPaneMarksUnusedVariables(t *testing.T) {
	s, _ := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node { return toolPane(cx, app, state.PaneScripts) })
	s.WaitFor("id:ws-env-key-input", 3*time.Second)
	s.state.WorkspaceEnv.Set(map[string]string{"PORT": "8080", "ZDOTDIR": "./x"})
	s.state.WorkspaceEnvUnused.Set([]string{"ZDOTDIR"})
	s.Settle()
	if !s.Exists("id:ws-env-unused-ZDOTDIR") || !s.Exists("id:ws-env-row-PORT") || s.Exists("id:ws-env-unused-PORT") {
		t.Fatal("the marks are not at the variables that are not used")
	}
	s.state.WorkspaceEnvUnused.Set(nil)
	s.Settle()
	if s.Exists("id:ws-env-unused-ZDOTDIR") {
		t.Fatal("the mark stays after the user has set the variable")
	}
}
