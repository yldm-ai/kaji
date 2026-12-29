//go:build !js

package devices

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type fakeTinydroidHost struct {
	mu          sync.Mutex
	adbListing  string
	connected   bool
	runningPID  int
	runningPort int
	listening   bool
	launchArgs  []string
	terminated  []int
	adbCalls    []string
}

func (f *fakeTinydroidHost) runADB(_ context.Context, _ string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	line := strings.Join(args, " ")
	f.adbCalls = append(f.adbCalls, line)
	switch {
	case line == "devices -l":
		if f.adbListing != "" {
			return []byte(f.adbListing), nil
		}
		if f.connected {
			return []byte("List of devices attached\n127.0.0.1:5555 device product:tinydroid model:Tinydroid device:tinydroid transport_id:1\n"), nil
		}
		return []byte("List of devices attached\n"), nil
	case line == "connect 127.0.0.1:5555":
		if f.listening {
			f.connected = true
			return []byte("connected to 127.0.0.1:5555\n"), nil
		}
		return nil, errors.New("adb: failed to connect")
	case strings.HasPrefix(line, "disconnect "):
		target := strings.TrimPrefix(line, "disconnect ")
		if target == "127.0.0.1:5555" {
			f.connected = false
		}
		return []byte("disconnected " + target + "\n"), nil
	case strings.HasSuffix(line, "wm size"):
		return []byte("Physical size: 1080x2400\n"), nil
	default:
		return nil, errors.New("unexpected adb " + line)
	}
}

func newTestTinydroid(f *fakeTinydroidHost, goos, goarch string) (*tinydroid, *Simulators) {
	a := newADB()
	a.path = func() string { return "adb" }
	a.run = f.runADB
	td := newTinydroid(a)
	td.goos = goos
	td.goarch = goarch
	td.binPath = func() string { return "/opt/tinydroid/tinydroid" }
	td.sysDir = func(string) string { return "/opt/tinydroid/image" }
	td.dataDir = func() string { return "" }
	td.checkHostLock = func() error { return nil }
	td.pickServePort = func() (int, error) { return 8080, nil }
	td.tcpListening = func(string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.listening
	}
	td.findProcess = func() (int, int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.runningPID, f.runningPort
	}
	td.alive = func(pid int) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return pid > 0 && pid == f.runningPID
	}
	td.terminate = func(pid int) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.terminated = append(f.terminated, pid)
		if f.runningPID == pid {
			f.runningPID = 0
			f.runningPort = 0
			f.listening = false
			f.connected = false
			f.adbListing = ""
		}
		return nil
	}
	td.kill = td.terminate
	td.poll = 5 * time.Millisecond
	s := newSimulators(newAttached(a.devices), namedMaker{"tinydroid:", td})
	return td, s
}

func TestTinydroidUnsupportedPlatforms(t *testing.T) {
	t.Run("macOS clearly states unsupported", func(t *testing.T) {
		f := &fakeTinydroidHost{}
		_, s := newTestTinydroid(f, "darwin", "arm64")
		list := s.List(t.Context())
		if len(list) != 1 {
			t.Fatalf("list = %+v", list)
		}
		sim := list[0]
		if sim.ID != "tinydroid:default" || sim.Name != "Tinydroid" || sim.State != protocol.RemoteSimulatorUnsupported {
			t.Fatalf("sim = %+v", sim)
		}
		if !strings.Contains(sim.Reason, "macOS") || !strings.Contains(sim.Reason, "Linux x86-64") {
			t.Fatalf("reason = %q", sim.Reason)
		}
		if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: true}); err == nil || !strings.Contains(err.Error(), "macOS") {
			t.Fatalf("Set on macOS = %v", err)
		}
	})

	t.Run("linux arm64 unsupported", func(t *testing.T) {
		f := &fakeTinydroidHost{}
		_, s := newTestTinydroid(f, "linux", "arm64")
		list := s.List(t.Context())
		if len(list) != 1 || list[0].State != protocol.RemoteSimulatorUnsupported || !strings.Contains(list[0].Reason, "linux/arm64") {
			t.Fatalf("list = %+v", list)
		}
	})

	t.Run("container without devtmpfs /dev/full unsupported", func(t *testing.T) {
		f := &fakeTinydroidHost{}
		td, s := newTestTinydroid(f, "linux", "amd64")
		td.checkHostLock = func() error {
			return errors.New("Tinydroid requires a real Linux host with /dev/full on devtmpfs")
		}
		list := s.List(t.Context())
		if len(list) != 1 || list[0].State != protocol.RemoteSimulatorUnsupported || !strings.Contains(list[0].Reason, "/dev/full") {
			t.Fatalf("list = %+v", list)
		}
	})

	t.Run("missing binary or system image unsupported", func(t *testing.T) {
		f := &fakeTinydroidHost{}
		td, s := newTestTinydroid(f, "linux", "amd64")
		td.binPath = func() string { return "" }
		list := s.List(t.Context())
		if len(list) != 1 || list[0].State != protocol.RemoteSimulatorUnsupported || !strings.Contains(list[0].Reason, "KAJI_TINYDROID_PATH") {
			t.Fatalf("missing bin list = %+v", list)
		}

		td.binPath = func() string { return "/opt/tinydroid/tinydroid" }
		td.sysDir = func(string) string { return "" }
		list = s.List(t.Context())
		if len(list) != 1 || list[0].State != protocol.RemoteSimulatorUnsupported || !strings.Contains(list[0].Reason, "image/system") {
			t.Fatalf("missing sys list = %+v", list)
		}
	})
}

