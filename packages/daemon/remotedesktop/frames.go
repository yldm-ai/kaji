package remotedesktop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// flushableBuffer implements jpeg's internal writer interface (io.Writer + io.ByteWriter + Flush() error)
// so image/jpeg.Encode writes directly into the pooled bytes.Buffer without allocating a 4 KiB bufio.Writer.
type flushableBuffer struct {
	*bytes.Buffer
}

func (flushableBuffer) Flush() error { return nil }

// tileSize is the side of the squares compared between frames to find what changed.
const tileSize = 64

// keyShare is the share of changed tiles past which a frame is sent whole: one JPEG of the screen is smaller than many of most of it.
const keyShare = 0.6

// parallelScaleMinPixels is the destination pixel count above which scaleInto splits rows across workers.
const parallelScaleMinPixels = 256 * 256

var jpegBufPool = sync.Pool{
	New: func() any {
		b := new(bytes.Buffer)
		b.Grow(64 * 1024)
		return b
	},
}

type bilinearTap struct {
	off0 uint32
	off1 uint32
	wx   uint32
	_    uint32
}

type scaleXTaps struct {
	taps []bilinearTap
}

var scaleTapPool = sync.Pool{
	New: func() any { return &scaleXTaps{} },
}

func putJPEGBuf(b *bytes.Buffer) {
	if b.Cap() <= 2*1024*1024 {
		jpegBufPool.Put(b)
	}
}

// frameSize fits a capture of w by h pixels into maxW by maxH, keeping its shape and never enlarging it; zero limits leave that side free.
func frameSize(w, h, maxW, maxH int) (int, int) {
	scale := 1.0
	if maxW > 0 && w > maxW {
		scale = float64(maxW) / float64(w)
	}
	if maxH > 0 && float64(h)*scale > float64(maxH) {
		scale = float64(maxH) / float64(h)
	}
	fw, fh := max(int(float64(w)*scale), 1), max(int(float64(h)*scale), 1)
	return fw, fh
}

// scaleInto draws src into dst, resized to dst's bounds.
func scaleInto(dst *image.RGBA, src *image.RGBA) {
	sb := src.Bounds()
	db := dst.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dstW, dstH := db.Dx(), db.Dy()
	if dstW <= 0 || dstH <= 0 || srcW <= 0 || srcH <= 0 {
		return
	}
	if dstW == srcW && dstH == srcH {
		if dst.Stride == src.Stride && db.Min == sb.Min && len(dst.Pix) == len(src.Pix) {
			copy(dst.Pix, src.Pix)
			return
		}
		rowBytes := dstW * 4
		for y := 0; y < dstH; y++ {
			so := src.PixOffset(sb.Min.X, sb.Min.Y+y)
			do := dst.PixOffset(db.Min.X, db.Min.Y+y)
			copy(dst.Pix[do:do+rowBytes], src.Pix[so:so+rowBytes])
		}
		return
	}
	if srcW == dstW*2 && srcH == dstH*2 {
		scaleBox2xRGBA(dst, src)
		return
	}
	scaleBilinearRGBA(dst, src)
}

func runRowStripes(dstH, totalPixels int, fn func(yStart, yEnd int)) {
	workers := 1
	if totalPixels >= parallelScaleMinPixels {
		workers = min(runtime.GOMAXPROCS(0), 8, dstH/16)
	}
	if workers <= 1 {
		fn(0, dstH)
		return
	}
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	for w := 1; w < workers; w++ {
		y0 := w * dstH / workers
		y1 := (w + 1) * dstH / workers
		go func(start, end int) {
			defer wg.Done()
			fn(start, end)
		}(y0, y1)
	}
	fn(0, dstH/workers)
	wg.Wait()
}

