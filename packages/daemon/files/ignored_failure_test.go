//go:build !js && !windows

package files

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Git can fail to answer once, as under load or while its configuration is broken. The files it ignores must not stay in the search for that.
func TestSearchForgetsAWalkWithoutGitsAnswer(t *testing.T) {
	root := commitFiles(t, "main.go", ".gitignore")
	for name, text := range map[string]string{"build.log": "noise", ".gitignore": "*.log\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	bin := t.TempDir()
	broken := filepath.Join(bin, "broken")
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\n[ -e '"+broken+"' ] && exit 128\nexec '"+git+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	svc := NewService()
	if _, err := svc.Search(root, "log", 10); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	if found, err := svc.Search(root, "log", 10); err != nil || len(found) != 0 {
		t.Errorf("the search finds the ignored %+v, %v", found, err)
	}
}