func TestTinydroidStartAndStopOnLinuxAMD64(t *testing.T) {
	f := &fakeTinydroidHost{}
	td, s := newTestTinydroid(f, "linux", "amd64")
	ended := make(chan error, 1)
	td.launch = func(bin string, args []string) (int, <-chan error, func(), error) {
		f.mu.Lock()
		f.launchArgs = append([]string{bin}, args...)
		f.runningPID = 4242
		f.runningPort = 8080
		f.listening = true
		f.mu.Unlock()
		return 4242, ended, func() {}, nil
	}

	list := s.List(t.Context())
	if len(list) != 1 || list[0].State != protocol.RemoteSimulatorOff || list[0].System != "Android 11 (API 30)" {
		t.Fatalf("initial list = %+v", list)
	}

	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: true}); err != nil {
		t.Fatal(err)
	}
	sim := settled(t, s, "tinydroid:default")
	if sim.State != protocol.RemoteSimulatorOn || !sim.Started || sim.DisplayID != protocol.FirstDeviceDisplayID {
		t.Fatalf("started sim = %+v", sim)
	}
	if sim.WebURL != "http://127.0.0.1:8080/" || sim.ADBAddr != "127.0.0.1:5555" {
		t.Fatalf("endpoints = web:%q adb:%q", sim.WebURL, sim.ADBAddr)
	}
	wantArgs := []string{"/opt/tinydroid/tinydroid", "--serve", "8080", "--net", "--adb", "5555", "--sys", "/opt/tinydroid/image"}
	if !slices.Equal(f.launchArgs, wantArgs) {
		t.Fatalf("launch args = %q, want %q", f.launchArgs, wantArgs)
	}

	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: false}); err != nil {
		t.Fatal(err)
	}
	sim = settled(t, s, "tinydroid:default")
	if sim.State != protocol.RemoteSimulatorOff || sim.Started || sim.DisplayID != 0 {
		t.Fatalf("stopped sim = %+v", sim)
	}
	if !slices.Equal(f.terminated, []int{4242}) {
		t.Fatalf("terminated = %v", f.terminated)
	}
}

