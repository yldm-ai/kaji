package sidebar

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TaskTitle names a workspace after the work in it. A chosen name stays. A branch or folder alone says little about the task a click will open, and several workspaces can share it.
func TaskTitle(w protocol.Workspace, sessionTitle string) string {
	if w.UserTitled() || w.Title != protocol.WorkspacePlaceholderTitle(w.Branch, w.Cwd) {
		return w.Title
	}
	if title := strings.TrimSpace(sessionTitle); title != "" && !protocol.IsDefaultSessionTitle(title) {
		return title
	}
	return w.Title
}
