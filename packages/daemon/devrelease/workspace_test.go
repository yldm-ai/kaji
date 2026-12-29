package devrelease

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDesktopPackageKnowsBothPlacesOfTheApp(t *testing.T) {
	for _, dir := range []string{"ade", "kaji"} {
		src := t.TempDir()
		if err := os.MkdirAll(filepath.Join(src, "apps", dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := desktopPackage(src); err == nil {
			t.Fatalf("apps/%s without a program counts as the app", dir)
		}
		if err := os.WriteFile(filepath.Join(src, "apps", dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := desktopPackage(src); err != nil || got != "./apps/"+dir {
			t.Fatalf("app in apps/%s: %q, %v", dir, got, err)
		}
	}
}
