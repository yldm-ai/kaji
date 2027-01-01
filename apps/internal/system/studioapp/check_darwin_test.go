//go:build darwin && !ios

package studioapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An image that anybody else made is refused, stays marked as downloaded and is not left mounted.
func TestCheckRefusesOtherApps(t *testing.T) {
	dir := t.TempDir()
	app := filepath.Join(dir, "in", "Kaji Studio.app", "Contents")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	info := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + appID + `</string></dict></plist>`
	if err := os.WriteFile(filepath.Join(app, "Info.plist"), []byte(info), 0o644); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "studio.dmg")
	makeImage(t, filepath.Join(dir, "in"), image)
	if err := check(t.Context(), image); err == nil || !strings.Contains(err.Error(), "codesign") {
		t.Fatalf("an unsigned app answers %v", err)
	}
	if mark, err := exec.Command("/usr/bin/xattr", "-p", "com.apple.quarantine", image).Output(); err != nil || !strings.HasPrefix(string(mark), "0081;") {
		t.Errorf("the image is marked %q, %v", mark, err)
	}
	awaitEjected(t, image)
}

// macOS sometimes loses the approval of a mount, and hdiutil waits for good with the image attached.
func TestCheckTriesAnImageThatNeverMountsAgain(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "in", "Kaji Studio.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "studio.dmg")
	makeImage(t, filepath.Join(dir, "in"), image)
	// The first attach leaves the image without a mount point and a process that holds the output open.
	fake := filepath.Join(dir, "hdiutil")
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = attach ] && [ ! -e %[1]q ]; then
	touch %[1]q
	/usr/bin/hdiutil attach -nomount %[2]q
	sleep 120 &
	wait
fi
exec /usr/bin/hdiutil "$@"
`, filepath.Join(dir, "tried"), image)
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	oldTool, oldTimeout := hdiutil, attachTimeout
	t.Cleanup(func() { hdiutil, attachTimeout = oldTool, oldTimeout })
	hdiutil, attachTimeout = fake, 20*time.Second
	begin := time.Now()
	if err := check(t.Context(), image); err == nil || !strings.Contains(err.Error(), "codesign") {
		t.Fatalf("an unsigned app answers %v", err)
	}
	if took := time.Since(begin); took < attachTimeout || took > 90*time.Second {
		t.Errorf("the check took %v", took)
	}
	awaitEjected(t, image)
}

func TestDiskOf(t *testing.T) {
	const info = `framework       : 710.60.3
================================================
image-path      : /tmp/other.dmg
image-type      : UDIF read-only compressed (zlib)
/dev/disk3	GUID_partition_scheme	
================================================
image-path      : /var/T/001/studio : beta.dmg
image-alias     : /private/var/T/001/studio : beta.dmg
/dev/disk4	GUID_partition_scheme	
/dev/disk4s1	41504653-0000-11AA-AA11-00306543ECAC	/private/tmp/m
`
	for path, want := range map[string]string{
		"/tmp/other.dmg":                       "/dev/disk3",
		"/var/T/001/studio : beta.dmg":         "/dev/disk4",
		"/private/var/T/001/studio : beta.dmg": "/dev/disk4",
		"/tmp/none.dmg":                        "",
	} {
		if got := diskOf(info, path); got != want {
			t.Errorf("%s is on %q, want %q", path, got, want)
		}
	}
}

// makeImage writes an image of dir without a disk of its own. "hdiutil create" formats a new one, and macOS sometimes never opens that: the test, the build slot it held and a release behind it once waited for 28 minutes.
func makeImage(t *testing.T, dir, image string) {
	t.Helper()
	if out, err := exec.Command("/usr/bin/hdiutil", "makehybrid", "-hfs", "-default-volume-name", "Kaji Studio", "-o", image, dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func awaitEjected(t *testing.T, image string) {
	t.Helper()
	// The list keeps an image for a moment after it was detached.
	mounted := func() bool {
		out, _ := exec.Command("/usr/bin/hdiutil", "info").Output()
		return strings.Contains(string(out), image)
	}
	for end := time.Now().Add(30 * time.Second); mounted(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the image is still mounted")
		}
	}
}
