package studio

import (
	"bytes"
	"image"
	"image/draw"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func TestPass8DrawBasicLabelBitExactParity(t *testing.T) {
	refLabel := func(dst *image.RGBA, x, y, scale, c int, str string) {
		if len(str) == 0 || scale <= 0 {
			return
		}
		gw := 7 * len(str)
		glyphs := image.NewRGBA(image.Rect(0, 0, gw, 14))
		pen := font.Drawer{Dst: glyphs, Src: image.NewUniform(rgb(c)), Face: basicfont.Face7x13, Dot: fixed.P(0, 11)}
		pen.DrawString(str)
		xdraw.NearestNeighbor.Scale(dst, image.Rect(x, y, x+scale*gw, y+14*scale), glyphs, glyphs.Bounds(), draw.Over, nil)
	}

	cases := []struct {
		x, y, scale, rgb int
		str              string
	}{
		{0, 0, 1, 0xffffff, "Hello, World! 0123456789"},
		{17, 6, 2, 0x65c9ff, "YLDM / STUDIO"},
		{-10, -5, 3, 0xffca79, "CLIPPED LEFT TOP"},
		{220, 40, 2, 0xff8392, "CLIPPED RIGHT EDGE"},
		{10, 10, 4, 0x62e5c1, "ABC\u2603XYZ"},
	}
	for i, tc := range cases {
		got := image.NewRGBA(image.Rect(0, 0, 260, 80))
		want := image.NewRGBA(image.Rect(0, 0, 260, 80))
		fillRGBARect(got, 0, 0, 260, 80, 0x101626)
		fillRGBARect(want, 0, 0, 260, 80, 0x101626)
		drawBasicLabel(got, tc.x, tc.y, tc.scale, tc.rgb, tc.str)
		refLabel(want, tc.x, tc.y, tc.scale, tc.rgb, tc.str)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("case %d (%q): pixel mismatch", i, tc.str)
		}
	}
}

func TestPass8NearestNeighborAndBackdropBitExactParity(t *testing.T) {
	// 1. Verify scaleNN768x432ToMovieTile matches xdraw.NearestNeighbor.Scale bit-for-bit.
	src := displayFrame(protocol.StudioKindGame, "engineering", nil, 12)
	gotTile := image.NewRGBA(image.Rect(0, 0, movieTileWidth, movieTileHeight))
	wantTile := image.NewRGBA(image.Rect(0, 0, movieTileWidth, movieTileHeight))
	scaleNN768x432ToMovieTile(gotTile, 0, 0, src)
	xdraw.NearestNeighbor.Scale(wantTile, wantTile.Bounds(), src, src.Bounds(), draw.Src, nil)
	if !bytes.Equal(gotTile.Pix, wantTile.Pix) {
		t.Fatal("scaleNN768x432ToMovieTile mismatch vs xdraw.NearestNeighbor.Scale")
	}

	// 2. Verify cached panorama backdrop matches direct render bit-for-bit across pan offsets.
	for _, company := range []string{protocol.StudioKindSoftware, protocol.StudioKindAgency, protocol.StudioKindContent} {
		for _, h := range []int{216, 432} {
			canvasCached := image.NewRGBA(image.Rect(0, 0, 768, h))
			sCached := newSketch(canvasCached, company)
			sCached.scratch.cachePano = true

			canvasDirect := image.NewRGBA(image.Rect(0, 0, 768, h))
			sDirect := newSketch(canvasDirect, company)

			for _, frame := range []int{0, 17, 30, movieFrames - 1} {
				pan := float64(frame) / movieFrames
				sCached.backdrop(0, 0, 768, h, pan)
				sDirect.backdrop(0, 0, 768, h, pan)
				if !bytes.Equal(canvasCached.Pix, canvasDirect.Pix) {
					t.Fatalf("company=%s h=%d frame=%d: cached pano backdrop differs from direct render", company, h, frame)
				}
			}
		}
	}

	// 3. Verify buildCompanyMarketingSheet matches frame-by-frame displayFrame + NearestNeighbor bit-for-bit.
	for _, company := range []string{protocol.StudioKindSoftware, protocol.StudioKindAgency, protocol.StudioKindContent} {
		got := buildCompanyMarketingSheet(company)
		const width, height = movieTileWidth, movieTileHeight
		want := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
		for i := range movieFrames {
			x, y := i%movieColumns*width, i/movieColumns*height
			f := displayFrame(company, "marketing", nil, i)
			xdraw.NearestNeighbor.Scale(want, image.Rect(x, y, x+width, y+height), f, f.Bounds(), draw.Src, nil)
		}
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatalf("company=%s: buildCompanyMarketingSheet pixel mismatch", company)
		}
	}

	// 4. Verify buildAudioSheet and buildMarketingSheet match frame-by-frame displayFrame bit-for-bit.
	{
		got := buildAudioSheet()
		const width, height = movieTileWidth, movieTileHeight
		want := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
		for i := range movieFrames {
			x, y := i%movieColumns*width, i/movieColumns*height
			f := displayFrame(protocol.StudioKindGame, "audio", nil, i)
			xdraw.NearestNeighbor.Scale(want, image.Rect(x, y, x+width, y+height), f, f.Bounds(), draw.Src, nil)
		}
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatal("buildAudioSheet pixel mismatch vs displayFrame")
		}
	}
	{
		got := buildMarketingSheet()
		const width, height = movieTileWidth, movieTileHeight
		want := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
		for i := range movieFrames {
			x, y := i%movieColumns*width, i/movieColumns*height
			f := displayFrame(protocol.StudioKindGame, "marketing", nil, i)
			xdraw.NearestNeighbor.Scale(want, image.Rect(x, y, x+width, y+height), f, f.Bounds(), draw.Src, nil)
		}
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatal("buildMarketingSheet pixel mismatch vs displayFrame")
		}
	}
}