// scaleBox2xRGBA performs an exact 2x2 box downscale for Retina displays.
func scaleBox2xRGBA(dst, src *image.RGBA) {
	sb, db := src.Bounds(), dst.Bounds()
	dstW, dstH := db.Dx(), db.Dy()
	srcStride, dstStride := src.Stride, dst.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstBase := dst.PixOffset(db.Min.X, db.Min.Y)
	sPix, dPix := src.Pix, dst.Pix

	runRowStripes(dstH, dstW*dstH, func(yStart, yEnd int) {
		rowSrcBytes := dstW * 8
		rowDstBytes := dstW * 4
		for y := yStart; y < yEnd; y++ {
			s0 := srcBase + (y*2)*srcStride
			s1 := s0 + srcStride
			d := dstBase + y*dstStride
			row0 := sPix[s0 : s0+rowSrcBytes]
			row1 := sPix[s1 : s1+rowSrcBytes]
			dRow := dPix[d : d+rowDstBytes]
			x := 0
			sx := 0
			dx := 0
			for ; x+1 < dstW; x += 2 {
				p0a := binary.LittleEndian.Uint64(row0[sx:])
				p1a := binary.LittleEndian.Uint64(row1[sx:])
				p0b := binary.LittleEndian.Uint64(row0[sx+8:])
				p1b := binary.LittleEndian.Uint64(row1[sx+8:])

				ra := ((p0a & 0xff) + ((p0a >> 32) & 0xff) + (p1a & 0xff) + ((p1a >> 32) & 0xff) + 2) >> 2
				ga := (((p0a >> 8) & 0xff) + ((p0a >> 40) & 0xff) + ((p1a >> 8) & 0xff) + ((p1a >> 40) & 0xff) + 2) >> 2
				ba := (((p0a >> 16) & 0xff) + ((p0a >> 48) & 0xff) + ((p1a >> 16) & 0xff) + ((p1a >> 48) & 0xff) + 2) >> 2
				aa := (((p0a >> 24) & 0xff) + (p0a >> 56) + ((p1a >> 24) & 0xff) + (p1a >> 56) + 2) >> 2
				outA := uint32(ra) | uint32(ga)<<8 | uint32(ba)<<16 | uint32(aa)<<24

				rb := ((p0b & 0xff) + ((p0b >> 32) & 0xff) + (p1b & 0xff) + ((p1b >> 32) & 0xff) + 2) >> 2
				gb := (((p0b >> 8) & 0xff) + ((p0b >> 40) & 0xff) + ((p1b >> 8) & 0xff) + ((p1b >> 40) & 0xff) + 2) >> 2
				bb := (((p0b >> 16) & 0xff) + ((p0b >> 48) & 0xff) + ((p1b >> 16) & 0xff) + ((p1b >> 48) & 0xff) + 2) >> 2
				ab := (((p0b >> 24) & 0xff) + (p0b >> 56) + ((p1b >> 24) & 0xff) + (p1b >> 56) + 2) >> 2
				outB := uint32(rb) | uint32(gb)<<8 | uint32(bb)<<16 | uint32(ab)<<24

				binary.LittleEndian.PutUint64(dRow[dx:], uint64(outA)|uint64(outB)<<32)
				sx += 16
				dx += 8
			}
			if x < dstW {
				p0 := binary.LittleEndian.Uint64(row0[sx:])
				p1 := binary.LittleEndian.Uint64(row1[sx:])
				r := ((p0 & 0xff) + ((p0 >> 32) & 0xff) + (p1 & 0xff) + ((p1 >> 32) & 0xff) + 2) >> 2
				g := (((p0 >> 8) & 0xff) + ((p0 >> 40) & 0xff) + ((p1 >> 8) & 0xff) + ((p1 >> 40) & 0xff) + 2) >> 2
				b := (((p0 >> 16) & 0xff) + ((p0 >> 48) & 0xff) + ((p1 >> 16) & 0xff) + ((p1 >> 48) & 0xff) + 2) >> 2
				a := (((p0 >> 24) & 0xff) + (p0 >> 56) + ((p1 >> 24) & 0xff) + (p1 >> 56) + 2) >> 2
				binary.LittleEndian.PutUint32(dRow[dx:], uint32(r)|uint32(g)<<8|uint32(b)<<16|uint32(a)<<24)
			}
		}
	})
}

