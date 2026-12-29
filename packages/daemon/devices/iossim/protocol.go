//go:build !js

// Package iossim operates the screen of a booted iOS simulator through Xcode's private CoreSimulator and SimulatorKit frameworks, without Simulator.app and without a display.
//
// Those frameworks change with Xcode and can crash, so Serve runs in a process of its own (`kaji _ios-simulator`), which answers one operation after the other on its standard input and output. The calls are those of alma's SimTool (github.com/yetone/alma, MIT).
package iossim

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math/bits"
	"runtime"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
)

var opJSONOpts = jsonv1.DefaultOptionsV1()

type pooledOpEncoder struct {
	buf bytes.Buffer
	enc jsontext.Encoder
}

var opEncoderPool = sync.Pool{
	New: func() any {
		pe := &pooledOpEncoder{}
		pe.buf.Grow(128)
		return pe
	},
}

// Kinds of Op.
const (
	OpCapture = "capture"
	// OpTouch puts the finger at X, Y, moves it there or lifts it there.
	OpTouch = "touch"
	OpHome  = "home"
	// OpLock presses the side button, which turns the screen off or on.
	OpLock = "lock"
	OpKey  = "key"
	// OpConsumer presses and releases Usage of the USB HID consumer page.
	OpConsumer = "consumer"
	// OpRotate turns the device to Orientation.
	OpRotate = "rotate"
)

// Orientations of a device, as UIDeviceOrientation numbers them.
const (
	Portrait       = 1
	UpsideDown     = 2
	LandscapeLeft  = 3
	LandscapeRight = 4
)

// Op is one operation, sent as a line of JSON.
type Op struct {
	Op string `json:"op"`
	// X and Y are fractions of the picture as it is turned now.
	X  float64 `json:"x,omitempty"`
	Y  float64 `json:"y,omitempty"`
	Up bool    `json:"up,omitempty"`
	// Usage is a key of the USB HID keyboard page, or with OpConsumer of the consumer page.
	Usage       uint32 `json:"usage,omitempty"`
	Orientation int    `json:"orientation,omitempty"`
}

// Kinds of answer, the first byte of each; a length of four bytes and the content follow.
const (
	answerOK = iota
	answerError
	// answerPicture is width and height in four bytes each and the pixels in RGBA.
	answerPicture
)

const maxAnswer = 256 << 20

func writeAnswer(w io.Writer, kind byte, parts ...[]byte) error {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	var head [5]byte
	head[0] = kind
	binary.BigEndian.PutUint32(head[1:], uint32(n))
	if n == 0 {
		_, err := w.Write(head[:])
		return err
	}
	if n <= 251 {
		var buf [256]byte
		copy(buf[:5], head[:])
		off := 5
		for _, p := range parts {
			off += copy(buf[off:], p)
		}
		_, err := w.Write(buf[:off])
		return err
	}
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	for _, p := range parts {
		if len(p) == 0 {
			continue
		}
		if _, err := w.Write(p); err != nil {
			return err
		}
	}
	return nil
}

func writePictureAnswer(w io.Writer, pic *image.RGBA) error {
	var head [13]byte
	head[0] = answerPicture
	binary.BigEndian.PutUint32(head[1:5], uint32(8+len(pic.Pix)))
	binary.BigEndian.PutUint32(head[5:9], uint32(pic.Rect.Dx()))
	binary.BigEndian.PutUint32(head[9:13], uint32(pic.Rect.Dy()))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	if len(pic.Pix) == 0 {
		return nil
	}
	_, err := w.Write(pic.Pix)
	return err
}

