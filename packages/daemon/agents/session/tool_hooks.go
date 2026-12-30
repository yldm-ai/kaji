//go:build !js

package session

import (
	"cmp"
	"context"
	"maps"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolaction"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetToolHooks sets where the owner's commands around tools are read from. Each turn takes those of its start along.
func (m *Manager) SetToolHooks(fn func() providers.ToolHooks) { m.toolHooks.Store(&fn) }

// withToolHooks gives req the owner's commands around tools. An agent that cannot be made to run them itself has them run by Kaji: before the tools it asks about, and after those it reports.
func (m *Manager) withToolHooks(req *providers.TurnRequest, provider string, sink *managerSink) {
	fn := m.toolHooks.Load()
	if fn == nil {
		return
	}
	req.ToolHooks = (*fn)()
	if len(req.ToolHooks.Hooks) == 0 {
		return
	}
	prov, ok := m.getRegistry().Get(provider)
	if !ok || providers.RunsToolHooks(prov) {
		return
	}
	h := &turnHooks{m: m, sink: sink, hooks: req.ToolHooks.Hooks, call: toolhooks.Call{SessionID: req.SessionID, Provider: provider, Cwd: req.Cwd, Folder: req.Cwd, Env: maps.Clone(req.Env)}}
	sink.mu.Lock()
	sink.hooks = h
	sink.mu.Unlock()
	if len(protocol.ToolHooksFor(h.hooks, protocol.ToolHookBefore)) == 0 || req.AskPermissionResponse == nil {
		return
	}
	ask := req.AskPermissionResponse
	req.AskPermissionResponse = func(ctx context.Context, perm protocol.SessionPermissionRequest) (protocol.PermissionResponseRequest, error) {
		if message, refused := h.before(ctx, perm); refused {
			return protocol.PermissionResponseRequest{SessionID: perm.SessionID, PermissionID: perm.ID, Decision: protocol.PermissionDeny, Message: message}, nil
		}
		resp, err := ask(ctx, perm)
		if resp.Decision == protocol.PermissionAllowAlways {
			// Kaji remembers it. An agent that did would not ask again, and the commands would not run.
			resp.Decision = protocol.PermissionAllowOnce
		}
		return resp, err
	}
	req.AskPermission = func(ctx context.Context, perm protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
		resp, err := req.AskPermissionResponse(ctx, perm)
		return resp.Decision, err
	}
}

// turnHooks runs the owner's commands for a turn whose agent does not run them.
type turnHooks struct {
	m     *Manager
	sink  *managerSink
	hooks []protocol.ToolHook
	// call is what every call of the turn has in common.
	call toolhooks.Call
	// last is closed once the commands for the tool before are through, which keeps them in the order of the tools.
	last chan struct{}
}

func (h *turnHooks) run(ctx context.Context, when string, call toolhooks.Call) toolhooks.Result {
	res := toolhooks.Run(ctx, h.hooks, when, call)
	for _, p := range res.Problems {
		h.sink.OnNotice("warning", p)
	}
	return res
}

// before runs the commands before a tool the agent asks about. The user reads a refusal in the conversation, because most of these agents hear only that they may not.
func (h *turnHooks) before(ctx context.Context, perm protocol.SessionPermissionRequest) (message string, refused bool) {
	call := h.call
	call.Tool, call.CallID, call.Input, call.Command, call.Path = perm.ToolName, perm.ID, perm.Input, perm.Command, perm.FilePath
	call.Kind = toolaction.Kind(perm.ToolKind)
	res := h.run(ctx, protocol.ToolHookBefore, call)
	if !res.Blocked {
		return "", false
	}
	message = providers.ToolRefusal(res)
	h.sink.OnNotice("info", message)
	return message, true
}

// detailKinds are what the details of a call say about what it does.
var detailKinds = map[protocol.ToolCallDetailType]toolaction.Kind{
	protocol.ToolDetailShell: toolaction.KindShell, protocol.ToolDetailEdit: toolaction.KindEdit, protocol.ToolDetailWrite: toolaction.KindEdit,
	protocol.ToolDetailRead: toolaction.KindRead, protocol.ToolDetailSearch: toolaction.KindRead, protocol.ToolDetailFetch: toolaction.KindNetwork,
}

// after runs the commands after a tool that item shows as finished, without holding up the agent's stream. The caller holds the sink's lock.
func (h *turnHooks) after(item protocol.TimelineItem) {
	if len(protocol.ToolHooksFor(h.hooks, protocol.ToolHookAfter)) == 0 {
		return
	}
	call := h.call
	call.Tool, call.CallID, call.Failed = item.ToolName, item.CallID, item.ToolStatus != protocol.ToolCallCompleted
	if d := item.Detail; d != nil {
		call.Input, call.Command, call.Path, call.Output = d.RawInput, d.Command, d.FilePath, d.Output
		call.Cwd = cmp.Or(d.Cwd, call.Cwd)
		call.Kind = detailKinds[d.Type]
	}
	before, done := h.last, make(chan struct{})
	h.last = done
	go func() {
		defer close(done)
		if before != nil {
			<-before
		}
		// A command such as a formatter ends also when the turn does; its own time limits it.
		res := h.run(context.Background(), protocol.ToolHookAfter, call)
		if res.Message == "" {
			return
		}
		if !h.m.tellTurn(h.sink, toolhooks.AfterText(call.Tool, res.Message)) {
			h.sink.OnNotice("info", res.Message)
		}
	}()
}

// tellTurn hands text to the agent of the sink's turn while it works, and reports whether it can take it. No row shows it.
func (m *Manager) tellTurn(sink *managerSink, text string) bool {
	la := sink.la
	la.steerRowMu.Lock()
	defer la.steerRowMu.Unlock()
	la.mu.Lock()
	defer la.mu.Unlock()
	if la.steerCh == nil || la.snap.ActiveTurnID != sink.turnID {
		return false
	}
	select {
	case la.steerCh <- text:
		return true
	default:
		return false
	}
}
