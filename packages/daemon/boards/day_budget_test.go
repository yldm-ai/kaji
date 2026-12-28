//go:build !js

package boards

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Auto-run starts no card once the budget of the day is used up, and the user still can.
func TestAutoRunWaitsForTheBudgetOfTheDay(t *testing.T) {
	d, ops, b := newTestDispatcher(t)
	var ids []string
	for _, title := range []string{"One", "Two", "Three"} {
		c, err := d.UpsertCard(protocol.BoardCard{BoardID: b.ID, Title: title})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, c.ID)
	}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 1}); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(time.Hour).UTC()
	ops.budgetUntil = until
	ops.changes = nil
	d.autoRun()
	if len(ops.started) != 0 {
		t.Fatalf("auto-run started %v over the budget", ops.started)
	}
	if len(ops.changes) != 1 || ops.changes[0].Board == nil || ops.changes[0].Board.AutoRun.BudgetUntil == nil || !ops.changes[0].Board.AutoRun.BudgetUntil.Equal(until) {
		t.Fatalf("clients are not told once: %+v", ops.changes)
	}
	d.autoRun()
	if len(ops.changes) != 1 {
		t.Fatalf("clients are told %d times", len(ops.changes))
	}

	if _, err := d.StartCard(t.Context(), protocol.BoardCardStartRequest{CardID: ids[2]}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ops.started, ids[2:]) || len(ops.auto) != 0 {
		t.Fatalf("started %v, by auto-run %v; want the card of the user", ops.started, ops.auto)
	}

	ops.budgetUntil = time.Time{}
	if _, err := d.SetAutoRun(protocol.BoardAutoRunSetRequest{BoardID: b.ID, Enabled: true, Concurrency: 2}); err != nil {
		t.Fatal(err)
	}
	d.autoRun()
	if !slices.Equal(ops.auto, ids[:1]) {
		t.Fatalf("on the next day auto-run started %v, want %v", ops.auto, ids[:1])
	}
	if list, err := d.ListBoards("proj-1"); err != nil || list[0].AutoRun.BudgetUntil != nil {
		t.Fatalf("the board still waits: %+v %v", list, err)
	}
}
