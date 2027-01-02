//go:build !js

package devices

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	tinydroidID        = "default"
	tinydroidName      = "Tinydroid"
	tinydroidSystem    = "Android 11 (API 30)"
	tinydroidADBPort   = 5555
	tinydroidADBAddr   = "127.0.0.1:5555"
	tinydroidServePort = 8080
	// tinydroidTakenExit is the exit code Tinydroid returns when another instance already holds /dev/full.
	tinydroidTakenExit = 3
)

// tinydroid manages the single Tinydroid Android runtime permitted per Linux x86-64 host.
// It strictly respects Tinydroid's one-device-per-computer lock (/dev/full on devtmpfs) and
// connects through adb on port 5555 while serving Tinydroid's web UI on loopback.
type tinydroid struct {
	adb           *adb
	goos, goarch  string
	binPath       func() string
	sysDir        func(bin string) string
	dataDir       func() string
	checkHostLock func() error
	pickServePort func() (int, error)
	tcpListening  func(addr string) bool
	findProcess   func() (pid int, servePort int)
	alive         func(pid int) bool
	terminate     func(pid int) error
	kill          func(pid int) error
	launch        func(bin string, args []string) (pid int, ended <-chan error, kill func(), err error)
	poll          time.Duration

	mu        sync.Mutex
	pid       int
	servePort int
}

// newTinydroid manages the Tinydroid of a daemon whose data is in home.
func newTinydroid(a *adb, home string) *tinydroid {
	return &tinydroid{
		adb:           a,
		goos:          runtime.GOOS,
		goarch:        runtime.GOARCH,
		binPath:       findTinydroid,
		sysDir:        findTinydroidSys,
		dataDir:       func() string { return tinydroidDataDir(home) },
		checkHostLock: checkDevFullDevtmpfs,
		pickServePort: pickTinydroidServePort,
		tcpListening:  tcpAddrListening,
		findProcess:   findTinydroidProcess,
		alive:         processAlive,
		terminate:     terminateProcess,
		kill:          killProcess,
		launch:        logsIn(home).launchTinydroid,
		poll:          500 * time.Millisecond,
	}
}

func (m *tinydroid) installed(ctx context.Context) []installed {
	one := installed{
		id:     tinydroidID,
		name:   tinydroidName,
		system: tinydroidSystem,
		state:  protocol.RemoteSimulatorOff,
	}
	if no := m.platform(); no != (unfit{}) {
		one.state, one.unfit = protocol.RemoteSimulatorUnsupported, no
		return []installed{one}
	}

	// If a Tinydroid instance is already running on this host, report it even if it was launched from a custom path.
	if serial := m.runningSerial(ctx); serial != "" {
		one.state = protocol.RemoteSimulatorOn
		one.key = "adb:" + serial
		one.adbAddr = tinydroidADBAddr
		if port := m.activeServePort(); port > 0 {
			one.webURL = fmt.Sprintf("http://127.0.0.1:%d/", port)
		}
		return []installed{one}
	}

	if _, _, no := m.suitability(); no != (unfit{}) {
		one.state, one.unfit = protocol.RemoteSimulatorUnsupported, no
	}
	return []installed{one}
}

// platform is why no Tinydroid runs on a computer of this kind.
func (m *tinydroid) platform() unfit {
	if m.goos == "darwin" {
		return unfit{protocol.RemoteSimulatorNotOnMacOS, "Tinydroid is not supported on macOS; it requires a Linux x86-64 host."}
	}
	if m.goos != "linux" || m.goarch != "amd64" {
		return unfit{protocol.RemoteSimulatorNeedsLinux, fmt.Sprintf("Tinydroid requires Linux x86-64 (this host is %s/%s).", m.goos, m.goarch)}
	}
	return unfit{}
}

func (m *tinydroid) suitability() (bin, sys string, no unfit) {
	if no := m.platform(); no != (unfit{}) {
		return "", "", no
	}
	if err := m.checkHostLock(); err != nil {
		return "", "", unfit{protocol.RemoteSimulatorNoHostLock, err.Error()}
	}
	bin = m.binPath()
	if bin == "" {
		return "", "", unfit{protocol.RemoteSimulatorNoProgram, "Tinydroid binary was not found. Install tinydroid for Linux x86-64 in PATH or set KAJI_TINYDROID_PATH."}
	}
	sys = m.sysDir(bin)
	if sys == "" {
		return "", "", unfit{protocol.RemoteSimulatorNoImage, "Tinydroid Android system image (image/system) was not found. Place the image directory next to the tinydroid binary or set KAJI_TINYDROID_SYS."}
	}
	if m.adb.path() == "" {
		return "", "", unfit{protocol.RemoteSimulatorNoADB, "adb was not found; install Android SDK Platform-Tools so Kaji can connect to Tinydroid on port 5555."}
	}
	return bin, sys, unfit{}
}

