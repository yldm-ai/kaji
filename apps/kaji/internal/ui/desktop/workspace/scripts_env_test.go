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

// TestScriptsPaneKeepsTheVariablesInTheirCard gives the pane the width of a narrow side panel.
func TestScriptsPaneKeepsTheVariablesInTheirCard(t *testing.T) {
	s, _ := startTwoWorkspaces(t, func(cx *core.Scope, app *state.AppState) core.Node { return toolPane(cx, app, state.PaneScripts) })
	s.WaitFor("id:ws-env-section", 3*time.Second)
	s.Resize(300, 900)
	s.Settle()
	card, text := s.Find("id:ws-env-section").WindowFrame(), s.Find("id:ws-env-section >> text:/injected into/").WindowFrame()
	if end := card.Origin.X + card.Size.Width; text.Origin.X+text.Size.Width > end {
		t.Fatalf("the text ends at %v, outside its card, which ends at %v", text.Origin.X+text.Size.Width, end)
	}
}
