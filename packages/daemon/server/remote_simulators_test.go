//go:build unix && !ios && !android

package server_test

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type oneSimulator struct {
	asked []protocol.RemoteSimulatorSetRequest
}

func (*oneSimulator) List(context.Context) []protocol.RemoteSimulator {
	return []protocol.RemoteSimulator{{ID: "ios:P", Name: "Phone", State: protocol.RemoteSimulatorOff}}
}

func (s *oneSimulator) Set(_ context.Context, req protocol.RemoteSimulatorSetRequest) error {
	s.asked = append(s.asked, req)
	if req.ID != "ios:P" {
		return errors.New("not installed")
	}
	return nil
}

func TestRemoteSimulatorsOverTheSocket(t *testing.T) {
	sims := &oneSimulator{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeScreen{}, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.RemoteSimulators {
		t.Fatal("feature not advertised")
	}
	setRemoteDesktop(t, cl, false)
	on := protocol.RemoteSimulatorSetRequest{ID: "ios:P", On: true}
	if _, err := cl.SetRemoteSimulator(t.Context(), on); err == nil || !strings.Contains(err.Error(), "turned off") || len(sims.asked) != 0 {
		t.Fatalf("with remote desktop off: %v, asked %+v", err, sims.asked)
	}
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if list, err := cl.RemoteSimulators(t.Context()); err != nil || len(list) != 1 || list[0].Name != "Phone" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if list, err := cl.SetRemoteSimulator(t.Context(), on); err != nil || len(list) != 1 || len(sims.asked) != 1 || sims.asked[0] != on {
		t.Fatalf("start = %+v, %v, asked %+v", list, err, sims.asked)
	}
	if _, err := cl.SetRemoteSimulator(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:none"}); err == nil {
		t.Fatal("an error of the simulators was lost")
	}
}

func TestRemoteSimulatorStartBlockedDuringActiveRolloutBuild(t *testing.T) {
	home := t.TempDir()
	sims := &oneSimulator{}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeScreen{}, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}

	unmark, err := devrelease.MarkRolloutBuild(filepath.Join(home, "rollouts"), devrelease.ActiveRollout{
		PID:     os.Getpid(),
		Version: "0.2.4.105",
		Stage:   "build",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer unmark()

	// Starting a simulator while a rollout build runs is refused with a plain reason.
	if _, err := cl.SetRemoteSimulator(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:P", On: true}); err == nil || !strings.Contains(err.Error(), "rollout build 0.2.4.105 is running") {
		t.Fatalf("start during rollout = %v, want rollout build backpressure error", err)
	}
	if len(sims.asked) != 0 {
		t.Fatalf("simulator backend called while rollout active: %+v", sims.asked)
	}

	// Stopping a simulator is still allowed during a rollout build.
	if _, err := cl.SetRemoteSimulator(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:P", On: false}); err != nil {
		t.Fatalf("stop during rollout failed: %v", err)
	}

	// Once the rollout marker is removed, starting succeeds again.
	unmark()
	if _, err := cl.SetRemoteSimulator(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "ios:P", On: true}); err != nil {
		t.Fatalf("start after rollout finished failed: %v", err)
	}
}

// oneDevice is an attached phone that records its buttons and adb operations.
type oneDevice struct {
	pressed   []string
	installed []string
	logcatReq protocol.RemoteDeviceLogcatRequest
}

func (*oneDevice) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: protocol.FirstDeviceDisplayID, Width: 30, Height: 60, Scale: 1, Name: "Phone", Buttons: []string{protocol.RemoteDeviceTurn}, ADB: true}}
}
func (d *oneDevice) Screen(int) remotedesktop.DeviceScreen { return d }
func (*oneDevice) Capture() (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 30, 60)), nil
}
func (*oneDevice) Input(protocol.RemoteDesktopInput) error { return nil }
func (d *oneDevice) Press(button string) error {
	d.pressed = append(d.pressed, button)
	return nil
}
func (d *oneDevice) InstallAPK(_ context.Context, apkPath string, _ bool) (string, error) {
	d.installed = append(d.installed, apkPath)
	return "Success", nil
}
func (d *oneDevice) Logcat(_ context.Context, req protocol.RemoteDeviceLogcatRequest) (string, error) {
	d.logcatReq = req
	if req.Clear {
		return "", nil
	}
	return "I App: ready", nil
}

func TestRemoteDeviceButtonsOverTheSocket(t *testing.T) {
	phone := &oneDevice{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &fakeScreen{}, RemoteDesktopDevices: phone})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.RemoteDeviceButtons || !cl.ServerInfo().Features.RemoteDeviceADB {
		t.Fatal("device features not advertised")
	}
	setRemoteDesktop(t, cl, false)
	if err := cl.PressRemoteDevice(t.Context(), protocol.FirstDeviceDisplayID, protocol.RemoteDeviceTurn); err == nil || len(phone.pressed) != 0 {
		t.Fatalf("with remote desktop off: %v, the phone got %q", err, phone.pressed)
	}
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := cl.PressRemoteDevice(t.Context(), protocol.FirstDeviceDisplayID, protocol.RemoteDeviceTurn); err != nil || len(phone.pressed) != 1 || phone.pressed[0] != protocol.RemoteDeviceTurn {
		t.Fatalf("press: %v, the phone got %q", err, phone.pressed)
	}
	if shot, err := cl.RemoteDeviceShot(t.Context(), protocol.FirstDeviceDisplayID); err != nil || shot.MIMEType != "image/png" || len(shot.Data) == 0 {
		t.Fatalf("picture: %q of %d bytes, %v", shot.MIMEType, len(shot.Data), err)
	}
	if _, err := cl.RemoteDeviceShot(t.Context(), protocol.FirstDeviceDisplayID+7); err == nil {
		t.Fatal("took a picture of a device that is not there")
	}
	installResp, err := cl.InstallRemoteDeviceAPK(t.Context(), protocol.RemoteDeviceInstallRequest{
		DisplayID: protocol.FirstDeviceDisplayID,
		APKData:   []byte("apk-bytes"),
		Replace:   true,
	})
	if err != nil || installResp.Output != "Success" || len(phone.installed) != 1 {
		t.Fatalf("install: %+v, %v, installed=%q", installResp, err, phone.installed)
	}
	logResp, err := cl.RemoteDeviceLogcat(t.Context(), protocol.RemoteDeviceLogcatRequest{
		DisplayID: protocol.FirstDeviceDisplayID,
		Package:   "com.example.debug",
		Lines:     40,
	})
	if err != nil || logResp.Output != "I App: ready" || phone.logcatReq.Package != "com.example.debug" {
		t.Fatalf("logcat: %+v, %v, req=%+v", logResp, err, phone.logcatReq)
	}
}