// scaleBilinearRGBA scales src into dst using 8-bit fixed-point bilinear interpolation.
func scaleBilinearRGBA(dst, src *image.RGBA) {
	sb, db := src.Bounds(), dst.Bounds()
	srcW, srcH := sb.Dx(), sb.Dy()
	dstW, dstH := db.Dx(), db.Dy()

	tapsBuf := scaleTapPool.Get().(*scaleXTaps)
	if cap(tapsBuf.taps) < dstW {
		tapsBuf.taps = make([]bilinearTap, dstW)
	} else {
		tapsBuf.taps = tapsBuf.taps[:dstW]
	}
	defer scaleTapPool.Put(tapsBuf)

	taps := tapsBuf.taps
	xRatio := float64(srcW) / float64(dstW)
	maxSX := srcW - 1
	for x := 0; x < dstW; x++ {
		fx := (float64(x)+0.5)*xRatio - 0.5
		if fx <= 0 {
			taps[x] = bilinearTap{off0: 0, off1: 0, wx: 0}
			continue
		}
		if fx >= float64(maxSX) {
			off := uint32(maxSX * 4)
			taps[x] = bilinearTap{off0: off, off1: off, wx: 0}
			continue
		}
		ix := int(fx)
		taps[x] = bilinearTap{
			off0: uint32(ix * 4),
			off1: uint32((ix + 1) * 4),
			wx:   uint32(math.Round((fx - float64(ix)) * 256)),
		}
	}

	srcStride, dstStride := src.Stride, dst.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstBase := dst.PixOffset(db.Min.X, db.Min.Y)
	sPix, dPix := src.Pix, dst.Pix
	yRatio := float64(srcH) / float64(dstH)
	maxSY := srcH - 1
	srcRowLen := srcW * 4

	runRowStripes(dstH, dstW*dstH, func(yStart, yEnd int) {
		for y := yStart; y < yEnd; y++ {
			fy := (float64(y)+0.5)*yRatio - 0.5
			var y0, y1 int
			var wy uint32
			if fy <= 0 {
				y0, y1, wy = 0, 0, 0
			} else if fy >= float64(maxSY) {
				y0, y1, wy = maxSY, maxSY, 0
			} else {
				y0 = int(fy)
				y1 = y0 + 1
				wy = uint32(math.Round((fy - float64(y0)) * 256))
			}
			iwy := 256 - wy
			sRow0 := sPix[srcBase+y0*srcStride : srcBase+y0*srcStride+srcRowLen]
			sRow1 := sPix[srcBase+y1*srcStride : srcBase+y1*srcStride+srcRowLen]
			dRow := dPix[dstBase+y*dstStride : dstBase+y*dstStride+dstW*4]
			for x := 0; x < dstW; x++ {
				t := taps[x]
				o0 := int(t.off0)
				o1 := int(t.off1)
				wx := t.wx
				iwx := 256 - wx
				dx := x * 4

				p00 := sRow0[o0 : o0+4 : o0+4]
				p01 := sRow0[o1 : o1+4 : o1+4]
				p10 := sRow1[o0 : o0+4 : o0+4]
				p11 := sRow1[o1 : o1+4 : o1+4]
				out := dRow[dx : dx+4 : dx+4]
				out[0] = byte(((uint32(p00[0])*iwx+uint32(p01[0])*wx)*iwy + (uint32(p10[0])*iwx+uint32(p11[0])*wx)*wy + 32768) >> 16)
				out[1] = byte(((uint32(p00[1])*iwx+uint32(p01[1])*wx)*iwy + (uint32(p10[1])*iwx+uint32(p11[1])*wx)*wy + 32768) >> 16)
				out[2] = byte(((uint32(p00[2])*iwx+uint32(p01[2])*wx)*iwy + (uint32(p10[2])*iwx+uint32(p11[2])*wx)*wy + 32768) >> 16)
				out[3] = byte(((uint32(p00[3])*iwx+uint32(p01[3])*wx)*iwy + (uint32(p10[3])*iwx+uint32(p11[3])*wx)*wy + 32768) >> 16)
			}
		}
	})
}

