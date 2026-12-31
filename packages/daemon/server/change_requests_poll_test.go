//go:build !js

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestAPullRequestIsFoundAgainAfterAFailedWrite has the store fail while the poller saves a change of a pull request. The forge has nothing new to say after that, so the change has to be found again.
func TestAPullRequestIsFoundAgainAfterAFailedWrite(t *testing.T) {
	b := newMergeBench(t)
	ws, _ := b.open("feat/one")
	alterStore(t, b.d, `CREATE TRIGGER full BEFORE UPDATE ON workspaces WHEN NEW.id = '`+ws.ID+`' BEGIN SELECT RAISE(ABORT, 'disk is full'); END`)
	file := filepath.Join(b.pulls, "feat_one")
	pull, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Replace(string(pull), `"title":"t"`, `"title":"renamed"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, "a poll that cannot save the change", func() bool {
		if err := b.d.cr.pollWorkspace(t.Context(), ws.ID); err != nil {
			return strings.Contains(err.Error(), "disk is full")
		}
		b.d.cr.mu.Lock()
		defer b.d.cr.mu.Unlock()
		return strings.Contains(b.d.cr.lastPR[ws.ID], "renamed")
	})
	// A poll of the daemon that is still on its way must not save the change in place of the next one.
	time.Sleep(time.Second)
	alterStore(t, b.d, `DROP TRIGGER full`)
	waitFor(t, 10*time.Second, "the change to be saved", func() bool {
		pr := cleanupStoredPR(b.now(ws.ID))
		return pr != nil && pr.Title == "renamed"
	})
}
