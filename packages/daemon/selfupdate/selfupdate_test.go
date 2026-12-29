//go:build (darwin || linux) && !ios && !android

package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestARestartOfTheComputerIsNoCrash(t *testing.T) {
	if bootID() == "" || bootID() != bootID() {
		t.Fatalf("the boot is %q, then %q", bootID(), bootID())
	}
	onTrial := func(boot string, until time.Duration) (string, Record) {
		home := t.TempDir()
		rec := Record{
			Rollout: &protocol.DaemonRollout{To: "0.2.0.0", State: protocol.RolloutDone},
			Trial:   &Trial{Binary: "/new", Previous: "/old", Until: time.Now().Add(until), Boot: boot},
		}
		if err := rec.save(home); err != nil {
			t.Fatal(err)
		}
		return home, LoadRecord(home)
	}

	home, rec := onTrial("the boot before", time.Minute)
	if previous, err := rec.Crashed(home); err != nil || previous != "" {
		t.Fatalf("after a restart of the computer: %q, %v", previous, err)
	}
	rec = LoadRecord(home)
	if rec.Trial == nil || rec.Trial.Boot != bootID() || rec.Rollout.State != protocol.RolloutDone {
		t.Fatalf("the build is not on trial any more: %+v %+v", rec.Trial, rec.Rollout)
	}
	if previous, err := rec.Crashed(home); err != nil || previous != "/old" || LoadRecord(home).Rollout.State != protocol.RolloutFailed {
		t.Fatalf("a crash after the restart: %q, %v", previous, err)
	}

	// A record of a version that did not note the boot, and a crash without a restart.
	for _, boot := range []string{"", bootID()} {
		home, rec := onTrial(boot, time.Minute)
		if previous, err := rec.Crashed(home); err != nil || previous != "/old" {
			t.Errorf("a crash in the boot %q: %q, %v", boot, previous, err)
		}
	}
	home, rec = onTrial("the boot before", -time.Minute)
	if previous, err := rec.Crashed(home); err != nil || previous != "" || LoadRecord(home).Trial != nil {
		t.Errorf("a restart after the trial: %q, %v", previous, err)
	}
}

func TestARehearsalThatIsCutOffIsMadeAgain(t *testing.T) {
	build := func(script string) string {
		path := filepath.Join(t.TempDir(), "kaji-cli")
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var busy *BusyError
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := rehearse(ctx, t.TempDir(), build("exec sleep 60")); !errors.As(err, &busy) {
		t.Fatalf("a check that was cut off: %v", err)
	}
	if _, err := rehearse(t.Context(), t.TempDir(), build("echo no such table >&2; exit 1")); err == nil || errors.As(err, &busy) || !strings.Contains(err.Error(), "no such table") {
		t.Fatalf("a build that cannot work: %v", err)
	}
	if version, err := rehearse(t.Context(), t.TempDir(), build("echo 0.2.0.0")); err != nil || version != "0.2.0.0" {
		t.Fatalf("a build that can: %q, %v", version, err)
	}
}
