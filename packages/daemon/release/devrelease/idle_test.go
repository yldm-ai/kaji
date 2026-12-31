//go:build !js && !ios && !android

package devrelease

import (
	"context"
	"errors"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWorkspacesThatWereNotCheckedAreNotIdle has the time for the check run out before all workspaces had their turn.
func TestWorkspacesThatWereNotCheckedAreNotIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	workspaces := []protocol.Workspace{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	checked := 0
	idle := func(context.Context, protocol.Workspace) error { checked++; return nil }
	if err := checkEach(ctx, workspaces[:1], idle); err != nil || checked != 1 {
		t.Fatalf("one workspace: %v after %d checks", err, checked)
	}
	cancel()
	if err := checkEach(ctx, workspaces, idle); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v after %d of 3 workspaces, want that the check was cut short", err, checked-1)
	}
}