// Call sends op over rw and reads its answer; the picture is nil for all but OpCapture.
func Call(w io.Writer, r *bufio.Reader, op Op) (*image.RGBA, error) {
	pe := opEncoderPool.Get().(*pooledOpEncoder)
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, opJSONOpts)
	if err := jsonv2.MarshalEncode(&pe.enc, op, opJSONOpts); err != nil {
		opEncoderPool.Put(pe)
		return nil, err
	}
	if pe.buf.Len() == 0 || pe.buf.Bytes()[pe.buf.Len()-1] != '\n' {
		pe.buf.WriteByte('\n')
	}
	_, werr := w.Write(pe.buf.Bytes())
	if pe.buf.Cap() <= 4096 {
		opEncoderPool.Put(pe)
	}
	if werr != nil {
		return nil, werr
	}
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxAnswer {
		return nil, fmt.Errorf("an answer of %d bytes", n)
	}
	switch head[0] {
	case answerOK:
		if n > 0 {
			if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
				return nil, err
			}
		}
		return nil, nil
	case answerError:
		body := make([]byte, n)
		if _, err := io.ReadFull(r, body); err != nil {
			return nil, err
		}
		return nil, &Refusal{string(body)}
	case answerPicture:
		if n < 8 {
			if n > 0 {
				if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
					return nil, err
				}
			}
			return nil, errors.New("a picture without a size")
		}
		var dims [8]byte
		if _, err := io.ReadFull(r, dims[:]); err != nil {
			return nil, err
		}
		w, h := int(binary.BigEndian.Uint32(dims[0:4])), int(binary.BigEndian.Uint32(dims[4:8]))
		pixLen := int(n) - 8
		if w <= 0 || h <= 0 || pixLen%(w*4) != 0 || pixLen/(w*4) != h {
			if pixLen > 0 {
				if _, err := io.CopyN(io.Discard, r, int64(pixLen)); err != nil {
					return nil, err
				}
			}
			return nil, fmt.Errorf("%d bytes for a %dx%d picture", pixLen, w, h)
		}
		pix := make([]byte, pixLen)
		if _, err := io.ReadFull(r, pix); err != nil {
			return nil, err
		}
		return &image.RGBA{Pix: pix, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}, nil
	}
	if n > 0 {
		if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("an answer of the unknown kind %d", head[0])
}

// Refusal is an operation the simulator did not take; the process goes on.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string { return r.Reason }

// screen is a simulator as Serve drives it.
type screen interface {
	do(op Op) (*image.RGBA, error)
}

// serve answers operations until in ends.
func serve(in io.Reader, out io.Writer, s screen) error {
	lines := bufio.NewScanner(in)
	var (
		br  bytes.Reader
		dec jsontext.Decoder
	)
	for lines.Scan() {
		var op Op
		br.Reset(lines.Bytes())
		dec.Reset(&br, opJSONOpts)
		err := jsonv2.UnmarshalDecode(&dec, &op, opJSONOpts)
		var pic *image.RGBA
		if err == nil {
			pic, err = s.do(op)
		}
		switch {
		case err != nil:
			err = writeAnswer(out, answerError, []byte(err.Error()))
		case pic != nil:
			err = writePictureAnswer(out, pic)
		default:
			err = writeAnswer(out, answerOK)
		}
		if err != nil {
			return err
		}
	}
	return lines.Err()
}

// quarterTurns is how often the picture of the framebuffer, which stays upright, is turned counterclockwise.
func quarterTurns(orientation int) int {
	switch orientation {
	case UpsideDown:
		return 2
	case LandscapeLeft:
		return 1
	case LandscapeRight:
		return 3
	}
	return 0
}

// unturn finds a point of the turned picture on the framebuffer; both are fractions.
func unturn(turns int, x, y float64) (float64, float64) {
	switch turns {
	case 1:
		return 1 - y, x
	case 2:
		return 1 - x, 1 - y
	case 3:
		return y, 1 - x
	}
	return x, y
}

const (
	bgraParallelMinPixels = 256 * 256
	bgraTransposeTile     = 16
)

func bgraToRGBA32(p uint32) uint32 {
	return ((p & 0x000000ff) << 16) | (p & 0x0000ff00) | ((p >> 16) & 0x000000ff) | 0xff000000
}

