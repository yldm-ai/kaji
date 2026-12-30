//go:build !js && !ios && !android

package localdaemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/media/kiln"
)

// The daemon finds the renderer of the Kaji Studio that ran last, and none once it is gone.
func TestLinkStage(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	home := t.TempDir()
	if err := linkStage(home, t.TempDir()); err != nil || kiln.StageBinary(home) != "" {
		t.Fatalf("an app without a renderer linked %q, %v", kiln.StageBinary(home), err)
	}
	// NSGo puts the ID of the app before the name in a bundle for macOS.
	for _, name := range []string{"kaji-stage", "ai.yldm.kaji.studio.kaji-stage"} {
		stage := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(stage, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := linkStage(home, filepath.Dir(stage)); err != nil {
				t.Fatal(err)
			}
		}
		got := kiln.StageBinary(home)
		if to, err := os.Readlink(got); err != nil || to != stage {
			t.Fatalf("the daemon finds %q, which leads to %q, %v", got, to, err)
		}
		if err := os.Remove(stage); err != nil {
			t.Fatal(err)
		}
		if got := kiln.StageBinary(home); got != "" {
			t.Fatalf("the daemon still finds %q", got)
		}
	}
}
