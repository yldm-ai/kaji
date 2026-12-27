//go:build !js

// Package buildslots bounds how many tools of the Go toolchain the sessions of a host run at once, all together. Every go command starts as many as there are cores, so a few sessions that build at the same time overload the machine, however few sessions its caps allow.
//
// Each slot is a file that a running tool holds a lock on. A script between the go command and its tools (go build -toolexec) takes the lock, so a slot is free again as soon as its tool ends, however it ends. The build cache does not depend on the script.
package buildslots

import (
	_ "embed"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

//go:embed run.sh
var script []byte

// Slots are the build slots of a host, with their files in one folder.
type Slots struct {
	dir string

	mu sync.Mutex
	// n is how many tools may run now, and most the highest n so far.
	n, most int
	// shared says that the script can be used. Without it only each go command by itself is bounded.
	shared bool
}

// New returns the slots with their files in dir. Set makes them.
func New(dir string) *Slots { return &Slots{dir: dir} }

// Set changes how many tools may run at once and returns how many it was, 0 before the first call. Tools that run already go on.
func (s *Slots) Set(n int) (was int, err error) {
	n = max(n, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	was = s.n
	if n == was {
		return was, nil
	}
	if was == 0 {
		// flock comes with Linux only, and -toolexec splits its value at spaces and quotes.
		_, err := exec.LookPath("flock")
		s.shared = runtime.GOOS == "linux" && err == nil && !strings.ContainsAny(s.dir, " \t\n'\"")
	}
	s.n, s.most = n, max(s.most, n)
	if !s.shared {
		return was, nil
	}
	if err := s.write(n); err != nil {
		s.shared = false
		return was, err
	}
	return was, nil
}

func (s *Slots) write(n int) error {
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	for i := 1; i <= n; i++ {
		// Never replaced, as a tool may hold its lock.
		f, err := os.OpenFile(filepath.Join(s.dir, strconv.Itoa(i)), os.O_CREATE|os.O_RDONLY, 0o644)
		if err != nil {
			return err
		}
		f.Close()
	}
	if old, err := os.ReadFile(s.script()); err != nil || string(old) != string(script) {
		if err := replace(s.script(), script, 0o755); err != nil {
			return err
		}
	}
	return replace(filepath.Join(s.dir, "jobs"), []byte(strconv.Itoa(n)+"\n"), 0o644)
}

func (s *Slots) script() string { return filepath.Join(s.dir, "run.sh") }

// replace writes a file that others read at the same time.
func replace(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Env returns env with the bounds in GOFLAGS, on top of the flags that are set there or for the user. env is not changed. Flags the user chose stay.
func (s *Slots) Env(env map[string]string) map[string]string {
	s.mu.Lock()
	most, shared := s.most, s.shared
	s.mu.Unlock()
	if most == 0 {
		return env
	}
	flags, ok := env["GOFLAGS"]
	if !ok {
		flags = userFlags()
	}
	has := func(name string) bool {
		for _, f := range strings.Fields(flags) {
			f = strings.TrimLeft(f, "'\"-")
			if f == name || strings.HasPrefix(f, name+"=") {
				return true
			}
		}
		return false
	}
	add := ""
	if !has("p") {
		add += " -p=" + strconv.Itoa(most)
	}
	if shared && !has("toolexec") {
		add += " -toolexec=" + s.script()
	}
	out := make(map[string]string, len(env)+1)
	for k, v := range env {
		out[k] = v
	}
	out["GOFLAGS"] = strings.TrimSpace(flags + add)
	return out
}

// userFlags is the GOFLAGS that a go command of this user has, from the environment or from `go env -w`, which a variable in the environment hides.
func userFlags() string {
	if v := os.Getenv("GOFLAGS"); v != "" {
		return v
	}
	path := os.Getenv("GOENV")
	if path == "off" {
		return ""
	}
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		path = filepath.Join(dir, "go", "env")
	}
	data, _ := os.ReadFile(path)
	for line := range strings.Lines(string(data)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "GOFLAGS="); ok {
			return v
		}
	}
	return ""
}
