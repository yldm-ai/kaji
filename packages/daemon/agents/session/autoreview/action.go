//go:build !js

// Package autoreview decides tool permission requests for the auto permission mode. Each harness's request is normalized into an Action; a deterministic classifier approves actions with clear safety evidence (read-only tools, edits inside the workspace, allow-listed shell commands), refuses to decide credential, system path and privilege escalation actions, and hands everything else to a small model reviewer that answers allow, block or ask. It ports Cindy's harness-independent auto review core (maker-core agents/shared/auto-review.ts and auto-review-decision.ts) and its Claude Code read-only tool policy.
package autoreview

import (
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolaction"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Kind classifies what a tool request does.
type Kind = toolaction.Kind

const (
	KindRead    = toolaction.KindRead
	KindEdit    = toolaction.KindEdit
	KindShell   = toolaction.KindShell
	KindNetwork = toolaction.KindNetwork
	KindOther   = toolaction.KindOther
)

// Action is a harness-independent view of one tool permission request.
type Action = toolaction.Action

// FromRequest normalizes a permission request that a harness in cwd made.
func FromRequest(req protocol.SessionPermissionRequest, cwd string) Action {
	return toolaction.FromRequest(req, cwd)
}
