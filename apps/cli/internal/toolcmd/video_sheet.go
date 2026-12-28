//go:build !js

package toolcmd

import (
	"image"
	"image/color"
	"image/draw"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	// cellSide is the longer side of a picture on a sheet.
	cellSide = 480
	columns  = 4
	perSheet = 16
)

// cell is a picture on a sheet, taken for the time at and shown since shown.
type cell struct {
	img       image.Image
	at, shown time.Duration
}

var timeFace = sync.OnceValue(func() font.Face {
	f, err := opentype.Parse(gobold.TTF)
	if err != nil {
		panic(err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: 26, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		panic(err)
	}
	return face
})

// sheet lays pictures of one size side by side, in rows of four, each with its time in the corner.
func sheet(cells []cell) image.Image {
	size := cells[0].img.Bounds().Size()
	wide := min(columns, len(cells))
	rows := (len(cells) + wide - 1) / wide
	out := image.NewRGBA(image.Rect(0, 0, wide*size.X, rows*size.Y))
	draw.Draw(out, out.Bounds(), image.Black, image.Point{}, draw.Src)
	face := timeFace()
	for i, c := range cells {
		at := image.Pt(i%wide*size.X, i/wide*size.Y)
		draw.Draw(out, image.Rectangle{Min: at, Max: at.Add(size)}, c.img, c.img.Bounds().Min, draw.Src)
		text := clock(c.at)
		w := font.MeasureString(face, text).Ceil()
		draw.Draw(out, image.Rect(at.X, at.Y, at.X+w+16, at.Y+34), image.NewUniform(color.RGBA{A: 190}), image.Point{}, draw.Over)
		d := font.Drawer{Dst: out, Src: image.White, Face: face, Dot: fixed.P(at.X+8, at.Y+26)}
		d.DrawString(text)
	}
	return out
}
