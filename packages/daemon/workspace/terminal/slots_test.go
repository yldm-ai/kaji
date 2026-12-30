//go:build unix && !ios && !android

package terminal

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func assertDistinctSlots(t *testing.T, m *Manager) {
	t.Helper()
	bySlot := map[uint8]string{}
	for _, info := range m.List("") {
		if other, taken := bySlot[info.Slot]; taken {
			t.Errorf("terminals %s and %s share slot %d, so one gets what is typed into the other", other, info.ID, info.Slot)
		}
		bySlot[info.Slot] = info.ID
	}
}

// TestSlotOfAnOpenTerminalIsNotGivenAway opens terminals after the one-byte slot numbers wrapped around.
func TestSlotOfAnOpenTerminalIsNotGivenAway(t *testing.T) {
	m := NewManager(nil)
	t.Cleanup(m.CloseAll)
	create := func() {
		t.Helper()
		if _, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, &protocol.TerminalProfile{Shell: "/bin/cat"}); err != nil {
			t.Fatal(err)
		}
	}
	create()
	create()
	m.nextSlot = 255
	create()
	create()
	assertDistinctSlots(t, m)
}

func TestNoTerminalWithoutAFreeSlot(t *testing.T) {
	m := NewManager(nil)
	for i := range m.slots {
		m.slots[i] = &session{}
	}
	_, err := m.Create(protocol.CreateTerminalRequest{Cwd: t.TempDir()}, &protocol.TerminalProfile{Shell: "/bin/cat"})
	if err == nil || !strings.Contains(err.Error(), "too many terminals") {
		t.Fatalf("err = %v", err)
	}
}
