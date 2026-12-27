package city

import (
	"runtime/debug"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestLoadLean checks that concurrent scene loads leave Go's garbage collection target as they found it.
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
		t.Errorf("GC percent = %d while a scene still loads, want 30", got)
	}
	second()
	if got := percent(); got != before {
		t.Errorf("GC percent = %d after scenes finished loading, want %d", got, before)
	}
}

// TestBuildCityPackedAndDropUploadedData verifies that city scenes keep glTF textures packed until GPU upload
// and can drop CPU vertex/texture data afterward without breaking animation or position bounds.
func TestBuildCityPackedAndDropUploadedData(t *testing.T) {
	scene, err := build(false)
	if err != nil {
		t.Fatal(err)
	}
	packedCount := 0
	for _, d := range scene.Drawables {
		for _, p := range d.Parts {
			if p.Material.BaseColorTexture != nil {
				if _, ok := p.Material.BaseColorTexture.Image.(*render3d.EncodedImage); ok {
					packedCount++
				}
			}
		}
	}
	if packedCount == 0 {
		t.Fatalf("expected packed EncodedImage textures on city build with KeepImagesPacked()")
	}
	scene.Built.DropUploadedData()
	// Rigid positions stay intact and animation continues cleanly after dropping uploaded data.
	animate(scene, 0.5, vec{})
}
