//go:build !js && !windows

package cloud

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSignInStartsPiWhereItIsInstalled runs the script of a node with stand-ins for its programs. Nodes from older images have no Pi, and their token has to go on working.
func TestSignInStartsPiWhereItIsInstalled(t *testing.T) {
	script, err := tokenScript(Token{Key: "key", Gateway: "https://gateway.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, everyapi string
		pi, fails      bool
	}{
		{"without pi", `[ "$2" != pi ]`, false, false},
		{"with pi", "exit 0", true, false},
		{"with a pi that does not start", `[ "$2" != pi ] || { echo refused; exit 1; }`, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin, home := t.TempDir(), t.TempDir()
			programs := map[string]string{"everyapi": `echo "$2" >>"$HOME/started"` + "\n" + c.everyapi, "timeout": "shift\nexec \"$@\""}
			if c.pi {
				programs["pi"] = "exit 0"
			}
			for name, body := range programs {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			// Only what the script needs, so that a Pi of the computer that runs the test is not found.
			for _, name := range []string{"sh", "mkdir", "base64"} {
				path, err := exec.LookPath(name)
				if err != nil {
					t.Skip(err)
				}
				if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(bin, "sh"), "-c", script)
			cmd.Env = []string{"HOME=" + home, "PATH=" + bin}
			out, err := cmd.CombinedOutput()
			if (err != nil) != c.fails || strings.Contains(string(out), "pi: refused") != c.fails {
				t.Fatalf("script: %v, %s", err, out)
			}
			started, _ := os.ReadFile(filepath.Join(home, "started"))
			want := "claude\ncodex\nantigravity\n"
			if c.pi {
				want += "pi\n"
			}
			if string(started) != want {
				t.Fatalf("started %q, want %q", started, want)
			}
		})
	}
}
