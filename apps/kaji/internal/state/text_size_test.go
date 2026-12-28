package state

import "testing"

// TestStepSizeStopsAtTheEnds walks through the sizes both ways, from a size that is no longer offered as well.
func TestStepSizeStopsAtTheEnds(t *testing.T) {
	sizes := []int{13, 14, 16, 20}
	for _, c := range []struct{ cur, by, want int }{
		{13, 1, 14}, {14, 1, 16}, {20, 1, 20}, {24, 1, 24},
		{20, -1, 16}, {14, -1, 13}, {13, -1, 13}, {12, -1, 12},
		{15, 1, 16}, {15, -1, 14}, {24, -1, 20}, {12, 1, 13},
	} {
		if got := stepSize(sizes, c.cur, c.by); got != c.want {
			t.Errorf("stepSize(%d, %d) = %d, want %d", c.cur, c.by, got, c.want)
		}
	}
}
