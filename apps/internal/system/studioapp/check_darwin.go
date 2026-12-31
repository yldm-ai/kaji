//go:build darwin && !ios

package studioapp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// team is who signs Kaji Studio for Apple. The signature of the list of releases says which file was published, and this one who made the app in it.
const team = "LXCL4Z68GU"

var (
	hdiutil = "/usr/bin/hdiutil"
	// attachTimeout is how long an image may take to mount. hdiutil checks the whole image first, which takes a busy computer some seconds. It waits for good when macOS loses the approval of the mount, and the next try succeeds.
	attachTimeout = 2 * time.Minute
)

// check marks the disk image at path as downloaded, so that Gatekeeper looks at the app when it first opens, and refuses an image whose app is not Kaji Studio of our team.
func check(ctx context.Context, path string) error {
	return checkApp(ctx, path, `anchor apple generic and certificate leaf[subject.OU] = "`+team+`" and identifier "`+appID+`"`)
}

func checkApp(ctx context.Context, path, requirement string) error {
	mark := fmt.Sprintf("0081;%x;Kaji;", time.Now().Unix())
	if err := run(ctx, "/usr/bin/xattr", "-w", "com.apple.quarantine", mark, path); err != nil {
		return err
	}
	mount, err := os.MkdirTemp("", "kaji-studio-")
	if err != nil {
		return err
	}
	defer os.Remove(mount)
	// A canceled download must not leave the image mounted.
	defer eject(context.WithoutCancel(ctx), path)
	if err := attach(ctx, path, mount); err != nil {
		return err
	}
	apps, err := filepath.Glob(filepath.Join(mount, "*.app"))
	if err != nil {
		return err
	}
	if len(apps) != 1 {
		return fmt.Errorf("the disk image holds %d apps", len(apps))
	}
	return run(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", "-R="+requirement, apps[0])
}

// attach mounts the image at path, with a second try when the first takes too long.
func attach(ctx context.Context, path, mount string) error {
	for try := 1; ; try++ {
		tctx, cancel := context.WithTimeout(ctx, attachTimeout)
		err := run(tctx, hdiutil, "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, path)
		late := errors.Is(tctx.Err(), context.DeadlineExceeded)
		cancel()
		if err == nil || !late || ctx.Err() != nil || try == 2 {
			return err
		}
		eject(ctx, path)
	}
}

// eject takes the image at path off the computer, also one that never got as far as a mount point.
func eject(ctx context.Context, path string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, hdiutil, "info").Output()
	if err != nil {
		return
	}
	if disk := diskOf(string(out), path); disk != "" {
		_ = run(ctx, hdiutil, "detach", "-force", disk)
	}
}

// diskOf returns the disk of the image at path in the list of hdiutil, which has the properties of each image before its disks, the whole one first.
func diskOf(info, path string) string {
	here := false
	for line := range strings.Lines(info) {
		line = strings.TrimSpace(line)
		if key, value, ok := strings.Cut(line, " : "); ok {
			switch strings.TrimSpace(key) {
			case "image-path":
				here = value == path
			case "image-alias":
				here = here || value == path
			}
		} else if here && strings.HasPrefix(line, "/dev/disk") {
			return strings.Fields(line)[0]
		}
	}
	return ""
}

func run(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	// The helper of hdiutil outlives it and holds its output open.
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return nil
}
