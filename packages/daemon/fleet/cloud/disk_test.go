//go:build !js && !windows

package cloud

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiskScript runs the script of a new machine with stand-ins for the tools that read and change its disk.
func TestDiskScript(t *testing.T) {
	const image, whole = "20000000000", "103000000000"
	for name, c := range map[string]struct {
		size, grown string
		grows, ok   bool
	}{
		"the first boot grew it":   {size: whole, grown: whole, ok: true},
		"it still has to grow":     {size: image, grown: whole, grows: true, ok: true},
		"it cannot be made larger": {size: image, grown: image, grows: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, content string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("size", c.size, 0o600)
			write("grown", c.grown, 0o600)
			for tool, body := range map[string]string{
				"df":       `case "$2" in *avail) echo "$(cat "$DIR/size") 90000000000" ;; *) cat "$DIR/size"; echo ;; esac`,
				"findmnt":  `case "$2" in SOURCE) echo /dev/sda1 ;; *) echo ext4 ;; esac`,
				"lsblk":    "echo sda",
				"readlink": `echo "$2"`,
				"sudo":     `echo "$@" >>"$DIR/calls"; [ "$1" != resize2fs ] || cp "$DIR/grown" "$DIR/size"`,
			} {
				write(tool, "#!/bin/sh\n"+body+"\n", 0o700)
			}
			cmd := exec.Command("sh", "-s")
			cmd.Stdin = strings.NewReader("want=100\n" + diskScript)
			cmd.Env = append(os.Environ(), "DIR="+dir, "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.Output()
			if (err == nil) != c.ok || c.ok && strings.TrimSpace(string(out)) != whole+" 90000000000" {
				t.Fatalf("output = %q, %v", out, err)
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			if grew := strings.Contains(string(calls), "growpart /dev/sda") && strings.Contains(string(calls), "resize2fs /dev/sda1"); grew != c.grows {
				t.Fatalf("calls = %q", calls)
			}
		})
	}
}
