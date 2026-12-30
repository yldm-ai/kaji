//go:build !js

package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeSimulators has a tablet that somebody else started. A phone that starts is seen starting once.
type fakeSimulators struct {
	mu         sync.Mutex
	list       []protocol.RemoteSimulator
	pressed    []string
	installed  int
	lastLogcat protocol.RemoteDeviceLogcatRequest
}

func (f *fakeSimulators) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: protocol.FirstDeviceDisplayID, Width: 30, Height: 60, Scale: 1, Name: "iPad", Buttons: []string{protocol.RemoteDeviceHome, protocol.RemoteDeviceTurn}, ADB: true}}
}
func (f *fakeSimulators) Screen(int) remotedesktop.DeviceScreen { return f }
func (*fakeSimulators) Capture() (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 30, 60)), nil
}
func (*fakeSimulators) Input(protocol.RemoteDesktopInput) error { return nil }
func (f *fakeSimulators) Press(button string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pressed = append(f.pressed, button)
	return nil
}
func (f *fakeSimulators) InstallAPK(_ context.Context, _ string, _ bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.installed++
	return "Success", nil
}
func (f *fakeSimulators) Logcat(_ context.Context, req protocol.RemoteDeviceLogcatRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastLogcat = req
	if req.Clear {
		return "", nil
	}
	return "I Demo: hello", nil
}

func (f *fakeSimulators) List(context.Context) []protocol.RemoteSimulator {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]protocol.RemoteSimulator{}, f.list...)
	for i := range f.list {
		switch f.list[i].State {
		case protocol.RemoteSimulatorStarting:
			f.list[i].State, f.list[i].Started = protocol.RemoteSimulatorOn, true
		case protocol.RemoteSimulatorStopping:
			f.list[i].State, f.list[i].Started = protocol.RemoteSimulatorOff, false
		}
	}
	return out
}

func (f *fakeSimulators) Set(_ context.Context, req protocol.RemoteSimulatorSetRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.list {
		if f.list[i].ID != req.ID {
			continue
		}
		if !req.On && !f.list[i].Started && !req.Foreign {
			return errors.New("foreign")
		}
		f.list[i].State = protocol.RemoteSimulatorStopping
		if req.On {
			f.list[i].State = protocol.RemoteSimulatorStarting
		}
		return nil
	}
	return errors.New("none")
}

func TestSimulatorCommands(t *testing.T) {
	sims := &fakeSimulators{list: []protocol.RemoteSimulator{
		{ID: "ios:P", Name: "iPhone 18", System: "iOS 27.0", State: protocol.RemoteSimulatorOff},
		{ID: "ios:T", Name: "iPad", System: "iOS 27.0", State: protocol.RemoteSimulatorOn, DisplayID: protocol.FirstDeviceDisplayID},
		{ID: "tinydroid:default", Name: "Tinydroid", System: "Android 11 (API 30)", State: protocol.RemoteSimulatorUnsupported, Reason: "Tinydroid is not supported on macOS; it requires a Linux x86-64 host."},
	}}
	d := startCLIDaemonWith(t, server.Options{RemoteSimulators: sims, RemoteDesktopDevices: sims})
	run := func(args ...string) (string, error) {
		cmdutil.FlagFormat, cmdutil.FlagJSONOut = cmdutil.FormatTable, false
		return runCLI(t, append([]string{"--host", d.Addr(), "simulator"}, args...)...)
	}
	cfg, err := d.cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = false
	if _, err := d.cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := run("ls"); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("with remote desktop off: %v", err)
	}
	cfg.RemoteDesktop = true
	if _, err := d.cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if out, err := run("ls"); err != nil || !strings.Contains(out, "ios:P") || !strings.Contains(out, "iOS 27.0") || !strings.Contains(out, "macOS") {
		t.Fatalf("ls = %q, %v", out, err)
	}
	if _, err := run("start", "Tinydroid"); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("start unsupported Tinydroid: %v", err)
	}
	if out, err := run("start", "iphone 18"); err != nil || out != "iPhone 18 is on\n" {
		t.Fatalf("start = %q, %v", out, err)
	}
	if out, err := run("stop", "ios:P"); err != nil || out != "iPhone 18 is off\n" {
		t.Fatalf("stop = %q, %v", out, err)
	}
	if out, err := run("press", "iPad", "turn"); err != nil || out != "Pressed turn of iPad\n" || len(sims.pressed) != 1 || sims.pressed[0] != protocol.RemoteDeviceTurn {
		t.Fatalf("press = %q, %v, the tablet got %q", out, err, sims.pressed)
	}
	if _, err := run("press", "iPad", "eject"); err == nil || !strings.Contains(err.Error(), "volume-up") {
		t.Fatalf("press of no button: %v", err)
	}
	if _, err := run("press", "iPad", "back"); err == nil || !strings.Contains(err.Error(), "it has home, turn") {
		t.Fatalf("press of a button of another kind: %v", err)
	}
	if _, err := run("press", "ios:P", "turn"); err == nil || !strings.Contains(err.Error(), "start") {
		t.Fatalf("press on one that is off: %v", err)
	}
	picture := filepath.Join(t.TempDir(), "tablet.png")
	if out, err := run("screenshot", "iPad", "--save", picture); err != nil || out != picture+"\n" {
		t.Fatalf("screenshot = %q, %v", out, err)
	}
	if b, err := os.ReadFile(picture); err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Fatalf("the picture has %d bytes, %v", len(b), err)
	}
	apk := filepath.Join(t.TempDir(), "app-debug.apk")
	if err := os.WriteFile(apk, []byte("fake-apk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run("install", "iPad", apk); err != nil || out != "Success\n" || sims.installed != 1 {
		t.Fatalf("install = %q, %v, installed=%d", out, err, sims.installed)
	}
	big := filepath.Join(t.TempDir(), "big-debug.apk")
	if err := os.WriteFile(big, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, 11<<20); err != nil {
		t.Fatal(err)
	}
	if out, err := run("install", "iPad", big); err != nil || out != "Success\n" || sims.installed != 2 {
		t.Fatalf("install of a large file on this computer = %q, %v, installed=%d", out, err, sims.installed)
	}
	// Its path means nothing to a daemon on another computer.
	if _, err := runCLI(t, "--host", "192.0.2.1:6767", "simulator", "install", "iPad", big); err == nil || !strings.Contains(err.Error(), "big-debug.apk has 11 MB") {
		t.Fatalf("install of a large file on another computer: %v", err)
	}
	if out, err := run("logcat", "iPad", "--package", "com.example.debug", "--lines", "50"); err != nil || out != "I Demo: hello\n" || sims.lastLogcat.Package != "com.example.debug" || sims.lastLogcat.Lines != 50 {
		t.Fatalf("logcat = %q, %v, req=%+v", out, err, sims.lastLogcat)
	}
	if out, err := run("logcat", "iPad", "--clear"); err != nil || !strings.Contains(out, "Cleared logcat") || !sims.lastLogcat.Clear {
		t.Fatalf("logcat --clear = %q, %v", out, err)
	}
	if _, err := run("stop", "iPad"); err == nil || !strings.Contains(err.Error(), "--foreign") {
		t.Fatalf("stop of somebody else's: %v", err)
	}
	if out, err := run("stop", "iPad", "--foreign"); err != nil || out != "iPad is off\n" {
		t.Fatalf("stop --foreign = %q, %v", out, err)
	}
	if _, err := run("start", "Pixel"); err == nil {
		t.Fatal("started one that is not there")
	}
}
