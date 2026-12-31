//go:build !js

package mcp

import (
	"context"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session/locks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type localLockService struct {
	*locks.Table
}

func (l localLockService) List(context.Context) ([]protocol.SessionLock, error) {
	return l.Table.List(), nil
}

func TestLockTools(t *testing.T) {
	srv, am, _ := newTestServer(t, protocol.DaemonConfig{})
	if slices.Contains(srv.ToolNames(""), "list_locks") {
		t.Fatal("lock tools without a lock table")
	}
	tb := locks.New(locks.Deps{
		Save:     srv.st.SaveSessionLock,
		Delete:   srv.st.DeleteSessionLock,
		Session:  am.Get,
		Deliver:  am.NotifyLock,
		RepoRoot: func(context.Context, string) (string, bool) { return "/src/app", true },
	})
	t.Cleanup(tb.Close)
	srv.deps.Locks = localLockService{Table: tb}
	if ext := srv.ToolNames(""); !slices.Contains(ext, "list_locks") || slices.Contains(ext, "acquire_lock") || slices.Contains(ext, "release_lock") || slices.Contains(ext, "renew_lock") {
		t.Fatalf("only sessions hold locks: %v", ext)
	}
	if _, ok := toolPermissions["list_locks"]; !ok {
		t.Fatal("list_locks has no principal permission")
	}

	var ids []string
	for range 2 {
		ag, err := am.Create(protocol.CreateSessionRequest{WorkspaceID: "ws-1", Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, ag.ID)
	}
	a, b := connect(t, srv, ids[0]), connect(t, srv, ids[1])
	var res protocol.SessionLockAcquireResult
	call(t, a, "acquire_lock", map[string]any{"reason": "merge", "ttlSeconds": 120}, &res)
	if !res.Acquired || res.Lock.Holder.SessionID != ids[0] || res.Lock.Holder.ExpiresAt == nil {
		t.Fatalf("acquire: %+v", res)
	}
	var renewed protocol.SessionLockRenewResult
	call(t, a, "renew_lock", map[string]any{"ttlSeconds": 240, "reason": "merge + checks"}, &renewed)
	if !renewed.Renewed || renewed.Lock.Holder.Reason != "merge + checks" {
		t.Fatalf("renew: %+v", renewed)
	}
	call(t, b, "acquire_lock", nil, &res)
	if res.Acquired || res.Position != 1 {
		t.Fatalf("wait: %+v", res)
	}
	var list sessionList
	call(t, a, "list_sessions", nil, &list)
	if i := slices.IndexFunc(list.Sessions, func(s sessionRow) bool { return s.SessionID == ids[1] }); i < 0 || list.Sessions[i].AwaitingLock != "app" {
		t.Fatalf("list_sessions does not show the wait: %+v", list)
	}
	var released protocol.SessionLockReleaseResult
	call(t, a, "release_lock", nil, &released)
	if !released.Released || released.Next == nil || released.Next.SessionID != ids[1] {
		t.Fatalf("release: %+v", released)
	}
	var held []protocol.SessionLock
	call(t, b, "list_locks", nil, &held)
	if len(held) != 1 || held[0].Holder.SessionID != ids[1] {
		t.Fatalf("list: %+v", held)
	}
	// Device lock
	call(t, a, "acquire_lock", map[string]any{"device": "pixel-8", "deviceHost": "mac-mini", "reason": "e2e"}, &res)
	if !res.Acquired || res.Lock.Kind != protocol.SessionLockKindDevice || res.Lock.Device != "pixel-8" || res.Lock.DeviceHost != "mac-mini" {
		t.Fatalf("device acquire: %+v", res)
	}
}
