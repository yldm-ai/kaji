package chatpicture

import (
	"bytes"
	"image"
	"image/png"
)

// Trim cuts the empty rest below the last message of a picture of the page. A web view gives a page at least its own height, so a short conversation leaves most of its picture empty. The rest that stays is as high as the empty rows at the top. A picture that needs no cut, or is none, comes back as it is.
func Trim(data []byte) []byte {
	// The empty rest is within the height of the view, which is never several times its width. That spares reading the picture of a long conversation.
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || size.Height > 3*size.Width {
		return data
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return data
	}
	b := img.Bounds()
	background := img.At(b.Min.X, b.Max.Y-1)
	empty := func(y int) bool {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.At(x, y) != background {
				return false
			}
		}
		return true
	}
	top := b.Min.Y
	for top < b.Max.Y && empty(top) {
		top++
	}
	if top == b.Max.Y {
		return data
	}
	bottom := b.Max.Y
	for empty(bottom - 1) {
		bottom--
	}
	bottom += top - b.Min.Y
	sub, ok := img.(interface {
		SubImage(r image.Rectangle) image.Image
	})
	if !ok || bottom >= b.Max.Y {
		return data
	}
	var out bytes.Buffer
	if err := png.Encode(&out, sub.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Max.X, bottom))); err != nil {
		return data
	}
	return out.Bytes()
}
