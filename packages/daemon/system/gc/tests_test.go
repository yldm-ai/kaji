//go:build !js && !ios && !android

package gc

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/daemontest"
)

// The tests that are killed cannot remove their temporary directories, so the names have to be ones that go.
func TestTheDirectoriesOfKilledTestsGo(t *testing.T) {
	temp, builds := t.TempDir(), t.TempDir()
	for name, dir := range map[string]string{"TMPDIR": temp, "TMP": temp, "TEMP": temp, "GOTMPDIR": builds, "TEST_TEMP_OF_ITS_OWN": ""} {
		t.Setenv(name, dir)
	}
	remove, err := daemontest.OwnTemp()
	if err != nil {
		t.Fatal(err)
	}
	made := map[string]string{temp: os.TempDir(), builds: os.Getenv("GOTMPDIR")}
	for place, dir := range made {
		if filepath.Dir(dir) != place || !tempNames.MatchString(filepath.Base(dir)) {
			t.Errorf("the tests have %s, which is left when they are killed", dir)
		}
		write(t, filepath.Join(dir, "kaji-demo-1", "main.go"), 10, time.Now())
	}
	// Another program that this binary plays.
	again, err := daemontest.OwnTemp()
	if err != nil {
		t.Fatal(err)
	}
	again()
	if os.TempDir() != made[temp] || gone(made[temp]) {
		t.Errorf("what the tests started uses %s, or removed %s", os.TempDir(), made[temp])
	}
	remove()
	for _, dir := range made {
		if !gone(dir) {
			t.Errorf("%s is still there", dir)
		}
	}
}
