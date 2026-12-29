package chatpicture

import (
	"bytes"
	"image"
	"image/png"
	"sync"
)

type trimPNGPool struct {
	pool sync.Pool
}

func (p *trimPNGPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (p *trimPNGPool) Put(b *png.EncoderBuffer) {
	p.pool.Put(b)
}

var (
	trimPNGEncoder = png.Encoder{
		CompressionLevel: png.DefaultCompression,
		BufferPool:       &trimPNGPool{},
	}
	bgRowPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 4096)
			return &b
		},
	}
)

func fillRepeated(dst []byte, pattern []byte) {
	n := copy(dst, pattern)
	for n < len(dst) {
		n += copy(dst[n:], dst[:n])
	}
}

func rowBounds(pix []byte, stride int, b image.Rectangle, bpp int) (top, bottom int, allEmpty bool) {
	w := b.Dx()
	rowBytes := w * bpp
	rowPtr := bgRowPool.Get().(*[]byte)
	bgRow := *rowPtr
	if cap(bgRow) < rowBytes {
		bgRow = make([]byte, rowBytes)
	} else {
		bgRow = bgRow[:rowBytes]
	}
	defer func() {
		if cap(bgRow) <= 64<<10 {
			*rowPtr = bgRow[:0]
			bgRowPool.Put(rowPtr)
		}
	}()

	lastOff := (b.Max.Y - 1 - b.Min.Y) * stride
	fillRepeated(bgRow, pix[lastOff:lastOff+bpp])

	top = b.Min.Y
	for top < b.Max.Y {
		off := (top - b.Min.Y) * stride
		if !bytes.Equal(pix[off:off+rowBytes], bgRow) {
			break
		}
		top++
	}
	if top == b.Max.Y {
		return top, b.Max.Y, true
	}
	bottom = b.Max.Y
	for bottom > top {
		off := (bottom - 1 - b.Min.Y) * stride
		if !bytes.Equal(pix[off:off+rowBytes], bgRow) {
			break
		}
		bottom--
	}
	return top, bottom, false
}

// Trim cuts the empty rest below the last message of a picture of the page. A web view gives a page at least its own height, so a short conversation leaves most of its picture empty. The rest that stays is as high as the empty rows at the top. A picture that needs no cut, or is none, comes back as it is.
func Trim(data []byte) []byte {
	// The empty rest is within the height of the view, which is never several times its width. That spares reading the picture of a long conversation.
	var rd bytes.Reader
	rd.Reset(data)
	size, err := png.DecodeConfig(&rd)
	if err != nil || size.Height > 3*size.Width {
		return data
	}
	rd.Reset(data)
	img, err := png.Decode(&rd)
	if err != nil {
		return data
	}
	b := img.Bounds()
	if b.Empty() {
		return data
	}

	var top, bottom int
	var allEmpty bool
	switch m := img.(type) {
	case *image.NRGBA:
		top, bottom, allEmpty = rowBounds(m.Pix, m.Stride, b, 4)
	case *image.RGBA:
		top, bottom, allEmpty = rowBounds(m.Pix, m.Stride, b, 4)
	case *image.Paletted:
		top, bottom, allEmpty = rowBounds(m.Pix, m.Stride, b, 1)
	case *image.Gray:
		top, bottom, allEmpty = rowBounds(m.Pix, m.Stride, b, 1)
	case *image.NRGBA64:
		top, bottom, allEmpty = rowBounds(m.Pix, m.Stride, b, 8)
	case *image.RGBA64:
		top, bottom, allEmpty = rowBounds(m.Pix, m.Stride, b, 8)
	default:
		background := img.At(b.Min.X, b.Max.Y-1)
		empty := func(y int) bool {
			for x := b.Min.X; x < b.Max.X; x++ {
				if img.At(x, y) != background {
					return false
				}
			}
			return true
		}
		top = b.Min.Y
		for top < b.Max.Y && empty(top) {
			top++
		}
		if top == b.Max.Y {
			allEmpty = true
		} else {
			bottom = b.Max.Y
			for empty(bottom - 1) {
				bottom--
			}
		}
	}
	if allEmpty {
		return data
	}
	bottom += top - b.Min.Y
	sub, ok := img.(interface {
		SubImage(r image.Rectangle) image.Image
	})
	if !ok || bottom >= b.Max.Y {
		return data
	}
	var out bytes.Buffer
	out.Grow(len(data))
	if err := trimPNGEncoder.Encode(&out, sub.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Max.X, bottom))); err != nil {
		return data
	}
	return out.Bytes()
}