func (m *tinydroid) activeServePort() int {
	m.mu.Lock()
	pid, port := m.pid, m.servePort
	if pid > 0 && !m.alive(pid) {
		m.pid = 0
		m.servePort = 0
		pid, port = 0, 0
	}
	m.mu.Unlock()
	if port > 0 {
		return port
	}
	_, procPort := m.findProcess()
	return procPort
}

func (m *tinydroid) runningSerial(ctx context.Context) string {
	if serial := m.adbTinydroidSerial(); serial != "" {
		return serial
	}
	// Only call `adb connect 127.0.0.1:5555` when a Tinydroid process is actually running and listening on 5555,
	// so we never create duplicate adb entries alongside emulator-5554 or connect to an unrelated service.
	if m.adb.path() == "" || !m.processRunning() || !m.tcpListening(tinydroidADBAddr) {
		return ""
	}
	_, _ = m.adb.run(ctx, m.adb.path(), "connect", tinydroidADBAddr)
	return m.adbTinydroidSerial()
}

func (m *tinydroid) adbTinydroidSerial() string {
	for _, d := range m.adb.devices() {
		// adb can also reach the Tinydroid of another computer, which is not this computer's to start or stop.
		if ad, ok := d.(*android); ok && ad.tinydroid && onThisComputer(ad.serial) {
			return ad.serial
		}
	}
	return ""
}

func (m *tinydroid) processRunning() bool {
	m.mu.Lock()
	pid := m.pid
	if pid > 0 && !m.alive(pid) {
		m.pid = 0
		m.servePort = 0
		pid = 0
	}
	m.mu.Unlock()
	if pid > 0 {
		return true
	}
	found, _ := m.findProcess()
	return found > 0
}

func (m *tinydroid) start(ctx context.Context, id string) (bool, error) {
	if id != tinydroidID {
		return false, fmt.Errorf("unknown Tinydroid device %q", id)
	}
	if m.runningSerial(ctx) != "" {
		return false, nil
	}
	if m.processRunning() {
		return false, errors.New("another Tinydroid instance is already running on this computer (Tinydroid allows one device per computer)")
	}
	bin, sys, no := m.suitability()
	if no != (unfit{}) {
		return false, errors.New(no.reason)
	}
	if m.tcpListening(tinydroidADBAddr) {
		// Tinydroid could not be reached there, and adb would show the other device in its place.
		return false, fmt.Errorf("port %d, which Tinydroid needs for adb, is already in use on this computer, for example by an Android emulator; shut that down first", tinydroidADBPort)
	}
	port, err := m.pickServePort()
	if err != nil {
		return false, fmt.Errorf("choose web UI port for Tinydroid: %w", err)
	}
	args := []string{
		"--serve", strconv.Itoa(port),
		"--net",
		"--adb", strconv.Itoa(tinydroidADBPort),
		"--sys", sys,
	}
	if dir := m.dataDir(); dir != "" {
		// It holds what the apps on the device store.
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return false, fmt.Errorf("create Tinydroid data directory: %w", err)
		}
		args = append(args, "--data", dir)
	}

	pid, ended, kill, err := m.launch(bin, args)
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	m.pid = pid
	m.servePort = port
	m.mu.Unlock()

	for {
		select {
		case err := <-ended:
			m.clearTracked(pid)
			if err == nil {
				return false, errors.New("Tinydroid closed before it was ready")
			}
			return false, err
		case <-ctx.Done():
			kill()
			m.clearTracked(pid)
			return false, errors.New("Tinydroid took too long to start")
		case <-time.After(m.poll):
			if m.runningSerial(ctx) != "" {
				// The system can give the process ID to another program later.
				go func() {
					<-ended
					m.clearTracked(pid)
				}()
				return true, nil
			}
		}
	}
}

func (m *tinydroid) clearTracked(pid int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pid == pid {
		m.pid = 0
		m.servePort = 0
	}
}

func (m *tinydroid) stop(ctx context.Context, id string) error {
	if id != tinydroidID {
		return fmt.Errorf("unknown Tinydroid device %q", id)
	}
	serials := m.adb.tinydroidTCPSerials(ctx)
	disconnect := func() {
		for _, serial := range serials {
			_, _ = m.adb.run(ctx, m.adb.path(), "disconnect", serial)
		}
	}
	m.mu.Lock()
	pid := m.pid
	m.mu.Unlock()
	if pid <= 0 || !m.alive(pid) {
		pid, _ = m.findProcess()
	}
	if pid <= 0 {
		disconnect()
		if m.adbTinydroidSerial() == "" {
			return nil
		}
		return errors.New("could not find the Tinydroid process to stop")
	}
	if err := m.terminate(pid); err != nil && m.alive(pid) {
		return fmt.Errorf("stop Tinydroid (process %d): %w", pid, err)
	}
	m.clearTracked(pid)
	disconnect()

	killAt := time.Now().Add(5 * time.Second)
	killed := false
	for {
		if !m.alive(pid) && m.adbTinydroidSerial() == "" {
			return nil
		}
		if !killed && m.alive(pid) && time.Now().After(killAt) {
			_ = m.kill(pid)
			killed = true
		}
		select {
		case <-ctx.Done():
			if m.alive(pid) {
				_ = m.kill(pid)
			}
			return errors.New("Tinydroid did not shut down")
		case <-time.After(m.poll):
		}
	}
}

