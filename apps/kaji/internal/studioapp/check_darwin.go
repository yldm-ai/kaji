//go:build darwin && !ios

package studioapp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// team is who signs Kaji Studio for Apple. The signature of the list of releases says which file was published, and this one who made the app in it.
const team = "LXCL4Z68GU"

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
	if err := run(ctx, "/usr/bin/hdiutil", "attach", "-nobrowse", "-readonly", "-noautoopen", "-mountpoint", mount, path); err != nil {
		return err
	}
	// A canceled download must not leave the image mounted.
	defer func() { _ = run(context.WithoutCancel(ctx), "/usr/bin/hdiutil", "detach", "-force", mount) }()
	apps, err := filepath.Glob(filepath.Join(mount, "*.app"))
	if err != nil {
		return err
	}
	if len(apps) != 1 {
		return fmt.Errorf("the disk image holds %d apps", len(apps))
	}
	return run(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", "-R="+requirement, apps[0])
}

func run(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", filepath.Base(name), err, strings.TrimSpace(string(out)))
	}
	return nil
}
