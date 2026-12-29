//go:build darwin && !ios

package studioapp

import (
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
	if out, err := exec.Command("/usr/bin/hdiutil", "create", "-srcfolder", filepath.Join(dir, "in"), "-format", "UDZO", image).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := check(t.Context(), image); err == nil || !strings.Contains(err.Error(), "codesign") {
		t.Fatalf("an unsigned app answers %v", err)
	}
	if mark, err := exec.Command("/usr/bin/xattr", "-p", "com.apple.quarantine", image).Output(); err != nil || !strings.HasPrefix(string(mark), "0081;") {
		t.Errorf("the image is marked %q, %v", mark, err)
	}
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
