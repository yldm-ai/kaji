//go:build !js

package devices

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeADB answers for a 1080x2400 phone and an emulator that is still offline, and records what else it is told.
type fakeADB struct {
	mu      sync.Mutex
	listing string
	w, h    int
	calls   []string
}

const phoneListing = "* daemon started successfully\nList of devices attached\n8AXY  device usb:1-1 product:crosshatch model:Pixel_3_XL device:crosshatch transport_id:1\nemulator-5554 offline transport_id:2\nR5 unauthorized transport_id:3\n\n"

func (f *fakeADB) run(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(args, " ")
	switch {
	case line == "devices -l":
		return []byte(f.listing), nil
	case strings.HasSuffix(line, "wm size"):
		return []byte("Physical size: 1440x3200\nOverride size: 1080x2400\n"), nil
	case strings.HasSuffix(line, "screencap"):
		return screencap(f.w, f.h, 16), nil
	}
	f.calls = append(f.calls, strings.TrimPrefix(line, "-s 8AXY shell input "))
	return nil, nil
}

func (f *fakeADB) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.calls
	f.calls = nil
	return out
}

func screencap(w, h, head int) []byte {
	out := make([]byte, head+w*h*4)
	binary.LittleEndian.PutUint32(out, uint32(w))
	binary.LittleEndian.PutUint32(out[4:], uint32(h))
	binary.LittleEndian.PutUint32(out[8:], pixelRGBA)
	for i := head; i < len(out); i++ {
		out[i] = byte(i - head)
	}
	return out
}

func attach(f *fakeADB) *Attached {
	a := newADB()
	a.path, a.run = func() string { return "adb" }, f.run
	return newAttached(a.devices)
}

func TestAndroidList(t *testing.T) {
	f := &fakeADB{listing: phoneListing, w: 1080, h: 2400}
	at := attach(f)
	want := protocol.RemoteDisplay{ID: protocol.FirstDeviceDisplayID, Width: 1080, Height: 2400, Scale: 1, Name: "Pixel 3 XL", Buttons: []string{"home", "back", "recents", "power", "volume-up", "volume-down"}, ADB: true}
	if got := at.Displays(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("displays = %+v", got)
	}
	// The size follows the turned screen, and an ID stays with its device.
	f.w, f.h = 2400, 1080
	img, err := at.Screen(want.ID).Capture()
	if err != nil || img.Bounds().Dx() != 2400 || img.Pix[5] != 5 {
		t.Fatalf("capture: %v", err)
	}
	f.listing = "List of devices attached\nemulator-5554 device model:sdk_gphone64 transport_id:4\n8AXY device model:Pixel_3_XL transport_id:5\n"
	at.listed = time.Time{}
	if got := at.Displays(); len(got) != 2 || got[0].ID != want.ID+1 || got[0].Name != "sdk gphone64" || got[1].ID != want.ID || got[1].Width != 2400 {
		t.Fatalf("displays = %+v", got)
	}
	f.listing = "List of devices attached\n"
	at.listed = time.Time{}
	if got := at.Displays(); len(got) != 0 || at.Screen(want.ID) != nil {
		t.Fatalf("a detached device is still there: %+v", got)
	}
	twins := parseDevices("A device model:Pixel_9\nB device model:Pixel_9\nC device\n")
	if len(twins) != 3 || twins[0].model != "Pixel 9 (A)" || twins[1].model != "Pixel 9 (B)" || twins[2].model != "C" {
		t.Fatalf("devices of one model = %+v", twins)
	}
	// Tinydroid exposed as both emulator-5554 and localhost:5555 deduplicates to one display.
	tdDup := parseDevices("List of devices attached\nlocalhost:5555 device product:tinydroid model:Tinydroid device:tinydroid\nemulator-5554 device product:tinydroid model:Tinydroid device:tinydroid\n")
	if len(tdDup) != 1 || tdDup[0].serial != "emulator-5554" || tdDup[0].model != "Tinydroid" {
		t.Fatalf("deduplicated Tinydroid = %+v", tdDup)
	}
	tcpSerials := parseTinydroidTCPSerials("List of devices attached\nemulator-5554 device product:tinydroid model:Tinydroid device:tinydroid\nlocalhost:5555 device product:tinydroid model:Tinydroid device:tinydroid\n127.0.0.1:5555 offline product:tinydroid model:Tinydroid device:tinydroid\n")
	if !slices.Equal(tcpSerials, []string{"localhost:5555", "127.0.0.1:5555"}) {
		t.Fatalf("tcp serials = %q", tcpSerials)
	}
}

