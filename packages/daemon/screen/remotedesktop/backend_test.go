package remotedesktop

import (
	"errors"
	"slices"
	"testing"
)

func TestClickTimesMakesEveryClick(t *testing.T) {
	for clicks, want := range map[int][]bool{1: {false}, 2: {true}, 3: {true, false}} {
		var got []bool
		if err := clickTimes(clicks, func(double bool) error {
			got = append(got, double)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%d clicks: double clicks %v, want %v", clicks, got, want)
		}
	}

	failed := errors.New("no pointer")
	calls := 0
	if err := clickTimes(3, func(bool) error { calls++; return failed }); !errors.Is(err, failed) || calls != 1 {
		t.Errorf("after a click that failed: %v and %d calls, want its error and no other click", err, calls)
	}
}
