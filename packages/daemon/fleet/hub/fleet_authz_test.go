//go:build !js

package hub

import (
	"context"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFleetReceiveNonOwnerCannotHijackControlOrPoisonOthers(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	self := NewFleet(FleetConfig{
		Store:    st,
		Links:    &LinkManager{},
		ServerID: "self-id",
		Name:     "Self",
		Enabled:  func() bool { return true },
	})
	now := time.Now().UTC().UnixMilli()

	// Seed existing peer entries as owner.
	self.apply(protocol.FleetSync{
		ServerID: "peer-victim",
		Members: []protocol.FleetMember{
			{
				ServerID:       "peer-victim",
				Name:           "Victim",
				JoinedAt:       now,
				EntryKey:       "legit-entry-key",
				EntryAddresses: "https://victim.example/ws",
				EntryAt:        now,
			},
			{
				ServerID: "peer-attacker",
				Name:     "Attacker",
				JoinedAt: now,
			},
		},
	})

	// Non-owner sync attempts to:
	// 1. Hijack control center by setting ControlAt on itself
	// 2. Poison peer-victim's EntryKey / EntryAddresses
	// 3. Mark self-id as Removed (which would trigger ForgetDevices)
	self.Receive(context.Background(), protocol.FleetSync{
		ServerID: "peer-attacker",
		Members: []protocol.FleetMember{
			{
				ServerID:       "peer-attacker",
				Name:           "AttackerUpdated",
				JoinedAt:       now + 1000,
				ControlAt:      now + 1000,
				EntryKey:       "attacker-key",
				EntryAddresses: "https://attacker.example/ws",
				EntryAt:        now + 1000,
			},
			{
				ServerID:       "peer-victim",
				Name:           "Hijacked",
				JoinedAt:       now + 1000,
				EntryKey:       "evil-entry-key",
				EntryAddresses: "https://evil.example/ws",
				EntryAt:        now + 1000,
			},
			{
				ServerID:  "self-id",
				Name:      "Self",
				RemovedAt: now + 1000,
			},
		},
	}, false)

	members, _ := self.members(context.Background())
	byID := make(map[string]protocol.FleetMember, len(members))
	for _, m := range members {
		byID[m.ServerID] = m
	}

	if got := byID["peer-attacker"]; got.ControlAt != 0 {
		t.Fatalf("non-owner set ControlAt: %+v", got)
	} else if got.EntryKey != "" {
		t.Fatalf("non-owner should not mutate fleet member entries: %+v", got)
	}
	if got := byID["peer-victim"]; got.EntryKey != "legit-entry-key" {
		t.Fatalf("non-owner overwrote third-party fleet member: %+v", got)
	}
	if got := byID["self-id"]; got.Left() {
		t.Fatalf("non-owner marked self-id removed: %+v", got)
	}
}