// changedRects compares cur with prev, both frames of the same size, and returns the rectangles to send: runs of changed tiles along each row of tiles, or the whole frame when prev is nil or most tiles changed. key is whether it is the whole frame.
func changedRects(prev, cur *image.RGBA) (rects []image.Rectangle, key bool) {
	b := cur.Bounds()
	if prev == nil || prev.Bounds() != b {
		return []image.Rectangle{b}, true
	}
	w, h := b.Dx(), b.Dy()
	cols, rows := (w+tileSize-1)/tileSize, (h+tileSize-1)/tileSize
	keyThreshold := keyShare * float64(cols*rows)
	contiguous := prev.Stride == cur.Stride && prev.Stride == w*4 && b.Min == (image.Point{})
	stride := cur.Stride

	// Fast parallel band+tile pass for contiguous frames up to 4096x4096 (64x64 tiles).
	// Probe band 0 first: when band 0 is heavily dirty (typical of scrolling/keyframes), stay
	// sequential so keyframe early-exit pays zero goroutine-launch overhead; otherwise fan out
	// remaining bands across workers so each dirty band's tile bitmask is resolved while hot in cache.
	if contiguous && len(cur.Pix) >= 2<<20 && rows >= 4 && rows <= 64 && cols <= 64 {
		pPix, cPix := prev.Pix, cur.Pix
		var bandMasks [64]uint64
		keyLimit := int32(math.Floor(keyThreshold))

		scanOneBand := func(ty int) (uint64, int) {
			y0 := ty * tileSize
			y1 := min(y0+tileSize, h)
			if bytes.Equal(pPix[y0*stride:y1*stride], cPix[y0*stride:y1*stride]) {
				return 0, 0
			}
			var mask uint64
			bandChanged := 0
			rowBase := y0 * stride
			for y := y0; y < y1; y++ {
				if !bytes.Equal(pPix[rowBase:rowBase+stride], cPix[rowBase:rowBase+stride]) {
					for tx := 0; tx < cols; tx++ {
						bit := uint64(1) << uint(tx)
						if mask&bit != 0 {
							continue
						}
						x0 := tx * tileSize
						x1 := min(x0+tileSize, w)
						off := x0 * 4
						rowBytes := (x1 - x0) * 4
						if !bytes.Equal(pPix[rowBase+off:rowBase+off+rowBytes], cPix[rowBase+off:rowBase+off+rowBytes]) {
							mask |= bit
							bandChanged++
						}
					}
					if bandChanged == cols {
						break
					}
				}
				rowBase += stride
			}
			return mask, bandChanged
		}

		mask0, changed0 := scanOneBand(0)
		bandMasks[0] = mask0
		if int32(changed0) > keyLimit {
			return []image.Rectangle{b}, true
		}

		var total int32
		if changed0 >= cols/2 {
			// Heavily dirty top band: scan remaining bands sequentially for fastest keyframe early-abort.
			total = int32(changed0)
			for ty := 1; ty < rows; ty++ {
				m, c := scanOneBand(ty)
				bandMasks[ty] = m
				total += int32(c)
				if total > keyLimit {
					return []image.Rectangle{b}, true
				}
			}
		} else {
			var totalChanged atomic.Int32
			if changed0 > 0 {
				totalChanged.Store(int32(changed0))
			}
			var keyAbort atomic.Bool
			workers := min(runtime.GOMAXPROCS(0), 6, rows-1)
			rem := rows - 1
			scanBandRange := func(start, end int) {
				for ty := start; ty < end; ty++ {
					if keyAbort.Load() {
						return
					}
					m, c := scanOneBand(ty)
					if c == 0 {
						continue
					}
					bandMasks[ty] = m
					if totalChanged.Add(int32(c)) > keyLimit {
						keyAbort.Store(true)
						return
					}
				}
			}
			var wg sync.WaitGroup
			wg.Add(workers - 1)
			for wk := 1; wk < workers; wk++ {
				s := 1 + wk*rem/workers
				e := 1 + (wk+1)*rem/workers
				go func(start, end int) {
					defer wg.Done()
					scanBandRange(start, end)
				}(s, e)
			}
			scanBandRange(1, 1+rem/workers)
			wg.Wait()
			if keyAbort.Load() {
				return []image.Rectangle{b}, true
			}
			total = totalChanged.Load()
		}

		if total == 0 {
			return nil, false
		}
		for ty := range rows {
			mask := bandMasks[ty]
			if mask == 0 {
				continue
			}
			y0 := ty * tileSize
			y1 := min(y0+tileSize, h)
			runStart := -1
			for tx := 0; tx <= cols; tx++ {
				if tx < cols && (mask&(uint64(1)<<uint(tx))) != 0 {
					if runStart < 0 {
						runStart = tx
					}
					continue
				}
				if runStart >= 0 {
					rects = append(rects, image.Rect(runStart*tileSize, y0, min(tx*tileSize, w), y1))
					runStart = -1
				}
			}
		}
		if len(rects) <= 1 {
			return rects, false
		}
		return mergeColumns(rects), false
	}

	changed := 0
	var tileMaskBuf [64]bool
	var tileMask []bool
	if cols <= len(tileMaskBuf) {
		tileMask = tileMaskBuf[:cols]
	} else {
		tileMask = make([]bool, cols)
	}

	for ty := range rows {
		y0 := ty * tileSize
		y1 := min(y0+tileSize, h)
		if contiguous {
			bandStart := y0 * stride
			bandEnd := y1 * stride
			if bytes.Equal(prev.Pix[bandStart:bandEnd], cur.Pix[bandStart:bandEnd]) {
				continue
			}
		}

		// Row-major single pass across the dirty band: cache-friendly sequential memory access.
		clear(tileMask)
		bandChanged := 0
		pPix, cPix := prev.Pix, cur.Pix
		pStride, cStride := prev.Stride, cur.Stride
		pRowBase := prev.PixOffset(b.Min.X, b.Min.Y+y0)
		cRowBase := cur.PixOffset(b.Min.X, b.Min.Y+y0)
		for y := y0; y < y1; y++ {
			if contiguous && bytes.Equal(pPix[pRowBase:pRowBase+stride], cPix[cRowBase:cRowBase+stride]) {
				pRowBase += pStride
				cRowBase += cStride
				continue
			}
			for tx := 0; tx < cols; tx++ {
				if tileMask[tx] {
					continue
				}
				x0 := tx * tileSize
				x1 := min(x0+tileSize, w)
				off := x0 * 4
				rowBytes := (x1 - x0) * 4
				if !bytes.Equal(pPix[pRowBase+off:pRowBase+off+rowBytes], cPix[cRowBase+off:cRowBase+off+rowBytes]) {
					tileMask[tx] = true
					bandChanged++
					if float64(changed+bandChanged) > keyThreshold {
						return []image.Rectangle{b}, true
					}
				}
			}
			if bandChanged == cols {
				break
			}
			pRowBase += pStride
			cRowBase += cStride
		}
		changed += bandChanged
		runStart := -1
		for tx := 0; tx <= cols; tx++ {
			if tx < cols && tileMask[tx] {
				if runStart < 0 {
					runStart = tx
				}
				continue
			}
			if runStart >= 0 {
				r := image.Rect(b.Min.X+runStart*tileSize, b.Min.Y+y0, b.Min.X+min(tx*tileSize, w), b.Min.Y+y1)
				rects = append(rects, r)
				runStart = -1
			}
		}
	}
	if len(rects) <= 1 {
		return rects, false
	}
	return mergeColumns(rects), false
}

