//go:build !js && !ios && !android

package gc

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// openTimeout ends an lsof that hangs, as it can on a network disk that went away.
const openTimeout = 20 * time.Second

// openIn returns the names in dir where a program of this user has a file open, itself or anywhere below it. It is a precaution beside the age: where that cannot be found out, as without lsof, it knows of none.
func openIn(ctx context.Context, dir string) map[string]bool {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil
	}
	names := map[string]bool{}
	add := func(path string) {
		if rest, ok := strings.CutPrefix(path, strings.TrimSuffix(real, "/")+"/"); ok {
			name, _, _ := strings.Cut(rest, "/")
			names[name] = true
		}
	}
	if runtime.GOOS == "linux" {
		// Those of other users cannot be read, and Glob passes over them.
		fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
		for _, fd := range fds {
			if path, err := os.Readlink(fd); err == nil {
				add(path)
			}
		}
		return names
	}
	bin, err := exec.LookPath("lsof")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	// It ends with 1 when it could not look at everything, and says what it saw.
	out, _ := exec.CommandContext(ctx, bin, "-w", "-n", "-P", "-u", strconv.Itoa(os.Getuid()), "-F", "n").Output()
	for lines := bufio.NewScanner(bytes.NewReader(out)); lines.Scan(); {
		if path, ok := strings.CutPrefix(lines.Text(), "n"); ok {
			add(path)
		}
	}
	return names
}