func TestTinydroidRespectsOneDevicePerComputer(t *testing.T) {
	t.Run("foreign instance requires confirmation to stop and is not duplicated on start", func(t *testing.T) {
		f := &fakeTinydroidHost{
			adbListing:  "List of devices attached\nemulator-5554 device product:tinydroid model:Tinydroid device:tinydroid transport_id:1\n",
			runningPID:  9001,
			runningPort: 9123,
			listening:   true,
		}
		td, s := newTestTinydroid(f, "linux", "amd64")
		launched := false
		td.launch = func(string, []string) (int, <-chan error, func(), error) {
			launched = true
			return 1, make(chan error, 1), func() {}, nil
		}

		list := s.List(t.Context())
		if len(list) != 1 || list[0].State != protocol.RemoteSimulatorOn || list[0].Started || list[0].WebURL != "http://127.0.0.1:9123/" {
			t.Fatalf("foreign list = %+v", list)
		}
		// Calling start directly does not spawn a second instance.
		if ours, err := td.start(t.Context(), "default"); err != nil || ours || launched {
			t.Fatalf("start when already running = (%v, %v), launched=%v", ours, err, launched)
		}
		// Stopping without Foreign confirmation fails with ErrForeignSimulator.
		if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: false}); !errors.Is(err, ErrForeignSimulator) {
			t.Fatalf("stop foreign without confirm = %v", err)
		}
		// Stopping with Foreign=true stops the foreign instance cleanly.
		if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: false, Foreign: true}); err != nil {
			t.Fatal(err)
		}
		sim := settled(t, s, "tinydroid:default")
		if sim.State != protocol.RemoteSimulatorOff || !slices.Equal(f.terminated, []int{9001}) {
			t.Fatalf("after foreign stop: %+v, terminated=%v", sim, f.terminated)
		}
	})

	t.Run("exit error surfaces in failed state", func(t *testing.T) {
		f := &fakeTinydroidHost{}
		td, s := newTestTinydroid(f, "linux", "amd64")
		ended := make(chan error, 1)
		ended <- errors.New("another Tinydroid instance is already running on this computer (Tinydroid allows one device per computer)")
		td.launch = func(string, []string) (int, <-chan error, func(), error) {
			return 77, ended, func() {}, nil
		}
		if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: true}); err != nil {
			t.Fatal(err)
		}
		sim := settled(t, s, "tinydroid:default")
		if sim.State != protocol.RemoteSimulatorOff || !strings.Contains(sim.Failed, "one device per computer") {
			t.Fatalf("failed sim = %+v", sim)
		}
	})
}

func TestHasDevFullOnDevtmpfs(t *testing.T) {
	realHost := strings.Join([]string{
		"27 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw",
		"28 27 0:7 / /dev rw,nosuid,noexec,relatime shared:2 - devtmpfs devtmpfs rw,mode=755",
		"29 28 0:24 / /dev/pts rw,nosuid,noexec,relatime shared:3 - devpts devpts rw",
	}, "\n")
	if !hasDevFullOnDevtmpfs(realHost) {
		t.Fatal("real host devtmpfs mount should pass")
	}

	bindMountedFull := strings.Join([]string{
		"27 1 0:30 / / rw - overlay overlay rw",
		"28 27 0:31 / /dev rw - tmpfs tmpfs rw",
		"29 28 0:7 /full /dev/full rw - devtmpfs devtmpfs rw",
	}, "\n")
	if !hasDevFullOnDevtmpfs(bindMountedFull) {
		t.Fatal("host devtmpfs /full bind mount should pass")
	}

	containerTmpfs := strings.Join([]string{
		"27 1 0:30 / / rw - overlay overlay rw",
		"28 27 0:31 / /dev rw - tmpfs tmpfs rw,mode=755",
	}, "\n")
	if hasDevFullOnDevtmpfs(containerTmpfs) {
		t.Fatal("container tmpfs /dev must not pass")
	}

	wrongRoot := "28 27 0:7 /other /dev rw - devtmpfs devtmpfs rw\n"
	if hasDevFullOnDevtmpfs(wrongRoot) {
		t.Fatal("devtmpfs with wrong root must not pass")
	}
}

func TestParseTinydroidCmdline(t *testing.T) {
	ok, port := parseTinydroidCmdline([]byte("/opt/tinydroid/tinydroid\x00--serve\x008088\x00--net\x00--adb\x005555\x00"))
	if !ok || port != 8088 {
		t.Fatalf("got (%v, %d), want (true, 8088)", ok, port)
	}
	ok, port = parseTinydroidCmdline([]byte("tinydroid\x00--serve=9000\x00"))
	if !ok || port != 9000 {
		t.Fatalf("got (%v, %d), want (true, 9000)", ok, port)
	}
	if ok, _ := parseTinydroidCmdline([]byte("tinydroid\x00--program\x00/bin/sh\x00")); ok {
		t.Fatal("--program helper should be ignored")
	}
	if ok, _ := parseTinydroidCmdline([]byte("/usr/bin/adb\x00-P\x005037\x00")); ok {
		t.Fatal("non-tinydroid binary should be ignored")
	}
}

