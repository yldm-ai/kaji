package studio

import (
	"bytes"
	"image"
	"io/fs"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// TestScenePicturesFitInMemory keeps the pictures of the models within what a scene may cost: the GPU holds each of them unpacked, at four bytes a pixel and a third more for the smaller copies, on phones too.
func TestScenePicturesFitInMemory(t *testing.T) {
	names, err := fs.Glob(assets, "models/*.glb")
	if err != nil || len(names) == 0 {
		t.Fatal(len(names), err)
	}
	total := 0
	for _, name := range names {
		doc, err := gltf.LoadModelFS(assets, name)
		if err != nil {
			t.Fatal(err)
		}
		for i := range doc.Images {
			raw, err := doc.ImageBytes(i)
			if err != nil {
				t.Fatal(err)
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("%s picture %d: %v", name, i, err)
			}
			if cfg.Width > 2048 || cfg.Height > 2048 {
				t.Errorf("%s has a picture of %d by %d pixels, want at most 2048", name, cfg.Width, cfg.Height)
			}
			total += cfg.Width * cfg.Height * 4 * 4 / 3
		}
	}
	if total > 420<<20 {
		t.Errorf("the pictures of all models take %d MB unpacked, want at most 420", total>>20)
	}
}
