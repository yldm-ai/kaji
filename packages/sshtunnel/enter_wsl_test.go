//go:build unix && !ios && !android

package sshtunnel

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// fakeWSL stands for wsl.exe. Its distributions are the folders in $WSL_DISTROS, each the home of its user, in the order of the file "list"; those in the file "running" run. As over SSH, it starts in a folder of Windows.
const fakeWSL = `echo "$*" >>"$WSL_DISTROS/calls"
utf16() { while IFS= read -r l; do printf '%s\r\n' "$l" | sed 's/./&\x00/g'; done; }
case "$*" in
"--list --quiet") utf16 <"$WSL_DISTROS/list"; exit ;;
"--list --quiet --running") utf16 <"$WSL_DISTROS/running"; exit ;;
esac
[ "$1 $3" = "--distribution --exec" ] || exit 9
export HOME="$WSL_DISTROS/$2" PATH="$LINUX_PATH"
unset KAJI_HOME
cd / || exit 9
shift 3
exec "$@"
`

// setupWindows makes the host of the fake ssh a Windows computer whose shell is Git Bash.
func setupWindows(t *testing.T, distros, running string) (dir string) {
	t.Helper()
	setupProbe(t)
	dir = t.TempDir()
	t.Setenv("LINUX_PATH", os.Getenv("PATH"))
	t.Setenv("WSL_DISTROS", dir)
	for name, list := range map[string]string{"list": distros, "running": running} {
		text := ""
		for _, d := range strings.Fields(list) {
			text += d + "\n"
			if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	programs := filepath.Join(t.TempDir(), "Program Files")
	t.Setenv("PROGRAMFILES", programs)
	writeProgram(t, filepath.Join(programs, "WSL"), "wsl.exe", fakeWSL)
	windows := filepath.Dir(writeProgram(t, t.TempDir(), "uname", "[ \"$1\" = -s ] && echo MINGW64_NT-10.0-26200 || echo MINGW64_NT-10.0-26200 x86_64\n"))
	// The sh of Git for Windows is bash, which leaves on stdin what it has not run yet.
	if err := os.WriteFile(filepath.Join(windows, "sh"), []byte("#!/bin/bash\nexec bash \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", windows+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

func TestAWindowsHostIsProbedInWSL(t *testing.T) {
	for _, tc := range []struct{ name, distros, running, daemon string }{
		{"the only distribution", "Ubuntu", "Ubuntu", "Ubuntu"},
		{"the default one is Docker's", "docker-desktop Ubuntu", "docker-desktop Ubuntu", "Ubuntu"},
		{"another than the default one", "Debian Ubuntu-24.04", "Ubuntu-24.04 Debian", "Ubuntu-24.04"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupWindows(t, tc.distros, tc.running)
			home := running(t, filepath.Join(dir, tc.daemon, ".kaji"))
			writeProgram(t, filepath.Join(home, "bin"), "kaji", homeKaji("5"))
			got, err := ProbeDaemon(t.Context(), Target{Host: "box"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Platform != (Platform{runtime.GOOS, runtime.GOARCH}) || !got.DaemonRunning || got.DaemonVersion != "5" || got.Home != home {
				t.Fatalf("got %+v", got)
			}
		})
	}
	t.Run("a stopped distribution is not started to look", func(t *testing.T) {
		dir := setupWindows(t, "Ubuntu Debian", "Ubuntu")
		if _, err := ProbeDaemon(t.Context(), Target{Host: "box"}); err != nil {
			t.Fatal(err)
		}
		if calls, _ := os.ReadFile(filepath.Join(dir, "calls")); strings.Contains(string(calls), "Debian") {
			t.Fatalf("calls %s", calls)
		}
	})
	t.Run("no distribution", func(t *testing.T) {
		setupWindows(t, "", "")
		var be *BootstrapError
		if _, err := ProbeDaemon(t.Context(), Target{Host: "box"}); !errors.As(err, &be) || be.Code != ErrUnsupportedPlatform || !strings.Contains(be.Detail, "WSL") {
			t.Fatalf("error %v", err)
		}
	})
}

func TestABuildIsDeliveredIntoWSL(t *testing.T) {
	dir := setupWindows(t, "Ubuntu", "Ubuntu")
	// Bytes after the script show that the binary arrives whole.
	content := "#!/bin/sh\npwd\nfor a in \"$@\"; do echo \"[$a]\"; done\nexit 0\n" + strings.Repeat("\x00\xff\r\n binary", 100_000)
	path := filepath.Join(t.TempDir(), "kaji")
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := LocalCLI(path, "6")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "Ubuntu")
	// The Kaji home is empty here, which is an argument that wsl.exe might drop.
	out, err := RunDelivered(t.Context(), Target{Host: "box"}, *bin, "", "6-abc", nil, "rollout", "", "/a b'c", "$HOME")
	if want := home + "\n[--home]\n[" + home + "/.kaji]\n[rollout]\n[]\n[/a b'c]\n[$HOME]\n"; err != nil || out != want {
		t.Fatalf("got %q, %v, want %q", out, err, want)
	}
	if got, err := os.ReadFile(filepath.Join(home, ".kaji", "daemon-builds", "versions", "6-abc", "kaji-cli")); err != nil || string(got) != content {
		t.Fatalf("installed %d of %d bytes, %v", len(got), len(content), err)
	}
	// The status of the script comes back.
	var failed *ScriptError
	if _, err := Run(t.Context(), Target{Host: "box"}, "exit 7"); !errors.As(err, &failed) || failed.ExitCode != 7 {
		t.Fatalf("error %v", err)
	}
}
