package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestLoadWords(t *testing.T) {
	low, mid, high := 2.314, 24.34, 786.35
	for want, m := range map[string]protocol.MachineStatus{
		"":                  {},
		"2.31":              {Load1: &low},
		"786 / 24.3 / 2.31": {Load1: &high, Load5: &mid, Load15: &low},
	} {
		if got := loadWords(m); got != want {
			t.Errorf("load %q, want %q", got, want)
		}
	}
}

// A line that just began grows from the right, and a reading over the top stays in the chart.
func TestNodePoints(t *testing.T) {
	size := core.Size{Width: 121, Height: 23}
	got := nodePoints(size, []float64{0, 200}, 100)
	if len(got) != 2 || got[1].X != 119.5 || got[1].Y != 1.5 || got[0].Y != 21.5 || got[0].X < 110 {
		t.Errorf("points %+v", got)
	}
	full := make([]float64, state.NodeHistory)
	if got := nodePoints(size, full, 100); got[0].X != 1.5 {
		t.Errorf("a full minute begins at %v", got[0].X)
	}
	if got := nodePoints(size, full, 0); got != nil {
		t.Errorf("no scale has points %+v", got)
	}
}