// mergeColumns joins a run with the one right below it when they span the same columns, so a changed block becomes one rectangle rather than one per row of tiles.
func mergeColumns(rects []image.Rectangle) []image.Rectangle {
	out := rects[:0]
	for _, r := range rects {
		merged := false
		// Rects arrive in non-decreasing Min.Y order; scan backwards while candidates can still touch r.Min.Y.
		for i := len(out) - 1; i >= 0; i-- {
			if out[i].Max.Y < r.Min.Y {
				break
			}
			if out[i].Min.X == r.Min.X && out[i].Max.X == r.Max.X && out[i].Max.Y == r.Min.Y {
				out[i].Max.Y = r.Max.Y
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, r)
		}
	}
	return out
}

// encodeRects encodes each rectangle of frame as a JPEG at quality.
func encodeRects(frame *image.RGBA, rects []image.Rectangle, quality int) ([]protocol.RemoteDesktopRect, [][]byte, error) {
	n := len(rects)
	if n == 0 {
		return nil, nil, nil
	}
	out := make([]protocol.RemoteDesktopRect, n)
	jpegs := make([][]byte, n)
	opts := &jpeg.Options{Quality: quality}

	// Sequential fast path for single rect or tiny total area: encode into one pooled buffer.
	totalPixels := 0
	for i, r := range rects {
		out[i] = protocol.RemoteDesktopRect{X: r.Min.X, Y: r.Min.Y, W: r.Dx(), H: r.Dy()}
		totalPixels += r.Dx() * r.Dy()
	}
	if n == 1 || totalPixels < 64*64*4 {
		buf := jpegBufPool.Get().(*bytes.Buffer)
		defer putJPEGBuf(buf)
		buf.Reset()
		fw := flushableBuffer{buf}
		var offBuf [16]int
		offsets := offBuf[:0]
		if n+1 > len(offBuf) {
			offsets = make([]int, n+1)
		} else {
			offsets = offBuf[:n+1]
		}
		offsets[0] = 0
		var sub image.RGBA
		for i, r := range rects {
			ir := r.Intersect(frame.Rect)
			if ir.Empty() {
				sub = image.RGBA{}
			} else {
				sub = image.RGBA{Pix: frame.Pix[frame.PixOffset(ir.Min.X, ir.Min.Y):], Stride: frame.Stride, Rect: ir}
			}
			if err := jpeg.Encode(fw, &sub, opts); err != nil {
				return nil, nil, err
			}
			offsets[i+1] = buf.Len()
		}
		slab := bytes.Clone(buf.Bytes())
		for i := range n {
			jpegs[i] = slab[offsets[i]:offsets[i+1]]
		}
		return out, jpegs, nil
	}

	// Parallel JPEG encoding across dirty rectangles.
	workers := min(n, runtime.GOMAXPROCS(0))
	var (
		wg       sync.WaitGroup
		nextIdx  atomic.Int32
		errOnce  sync.Once
		firstErr error
	)
	runWorker := func() {
		buf := jpegBufPool.Get().(*bytes.Buffer)
		defer putJPEGBuf(buf)
		fw := flushableBuffer{buf}
		var sub image.RGBA
		for {
			idx := int(nextIdx.Add(1) - 1)
			if idx >= n {
				return
			}
			buf.Reset()
			ir := rects[idx].Intersect(frame.Rect)
			if ir.Empty() {
				sub = image.RGBA{}
			} else {
				sub = image.RGBA{Pix: frame.Pix[frame.PixOffset(ir.Min.X, ir.Min.Y):], Stride: frame.Stride, Rect: ir}
			}
			if err := jpeg.Encode(fw, &sub, opts); err != nil {
				errOnce.Do(func() { firstErr = err })
				return
			}
			jpegs[idx] = bytes.Clone(buf.Bytes())
		}
	}

	wg.Add(workers - 1)
	for w := 1; w < workers; w++ {
		go func() {
			defer wg.Done()
			runWorker()
		}()
	}
	runWorker()
	wg.Wait()
	if firstErr != nil {
		return nil, nil, firstErr
	}
	return out, jpegs, nil
}