// findTinydroid looks for the Tinydroid binary in KAJI_TINYDROID_PATH, PATH, and standard user/system directories.
func findTinydroid() string {
	if p := strings.TrimSpace(os.Getenv("KAJI_TINYDROID_PATH")); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
		return ""
	}
	if p, err := exec.LookPath("tinydroid"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, ".local", "bin", "tinydroid"),
		filepath.Join(home, ".kaji", "tinydroid", "tinydroid"),
		"/opt/tinydroid/tinydroid",
		"/usr/local/bin/tinydroid",
	}
	for _, p := range candidates {
		if p == "" || !filepath.IsAbs(p) {
			continue
		}
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

// findTinydroidSys finds Tinydroid's image directory (the parent containing system/) for --sys.
func findTinydroidSys(bin string) string {
	if p := strings.TrimSpace(os.Getenv("KAJI_TINYDROID_SYS")); p != "" {
		if dir := normalizeTinydroidSysDir(p); dir != "" {
			return dir
		}
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
		return ""
	}
	var dirs []string
	if bin != "" {
		dir := filepath.Dir(bin)
		dirs = append(dirs,
			filepath.Join(dir, "image"),
			filepath.Join(dir, "..", "image"),
			filepath.Join(dir, "..", "..", "image"),
		)
		if resolved, err := filepath.EvalSymlinks(bin); err == nil && resolved != bin {
			rdir := filepath.Dir(resolved)
			dirs = append(dirs,
				filepath.Join(rdir, "image"),
				filepath.Join(rdir, "..", "image"),
				filepath.Join(rdir, "..", "..", "image"),
			)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".kaji", "tinydroid", "image"))
	}
	for _, d := range dirs {
		if dir := normalizeTinydroidSysDir(d); dir != "" {
			return dir
		}
	}
	return ""
}

// normalizeTinydroidSysDir returns the Tinydroid image directory (containing system/) that --sys expects.
// If dir points directly at image/system, it normalizes to its parent image directory.
func normalizeTinydroidSysDir(dir string) string {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	if sysInfo, err := os.Stat(filepath.Join(dir, "system")); err == nil && sysInfo.IsDir() {
		return dir
	}
	if filepath.Base(filepath.Clean(dir)) == "system" {
		if _, err := os.Stat(filepath.Join(dir, "etc")); err == nil {
			return filepath.Dir(filepath.Clean(dir))
		}
		if _, err := os.Stat(filepath.Join(dir, "build.prop")); err == nil {
			return filepath.Dir(filepath.Clean(dir))
		}
	}
	return ""
}

// tinydroidDataDir is where the device keeps what its apps store: below the data of the daemon that starts it.
func tinydroidDataDir(home string) string {
	if p := strings.TrimSpace(os.Getenv("KAJI_TINYDROID_DATA")); p != "" {
		return p
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, "tinydroid", "data")
}

// checkDevFullDevtmpfs verifies the host satisfies Tinydroid's one-device-per-computer /dev/full devtmpfs requirement.
func checkDevFullDevtmpfs() error {
	info, err := os.Stat("/dev/full")
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return errors.New("Tinydroid requires a real Linux host with /dev/full on devtmpfs (one device per computer; containers without host devtmpfs are not supported).")
	}
	mountinfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return errors.New("Tinydroid requires /proc/self/mountinfo on a real Linux host with /dev/full on devtmpfs.")
	}
	if !hasDevFullOnDevtmpfs(string(mountinfo)) {
		return errors.New("Tinydroid requires a real Linux host with /dev/full on devtmpfs (one device per computer; containers without host devtmpfs are not supported).")
	}
	return nil
}

// hasDevFullOnDevtmpfs checks /proc/self/mountinfo using the same mount-prefix rule as Tinydroid's host/src/unix/one.rs.
func hasDevFullOnDevtmpfs(mountinfo string) bool {
	const target = "/dev/full"
	bestLen := -1
	bestOK := false
	for line := range strings.SplitSeq(mountinfo, "\n") {
		before, after, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		pre := strings.Fields(before)
		post := strings.Fields(after)
		if len(pre) < 5 || len(post) < 1 {
			continue
		}
		root := unescapeMountField(pre[3])
		mp := unescapeMountField(pre[4])
		fsType := post[0]

		var rest string
		switch {
		case target == mp:
			rest = ""
		case mp == "/":
			rest = target
		case strings.HasPrefix(target, mp+"/"):
			rest = target[len(mp):]
		default:
			continue
		}
		if len(mp) >= bestLen {
			bestLen = len(mp)
			bestOK = fsType == "devtmpfs" && path.Clean(path.Join(root, rest)) == "/full"
		}
	}
	return bestOK
}