// windowScreen is a fakeScreen with two windows, the ones shown first in front.
type windowScreen struct {
	fakeScreen
	list []remotedesktop.Window
}

func (s *windowScreen) Windows() ([]remotedesktop.Window, error) { return s.list, nil }
func (s *windowScreen) ShowWindow(id string) error {
	for i, w := range s.list {
		if w.ID == id {
			s.list[0].Front, s.list[i].Front = false, true
			s.list[0], s.list[i] = s.list[i], s.list[0]
			return nil
		}
	}
	return remotedesktop.ErrWindowGone
}

func TestRemoteWindowsOverTheSocket(t *testing.T) {
	screen := &windowScreen{list: []remotedesktop.Window{{ID: "1", App: "Editor", Title: "main.go", Bounds: image.Rect(0, 0, 90, 90), Front: true}, {ID: "2", App: "Mail", Title: "Inbox", Minimized: true}}}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if !cl.ServerInfo().Features.RemoteWindows {
		t.Fatal("feature not advertised")
	}
	setRemoteDesktop(t, cl, false)
	if list, err := cl.RemoteWindows(t.Context()); err == nil || len(list) != 0 {
		t.Fatalf("with remote desktop off: %+v, %v", list, err)
	}
	if err := cl.ShowRemoteWindow(t.Context(), "2"); err == nil || screen.list[0].ID != "1" {
		t.Fatalf("with remote desktop off: %v, in front %+v", err, screen.list[0])
	}
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	list, err := cl.RemoteWindows(t.Context())
	if err != nil || len(list) != 2 || list[0].Title != "main.go" || !list[0].Front || list[0].DisplayID == nil || !list[1].Minimized || list[1].DisplayID != nil {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if err := cl.ShowRemoteWindow(t.Context(), "2"); err != nil {
		t.Fatal(err)
	}
	if list, err = cl.RemoteWindows(t.Context()); err != nil || list[0].App != "Mail" || !list[0].Front {
		t.Fatalf("after showing it: %+v, %v", list, err)
	}
	if err := cl.ShowRemoteWindow(t.Context(), "3"); err == nil || !strings.Contains(err.Error(), "not open any more") {
		t.Fatalf("a closed window: %v", err)
	}
}

// headless is a server: it has no screen to show.
type headless struct{ fakeScreen }

func (*headless) Supported() (bool, string) { return false, "no display" }

type noSimulator struct{ oneSimulator }

func (*noSimulator) List(context.Context) []protocol.RemoteSimulator {
	return []protocol.RemoteSimulator{{ID: "tinydroid:default", State: protocol.RemoteSimulatorUnsupported}}
}

// A computer without a screen says whether it has a simulator to show instead, also while its remote desktop is off.
func TestStatusOfAComputerWithoutAScreenNamesItsSimulators(t *testing.T) {
	for _, c := range []struct {
		name   string
		screen remotedesktop.Backend
		sims   server.RemoteSimulators
		want   bool
	}{
		{"a server with a simulator", &headless{}, &oneSimulator{}, true},
		{"a server that can run none", &headless{}, &noSimulator{}, false},
		{"a computer with a screen", &fakeScreen{}, &oneSimulator{}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: c.screen, RemoteSimulators: c.sims})
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
			if err := cl.Connect(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer cl.Close()
			for _, on := range []bool{false, true} {
				setRemoteDesktop(t, cl, on)
				if st, err := cl.RemoteDesktopStatus(t.Context()); err != nil || st.Simulators != c.want || st.Enabled != on {
					t.Fatalf("with remote desktop %v: %+v, %v", on, st, err)
				}
			}
		})
	}
}

// slowSimulators names its simulator only once it may, as Xcode does while several of them run.
type slowSimulators struct {
	oneSimulator
	answer chan struct{}
}

func (s *slowSimulators) List(ctx context.Context) []protocol.RemoteSimulator {
	<-s.answer
	return s.oneSimulator.List(ctx)
}

// The status of a computer without a screen is there although its simulators take long to name, and has them once they are known.
func TestStatusDoesNotWaitForSimulatorsThatTakeLong(t *testing.T) {
	sims := &slowSimulators{answer: make(chan struct{})}
	answer := sync.OnceFunc(func() { close(sims.answer) })
	defer answer()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: &headless{}, RemoteSimulators: sims})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	status := func() protocol.RemoteDesktopStatus {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		st, err := cl.RemoteDesktopStatus(ctx)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		return st
	}
	if status().Simulators {
		t.Fatal("the status names simulators that nobody has found yet")
	}
	answer()
	for deadline := time.Now().Add(10 * time.Second); !status().Simulators; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the status does not name the simulators that were found")
		}
	}
}
