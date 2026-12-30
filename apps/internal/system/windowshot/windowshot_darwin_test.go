//go:build darwin && !ios

package windowshot

import "testing"

// Listing the windows needs no permission, so it can be checked on any Mac. One without a session has none.
func TestWindows(t *testing.T) {
	all, err := windows()
	if err != nil {
		t.Skipf("no window server: %v", err)
	}
	for _, w := range all {
		if w.number == 0 || w.pid == 0 {
			t.Errorf("a window without a number or an owner: %+v", w)
		}
	}
}

func BenchmarkWindows(b *testing.B) {
	if _, err := windows(); err != nil {
		b.Skipf("no window server: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	var total int
	for range b.N {
		all, err := windows()
		if err != nil {
			b.Fatal(err)
		}
		total += len(all)
	}
	_ = total
}