func unescapeMountField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func pickTinydroidServePort() (int, error) {
	if raw := strings.TrimSpace(os.Getenv("KAJI_TINYDROID_SERVE_PORT")); raw != "" {
		port, err := strconv.Atoi(raw)
		if err != nil || port < 1 || port > 65535 {
			return 0, fmt.Errorf("invalid KAJI_TINYDROID_SERVE_PORT %q", raw)
		}
		return port, nil
	}
	if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", tinydroidServePort)); err == nil {
		_ = ln.Close()
		return tinydroidServePort, nil
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func tcpAddrListening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// findTinydroidProcess looks for a running Tinydroid and returns its PID and --serve port if present.
func findTinydroidProcess() (int, int) { return findTinydroidIn("/proc") }

// findTinydroidIn finds Tinydroid among the processes below proc. It runs some of itself as further processes, which carry its name and may carry its arguments too: the one that none of the others started is the device, and only its end is the end of the device.
func findTinydroidIn(proc string) (pid, servePort int) {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return 0, 0
	}
	ports, parents := map[int]int{}, map[int]int{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(proc, entry.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		exe, _ := os.Readlink(filepath.Join(dir, "exe"))
		if ok, port := parseTinydroidProcess(exe, raw); ok {
			ports[pid], parents[pid] = port, parentOf(dir)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(ports)) {
		if _, helper := ports[parents[p]]; helper {
			continue
		}
		// A helper whose parent is gone has no address of the web interface.
		if pid == 0 || servePort == 0 && ports[p] > 0 {
			pid, servePort = p, ports[p]
		}
	}
	return pid, servePort
}

// parentOf reads the parent of a process from its folder in /proc, 0 when it is gone.
func parentOf(dir string) int {
	stat, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return 0
	}
	// "4242 (the name) S 1 ...", where the name may hold anything.
	fields := bytes.Fields(stat[bytes.LastIndexByte(stat, ')')+1:])
	if len(fields) < 2 {
		return 0
	}
	parent, _ := strconv.Atoi(string(fields[1]))
	return parent
}

func parseTinydroidCmdline(raw []byte) (isTinydroid bool, servePort int) {
	return parseTinydroidProcess("", raw)
}

func parseTinydroidProcess(exe string, raw []byte) (isTinydroid bool, servePort int) {
	parts := bytes.Split(bytes.TrimRight(raw, "\x00"), []byte{0})
	if len(parts) == 0 || len(parts[0]) == 0 {
		return false, 0
	}
	argv0Base := filepath.Base(string(parts[0]))
	exeBase := filepath.Base(strings.TrimSuffix(exe, " (deleted)"))
	if argv0Base != "tinydroid" && exeBase != "tinydroid" {
		return false, 0
	}
	for i := 1; i < len(parts); i++ {
		arg := string(parts[i])
		if arg == "--program" {
			return false, 0
		}
		if arg == "--serve" && i+1 < len(parts) {
			if p, err := strconv.Atoi(string(parts[i+1])); err == nil && p > 0 && p <= 65535 {
				servePort = p
			}
		} else if v, ok := strings.CutPrefix(arg, "--serve="); ok {
			if p, err := strconv.Atoi(v); err == nil && p > 0 && p <= 65535 {
				servePort = p
			}
		}
	}
	return true, servePort
}

func (l logs) launchTinydroid(bin string, args []string) (int, <-chan error, func(), error) {
	logFile, err := l.open("tinydroid")
	if err != nil {
		return 0, nil, nil, err
	}
	cmd := exec.Command(bin, args...)
	cmd.Env = childenv.Environ()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	detach(cmd)
	err = cmd.Start()
	logFile.Close()
	if err != nil {
		return 0, nil, nil, err
	}
	pid := cmd.Process.Pid
	ended, over := make(chan error, 1), make(chan struct{})
	go l.trimUntil(over)
	go func() {
		err := cmd.Wait()
		close(over)
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) && exitErr.ExitCode() == tinydroidTakenExit {
				err = errors.New("another Tinydroid instance is already running on this computer (Tinydroid allows one device per computer)")
			} else if msg := lastLogLine(logFile.Name()); msg != "" {
				err = fmt.Errorf("tinydroid: %s", msg)
			}
		}
		ended <- err
	}()
	return pid, ended, func() { _ = killProcess(pid) }, nil
}

func lastLogLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}
