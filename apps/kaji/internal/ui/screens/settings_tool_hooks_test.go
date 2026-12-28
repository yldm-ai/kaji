//go:build !js

package screens

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startHooks shows the page for a session with these rights. The host keeps what is saved.
func startHooks(t *testing.T, hooks []protocol.ToolHook, rights ...protocol.DaemonPermission) *fakehost.App {
	t.Helper()
	answer := func() any { return protocol.ToolHooksResponse{Hooks: slices.Clone(hooks)} }
	return fakehost.Start(t, func(h *fakehost.Host) {
		h.Answer(protocol.MsgToolHooksListReq, func(json.RawMessage) (any, string) { return answer(), "" })
		h.Answer(protocol.MsgToolHooksSaveReq, func(raw json.RawMessage) (any, string) {
			var req protocol.ToolHookSaveRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			if i := slices.IndexFunc(hooks, func(h protocol.ToolHook) bool { return h.ID == req.Hook.ID }); i >= 0 {
				hooks[i] = req.Hook
			} else {
				req.Hook.ID = "new"
				hooks = append(hooks, req.Hook)
			}
			return answer(), ""
		})
		h.Answer(protocol.MsgToolHooksDeleteReq, func(raw json.RawMessage) (any, string) {
			var req protocol.ToolHookDeleteRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err.Error()
			}
			hooks = slices.DeleteFunc(hooks, func(h protocol.ToolHook) bool { return h.ID == req.ID })
			return answer(), ""
		})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
			s.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
				info.Access = &protocol.SessionAccess{Permissions: rights}
				info.Features.ToolHooks = true
				return info
			})
			return settingsToolHooks(cx, s)
		}}
	})
}

func TestOwnerChangesHooks(t *testing.T) {
	hooks := []protocol.ToolHook{{ID: "one", When: protocol.ToolHookBefore, Tools: "mcp__github__*", Command: "./check.sh", TimeoutSec: 45}}
	r := startHooks(t, hooks, protocol.PermAccessManage)
	saved := func(n int) protocol.ToolHook {
		t.Helper()
		r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgToolHooksSaveReq)) == n })
		var req protocol.ToolHookSaveRequest
		if err := json.Unmarshal(r.Host.Got(protocol.MsgToolHooksSaveReq)[n-1], &req); err != nil {
			t.Fatal(err)
		}
		return req.Hook
	}
	r.WaitFor("id:settings-hooks-row-one >> text:Before a tool · mcp__github__*", 5*time.Second)

	// Changing one keeps what the form does not offer, such as a time set in config.yaml.
	r.Press("id:settings-hooks-edit-one")
	r.WaitFor("id:settings-hooks-names", 3*time.Second)
	if got := r.Find("id:settings-hooks-names").Text; got != "mcp__github__*" {
		t.Fatalf("the form names the tools %q", got)
	}
	r.Type("id:settings-hooks-command", " --strict")
	r.Press("id:settings-hooks-save")
	if got, want := saved(1), (protocol.ToolHook{ID: "one", When: protocol.ToolHookBefore, Tools: "mcp__github__*", Command: "./check.sh --strict", TimeoutSec: 45}); got != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	r.WaitForGone("id:settings-hooks-form", 3*time.Second)

	r.Press("id:settings-hooks-add")
	r.WaitFor("id:settings-hooks-command", 3*time.Second)
	if r.Enabled("id:settings-hooks-save") {
		t.Error("a hook without a command can be saved")
	}
	r.Type("id:settings-hooks-command", "gofmt -w $KAJI_FILE")
	r.Press("id:settings-hooks-save")
	if got, want := saved(2), (protocol.ToolHook{When: protocol.ToolHookAfter, Tools: protocol.ToolHookEdits, Command: "gofmt -w $KAJI_FILE"}); got != want {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	r.WaitFor("id:settings-hooks-row-new >> text:After a tool · File changes", 3*time.Second)

	r.Press("id:settings-hooks-on-new")
	if got := saved(3); !got.Disabled || got.ID != "new" {
		t.Fatalf("saved %+v, want it off", got)
	}
	r.Press("id:settings-hooks-delete-one")
	r.WaitFor("id:settings-hooks-delete-confirm-one", 3*time.Second)
	r.Press("id:settings-hooks-delete-confirm-one")
	r.WaitForGone("id:settings-hooks-row-one", 5*time.Second)
}

func TestOthersSeeThatHooksAreTheOwners(t *testing.T) {
	r := startHooks(t, []protocol.ToolHook{{ID: "one", When: protocol.ToolHookBefore, Command: "x"}}, protocol.PermDaemonManage)
	r.WaitFor("text:Only the owner of this computer can see and change its hooks", 5*time.Second)
	if r.Exists("id:settings-hooks-add") || len(r.Host.Got(protocol.MsgToolHooksListReq)) != 0 {
		t.Fatal("the page asks for hooks that are not this session's to see")
	}
}
