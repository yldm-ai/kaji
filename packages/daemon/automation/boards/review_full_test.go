//go:build !js

package boards

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Auto-run starts nothing while too much waits for its acceptance, says so once, and goes on by itself. The user still can start a card.
func TestAutoRunWaitsWhileReviewIsFull(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	var ids []string
	for _, title := range []string{"One", "Two"} {
		c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	ops.reviewFull, ops.changes = true, nil
	d.autoRun()
	d.autoRun()
	if len(ops.started) != 0 {
		t.Fatalf("auto-run started %v", ops.started)
	}
	if len(ops.changes) != 1 || ops.changes[0].Board == nil || !ops.changes[0].Board.AutoRun.ReviewFull {
		t.Fatalf("clients are not told once: %+v", ops.changes)
	}
	if _, err := d.StartCard(t.Context(), protocol.BoardCardStartRequest{CardID: ids[1]}); err != nil || !slices.Equal(ops.started, ids[1:]) {
		t.Fatalf("the user started %v, %v", ops.started, err)
	}
	ops.reviewFull = false
	d.autoRun()
	if !slices.Equal(ops.auto, ids[:1]) {
		t.Fatalf("with room again auto-run started %v, want %v", ops.auto, ids[:1])
	}
}
