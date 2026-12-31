//go:build !js && !windows

package modals

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A prompt link to a repository without a project asks to add it. Its draft follows the project that is added there, and goes when the user cancels.
func TestCancelForgetsThePromptLink(t *testing.T) {
	for _, add := range []bool{true, false} {
		app, st, rocket := startAddProject(t)
		app.Post(func() {
			st.WatchPendingPromptLinks(st.Scope)
			st.OpenPromptLink(state.PromptLink{Repo: "octo/rocket", Prompt: "Fix the engine"})
		})
		app.WaitFor("id:add-project-submit", 15*time.Second)
		if add {
			app.Clear("id:add-project-repo")
			app.Type("id:add-project-repo", rocket)
			app.Type("id:add-project-clone-dir", t.TempDir())
			app.Press("id:add-project-submit")
		} else {
			app.Press("role:button Cancel")
		}
		app.WaitForGone("id:add-project-submit", 20*time.Second)
		app.Settle()
		// The project has its repository only now, so that the link can wait for it here.
		app.Post(func() {
			st.Projects.Set([]protocol.Project{{ID: "rocket", Path: "/rocket", RemoteURL: "https://github.com/octo/rocket.git"}})
			st.Workspaces.Set([]protocol.Workspace{{ID: "rocket-ws", ProjectID: "rocket", Cwd: "/rocket"}})
		})
		app.Settle()
		if opened := st.SelectedWorkspaceID.GetUntracked() == "rocket-ws"; opened != add {
			t.Errorf("added %t: the draft of the link opened %t", add, opened)
		}
	}
}
