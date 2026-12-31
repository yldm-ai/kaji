package remotedesktop

import (
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestADoubleClickOfAViewerIsTwoClicks sends what the app does: a click for each press, with how many followed each other so far.
func TestADoubleClickOfAViewerIsTwoClicks(t *testing.T) {
	usual := doubleClickTime
	doubleClickTime = time.Minute
	t.Cleanup(func() { doubleClickTime = usual })
	fb := newFake(256, 128)
	s, _ := newService(fb, on())
	out := newSink()
	if _, err := s.Start(Owner{ClientID: "c", Send: out.send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: 1}); err != nil {
		t.Fatal(err)
	}
	for i, x := range []float64{0.5, 0.51, 0.5} {
		if err := s.Input("c", protocol.RemoteDesktopInput{StreamID: 1, Kind: protocol.RemoteInputClick, X: x, Y: 0.5, Clicks: i + 1}); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"move 1050,50 ", "click left 1", "move 1050,50 ", "click left 2-2", "move 1050,50 ", "click left 3-3"}
	deadline := time.Now().Add(5 * time.Second)
	for len(fb.callsSnapshot()) < len(want) && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := fb.callsSnapshot(); !slices.Equal(got, want) {
		t.Fatalf("calls %q, want %q", got, want)
	}
}

func TestADoubleTapOfAViewerIsTwoTapsOnAPhone(t *testing.T) {
	usual := doubleClickTime
	doubleClickTime = time.Minute
	t.Cleanup(func() { doubleClickTime = usual })
	phone := &fakePhone{w: 400, h: 800}
	s := New(Options{Backend: newFake(200, 100), Devices: phone, Enabled: on().Load, Interval: 5 * time.Millisecond})
	if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: protocol.FirstDeviceDisplayID}); err != nil {
		t.Fatal(err)
	}
	defer s.Stop("c", 1)
	for n := 1; n <= 2; n++ {
		if err := s.Input("c", protocol.RemoteDesktopInput{StreamID: 1, Kind: protocol.RemoteInputClick, X: 0.5, Y: 0.5, Clicks: n}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(phone.took()) < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	taps := 0
	for _, in := range phone.took() {
		taps += in.Clicks
	}
	if taps != 2 {
		t.Fatalf("%d taps, want 2", taps)
	}
}

func TestViewerClicksThatDoNotFollowEachOtherAreMadeInFull(t *testing.T) {
	d := protocol.RemoteDisplay{Width: 1001, Height: 1001}
	start := time.Now()
	click := func(x float64, button string, n int) protocol.RemoteDesktopInput {
		return protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: x, Button: button, Clicks: n}
	}
	const left, right = protocol.RemoteButtonLeft, protocol.RemoteButtonRight
	for name, c := range map[string]struct {
		before, in protocol.RemoteDesktopInput
		after      time.Duration
		first      int
		x          float64
	}{
		"a double click":              {click(0.5, left, 1), click(0.503, left, 2), 200 * time.Millisecond, 2, 0.5},
		"a fourth click":              {click(0.5, left, 3), click(0.5, left, 4), 200 * time.Millisecond, 4, 0.5},
		"the button by default":       {click(0.5, "", 1), click(0.5, left, 2), 200 * time.Millisecond, 2, 0.5},
		"late":                        {click(0.5, left, 1), click(0.5, left, 2), time.Second, 1, 0.5},
		"elsewhere":                   {click(0.5, left, 1), click(0.52, left, 2), 200 * time.Millisecond, 1, 0.52},
		"with another button":         {click(0.5, left, 1), click(0.5, right, 2), 200 * time.Millisecond, 1, 0.5},
		"two single clicks":           {click(0.5, left, 1), click(0.5, left, 1), 200 * time.Millisecond, 1, 0.5},
		"one that was lost":           {click(0.5, left, 1), click(0.5, left, 3), 200 * time.Millisecond, 1, 0.5},
		"a whole one after a click":   {click(0.5, left, 2), click(0.5, left, 2), 200 * time.Millisecond, 1, 0.5},
		"after a key in between them": {protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "a"}, click(0.5, left, 2), 200 * time.Millisecond, 1, 0.5},
	} {
		var v viewerClicks
		v.next(d, c.before, start)
		if in, first := v.next(d, c.in, start.Add(c.after)); first != c.first || in.X != c.x || in.Clicks != c.in.Clicks {
			t.Errorf("%s: from click %d of %d at %g, want from %d at %g", name, first, in.Clicks, in.X, c.first, c.x)
		}
	}
}
