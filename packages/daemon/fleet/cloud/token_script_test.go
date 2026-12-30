//go:build !js && !windows

package cloud

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestSignInStartsPiAndOpenCodeWhereTheyAreInstalled runs the script of a node with stand-ins for its programs. Nodes from older images have neither, and their token has to go on working.
func TestSignInStartsPiAndOpenCodeWhereTheyAreInstalled(t *testing.T) {
	script, err := tokenScript(Token{Key: "key", Gateway: "https://gateway.test"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, everyapi, extra string
		fails                 bool
	}{
		{"without pi", `[ "$2" != pi ]`, "", false},
		{"with pi", "exit 0", "pi", false},
		{"with a pi that does not start", `[ "$2" != pi ] || { echo refused; exit 1; }`, "pi", true},
		{"with opencode", "exit 0", "opencode", false},
		{"with an opencode that does not start", `[ "$2" != opencode ] || { echo refused; exit 1; }`, "opencode", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin, home := t.TempDir(), t.TempDir()
			programs := map[string]string{"everyapi": `echo "$2" >>"$HOME/started"` + "\n" + c.everyapi, "timeout": "shift\nexec \"$@\""}
			if c.extra != "" {
				programs[c.extra] = "exit 0"
			}
			for name, body := range programs {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			// Only what the script needs, so that programs of the computer that runs the test are not found.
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
			if (err != nil) != c.fails || strings.Contains(string(out), c.extra+": refused") != c.fails {
				t.Fatalf("script: %v, %s", err, out)
			}
			started, _ := os.ReadFile(filepath.Join(home, "started"))
			want := "claude\ncodex\nantigravity\n"
			if c.extra != "" {
				want += c.extra + "\n"
			}
			if string(started) != want {
				t.Fatalf("started %q, want %q", started, want)
			}
		})
	}
}
