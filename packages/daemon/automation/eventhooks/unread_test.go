//go:build linux || darwin

package eventhooks

import (
	"os"
	"testing"
)

func TestUnreadCountsWhatIsInThePipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.WriteString("event\n"); err != nil {
		t.Fatal(err)
	}
	if n := Unread(w); n != 6 {
		t.Errorf("unread = %d, want 6", n)
	}
	// Nobody will read it any more. Waiting for that would hide the broken pipe.
	_ = r.Close()
	if n := Unread(w); n != 0 {
		t.Errorf("unread = %d without a reader", n)
	}
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n := Unread(f); n != 0 {
		t.Errorf("unread = %d in a file", n)
	}
}
