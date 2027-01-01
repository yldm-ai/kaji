//go:build darwin && !ios

package remotedesktop

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// realInput posts to this Mac; only the picture and the grants are the fake's.
type realInput struct {
	*fakeBackend
	mac Backend
	old bool // what Button did before #2115: every press is a first one
}

func (r *realInput) Displays() []protocol.RemoteDisplay { return r.mac.Displays() }
func (r *realInput) MoveTo(x, y int, held string) error { return r.mac.MoveTo(x, y, held) }
func (r *realInput) Button(b string, down bool, n int) error {
	if r.old {
		n = 1
	}
	return r.mac.Button(b, down, n)
}

func TestLiveDoubleClick(t *testing.T) {
	log := os.Getenv("CLICK_LOG")
	if log == "" {
		t.Skip("needs the window")
	}
	read := func() string { b, _ := os.ReadFile(log); return string(b) }
	for _, old := range []bool{true, false} {
		name := map[bool]string{true: "before", false: "after"}[old]
		b := &realInput{fakeBackend: newFake(256, 128), mac: NewBackend(""), old: old}
		ds := b.Displays()
		screen, input := b.mac.Permissions()
		t.Logf("%s: displays %+v, grants screen=%s input=%s", name, ds, screen, input)
		s, _ := newService(b, on())
		if _, err := s.Start(Owner{ClientID: "c", Send: func([]byte) bool { return true }}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: ds[0].ID}); err != nil {
			t.Fatal(err)
		}
		at := len(read())
		x, y := 360.0/float64(ds[0].Width-1), 320.0/float64(ds[0].Height-1)
		for range 2 {
			for _, k := range []string{protocol.RemoteInputMove, protocol.RemoteInputDown, protocol.RemoteInputUp} {
				if err := s.Input("c", protocol.RemoteDesktopInput{StreamID: 1, Kind: k, X: x, Y: y, Button: protocol.RemoteButtonLeft}); err != nil {
					t.Fatal(err)
				}
				time.Sleep(40 * time.Millisecond)
			}
		}
		time.Sleep(2 * time.Second)
		got := read()[at:]
		t.Logf("%s: the window saw:\n%s", name, got)
		if double := strings.Contains(got, "down clickCount=2"); double == old {
			t.Errorf("%s: double click seen = %v", name, double)
		}
		if word := strings.Contains(got, `selected="wonderful"`); word == old {
			t.Errorf("%s: word selected = %v", name, word)
		}
		s.Stop("c", 1)
		time.Sleep(2 * time.Second)
	}
}
