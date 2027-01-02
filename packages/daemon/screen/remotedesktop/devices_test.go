package remotedesktop

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakePhone is one attached phone; block holds an input until it is closed.
type fakePhone struct {
	mu     sync.Mutex
	w, h   int
	gone   bool
	inputs []protocol.RemoteDesktopInput
	pushed []string
	block  chan struct{}
}

func (p *fakePhone) Displays() []protocol.RemoteDisplay {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone {
		return nil
	}
	return []protocol.RemoteDisplay{{ID: protocol.FirstDeviceDisplayID, Width: p.w, Height: p.h, Scale: 1, Name: "Pixel", Buttons: []string{protocol.RemoteDeviceHome, protocol.RemoteDeviceVolumeUp}}}
}

func (p *fakePhone) Screen(id int) DeviceScreen {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone || id != protocol.FirstDeviceDisplayID {
		return nil
	}
	return p
}

func (p *fakePhone) Capture() (*image.RGBA, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return image.NewRGBA(image.Rect(0, 0, p.w, p.h)), nil
}

func (p *fakePhone) Input(in protocol.RemoteDesktopInput) error {
	if p.block != nil {
		<-p.block
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inputs = append(p.inputs, in)
	return nil
}

func (p *fakePhone) Press(button string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pushed = append(p.pushed, button)
	return nil
}

func (p *fakePhone) took() []protocol.RemoteDesktopInput {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]protocol.RemoteDesktopInput(nil), p.inputs...)
}

// noScreen is a machine without a screen, as a server.
type noScreen struct{ unsupported }

func TestDeviceStream(t *testing.T) {
	phone := &fakePhone{w: 400, h: 800, block: make(chan struct{})}
	backend := newFake(200, 100)
	// The grants are for the machine's own screen.
	backend.screenOK, backend.inputOK = protocol.RemoteDesktopPermDenied, protocol.RemoteDesktopPermDenied
	enabled := on()
	s := New(Options{Backend: backend, Devices: phone, Enabled: enabled.Load, Interval: 5 * time.Millisecond})
	out := newSink()
	owner := Owner{ClientID: "c", Send: out.send}
	if st := s.Status(); len(st.Displays) != 3 || st.Displays[2].Name != "Pixel" {
		t.Fatalf("status = %+v", st)
	}
	if _, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 1}); !errors.Is(err, ErrNoScreenGrant) {
		t.Fatalf("the machine's screen without its grant: %v", err)
	}
	resp, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: protocol.FirstDeviceDisplayID})
	if err != nil || resp.FrameWidth != 400 || resp.FrameHeight != 800 || resp.Display.Name != "Pixel" {
		t.Fatalf("start = %+v, %v", resp, err)
	}
	defer s.Stop("c", 1)
	if s.ScreenWatched() {
		t.Fatal("a phone's screen counts as the computer's")
	}
	frame, err := protocol.DecodeRemoteDesktopFrame(out.next(t))
	if err != nil || frame.Header.CursorX != -1 {
		t.Fatalf("frame = %+v, %v", frame.Header, err)
	}
	// Scrolls that pile up while the phone is busy become one, and order is kept.
	send := func(in protocol.RemoteDesktopInput) {
		t.Helper()
		in.StreamID = 1
		if err := s.Input("c", in); err != nil {
			t.Fatal(err)
		}
	}
	send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 0.25, Y: 0.5})
	for range 5 {
		send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputScroll, DY: 2})
	}
	send(protocol.RemoteDesktopInput{Kind: protocol.RemoteInputKey, Key: "enter"})
	close(phone.block)
	deadline := time.Now().Add(3 * time.Second)
	for len(phone.took()) < 3 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	got := phone.took()
	if len(got) < 3 || got[0].X != 0.25 || got[len(got)-1].Key != "enter" {
		t.Fatalf("inputs = %+v", got)
	}
	dy := 0
	for _, in := range got[1 : len(got)-1] {
		dy += in.DY
	}
	if dy != 10 || len(got) != 3 {
		t.Fatalf("scrolled %d lines in %d inputs", dy, len(got)-2)
	}
	if calls := backend.callsSnapshot(); len(calls) != 0 {
		t.Fatalf("the computer got the phone's inputs: %v", calls)
	}
	// Unplugged, the stream says so.
	phone.mu.Lock()
	phone.gone = true
	phone.mu.Unlock()
	for {
		op, _, _, reason, err := protocol.DecodeRemoteDesktopControl(out.next(t))
		if err == nil && op == protocol.RemoteDesktopOpEnd {
			if !strings.Contains(reason, "not attached") {
				t.Fatalf("ended with %q", reason)
			}
			break
		}
	}
	if _, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 2, DisplayID: protocol.FirstDeviceDisplayID}); !errors.Is(err, errDeviceGone) {
		t.Fatalf("start on a phone that is gone: %v", err)
	}
	enabled.Store(false)
	phone.gone = false
	if _, err := s.Start(owner, protocol.RemoteDesktopStartRequest{StreamID: 3, DisplayID: protocol.FirstDeviceDisplayID}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("start while remote desktop is off: %v", err)
	}
}

