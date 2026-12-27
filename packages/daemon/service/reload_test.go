//go:build !js && !windows

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeLaunchctl puts a launchctl on PATH that logs its calls. A job that is loaded stays so for two more attempts to load it after bootout, as with a daemon that takes a moment to end.
func fakeLaunchctl(t *testing.T, loaded bool) (calls func() string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
cd "$(dirname "$0")" || exit 1
echo "$1" >> calls
case $1 in
print) [ -e loaded ] ;;
bootout) echo 1 >> ending ;;
bootstrap)
  if [ -e broken ]; then echo "Bootstrap failed: 5: Input/output error"; exit 5; fi
  [ -e loaded ] || exit 0
  if [ "$(wc -l < ending)" -lt 3 ]; then echo 1 >> ending; echo "Bootstrap failed: 5: Input/output error"; exit 5; fi ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "launchctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "broken"
	if loaded {
		name = "loaded"
	}
	if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		data, err := os.ReadFile(filepath.Join(dir, "calls"))
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(strings.Fields(string(data)), " ")
	}
}

func TestReloadAgentWaitsUntilTheOldOneIsGone(t *testing.T) {
	calls := fakeLaunchctl(t, true)
	if err := reloadAgent("gui/501", Label, "daemon.plist"); err != nil {
		t.Fatal(err)
	}
	if got, want := calls(), "print bootout bootstrap bootstrap bootstrap"; got != want {
		t.Fatalf("calls %q, want %q", got, want)
	}
}

// Nothing has to end first, so an error is final.
func TestReloadAgentReportsWhatLaunchdRefuses(t *testing.T) {
	calls := fakeLaunchctl(t, false)
	if err := reloadAgent("gui/501", Label, "daemon.plist"); err == nil || !strings.Contains(err.Error(), "Input/output error") {
		t.Fatalf("a definition that launchd refuses: %v", err)
	}
	if got, want := calls(), "print bootstrap"; got != want {
		t.Fatalf("calls %q, want %q", got, want)
	}
}
