package main

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-stage/audio"
	"github.com/nsgo-dev/nsgo/core"
)

func TestDegreeLabelAndWritePNG(t *testing.T) {
	if got := degreeLabel(0); got != "000°" {
		t.Fatalf("degreeLabel(0) = %q, want 000°", got)
	}
	if got := degreeLabel(360); got != "360°" {
		t.Fatalf("degreeLabel(360) = %q, want 360°", got)
	}
	out := filepath.Join(t.TempDir(), "cover.png")
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	if err := writePNGAtomic(out, img); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(out)
	if err != nil || fi.Size() == 0 {
		t.Fatalf("cover.png not written: %v", err)
	}
}

func TestDrawBackdropParity(t *testing.T) {
	var got core.Drawing
	drawBackdrop(&got)
	var want core.Drawing
	want.SetFillGradient(turntableBGGrad).FillRect(0, 0, 640, 360)
	want.SetFillColor(turntableGold).FillRect(28, 27, 4, 13)
	want.SetFillColor(turntableTitleText).FillText("KAJI   /   DESIGN", 41, 38, turntableTitleFont)
	want.SetFillColor(turntableSubText).FillText("TURNTABLE", 540, 38, turntableSubFont)
	want.BeginPath()
	for i := 0; i <= 72; i++ {
		h := float32(3)
		if i%9 == 0 {
			h = 9
		}
		want.Rect(28+float32(i)*8, 332-h, 1, h)
	}
	want.Fill()
	if !reflect.DeepEqual(got.Ops, want.Ops) {
		t.Fatalf("drawBackdrop ops mismatch: got %d ops, want %d ops", len(got.Ops), len(want.Ops))
	}
}

func BenchmarkAudioRender(b *testing.B) {
	ctx := context.Background()
	comp := score()
	b.ResetTimer()
	for range b.N {
		s, err := audio.Render(ctx, comp)
		if err != nil {
			b.Fatal(err)
		}
		if len(s.Samples()) == 0 {
			b.Fatal("empty audio")
		}
	}
}

func BenchmarkWritePNGAtomic1280x720(b *testing.B) {
	img := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = byte(i)
		img.Pix[i+1] = byte(i >> 3)
		img.Pix[i+2] = 0x33
		img.Pix[i+3] = 0xff
	}
	out := filepath.Join(b.TempDir(), "cover.png")
	b.ResetTimer()
	for range b.N {
		if err := writePNGAtomic(out, img); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTurntableRecord120Frames(b *testing.B) {
	clip := turntable(nil)
	b.ReportAllocs()
	for range b.N {
		var d core.Drawing
		for range clip.Frames {
			drawBackdrop(&d)
			d.FillText(degreeLabel(180), 28, 300, turntableDegFont)
			d.Ops = d.Ops[:0]
			d.Images = d.Images[:0]
		}
	}
}