// slowPhone is a phone that the computer takes long to list, as with simctl while several simulators run.
type slowPhone struct {
	fakePhone
	looks  atomic.Int32
	answer chan struct{}
}

func (p *slowPhone) Displays() []protocol.RemoteDisplay {
	p.looks.Add(1)
	<-p.answer
	return p.fakePhone.Displays()
}

func TestStatusDoesNotWaitForDevicesThatTakeLong(t *testing.T) {
	phone := &slowPhone{fakePhone: fakePhone{w: 640, h: 1280}, answer: make(chan struct{})}
	s := New(Options{Backend: noScreen{unsupported{"no screen here"}}, Devices: phone, Enabled: func() bool { return true }})
	defer s.StopAll("done")
	status := func() protocol.RemoteDesktopStatus {
		t.Helper()
		got := make(chan protocol.RemoteDesktopStatus, 1)
		go func() { got <- s.Status() }()
		select {
		case st := <-got:
			return st
		case <-time.After(10 * time.Second):
			t.Fatal("the status waits for the devices")
			panic("unreachable")
		}
	}
	for range 2 {
		if st := status(); len(st.Displays) != 0 {
			t.Fatalf("displays nobody has found yet: %+v", st.Displays)
		}
	}
	if n := phone.looks.Load(); n != 1 {
		t.Fatalf("%d looks at the same time", n)
	}
	phone.answer <- struct{}{}
	for deadline := time.Now().Add(10 * time.Second); len(s.seenDevicesNow()) != 1; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the devices that were found are not kept")
		}
	}
	// The next look takes long again, and the last list counts meanwhile.
	if st := status(); len(st.Displays) != 1 || st.Displays[0].Name != "Pixel" {
		t.Fatalf("displays = %+v", st.Displays)
	}
	close(phone.answer)
}