func bgraToRGBA64(v uint64) uint64 {
	return ((v & 0x000000ff000000ff) << 16) | (v & 0x0000ff000000ff00) | ((v >> 16) & 0x000000ff000000ff) | 0xff000000ff000000
}

func runBGRAStripes(n, minPerWorker, totalPixels int, fn func(start, end int)) {
	workers := 1
	if totalPixels >= bgraParallelMinPixels {
		workers = min(runtime.GOMAXPROCS(0), 8, n/minPerWorker)
	}
	if workers <= 1 {
		fn(0, n)
		return
	}
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	for wk := 1; wk < workers; wk++ {
		s := wk * n / workers
		e := (wk + 1) * n / workers
		go func(start, end int) {
			defer wg.Done()
			fn(start, end)
		}(s, e)
	}
	fn(0, n/workers)
	wg.Wait()
}

// turnBGRA copies a framebuffer of w by h pixels in BGRA into an upright picture.
func turnBGRA(src []byte, stride, w, h, turns int) *image.RGBA {
	outW, outH := w, h
	if turns%2 == 1 {
		outW, outH = h, w
	}
	pic := image.NewRGBA(image.Rect(0, 0, outW, outH))
	if w <= 0 || h <= 0 {
		return pic
	}
	if turns >= 0 && turns <= 3 && stride >= w*4 && len(src) >= (h-1)*stride+w*4 {
		dStride := pic.Stride
		totalPixels := w * h
		switch turns {
		case 0:
			runBGRAStripes(h, 16, totalPixels, func(yStart, yEnd int) {
				for y := yStart; y < yEnd; y++ {
					sRow := src[y*stride : y*stride+w*4]
					dRow := pic.Pix[y*dStride : y*dStride+w*4]
					x := 0
					for ; x+7 < w; x += 8 {
						off := x * 4
						_ = sRow[off+31]
						_ = dRow[off+31]
						binary.LittleEndian.PutUint64(dRow[off:], bgraToRGBA64(binary.LittleEndian.Uint64(sRow[off:])))
						binary.LittleEndian.PutUint64(dRow[off+8:], bgraToRGBA64(binary.LittleEndian.Uint64(sRow[off+8:])))
						binary.LittleEndian.PutUint64(dRow[off+16:], bgraToRGBA64(binary.LittleEndian.Uint64(sRow[off+16:])))
						binary.LittleEndian.PutUint64(dRow[off+24:], bgraToRGBA64(binary.LittleEndian.Uint64(sRow[off+24:])))
					}
					for ; x+1 < w; x += 2 {
						off := x * 4
						binary.LittleEndian.PutUint64(dRow[off:], bgraToRGBA64(binary.LittleEndian.Uint64(sRow[off:])))
					}
					if x < w {
						off := x * 4
						binary.LittleEndian.PutUint32(dRow[off:], bgraToRGBA32(binary.LittleEndian.Uint32(sRow[off:])))
					}
				}
			})
			return pic
		case 2:
			runBGRAStripes(h, 16, totalPixels, func(yStart, yEnd int) {
				for y := yStart; y < yEnd; y++ {
					sRow := src[(h-1-y)*stride : (h-1-y)*stride+w*4]
					dRow := pic.Pix[y*dStride : y*dStride+w*4]
					x := 0
					for ; x+7 < w; x += 8 {
						doff := x * 4
						_ = dRow[doff+31]
						binary.LittleEndian.PutUint64(dRow[doff:], bits.RotateLeft64(bgraToRGBA64(binary.LittleEndian.Uint64(sRow[(w-2-x)*4:])), 32))
						binary.LittleEndian.PutUint64(dRow[doff+8:], bits.RotateLeft64(bgraToRGBA64(binary.LittleEndian.Uint64(sRow[(w-4-x)*4:])), 32))
						binary.LittleEndian.PutUint64(dRow[doff+16:], bits.RotateLeft64(bgraToRGBA64(binary.LittleEndian.Uint64(sRow[(w-6-x)*4:])), 32))
						binary.LittleEndian.PutUint64(dRow[doff+24:], bits.RotateLeft64(bgraToRGBA64(binary.LittleEndian.Uint64(sRow[(w-8-x)*4:])), 32))
					}
					for ; x+1 < w; x += 2 {
						binary.LittleEndian.PutUint64(dRow[x*4:], bits.RotateLeft64(bgraToRGBA64(binary.LittleEndian.Uint64(sRow[(w-2-x)*4:])), 32))
					}
					if x < w {
						binary.LittleEndian.PutUint32(dRow[x*4:], bgraToRGBA32(binary.LittleEndian.Uint32(sRow[(w-1-x)*4:])))
					}
				}
			})
			return pic
		case 1:
			// dst[dy, dx] = bgraToRGBA(src[sy=dx, sx=w-1-dy]), blocked in 16x16 tiles for L1 locality.
			tileRows := (outH + bgraTransposeTile - 1) / bgraTransposeTile
			runBGRAStripes(tileRows, 4, totalPixels, func(trStart, trEnd int) {
				for tr := trStart; tr < trEnd; tr++ {
					by := tr * bgraTransposeTile
					yEnd := min(by+bgraTransposeTile, outH)
					for bx := 0; bx < outW; bx += bgraTransposeTile {
						xEnd := min(bx+bgraTransposeTile, outW)
						for dy := by; dy < yEnd; dy++ {
							dRow := pic.Pix[dy*dStride : dy*dStride+outW*4]
							sColOff := (w - 1 - dy) * 4
							for dx := bx; dx < xEnd; dx++ {
								p := binary.LittleEndian.Uint32(src[dx*stride+sColOff:])
								binary.LittleEndian.PutUint32(dRow[dx*4:], bgraToRGBA32(p))
							}
						}
					}
				}
			})
			return pic
		case 3:
			// dst[dy, dx] = bgraToRGBA(src[sy=h-1-dx, sx=dy]), blocked in 16x16 tiles for L1 locality.
			tileRows := (outH + bgraTransposeTile - 1) / bgraTransposeTile
			runBGRAStripes(tileRows, 4, totalPixels, func(trStart, trEnd int) {
				for tr := trStart; tr < trEnd; tr++ {
					by := tr * bgraTransposeTile
					yEnd := min(by+bgraTransposeTile, outH)
					for bx := 0; bx < outW; bx += bgraTransposeTile {
						xEnd := min(bx+bgraTransposeTile, outW)
						for dy := by; dy < yEnd; dy++ {
							dRow := pic.Pix[dy*dStride : dy*dStride+outW*4]
							sColOff := dy * 4
							for dx := bx; dx < xEnd; dx++ {
								p := binary.LittleEndian.Uint32(src[(h-1-dx)*stride+sColOff:])
								binary.LittleEndian.PutUint32(dRow[dx*4:], bgraToRGBA32(p))
							}
						}
					}
				}
			})
			return pic
		}
	}
	// Where the picture's first pixel is in src, and the way to the next one in a row and to the next row.
	start, right, down := 0, 4, stride
	switch turns {
	case 1:
		start, right, down = (w-1)*4, stride, -4
	case 2:
		start, right, down = (h-1)*stride+(w-1)*4, -4, -stride
	case 3:
		start, right, down = (h-1)*stride, -stride, 4
	}
	to := 0
	for y := range outH {
		from := start + y*down
		for range outW {
			p := src[from : from+4 : from+4]
			q := pic.Pix[to : to+4 : to+4]
			q[0], q[1], q[2], q[3] = p[2], p[1], p[0], 0xff
			from += right
			to += 4
		}
	}
	return pic
}
