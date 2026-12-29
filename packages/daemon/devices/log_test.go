//go:build !js

package devices

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The output of a device that runs for weeks must not fill the disk.
func TestOutputOfADeviceStaysSmall(t *testing.T) {
	l := logsIn(t.TempDir())
	f, err := l.open("tinydroid")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	size := func() int64 {
		info, err := os.Stat(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return info.Size()
	}
	if _, err := f.WriteString("ready\n"); err != nil {
		t.Fatal(err)
	}
	if l.trim(); size() != 6 {
		t.Fatalf("a short output has %d bytes after a trim", size())
	}
	if _, err := f.Write(bytes.Repeat([]byte("frame\n"), maxLog/6+1)); err != nil {
		t.Fatal(err)
	}
	if l.trim(); size() != 0 {
		t.Fatalf("a long output has %d bytes after a trim", size())
	}
	// The device goes on at the beginning and not behind a hole.
	if _, err := f.WriteString("more\n"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(f.Name()); err != nil || string(b) != "more\n" {
		t.Fatalf("output = %q, %v", b, err)
	}
}

func TestTinydroidKeepsItsDataWithTheDaemon(t *testing.T) {
	t.Setenv("KAJI_TINYDROID_DATA", "")
	home := t.TempDir()
	if got, want := newTinydroid(newADB(), home).dataDir(), filepath.Join(home, "tinydroid", "data"); got != want {
		t.Fatalf("data folder = %q, want %q", got, want)
	}
	t.Setenv("KAJI_TINYDROID_DATA", "/srv/tinydroid")
	if got := newTinydroid(newADB(), home).dataDir(); got != "/srv/tinydroid" {
		t.Fatalf("data folder = %q, want the chosen one", got)
	}
}

// Tinydroid starts further processes of itself. Stopping one of them leaves the device running.
func TestTinydroidAmongItsHelpers(t *testing.T) {
	const device = "/opt/tinydroid/tinydroid\x00--serve\x008088\x00--net\x00"
	type process struct{ cmdline, stat string }
	for name, c := range map[string]struct {
		processes map[string]process
		pid, port int
	}{
		// Folders are listed by name, so 10001 comes before 9998.
		"helpers with its arguments": {map[string]process{
			"9998":  {device, "9998 (tinydroid) S 1 9998"},
			"10001": {device, "10001 (tinydroid) S 9998 9998"},
			"10002": {device, "10002 (a) b) S 10001 9998"},
		}, 9998, 8088},
		"helpers without them": {map[string]process{
			"9998":  {device, "9998 (tinydroid) S 1 9998"},
			"10001": {"tinydroid\x00zygote\x00", "10001 (tinydroid) S 9998 9998"},
		}, 9998, 8088},
		"a helper left behind": {map[string]process{
			"500":  {"tinydroid\x00zygote\x00", "500 (tinydroid) S 1 500"},
			"9998": {device, "9998 (tinydroid) S 1 9998"},
		}, 9998, 8088},
		"without the web interface": {map[string]process{
			"9998": {"tinydroid\x00--net\x00", "9998 (tinydroid) S 1 9998"},
		}, 9998, 0},
		"nothing": {map[string]process{"1": {"/sbin/init\x00", "1 (init) S 0 1"}}, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			proc := t.TempDir()
			for pid, p := range c.processes {
				dir := filepath.Join(proc, pid)
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				for file, content := range map[string]string{"cmdline": p.cmdline, "stat": p.stat} {
					if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if pid, port := findTinydroidIn(proc); pid != c.pid || port != c.port {
				t.Fatalf("found %d with port %d, want %d with %d", pid, port, c.pid, c.port)
			}
		})
	}
}