func TestNoADB(t *testing.T) {
	a := newADB()
	a.path = func() string { return "" }
	a.run = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("ran") }
	if got := newAttached(a.devices).Displays(); len(got) != 0 {
		t.Fatalf("displays = %+v", got)
	}
}

func TestParseScreencap(t *testing.T) {
	for _, head := range []int{12, 16} {
		if img, err := parseScreencap(screencap(3, 2, head)); err != nil || img.Pix[0] != 0 || img.Pix[23] != 23 {
			t.Errorf("a header of %d bytes: %v", head, err)
		}
	}
	short := screencap(3, 2, 16)
	other := screencap(3, 2, 16)
	other[8] = 4
	huge := screencap(1, 1, 16)
	binary.LittleEndian.PutUint32(huge, 1<<31)
	for name, out := range map[string][]byte{"nothing": nil, "an error": []byte("error: secure window"), "a cut picture": short[:20], "another format": other, "a huge one": huge} {
		if _, err := parseScreencap(out); err == nil {
			t.Errorf("took %s for a picture", name)
		}
	}
}

func TestAndroidInput(t *testing.T) {
	f := &fakeADB{listing: phoneListing, w: 1080, h: 2400}
	at := attach(f)
	screen := at.Screen(at.Displays()[0].ID).(*android)
	in := func(kind string, x, y float64, more ...func(*protocol.RemoteDesktopInput)) protocol.RemoteDesktopInput {
		i := protocol.RemoteDesktopInput{Kind: kind, X: x, Y: y}
		for _, m := range more {
			m(&i)
		}
		return i
	}
	button := func(b string) func(*protocol.RemoteDesktopInput) {
		return func(i *protocol.RemoteDesktopInput) { i.Button = b }
	}
	key := func(k string, mods ...string) protocol.RemoteDesktopInput {
		return protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: k, Modifiers: mods}
	}
	up := key("a")
	up.Up = true
	for _, c := range []struct {
		name string
		in   []protocol.RemoteDesktopInput
		want []string
	}{
		{"tap", []protocol.RemoteDesktopInput{in(protocol.RemoteInputClick, 0.5, 0.5)}, []string{"tap 540 1200"}},
		{"double tap", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputClick, X: 1, Y: 1, Clicks: 2}}, []string{"tap 1079 2399", "tap 1079 2399"}},
		{"right click holds", []protocol.RemoteDesktopInput{in(protocol.RemoteInputClick, 0, 0, button(protocol.RemoteButtonRight))}, []string{"swipe 0 0 0 0 700"}},
		{"down and up taps", []protocol.RemoteDesktopInput{in(protocol.RemoteInputDown, 0.5, 0.5), in(protocol.RemoteInputMove, 0.501, 0.5), in(protocol.RemoteInputUp, 0.501, 0.5)}, []string{"tap 540 1200"}},
		{"drag", []protocol.RemoteDesktopInput{in(protocol.RemoteInputDown, 0.5, 0.75), in(protocol.RemoteInputMove, 0.5, 0.5), in(protocol.RemoteInputUp, 0.5, 0.25)}, []string{"swipe 540 1799 540 600 400"}},
		{"an up alone", []protocol.RemoteDesktopInput{in(protocol.RemoteInputUp, 0.5, 0.5)}, nil},
		{"scroll down", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputScroll, X: 0.5, Y: 0.5, DY: 3}}, []string{"swipe 540 1200 540 900 150"}},
		{"scroll far", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputScroll, X: 0.5, Y: 0.5, DY: 300}}, []string{"swipe 540 1200 540 120 150"}},
		{"keys", []protocol.RemoteDesktopInput{key(protocol.RemoteKeyEscape), key(protocol.RemoteKeyHome), key("a"), up}, []string{"keyevent KEYCODE_BACK", "keyevent KEYCODE_HOME", "text a"}},
		{"shortcut", []protocol.RemoteDesktopInput{key("c", protocol.RemoteModMeta, protocol.RemoteModCtrl)}, []string{"keycombination KEYCODE_CTRL_LEFT KEYCODE_C"}},
		{"text", []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputText, Text: "it's 5%s; rm -rf $HOME\nok"}}, []string{`text "it's%s5%"`, "text 's;%srm%s-rf%s$HOME'", "keyevent KEYCODE_ENTER", "text ok"}},
	} {
		for _, i := range c.in {
			if err := screen.Input(i); err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		if got := f.took(); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	for _, bad := range []protocol.RemoteDesktopInput{{Kind: protocol.RemoteInputText, Text: "日本"}, key("é"), key("é", protocol.RemoteModCtrl), {Kind: "pinch"}} {
		if err := screen.Input(bad); err == nil {
			t.Errorf("took %+v", bad)
		}
	}
	if got := f.took(); len(got) != 0 {
		t.Errorf("sent %q for inputs it refused", got)
	}
}

func TestAndroidButtons(t *testing.T) {
	f := &fakeADB{listing: "List of devices attached\n8AXY device model:Pixel_3_XL transport_id:1\nemulator-5554 device model:sdk transport_id:2\n", w: 1080, h: 2400}
	at := attach(f)
	list := at.Displays()
	if len(list) != 2 {
		t.Fatalf("displays = %+v", list)
	}
	phone, emulator := at.Screen(list[0].ID), at.Screen(list[1].ID)
	f.took()
	for _, button := range list[0].Buttons {
		if err := phone.Press(button); err != nil {
			t.Fatalf("%s: %v", button, err)
		}
	}
	if want := append(slices.Clone(list[0].Buttons), protocol.RemoteDeviceTurn); !slices.Equal(list[1].Buttons, want) {
		t.Errorf("an emulator has the buttons %q, want %q", list[1].Buttons, want)
	}
	if err := emulator.Press(protocol.RemoteDeviceTurn); err != nil {
		t.Fatal(err)
	}
	for _, button := range []string{protocol.RemoteDeviceTurn, "eject"} {
		if err := phone.Press(button); err == nil {
			t.Errorf("a real phone took %q", button)
		}
	}
	if got, want := f.took(), []string{"keyevent KEYCODE_HOME", "keyevent KEYCODE_BACK", "keyevent KEYCODE_APP_SWITCH", "keyevent KEYCODE_POWER", "keyevent KEYCODE_VOLUME_UP", "keyevent KEYCODE_VOLUME_DOWN", "-s emulator-5554 emu rotate"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestTinydroidTurnInstallAndLogcat(t *testing.T) {
	var calls []string
	rotation, setting := "lock 0\n", ""
	a := newADB()
	a.path = func() string { return "adb" }
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		switch {
		case line == "devices -l":
			return []byte("List of devices attached\n127.0.0.1:5555 device product:tinydroid model:Tinydroid device:tinydroid transport_id:1\n"), nil
		case strings.HasSuffix(line, "wm size"):
			return []byte("Physical size: 1080x2400\n"), nil
		case line == "-s 127.0.0.1:5555 shell wm user-rotation":
			calls = append(calls, line)
			if rotation == "" {
				return nil, errors.New("adb: Unknown command: user-rotation")
			}
			return []byte(rotation), nil
		case line == "-s 127.0.0.1:5555 shell settings get system user_rotation":
			calls = append(calls, line)
			return []byte(setting), nil
		case strings.HasPrefix(line, "-s 127.0.0.1:5555 shell wm set-user-rotation "):
			calls = append(calls, line)
			return nil, nil
		case strings.HasPrefix(line, "-s 127.0.0.1:5555 install "):
			calls = append(calls, line)
			return []byte("Success\n"), nil
		case line == "-s 127.0.0.1:5555 shell run-as com.example.debug true":
			calls = append(calls, line)
			return nil, nil
		case line == "-s 127.0.0.1:5555 shell run-as com.example.release true":
			calls = append(calls, line)
			return nil, errors.New("adb: run-as: package not debuggable: com.example.release")
		case line == "-s 127.0.0.1:5555 shell pidof com.example.debug":
			calls = append(calls, line)
			return []byte("4242\n"), nil
		case strings.HasPrefix(line, "-s 127.0.0.1:5555 logcat "):
			calls = append(calls, line)
			if strings.HasSuffix(line, "-c") {
				return nil, nil
			}
			return []byte("01-01 00:00:01.000  4242  4242 I Demo    : hello\n"), nil
		default:
			return nil, errors.New("unexpected " + line)
		}
	}

	at := newAttached(a.devices)
	displays := at.Displays()
	if len(displays) != 1 || !displays[0].ADB || !slices.Contains(displays[0].Buttons, protocol.RemoteDeviceTurn) {
		t.Fatalf("displays = %+v", displays)
	}
	dev := at.Screen(displays[0].ID).(*android)
	if !dev.tinydroid {
		t.Fatal("expected tinydroid device flag to be set")
	}

	// Turn uses wm user-rotation on Tinydroid rather than emu rotate.
	if err := dev.Press(protocol.RemoteDeviceTurn); err != nil {
		t.Fatalf("Press(turn): %v", err)
	}
	if !slices.Equal(calls, []string{
		"-s 127.0.0.1:5555 shell wm user-rotation",
		"-s 127.0.0.1:5555 shell wm set-user-rotation lock 1",
	}) {
		t.Fatalf("turn calls = %q", calls)
	}
	calls = nil

	// The wm of Android 11 sets the rotation and does not tell it.
	rotation, setting = "", "1\n"
	if err := dev.Press(protocol.RemoteDeviceTurn); err != nil {
		t.Fatalf("Press(turn): %v", err)
	}
	if last := calls[len(calls)-1]; last != "-s 127.0.0.1:5555 shell wm set-user-rotation lock 2" {
		t.Fatalf("the second turn: %q", last)
	}
	calls = nil

	// InstallAPK allows debuggable APK and rejects non-debuggable release APK on Tinydroid.
	debugAPK := writeTestAPK(t, buildTestAXML(t, true, true, true, true))
	releaseAPK := writeTestAPK(t, buildTestAXML(t, true, true, true, false))
	out, err := dev.InstallAPK(t.Context(), debugAPK, true)
	if err != nil || out != "Success" {
		t.Fatalf("InstallAPK(debug): %q, %v", out, err)
	}
	if len(calls) != 1 || !strings.Contains(calls[0], "install -r ") {
		t.Fatalf("install calls = %q", calls)
	}
	calls = nil
	if _, err := dev.InstallAPK(t.Context(), releaseAPK, true); err == nil || !strings.Contains(err.Error(), "debuggable") {
		t.Fatalf("InstallAPK(release) = %v, want debuggable error", err)
	}
	if len(calls) != 0 {
		t.Fatalf("release APK should be rejected before calling adb: %q", calls)
	}

	// Logcat for debuggable package verifies run-as and filters by pid.
	logs, err := dev.Logcat(t.Context(), protocol.RemoteDeviceLogcatRequest{Package: "com.example.debug", Lines: 50, Filter: "Demo:I *:S"})
	if err != nil || !strings.Contains(logs, "hello") {
		t.Fatalf("Logcat(debug): %q, %v", logs, err)
	}
	if !slices.Equal(calls, []string{
		"-s 127.0.0.1:5555 shell run-as com.example.debug true",
		"-s 127.0.0.1:5555 shell pidof com.example.debug",
		"-s 127.0.0.1:5555 logcat -d -t 50 --pid=4242 Demo:I *:S",
	}) {
		t.Fatalf("logcat calls = %q", calls)
	}
	calls = nil

	// Logcat rejects non-debuggable package.
	if _, err := dev.Logcat(t.Context(), protocol.RemoteDeviceLogcatRequest{Package: "com.example.release"}); err == nil || !strings.Contains(err.Error(), "not debuggable") {
		t.Fatalf("Logcat(release) = %v", err)
	}

	// Logcat rejects shell injection / invalid package or flag injection in filter.
	if _, err := dev.Logcat(t.Context(), protocol.RemoteDeviceLogcatRequest{Package: "com.bad;rm"}); err == nil {
		t.Fatal("accepted invalid package name")
	}
	if _, err := dev.Logcat(t.Context(), protocol.RemoteDeviceLogcatRequest{Filter: "-f /tmp/x"}); err == nil {
		t.Fatal("accepted flag in logcat filter")
	}

	// Logcat clear.
	calls = nil
	if _, err := dev.Logcat(t.Context(), protocol.RemoteDeviceLogcatRequest{Clear: true}); err != nil {
		t.Fatalf("Logcat(clear): %v", err)
	}
	if !slices.Equal(calls, []string{"-s 127.0.0.1:5555 logcat -c"}) {
		t.Fatalf("clear calls = %q", calls)
	}
}
