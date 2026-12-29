package studio

import (
	"runtime/debug"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestLoadLean checks that two scenes that load at the same time leave Go's garbage collection as they found it.
func TestLoadLean(t *testing.T) {
	percent := func() int {
		p := debug.SetGCPercent(100)
		debug.SetGCPercent(p)
		return p
	}
	before := percent()
	first, second := loadLean(), loadLean()
	first()
	if got := percent(); got != 30 {
		t.Errorf("Go collects at %d percent while a scene still loads, want 30", got)
	}
	second()
	if got := percent(); got != before {
		t.Errorf("Go collects at %d percent after the scenes are loaded, want %d", got, before)
	}
}

// TestFailedSceneEndsLeanLoading sets up a street without its parts, which no renderer can draw.
func TestFailedSceneEndsLeanLoading(t *testing.T) {
	percent := func() int {
		p := debug.SetGCPercent(100)
		debug.SetGCPercent(p)
		return p
	}
	before := percent()
	dev := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(dev.Close)
	w := &world{}
	if err := w.setup(nil, dev.Device(), &scenemodel.Built{}); err == nil {
		t.Fatal("an empty street was set up")
	}
	if got := percent(); got != before {
		w.settled()
		t.Errorf("Go collects at %d percent after the scene failed, want %d", got, before)
	}
}
