//go:build !js

package server_test

import (
	"bytes"
	"image"
	"image/color/palette"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestFilePictureDownload downloads files of a folder to show them: a large picture comes smaller, and all else as it is.
func TestFilePictureDownload(t *testing.T) {
	cl, ctx := startOpsDaemon(t)
	dir := t.TempDir()
	write := func(name string, data []byte) []byte {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
		return data
	}
	var large, moving bytes.Buffer
	shot := image.NewRGBA(image.Rect(0, 0, 1280, 800))
	for i := range shot.Pix {
		shot.Pix[i] = byte(i * i >> 7)
	}
	if err := png.Encode(&large, shot); err != nil {
		t.Fatal(err)
	}
	frame := image.NewPaletted(shot.Rect, palette.Plan9)
	if err := gif.EncodeAll(&moving, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{10, 10}}); err != nil {
		t.Fatal(err)
	}
	whole := write("shot.png", large.Bytes())
	small, err := cl.DownloadPicture(ctx, dir, "shot.png", 320)
	if err != nil {
		t.Fatal(err)
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(small)); err != nil || c.Width != 320 || c.Height != 200 {
		t.Errorf("the small picture is %dx%d (%v)", c.Width, c.Height, err)
	}
	if b, err := cl.DownloadFile(ctx, dir, "shot.png"); err != nil || !bytes.Equal(b, whole) {
		t.Errorf("the file itself came changed (%v)", err)
	}
	for name, data := range map[string][]byte{
		"moving.gif": write("moving.gif", moving.Bytes()),
		"icon.svg":   write("icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="4000" height="4000"/>`)),
		"broken.png": write("broken.png", whole[:200]),
		"notes.txt":  write("notes.txt", []byte("no picture")),
	} {
		if b, err := cl.DownloadPicture(ctx, dir, name, 320); err != nil || !bytes.Equal(b, data) {
			t.Errorf("%s came changed (%v)", name, err)
		}
	}
	if b, err := cl.DownloadPicture(ctx, dir, "shot.png", 1600); err != nil || !bytes.Equal(b, whole) {
		t.Errorf("a picture that is small enough came changed (%v)", err)
	}
	// What follows a PNG is not read, so these are pictures in files of any size.
	padded := func(name string, size int) []byte {
		return write(name, append(bytes.Clone(whole), make([]byte, size-len(whole))...))
	}
	big := padded("big.png", 2*protocol.MaxFileDownloadBytes+1000)
	small, err = cl.DownloadPicture(ctx, dir, "big.png", 320)
	if c, _, cfgErr := image.DecodeConfig(bytes.NewReader(small)); err != nil || cfgErr != nil || c.Width != 320 {
		t.Errorf("a picture larger than a download is %d wide (%v, %v)", c.Width, err, cfgErr)
	}
	if b, err := cl.DownloadPicture(ctx, dir, "big.png", 1600); err == nil {
		t.Errorf("a picture that stays too large for a download came with %d bytes", len(b))
	}
	if b, err := cl.DownloadPictureFile(ctx, dir, "big.png"); err != nil || !bytes.Equal(b, big) {
		t.Errorf("a picture read in parts has %d of %d bytes (%v)", len(b), len(big), err)
	}
	if b, err := cl.DownloadPictureFile(ctx, dir, "shot.png"); err != nil || !bytes.Equal(b, whole) {
		t.Errorf("a picture read at once came changed (%v)", err)
	}
	padded("huge.png", protocol.MaxPictureFileBytes+1)
	if b, err := cl.DownloadPictureFile(ctx, dir, "huge.png"); err == nil {
		t.Errorf("a picture over the limit came with %d bytes", len(b))
	}
}