// A computer that takes longer for a look than the interval never waits between two of them.
func TestStreamOfAStillPictureEndsOnASlowComputer(t *testing.T) {
	phone := &fakePhone{w: 400, h: 800}
	s := New(Options{Backend: newFake(200, 100), Devices: phone, Enabled: func() bool { return true }, Interval: time.Nanosecond})
	if _, err := s.Start(Owner{ClientID: "c", Send: newSink().send}, protocol.RemoteDesktopStartRequest{StreamID: 1, DisplayID: protocol.FirstDeviceDisplayID}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	stopped := make(chan error, 1)
	go func() { stopped <- s.Stop("c", 1) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the stream does not end")
	}
}

func (s *Service) seenDevicesNow() []protocol.RemoteDisplay {
	s.devicesSeen.mu.Lock()
	defer s.devicesSeen.mu.Unlock()
	return s.devicesSeen.list
}

func TestSessionOnDevice(t *testing.T) {
	phone := &fakePhone{w: 1280, h: 640}
	s := New(Options{Backend: noScreen{unsupported{"no screen here"}}, Devices: phone, SessionsEnabled: func() bool { return true }})
	defer s.StopAll("done")
	a := Controller{ID: "s1"}
	ds, err := s.SessionDisplays(a)
	if err != nil || len(ds) != 1 {
		t.Fatalf("displays = %+v, %v", ds, err)
	}
	// The phone was turned after it was listed, so the picture is upright and points refer to it.
	phone.mu.Lock()
	phone.w, phone.h = 640, 1280
	phone.mu.Unlock()
	shot, err := s.SessionScreenshot(a, 0)
	if err != nil || shot.Width != 640 || shot.Height != 1280 || shot.CursorX != -1 {
		t.Fatalf("shot = %dx%d, %v", shot.Width, shot.Height, err)
	}
	if err := s.SessionInput(a, ds[0].ID, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputClick, X: 639, Y: 1279}); err != nil {
		t.Fatal(err)
	}
	if got := phone.took(); len(got) != 1 || got[0].X != 1 || got[0].Y != 1 {
		t.Fatalf("inputs = %+v", got)
	}
	phone.gone = true
	if _, err := s.SessionDisplays(a); err == nil || !strings.Contains(err.Error(), "no screen here") {
		t.Fatalf("no display at all: %v", err)
	}
	if _, err := s.SessionScreenshot(a, ds[0].ID); err == nil || !strings.Contains(err.Error(), "computer_displays") {
		t.Fatalf("a phone that is gone: %v", err)
	}
}

func TestDeviceButtonsAndPicture(t *testing.T) {
	phone := &fakePhone{w: 400, h: 800}
	enabled := on()
	s := New(Options{Backend: newFake(200, 100), Devices: phone, Enabled: enabled.Load})
	if err := s.PressDevice(protocol.FirstDeviceDisplayID, protocol.RemoteDeviceVolumeUp); err != nil || len(phone.pushed) != 1 || phone.pushed[0] != protocol.RemoteDeviceVolumeUp {
		t.Fatalf("press: %v, the phone got %q", err, phone.pushed)
	}
	if err := s.PressDevice(protocol.FirstDeviceDisplayID, protocol.RemoteDeviceShake); err == nil || len(phone.pushed) != 1 || err.Error() != `Pixel has no button "shake"; it has home, volume-up` {
		t.Fatalf("a button the phone does not have: %v, the phone got %q", err, phone.pushed)
	}
	shot, err := s.DeviceShot(protocol.FirstDeviceDisplayID)
	if err != nil || shot.MIMEType != "image/png" {
		t.Fatalf("picture: %q, %v", shot.MIMEType, err)
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(shot.Data)); err != nil || c.Width != 400 || c.Height != 800 {
		t.Fatalf("the picture is %dx%d, %v", c.Width, c.Height, err)
	}
	// The machine's own screen has neither.
	if err := s.PressDevice(0, protocol.RemoteDeviceVolumeUp); err == nil {
		t.Error("pressed a button of the machine")
	}
	if _, err := s.DeviceShot(0); err == nil {
		t.Error("took a picture of the machine")
	}
	enabled.Store(false)
	if err := s.PressDevice(protocol.FirstDeviceDisplayID, protocol.RemoteDeviceTurn); !errors.Is(err, ErrDisabled) {
		t.Errorf("press while turned off: %v", err)
	}
	if _, err := s.DeviceShot(protocol.FirstDeviceDisplayID); !errors.Is(err, ErrDisabled) {
		t.Errorf("picture while turned off: %v", err)
	}
	if len(phone.pushed) != 1 {
		t.Errorf("the phone got %q", phone.pushed)
	}
}