func TestParseTinydroidProcessSelfExe(t *testing.T) {
	raw := []byte("/proc/self/exe\x00--open\x00/data/app/id.tinydroid.hello.apk\x00--serve\x0018088\x00--net\x00--adb\x005555\x00")
	ok, port := parseTinydroidProcess("/opt/tinydroid/tinydroid", raw)
	if !ok || port != 18088 {
		t.Fatalf("self-exe tinydroid: got (%v, %d), want (true, 18088)", ok, port)
	}
	ok, port = parseTinydroidProcess("/opt/tinydroid/tinydroid (deleted)", raw)
	if !ok || port != 18088 {
		t.Fatalf("deleted self-exe tinydroid: got (%v, %d), want (true, 18088)", ok, port)
	}
	if ok, _ := parseTinydroidProcess("/opt/tinydroid/tinydroid", []byte("/proc/self/exe\x00--program\x00/bin/sh\x00")); ok {
		t.Fatal("--program helper must still be ignored when exe is tinydroid")
	}
	if ok, _ := parseTinydroidProcess("/usr/bin/python3", raw); ok {
		t.Fatal("unrelated /proc/self/exe binary must not match")
	}
}

func TestFindTinydroidSys(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "tinydroid")
	if err := os.WriteFile(bin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	imgDir := filepath.Join(root, "image")
	sysDir := filepath.Join(imgDir, "system")
	if err := os.MkdirAll(filepath.Join(sysDir, "etc"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("KAJI_TINYDROID_SYS", "")
	if got := findTinydroidSys(bin); got != imgDir {
		t.Fatalf("auto-discovered sys dir = %q, want %q", got, imgDir)
	}

	t.Setenv("KAJI_TINYDROID_SYS", imgDir)
	if got := findTinydroidSys(bin); got != imgDir {
		t.Fatalf("explicit image dir = %q, want %q", got, imgDir)
	}

	t.Setenv("KAJI_TINYDROID_SYS", sysDir)
	if got := findTinydroidSys(bin); got != imgDir {
		t.Fatalf("legacy image/system env = %q, want normalized %q", got, imgDir)
	}
}

func TestTinydroidStopDisconnectsTCPSerialsAlongsideEmulator(t *testing.T) {
	f := &fakeTinydroidHost{
		adbListing: strings.Join([]string{
			"List of devices attached",
			"emulator-5554 device product:tinydroid model:Tinydroid device:tinydroid transport_id:2",
			"localhost:5555 device product:tinydroid model:Tinydroid device:tinydroid transport_id:3",
			"127.0.0.1:5555 offline product:tinydroid model:Tinydroid device:tinydroid transport_id:4",
		}, "\n") + "\n",
		runningPID:  9002,
		runningPort: 8080,
		listening:   true,
	}
	_, s := newTestTinydroid(f, "linux", "amd64")
	if err := s.Set(t.Context(), protocol.RemoteSimulatorSetRequest{ID: "tinydroid:default", On: false, Foreign: true}); err != nil {
		t.Fatal(err)
	}
	sim := settled(t, s, "tinydroid:default")
	if sim.State != protocol.RemoteSimulatorOff {
		t.Fatalf("after stop: %+v", sim)
	}
	if !slices.Contains(f.adbCalls, "disconnect localhost:5555") || !slices.Contains(f.adbCalls, "disconnect 127.0.0.1:5555") {
		t.Fatalf("expected both TCP Tinydroid serials to be disconnected, adbCalls = %q", f.adbCalls)
	}
}

func TestAVDsSkipsTinydroidEmulatorSerial(t *testing.T) {
	a := newADB()
	a.path = func() string { return "adb" }
	var emuCalls []string
	a.run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		line := strings.Join(args, " ")
		switch {
		case line == "devices -l":
			return []byte("List of devices attached\nemulator-5554 device product:tinydroid model:Tinydroid device:tinydroid\n"), nil
		case strings.HasSuffix(line, "wm size"):
			return []byte("Physical size: 1080x2400\n"), nil
		default:
			emuCalls = append(emuCalls, line)
			return nil, errors.New("should not call emu on tinydroid")
		}
	}
	m := newAVDs(a)
	if got := m.running(t.Context()); len(got) != 0 || len(emuCalls) != 0 {
		t.Fatalf("running = %v, emuCalls = %v", got, emuCalls)
	}
}
