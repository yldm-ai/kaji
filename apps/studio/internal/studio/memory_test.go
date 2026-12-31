package studio

import (
	"io/fs"
	"runtime/debug"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/yldm-ai/kaji/apps/studio/internal/city"
)

// meanwhile is the files of a scene whose load meets the start of another one, and which cannot be read.
type meanwhile struct{ start func() }

func (m *meanwhile) Open(name string) (fs.File, error) {
	m.start()
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

// TestCityLoadsWhileTheCampusDoes leaves for the city while the campus still loads. The one that ends last gives Go's garbage collection back as both found it.
func TestCityLoadsWhileTheCampusDoes(t *testing.T) {
	percent := func() int {
		p := debug.SetGCPercent(100)
		debug.SetGCPercent(p)
		return p
	}
	before := percent()
	var arrived func()
	if _, err := prepareFrom(&meanwhile{func() { arrived = city.LoadLean() }}, false, staffCapacity{}, storey(false), ""); err == nil {
		t.Fatal("a scene without files was built")
	}
	if got := percent(); got != 30 {
		t.Errorf("Go collects at %d percent while the city still loads, want 30", got)
	}
	arrived()
	if got := percent(); got != before {
		debug.SetGCPercent(before)
		t.Errorf("Go collects at %d percent after both are loaded, want %d", got, before)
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