func TestLargeDevicePictureIsJPEG(t *testing.T) {
	shot, err := encodeShot(image.NewRGBA(image.Rect(0, 0, 30, 20)), 10)
	if err != nil || shot.MIMEType != "image/jpeg" {
		t.Fatalf("%q, %v", shot.MIMEType, err)
	}
	if c, format, err := image.DecodeConfig(bytes.NewReader(shot.Data)); err != nil || format != "jpeg" || c.Width != 30 {
		t.Fatalf("%s of %d, %v", format, c.Width, err)
	}
}

type fakeADBPhone struct {
	fakePhone
	installedPath    string
	installedReplace bool
	installedBytes   []byte
	logcatReq        protocol.RemoteDeviceLogcatRequest
}

func (p *fakeADBPhone) Screen(id int) DeviceScreen {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone || id != protocol.FirstDeviceDisplayID {
		return nil
	}
	return p
}

func (p *fakeADBPhone) InstallAPK(_ context.Context, apkPath string, replace bool) (string, error) {
	b, err := os.ReadFile(apkPath)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.installedPath = apkPath
	p.installedReplace = replace
	p.installedBytes = b
	return "Success", nil
}

func (p *fakeADBPhone) Logcat(_ context.Context, req protocol.RemoteDeviceLogcatRequest) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.logcatReq = req
	if req.Clear {
		return "", nil
	}
	return "I Demo: ok", nil
}

func TestDeviceADBInstallAndLogcat(t *testing.T) {
	phone := &fakeADBPhone{fakePhone: fakePhone{w: 400, h: 800}}
	enabled := on()
	s := New(Options{Backend: newFake(200, 100), Devices: phone, Enabled: enabled.Load})

	resp, err := s.InstallDeviceAPK(t.Context(), protocol.RemoteDeviceInstallRequest{
		DisplayID: protocol.FirstDeviceDisplayID,
		APKData:   []byte("fake-apk-payload"),
		Replace:   true,
	})
	if err != nil || resp.Output != "Success" {
		t.Fatalf("InstallDeviceAPK: %+v, %v", resp, err)
	}
	if string(phone.installedBytes) != "fake-apk-payload" || !phone.installedReplace {
		t.Fatalf("installed bytes=%q replace=%v", phone.installedBytes, phone.installedReplace)
	}
	if _, err := os.Stat(phone.installedPath); !os.IsNotExist(err) {
		t.Fatalf("temp APK %q should be cleaned up", phone.installedPath)
	}

	logResp, err := s.DeviceLogcat(t.Context(), protocol.RemoteDeviceLogcatRequest{
		DisplayID: protocol.FirstDeviceDisplayID,
		Package:   "com.example.app",
		Lines:     100,
	})
	if err != nil || logResp.Output != "I Demo: ok" || phone.logcatReq.Package != "com.example.app" {
		t.Fatalf("DeviceLogcat: %+v, %v", logResp, err)
	}

	// Non-ADB device refuses install/logcat.
	plain := &fakePhone{w: 400, h: 800}
	sPlain := New(Options{Backend: newFake(200, 100), Devices: plain, Enabled: enabled.Load})
	if _, err := sPlain.InstallDeviceAPK(t.Context(), protocol.RemoteDeviceInstallRequest{DisplayID: protocol.FirstDeviceDisplayID, APKPath: "/tmp/a.apk"}); err == nil {
		t.Fatal("non-ADB device accepted InstallDeviceAPK")
	}
	if _, err := sPlain.DeviceLogcat(t.Context(), protocol.RemoteDeviceLogcatRequest{DisplayID: protocol.FirstDeviceDisplayID}); err == nil {
		t.Fatal("non-ADB device accepted DeviceLogcat")
	}

	enabled.Store(false)
	if _, err := s.DeviceLogcat(t.Context(), protocol.RemoteDeviceLogcatRequest{DisplayID: protocol.FirstDeviceDisplayID}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("DeviceLogcat while disabled: %v", err)
	}
}
