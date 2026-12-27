package gitbin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// appleGit is on every Mac. Without the Command Line Tools or Xcode it only opens Apple's dialog that offers to install them.
const appleGit = "/usr/bin/git"

func installed() bool {
	path, err := exec.LookPath("git")
	if err != nil {
		return false
	}
	return path != appleGit || developerGit(developerDir())
}

// developerDir is the folder of the tools appleGit passes its work to, "" when none was chosen. xcode-select -p only prints it and opens no dialog.
func developerDir() string {
	if dir := os.Getenv("DEVELOPER_DIR"); dir != "" {
		return dir
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/xcode-select", "-p").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func developerGit(dir string) bool {
	if dir == "" {
		return false
	}
	// DEVELOPER_DIR may name Xcode itself.
	for _, bin := range []string{"usr/bin/git", "Contents/Developer/usr/bin/git"} {
		if fi, err := os.Stat(filepath.Join(dir, bin)); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}
