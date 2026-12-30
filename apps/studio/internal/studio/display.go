package studio

import (
	"fmt"
	"github.com/yldm-ai/kaji/packages/protocol"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/vector"
)

const (
	movieTileWidth  = 192
	movieTileHeight = 108
)

var (
	face7x13Mask = basicfont.Face7x13.Mask.(*image.Alpha)

	// rgba768x432Pool recycles temporary 768x432 work canvases across display sheet builds without retaining heap past GC.
	rgba768x432Pool = sync.Pool{
		New: func() any {
			return image.NewRGBA(image.Rect(0, 0, 768, 432))
		},
	}

	// Precomputed exact x/image/draw NearestNeighbor source indices for 768x432 -> movieTileWidth x movieTileHeight movie tiles:
	// sx = (2*dx + 1) * sw / (2*dw), sy = (2*dy + 1) * sh / (2*dh).
	nn768toTileX = func() [movieTileWidth]int {
		var t [movieTileWidth]int
		for dx := range t {
			t[dx] = int((2*uint64(dx)+1)*768/(2*movieTileWidth)) * 4
		}
		return t
	}()
	nn432toTileY = func() [movieTileHeight]int {
		var t [movieTileHeight]int
		for dy := range t {
			t[dy] = int((2*uint64(dy) + 1) * 432 / (2 * movieTileHeight))
		}
		return t
	}()
	degLabels = func() [movieFrames]string {
		var t [movieFrames]string
		for i := range t {
			t[i] = fmt.Sprintf("%03d DEG", i*360/movieFrames)
		}
		return t
	}()
)

// displayScratch holds per-worker temporary canvases and rasterizers reused across
// workstationDisplay builds within one scene preparation, with zero global retention.
type displayScratch struct {
	canvas    *image.RGBA
	tile      *image.RGBA
	save      *image.RGBA
	save2     *image.RGBA
	raster    *vector.Rasterizer
	alphaMask *image.Alpha
}

func (sc *displayScratch) getCanvas() *image.RGBA {
	if sc == nil {
		return image.NewRGBA(image.Rect(0, 0, 768, 432))
	}
	if sc.canvas == nil {
		sc.canvas = image.NewRGBA(image.Rect(0, 0, 768, 432))
	} else {
		clear(sc.canvas.Pix)
	}
	return sc.canvas
}

func (sc *displayScratch) getTile(w, h int) *image.RGBA {
	need := w * h * 4
	if sc == nil {
		return image.NewRGBA(image.Rect(0, 0, w, h))
	}
	if sc.tile == nil || cap(sc.tile.Pix) < need {
		sc.tile = image.NewRGBA(image.Rect(0, 0, w, h))
		return sc.tile
	}
	sc.tile.Pix = sc.tile.Pix[:need]
	sc.tile.Stride = w * 4
	sc.tile.Rect = image.Rect(0, 0, w, h)
	return sc.tile
}

func (sc *displayScratch) getSave(slot **image.RGBA, r image.Rectangle) *image.RGBA {
	w, h := r.Dx(), r.Dy()
	need := w * h * 4
	if sc == nil || slot == nil {
		return image.NewRGBA(r)
	}
	img := *slot
	if img == nil || cap(img.Pix) < need {
		img = image.NewRGBA(r)
		*slot = img
		return img
	}
	img.Pix = img.Pix[:need]
	img.Stride = w * 4
	img.Rect = r
	return img
}

func (sc *displayScratch) getRaster() *vector.Rasterizer {
	if sc == nil {
		return vector.NewRasterizer(0, 0)
	}
	if sc.raster == nil {
		sc.raster = vector.NewRasterizer(0, 0)
	}
	return sc.raster
}

func (sc *displayScratch) getAlphaMask(w, h int) *image.Alpha {
	need := w * h
	if sc == nil {
		return image.NewAlpha(image.Rect(0, 0, w, h))
	}
	if sc.alphaMask == nil || cap(sc.alphaMask.Pix) < need {
		sc.alphaMask = image.NewAlpha(image.Rect(0, 0, w, h))
		return sc.alphaMask
	}
	sc.alphaMask.Pix = sc.alphaMask.Pix[:need]
	sc.alphaMask.Stride = w
	sc.alphaMask.Rect = image.Rect(0, 0, w, h)
	return sc.alphaMask
}

// scaleRGBA4x1Region downscales RGBA by an exact 4:1 factor in both axes, matching
// xdraw.ApproxBiLinear.Scale bit-for-bit on dst region [dx0, dx1) x [dy0, dy1)
// placed at (dstX, dstY), reading from src offset (srcX, srcY).
func scaleRGBA4x1Region(dst *image.RGBA, dstX, dstY int, src *image.RGBA, srcX, srcY, dx0, dy0, dx1, dy1 int) {
	dPix, dStride := dst.Pix, dst.Stride
	sPix, sStride := src.Pix, src.Stride
	dMinX, dMinY := dst.Rect.Min.X, dst.Rect.Min.Y
	sMinX, sMinY := src.Rect.Min.X, src.Rect.Min.Y
	for dy := dy0; dy < dy1; dy++ {
		sy0 := srcY + dy*4 + 1 - sMinY
		row0 := sPix[sy0*sStride:]
		row1 := sPix[(sy0+1)*sStride:]
		dOff := (dstY+dy-dMinY)*dStride + (dstX+dx0-dMinX)*4
		sxOff := (srcX + dx0*4 + 1 - sMinX) * 4
		for dx := dx0; dx < dx1; dx++ {
			r := uint32(row0[sxOff]) + uint32(row0[sxOff+4]) + uint32(row1[sxOff]) + uint32(row1[sxOff+4])
			g := uint32(row0[sxOff+1]) + uint32(row0[sxOff+5]) + uint32(row1[sxOff+1]) + uint32(row1[sxOff+5])
			b := uint32(row0[sxOff+2]) + uint32(row0[sxOff+6]) + uint32(row1[sxOff+2]) + uint32(row1[sxOff+6])
			a := uint32(row0[sxOff+3]) + uint32(row0[sxOff+7]) + uint32(row1[sxOff+3]) + uint32(row1[sxOff+7])
			dPix[dOff] = uint8((r * 257) >> 10)
			dPix[dOff+1] = uint8((g * 257) >> 10)
			dPix[dOff+2] = uint8((b * 257) >> 10)
			dPix[dOff+3] = uint8((a * 257) >> 10)
			dOff += 4
			sxOff += 16
		}
	}
}

// scaleRGBA3x1Region downscales RGBA by an exact 3:1 factor in both axes, matching
// xdraw.ApproxBiLinear.Scale bit-for-bit on dst region [dx0, dx1) x [dy0, dy1)
// placed at (dstX, dstY). At 3:1, ApproxBiLinear samples the exact center pixel (3*dx+1, 3*dy+1).
func scaleRGBA3x1Region(dst *image.RGBA, dstX, dstY int, src *image.RGBA, dx0, dy0, dx1, dy1 int) {
	dPix, dStride := dst.Pix, dst.Stride
	sPix, sStride := src.Pix, src.Stride
	dMinX, dMinY := dst.Rect.Min.X, dst.Rect.Min.Y
	sMinX, sMinY := src.Rect.Min.X, src.Rect.Min.Y
	for dy := dy0; dy < dy1; dy++ {
		sRow := sPix[(dy*3+1-sMinY)*sStride:]
		dOff := (dstY+dy-dMinY)*dStride + (dstX+dx0-dMinX)*4
		sxOff := (dx0*3 + 1 - sMinX) * 4
		for dx := dx0; dx < dx1; dx++ {
			dPix[dOff] = sRow[sxOff]
			dPix[dOff+1] = sRow[sxOff+1]
			dPix[dOff+2] = sRow[sxOff+2]
			dPix[dOff+3] = sRow[sxOff+3]
			dOff += 4
			sxOff += 12
		}
	}
}

// scaleRGBA3to2 downscales a 3k x 3m RGBA image to 2k x 2m, matching xdraw.ApproxBiLinear.Scale bit-for-bit.
func scaleRGBA3to2(dst, src *image.RGBA) {
	dw, dh := dst.Rect.Dx(), dst.Rect.Dy()
	dPix, dStride := dst.Pix, dst.Stride
	sPix, sStride := src.Pix, src.Stride
	for dy := range dh {
		var sy0 int
		var wy0, wy1 uint32
		if dy&1 == 0 {
			sy0 = (dy >> 1) * 3
			wy0, wy1 = 3, 1
		} else {
			sy0 = (dy>>1)*3 + 1
			wy0, wy1 = 1, 3
		}
		row0 := sPix[sy0*sStride:]
		row1 := sPix[(sy0+1)*sStride:]
		dOff := dy * dStride
		for dx := 0; dx < dw; dx += 2 {
			sx := (dx >> 1) * 3 * 4
			// Even dx: sx0=3k, sx1=3k+1, wx0=3, wx1=1
			w00, w10, w01, w11 := wy0*3, wy0*1, wy1*3, wy1*1
			dPix[dOff+0] = uint8(((uint32(row0[sx+0])*w00 + uint32(row0[sx+4])*w10 + uint32(row1[sx+0])*w01 + uint32(row1[sx+4])*w11) * 257) >> 12)
			dPix[dOff+1] = uint8(((uint32(row0[sx+1])*w00 + uint32(row0[sx+5])*w10 + uint32(row1[sx+1])*w01 + uint32(row1[sx+5])*w11) * 257) >> 12)
			dPix[dOff+2] = uint8(((uint32(row0[sx+2])*w00 + uint32(row0[sx+6])*w10 + uint32(row1[sx+2])*w01 + uint32(row1[sx+6])*w11) * 257) >> 12)
			dPix[dOff+3] = uint8(((uint32(row0[sx+3])*w00 + uint32(row0[sx+7])*w10 + uint32(row1[sx+3])*w01 + uint32(row1[sx+7])*w11) * 257) >> 12)
			// Odd dx+1: sx0=3k+1, sx1=3k+2, wx0=1, wx1=3
			w00, w10, w01, w11 = wy0*1, wy0*3, wy1*1, wy1*3
			dPix[dOff+4] = uint8(((uint32(row0[sx+4])*w00 + uint32(row0[sx+8])*w10 + uint32(row1[sx+4])*w01 + uint32(row1[sx+8])*w11) * 257) >> 12)
			dPix[dOff+5] = uint8(((uint32(row0[sx+5])*w00 + uint32(row0[sx+9])*w10 + uint32(row1[sx+5])*w01 + uint32(row1[sx+9])*w11) * 257) >> 12)
			dPix[dOff+6] = uint8(((uint32(row0[sx+6])*w00 + uint32(row0[sx+10])*w10 + uint32(row1[sx+6])*w01 + uint32(row1[sx+10])*w11) * 257) >> 12)
			dPix[dOff+7] = uint8(((uint32(row0[sx+7])*w00 + uint32(row0[sx+11])*w10 + uint32(row1[sx+7])*w01 + uint32(row1[sx+11])*w11) * 257) >> 12)
			dOff += 8
		}
	}
}

func fillRGBARectClipped(img *image.RGBA, clip image.Rectangle, x, y, w, h, rgb int) {
	x0, y0 := max(clip.Min.X, x), max(clip.Min.Y, y)
	x1, y1 := min(clip.Max.X, x+w), min(clip.Max.Y, y+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	b := img.Bounds()
	r, g, bl := uint8(rgb>>16), uint8(rgb>>8), uint8(rgb)
	stride := img.Stride
	pix := img.Pix
	// Fill first row, then copy it across subsequent rows.
	firstRow := pix[(y0-b.Min.Y)*stride+(x0-b.Min.X)*4 : (y0-b.Min.Y)*stride+(x1-b.Min.X)*4]
	for i := 0; i < len(firstRow); i += 4 {
		firstRow[i], firstRow[i+1], firstRow[i+2], firstRow[i+3] = r, g, bl, 255
	}
	for yy := y0 + 1; yy < y1; yy++ {
		dstRow := pix[(yy-b.Min.Y)*stride+(x0-b.Min.X)*4 : (yy-b.Min.Y)*stride+(x1-b.Min.X)*4]
		copy(dstRow, firstRow)
	}
}

func fillRGBARect(img *image.RGBA, x, y, w, h, rgb int) {
	fillRGBARectClipped(img, img.Bounds(), x, y, w, h, rgb)
}

// drawBasicLabel draws str directly onto img using basicfont.Face7x13 scaled by an integer factor,
// matching font.Drawer + xdraw.NearestNeighbor.Scale(..., draw.Over) bit-for-bit with zero allocations.
func drawBasicLabel(img *image.RGBA, x, y, scale, rgb int, str string) {
	if len(str) == 0 || scale <= 0 {
		return
	}
	b := img.Bounds()
	if y >= b.Max.Y || y+13*scale <= b.Min.Y || x >= b.Max.X || x+7*len(str)*scale <= b.Min.X {
		return
	}
	rCol, gCol, bCol := uint8(rgb>>16), uint8(rgb>>8), uint8(rgb)
	pix := img.Pix
	stride := img.Stride
	mPix := face7x13Mask.Pix
	mStride := face7x13Mask.Stride
	cx := 0
	for _, r := range str {
		glyphIdx := 95
		if r >= 0x20 && r < 0x7f {
			glyphIdx = int(r - 0x20)
		}
		gx0 := x + cx*scale
		cx += 7
		if gx0 >= b.Max.X {
			break
		}
		if gx0+6*scale <= b.Min.X {
			continue
		}
		baseRow := glyphIdx * 13
		for gy := range 13 {
			dy0 := y + gy*scale
			dy1 := dy0 + scale
			if dy1 <= b.Min.Y || dy0 >= b.Max.Y {
				continue
			}
			if dy0 < b.Min.Y {
				dy0 = b.Min.Y
			}
			if dy1 > b.Max.Y {
				dy1 = b.Max.Y
			}
			mRow := mPix[(baseRow+gy)*mStride:]
			for gx := range 6 {
				if mRow[gx] == 0 {
					continue
				}
				dx0 := gx0 + gx*scale
				dx1 := dx0 + scale
				if dx1 <= b.Min.X || dx0 >= b.Max.X {
					continue
				}
				if dx0 < b.Min.X {
					dx0 = b.Min.X
				}
				if dx1 > b.Max.X {
					dx1 = b.Max.X
				}
				for yy := dy0; yy < dy1; yy++ {
					off := (yy-b.Min.Y)*stride + (dx0-b.Min.X)*4
					for xx := dx0; xx < dx1; xx++ {
						pix[off] = rCol
						pix[off+1] = gCol
						pix[off+2] = bCol
						pix[off+3] = 255
						off += 4
					}
				}
			}
		}
	}
}

func restoreRGBARect(dst, src *image.RGBA, r image.Rectangle) {
	r = r.Intersect(dst.Bounds()).Intersect(src.Bounds())
	if r.Empty() {
		return
	}
	wBytes := r.Dx() * 4
	dMinX, dMinY := dst.Rect.Min.X, dst.Rect.Min.Y
	sMinX, sMinY := src.Rect.Min.X, src.Rect.Min.Y
	for yy := r.Min.Y; yy < r.Max.Y; yy++ {
		dOff := (yy-dMinY)*dst.Stride + (r.Min.X-dMinX)*4
		sOff := (yy-sMinY)*src.Stride + (r.Min.X-sMinX)*4
		copy(dst.Pix[dOff:dOff+wBytes], src.Pix[sOff:sOff+wBytes])
	}
}

func copyMovieTile(sheet *image.RGBA, tileX, tileY int, tile *image.RGBA) {
	const rowBytes = movieTileWidth * 4
	for dy := range movieTileHeight {
		dOff := (tileY+dy)*sheet.Stride + tileX*4
		sOff := dy * tile.Stride
		copy(sheet.Pix[dOff:dOff+rowBytes], tile.Pix[sOff:sOff+rowBytes])
	}
}

func scaleNN768x432ToMovieTile(dst *image.RGBA, dstX, dstY int, src *image.RGBA) {
	scaleNN768x432ToMovieTileRegion(dst, dstX, dstY, src, 0, 0, movieTileWidth, movieTileHeight)
}

// scaleNN768x432ToMovieTileRegion scales destination sub-rect [dx0, dx1) x [dy0, dy1) using precomputed
// exact NearestNeighbor coordinates, avoiding divisions and untouched background work.
func scaleNN768x432ToMovieTileRegion(dst *image.RGBA, dstX, dstY int, src *image.RGBA, dx0, dy0, dx1, dy1 int) {
	dPix := dst.Pix
	dStride := dst.Stride
	sPix := src.Pix
	sStride := src.Stride
	for dy := dy0; dy < dy1; dy++ {
		sRow := sPix[nn432toTileY[dy]*sStride:]
		dOff := (dstY+dy)*dStride + (dstX+dx0)*4
		for dx := dx0; dx < dx1; dx++ {
			sxOff := nn768toTileX[dx]
			dPix[dOff] = sRow[sxOff]
			dPix[dOff+1] = sRow[sxOff+1]
			dPix[dOff+2] = sRow[sxOff+2]
			dPix[dOff+3] = sRow[sxOff+3]
			dOff += 4
		}
	}
}

// dstBoundsForSrc768x432 returns the inclusive-exclusive destination tile pixel range [dx0, dx1) x [dy0, dy1)
// whose NearestNeighbor samples fall inside srcRect.
func dstBoundsForSrc768x432(srcRect image.Rectangle) (dx0, dy0, dx1, dy1 int) {
	dx0, dx1 = movieTileWidth, 0
	for dx, sxOff := range nn768toTileX {
		sx := sxOff >> 2
		if sx >= srcRect.Min.X && sx < srcRect.Max.X {
			if dx < dx0 {
				dx0 = dx
			}
			dx1 = dx + 1
		}
	}
	dy0, dy1 = movieTileHeight, 0
	for dy, sy := range nn432toTileY {
		if sy >= srcRect.Min.Y && sy < srcRect.Max.Y {
			if dy < dy0 {
				dy0 = dy
			}
			dy1 = dy + 1
		}
	}
	return dx0, dy0, dx1, dy1
}

// Atlas rows keep status changes on the existing per-draw UV path without rebuilding GPU textures.
var displayPhases = [...]string{"STANDBY", "PLANNING", "BUILDING", "REVIEWING", "REVIEW", "ACTION"}

func displayRow(kind string, c Crew, accepted int) int {
	return displayRowKindPtr(strings.TrimPrefix(kind, "studio-"), &c, accepted)
}

func displayRowKind(kind string, c Crew, accepted int) int {
	return displayRowKindPtr(kind, &c, accepted)
}

func displayRowKindPtr(kind string, c *Crew, accepted int) int {
	switch kind {
	case "wall1", "support":
		return c.Headcount()
	case "wall2", "product", "milestones":
		return accepted
	}
	if c.NeedsYou {
		return 5
	}
	switch c.Phase {
	case "planning":
		return 1
	case "building":
		return 2
	case "reviewing":
		return 3
	case "review":
		return 4
	}
	return 0
}

func getRGBA768x432() *image.RGBA {
	img := rgba768x432Pool.Get().(*image.RGBA)
	clear(img.Pix)
	return img
}

func putRGBA768x432(img *image.RGBA) {
	if img != nil && img.Rect == image.Rect(0, 0, 768, 432) && len(img.Pix) == 768*432*4 {
		rgba768x432Pool.Put(img)
	}
}

func copyRectToNewRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(src.Bounds())
	dst := image.NewRGBA(r)
	restoreRGBARect(dst, src, r)
	return dst
}

// displayFrame draws one frame of a screen program for a company type. A game studio shows its character art and playtests; another type draws its own program for the slots companyFrame covers, its own skyline beside the status rows, and shares the rest (mixing desk, code editor). Only the game studio reads art.
func displayFrame(company, kind string, art map[string]image.Image, frame int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 768, 432))
	return displayFrameInto(img, company, kind, art, frame)
}

func displayFrameInto(img *image.RGBA, company, kind string, art map[string]image.Image, frame int) *image.RGBA {
	return displayFrameIntoWith(img, company, kind, art, frame, nil)
}

func displayFrameIntoWith(img *image.RGBA, company, kind string, art map[string]image.Image, frame int, sc *displayScratch) *image.RGBA {
	heroes := [...]string{"ken", "luna", "mira", "pilot", "scout", "maker"}
	hero := heroes[frame/4%len(heroes)]
	if !gameKind(company) && companyFrame(company, kind, newSketch(img, company), frame) {
		return img
	}
	const navy, slate, white, muted, cyan, green, gold, coral = 0x101626, 0x202b43, 0xf2f4fc, 0x96aec8, 0x65c9ff, 0x62e5c1, 0xffca79, 0xff8392
	rect := func(x, y, w, h, c int) { fillRGBARect(img, x, y, w, h, c) }
	label := func(x, y, s, c int, str string) { drawBasicLabel(img, x, y, s, c, str) }
	portrait := func(id string, x, y, w, h int) {
		src := art[id]
		if src == nil {
			return
		}
		crop := src.Bounds()
		if crop.Dx()*h > crop.Dy()*w {
			dx := (crop.Dx() - crop.Dy()*w/h) / 2
			crop.Min.X += dx
			crop.Max.X -= dx
		} else {
			crop.Max.Y = crop.Min.Y + crop.Dx()*h/w
		}
		op := draw.Over
		if _, opaque := src.(*image.YCbCr); opaque {
			op = draw.Src
		}
		xdraw.ApproxBiLinear.Scale(img, image.Rect(x, y, x+w, y+h), src, crop, op, nil)
	}
	rect(0, 0, 768, 432, navy)
	rect(0, 0, 768, 38, slate)
	label(17, 6, 2, white, "YLDM")
	label(651, 7, 2, cyan, "STUDIO")
	switch kind {
	case "audio":
		label(132, 7, 2, white, "MIX   /   DEMO   48 kHz")
		for i, track := range []string{"DIALOG", "FOLEY", "AMBIENCE", "SCORE"} {
			y := 60 + i*84
			c := []int{cyan, gold, green, coral}[i]
			label(16, y+18, 2, c, track)
			rect(154, y, 584, 74, slate)
			for j := range 190 {
				h := 2 + ((j*43+i*21)%31)*((j+37*i)%29)/29
				rect(162+j*3, y+37-h, 2, h*2, c)
			}
		}
		for track := range 4 {
			level := int(16 + 12*math.Sin(float64(frame)*math.Pi*8/movieFrames+float64(track)*2))
			for j := range level {
				tone := green
				if j > 21 {
					tone = gold
				}
				rect(18+4*j, 120+track*84, 3, 6, tone)
			}
		}
		rect(162+frame*568/movieFrames, 47, 4, 353, white)
		rect(157+frame*568/movieFrames, 43, 14, 9, white)
	case "play":
		portrait("harbor", 0, 0, 768, 432)
		portrait("party-"+hero, 410+frame%4*7, 13, 236, 413)
		rect(16, 250, 405, 116, navy)
		label(33, 258, 6, white, "STARPORT")
		label(35, 333, 2, gold, "PLAYTEST   /   START")
	case "print-mira", "print-ken", "print-luna":
		id := strings.TrimPrefix(kind, "print-")
		rect(0, 0, 768, 432, 0xffe8c9)
		if src := art["party-"+id]; src != nil {
			xdraw.ApproxBiLinear.Scale(img, image.Rect(0, 0, 768, 432), src, src.Bounds(), draw.Over, nil)
		}
	case "lineup":
		label(143, 6, 2, white, "STARPORT    /    CHARACTER LINEUP")
		for i, id := range []string{"mira", "pilot", "ken", "luna", "scout", "maker"} {
			x := 10 + i*126
			if frame/4 == i {
				rect(x, 365, 117, 5, cyan)
			}
			rect(x, 51, 117, 314, 0xe7ded5)
			portrait("party-"+id, x, 51, 117, 314)
			label(x+16, 380, 2, gold, strings.ToUpper(id))
		}
	case "engineering", "security", "ops":
		files := [...]string{"camera.go", "walk.go", "office.go", "player.go", "models", "sound"}
		if !gameKind(company) {
			files = companyFiles(company)
		}
		label(180, 7, 2, white, fmt.Sprintf("%-17s%-14s+", files[0], files[1]))
		rect(176, 35, 134, 3, cyan)
		rect(0, 38, 157, 362, 0x161f32)
		for i, name := range []string{"EXPLORER", "v studio", "  " + files[0], "  " + files[2], "  " + files[3], "  " + files[1], "> " + files[4], "> " + files[5]} {
			if i == 2 {
				rect(0, 53+29*i, 157, 28, 0x304367)
			}
			label(12, 60+29*i, 1, muted, name)
		}
		for i, line := range []string{"package studio", "", "func (w *world) turn(dx float32) {", "    w.orbit = wrap(w.orbit + dx)", "}", "", "func wrap(a float32) float32 {", "    for a > math.Pi {", "        a -= 2 * math.Pi", "    }", "    return a", "}"} {
			label(172, 56+28*i, 1, muted, fmt.Sprintf("%2d", i+1))
			x := 201
			for _, word := range strings.Split(line, " ") {
				c := white
				switch word {
				case "package", "func", "for", "return":
					c = 0xd99ffa
				case "float32", "wrap(a", "turn(dx":
					c = green
				case "math.Pi", "2":
					c = gold
				}
				if word != "" {
					label(x, 49+28*i, 2, c, word)
				}
				x += (len(word) + 1) * 14
			}
		}
		line := frame % 12
		if frame < 12 {
			rect(165, 75+line*28, 600, max(0, 321-line*28), navy)
		}
		rect(541, 51+line*28, 8, 20, white)
		rect(164, 47+28*line, 3, 26, cyan)
		rect(201, 74+line*28, 90+line*9, 2, green)
		rect(0, 398, 768, 34, 0x245b86)
		label(14, 402, 2, white, fmt.Sprintf("DEMO       Go     UTF-8           Ln %02d", line+1))
	case "marketing":
		label(155, 6, 2, white, "STARPORT  /  GEM TURNTABLE")
		for i := range 16 {
			rect(10+i*36, 46, 1, 338, slate)
		}
		for i := range 10 {
			rect(0, 54+i*36, 564, 1, slate)
		}
		label(604, 98, 2, cyan, "PREVIEW")
		label(606, 177, 2, white, degLabel(frame))
		drawGem(img, frame)
	case "design", "gallery", "launch", "meeting":
		label(160, 6, 2, white, "STARPORT    /    CHARACTER ART")
		if kind == "meeting" {
			portrait("party-"+hero, 0, 38, 246, 394)
			portrait("party-"+heroes[(frame/4+1)%6], 522, 38, 246, 394)
			label(288, 126, 4, gold, "STARPORT")
			label(306, 204, 2, white, "ART PREVIEW")
			label(320, 287, 2, cyan, fmt.Sprintf("%02d  /  06", frame/4+1))
			break
		}
		rect(0, 38, 66, 394, slate)
		for i, t := range []string{"+", "T", "/", "O", "#", "A"} {
			label(23, 66+i*53, 2, muted, t)
		}
		id := "guide-luna"
		if kind == "gallery" {
			id = "guide-ken"
		}
		zoom := frame % 4 * 6
		portrait(id, 74, 47, 242, 374)
		portrait("party-"+hero, 324-zoom/2, 47, 206+zoom, 374)
		rect(544, 258+frame%4*37, 4, 31, green)
		label(550, 55, 2, white, "PALETTE")
		for i, c := range []int{gold, coral, cyan, green, 0xc3aeff, 0x355c91} {
			rect(552+i%3*63, 104+i/3*40, 55, 34, c)
		}
		label(550, 221, 2, white, "LAYERS")
		for i, t := range []string{"Highlights", "Linework", "Uniform", "Background"} {
			label(550, 263+i*37, 2, muted, "+ "+t)
		}
	case "wall3", "wall5":
		team := []string{"party-ken", "party-mira", "party-scout"}
		if kind == "wall5" {
			team = []string{"party-luna", "party-pilot", "party-maker"}
		}
		portrait("harbor", 0, 0, 768, 432)
		for i := range team {
			portrait(team[(i+frame/8)%3], i*247+33, 10, 204, 420)
		}
	case "lobby":
		portrait("harbor", 0, 0, 768, 216)
		rect(0, 0, 326, 216, navy)
		label(29, 23, 5, cyan, "YLDM")
		label(29, 96, 4, white, "STARPORT")
		label(30, 165, 2, gold, strings.ToUpper(hero))
		portrait("party-"+hero, 480+frame%4*6, 0, 119, 216)
	case "device":
		portrait("harbor", 0, 0, 284, 432)
		portrait("party-"+hero, 30, 40, 224, 339)
		rect(0, 0, 284, 40, navy)
		label(18, 6, 2, cyan, "DEVICE PREVIEW")
		rect(0, 378, 284, 54, navy)
		label(20, 385, 3, white, strings.ToUpper(hero))
	case "wall4":
		portrait("harbor", 0, 0, 768, 432)
		portrait("party-"+hero, 385+frame%4*11, 12, 300, 407)
		rect(0, 374, 768, 58, navy)
		label(32, 383, 3, gold, "YLDM    /    STARPORT")
		label(555, 385, 2, white, strings.ToUpper(hero))
	default:
		title := "DEPARTMENT"
		id, pan := "guide-ken", .3
		if kind == "wall1" || kind == "support" {
			title = "ON DUTY"
			id, pan = "guide-mira", .05
		}
		if kind == "wall2" || kind == "product" || kind == "milestones" {
			title = "APPROVED"
			id, pan = "guide-luna", .95
		}
		if kind == "data" {
			id, pan = "harbor", .6
			title = "WORKFLOW"
		}
		if kind == "build" {
			title = "BUILD TEAM"
			rect(0, 0, 768, 432, navy)
			label(28, 24, 3, cyan, "YLDM   /   R&D")
			if version := core.App().Version; version != "" {
				label(28, 350, 3, muted, "KAJI  "+version)
			}
		} else if gameKind(company) {
			portrait(id, 405, 0, 363, 432)
		} else {
			// Another company type shows its own skyline where the game studio shows a guide, each panel a different stretch of it.
			newSketch(img, company).backdrop(405, 0, 363, 432, pan)
		}
		label(28, 96, 4, muted, title)
		rect(30, 168, 330, 3, slate)
		rows := atlasRows(kind)
		const statusWidth = 256
		cell := min(144, 2048/rows)
		pages := image.NewRGBA(image.Rect(0, 0, statusWidth, cell*rows))
		source := img.Bounds()
		if kind == "build" {
			source.Max.X = 432
		}
		// Scale the static base once into a single tile, and only re-scale the dirty band per row.
		baseTile := sc.getTile(statusWidth, cell)
		exact3x1 := kind != "build" && source.Dx() == statusWidth*3 && source.Dy() == cell*3
		if exact3x1 {
			scaleRGBA3x1Region(baseTile, 0, 0, img, 0, 0, statusWidth, cell)
		} else {
			xdraw.ApproxBiLinear.Scale(baseTile, baseTile.Bounds(), img, source, draw.Src, nil)
		}
		dirtyRect := image.Rect(24, 190, 384, 368)
		if kind == "build" {
			dirtyRect = image.Rect(24, 190, 432, 286)
		}
		// Compute tight destination Y band whose ApproxBiLinear taps can overlap dirtyRect.
		dy0 := max(0, (dirtyRect.Min.Y*cell)/source.Dy()-1)
		dy1 := min(cell, (dirtyRect.Max.Y*cell+source.Dy()-1)/source.Dy()+2)
		var dirtySave *image.RGBA
		if sc != nil {
			dirtySave = sc.getSave(&sc.save, dirtyRect)
			restoreRGBARect(dirtySave, img, dirtyRect)
		} else {
			dirtySave = copyRectToNewRGBA(img, dirtyRect)
		}
		rowBytes := statusWidth * 4
		for n := range rows {
			if n > 0 {
				restoreRGBARect(img, dirtySave, dirtyRect)
			}
			status := displayPhases[n%len(displayPhases)]
			tone := []int{cyan, gold, green, cyan, gold, coral}[n%len(displayPhases)]
			if title == "ON DUTY" || title == "APPROVED" {
				count, total := n, 4
				if title == "APPROVED" && n > 4 {
					count, total = n-5, len(protocol.StudioCycle)
				}
				label(32, 194, 6, white, fmt.Sprintf("%d / %d", min(total, count), total))
				for k := range total {
					c := slate
					if k < count {
						c = green
					}
					rect(32+330*k/total, 343, 330/total-6, 12, c)
				}
			} else {
				if kind == "build" {
					label(28, 194, 6, tone, status)
				} else {
					label(28, 204, 5, tone, status)
					label(32, 335, 2, muted, "YLDM  /  PROJECT")
				}
			}
			// Copy pre-scaled static tile, then overwrite only the dirty band.
			for dy := range cell {
				dOff := (cell*n + dy) * pages.Stride
				sOff := dy * baseTile.Stride
				copy(pages.Pix[dOff:dOff+rowBytes], baseTile.Pix[sOff:sOff+rowBytes])
			}
			if kind == "build" {
				sub := pages.SubImage(image.Rect(0, cell*n+dy0, statusWidth, cell*n+dy1)).(*image.RGBA)
				xdraw.ApproxBiLinear.Scale(sub, image.Rect(0, cell*n, statusWidth, cell*(n+1)), img, source, draw.Src, nil)
			} else if exact3x1 {
				scaleRGBA3x1Region(pages, 0, cell*n, img, 8, dy0, statusWidth/2, dy1)
			} else {
				// 384/768 == 128/256 exactly, keeping the right portrait/skyline half bit-identical to full-frame scaling.
				sub := pages.SubImage(image.Rect(0, cell*n+dy0, statusWidth/2, cell*n+dy1)).(*image.RGBA)
				xdraw.ApproxBiLinear.Scale(sub, image.Rect(0, cell*n, statusWidth/2, cell*(n+1)), img, image.Rect(0, 0, 384, 432), draw.Src, nil)
			}
		}
		img = pages
	}
	return img
}

// movieFrames at the movieRate frames a second of setDisplayFrameKind make a film of two seconds.
const (
	movieFrames  = 30
	movieColumns = 6
	movieRate    = 15
)

func degLabel(frame int) string {
	if frame >= 0 && frame < len(degLabels) {
		return degLabels[frame]
	}
	return fmt.Sprintf("%03d DEG", frame*360/movieFrames)
}

func reel(kind string) bool {
	switch kind {
	case "device", "audio", "play", "engineering", "security", "ops", "lineup", "design", "gallery", "marketing", "launch", "meeting", "wall3", "wall4", "wall5", "lobby":
		return true
	}
	return false
}

// Keep the studio overlays stationary while the flight path loops through the harbor.
func flightFilm(kind string, art map[string]image.Image) image.Image {
	return flightFilmWith(kind, art, nil)
}

func flightFilmWith(kind string, art map[string]image.Image, sc *displayScratch) image.Image {
	const width = movieTileWidth
	height := movieTileHeight
	scratch := sc.getCanvas()
	base := displayFrameIntoWith(scratch, protocol.StudioKindGame, kind, art, 0, sc)
	crop := base.Bounds()
	left := 0
	if kind == "lobby" {
		crop.Max.Y = 216
		height = movieTileHeight / 2
		left = 326 * width / 768
	}
	bg := sc.getTile(width, height)
	scaleRGBA4x1Region(bg, 0, 0, base, 0, 0, 0, 0, width, height)
	sheet := image.NewRGBA(image.Rect(0, 0, width*movieColumns, height*(movieFrames/movieColumns)))
	trailColor := color.RGBA{49, 95, 98, 130}
	rowBytes := width * 4
	sPix, sStride := sheet.Pix, sheet.Stride
	bgPix, bgStride := bg.Pix, bg.Stride
	for i := range movieFrames {
		ox, oy := i%movieColumns*width, i/movieColumns*height
		for dy := range height {
			dOff := (oy+dy)*sStride + ox*4
			sOff := dy * bgStride
			copy(sPix[dOff:dOff+rowBytes], bgPix[sOff:sOff+rowBytes])
		}
		// Parallax trails move at two depths behind the shuttle.
		for j := range 16 {
			x := left + (j*53+i*(1+j%2)*(width-left)/movieFrames)%(width-left)
			y := 5 + (j*31)%(height/2)
			x1 := min(width, x+3+j%5)
			if y < height && x < x1 {
				blendRGBARect(sheet, ox+x, oy+y, x1-x, 1, trailColor)
			}
		}
		x := left - 15 + i*(width-left+60)/movieFrames
		y := height/3 + int(float32(height)*.17*sin(2*math.Pi*float32(i)/movieFrames))
		for j, line := range [8]string{"           ##", "          ###", "        ######", "    +++####@@###", " +++++############", "    +++########", "          ###", "           ##"} {
			py := y + j
			if py < 0 || py >= height {
				continue
			}
			rowOff := (oy + py) * sStride
			for k := 0; k < len(line); k++ {
				c := line[k]
				px := x + k
				if c == ' ' || px < left || px >= width {
					continue
				}
				var r, g, b uint8 = 255, 248, 220
				switch c {
				case '+':
					r, g, b = 72, 216, 255
				case '@':
					r, g, b = 15, 62, 92
				case '#':
					if j > 4 {
						r, g, b = 235, 145, 49
					}
				}
				off := rowOff + (ox+px)*4
				sPix[off], sPix[off+1], sPix[off+2], sPix[off+3] = r, g, b, 255
			}
		}
	}
	return sheet
}

func blendRGBARect(img *image.RGBA, x, y, w, h int, c color.RGBA) {
	b := img.Bounds()
	x0, y0 := max(b.Min.X, x), max(b.Min.Y, y)
	x1, y1 := min(b.Max.X, x+w), min(b.Max.Y, y+h)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	sr, sg, sb, sa := uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	invA := 255 - sa
	stride := img.Stride
	pix := img.Pix
	for yy := y0; yy < y1; yy++ {
		off := (yy-b.Min.Y)*stride + (x0-b.Min.X)*4
		for xx := x0; xx < x1; xx++ {
			dr, dg, db, da := uint32(pix[off]), uint32(pix[off+1]), uint32(pix[off+2]), uint32(pix[off+3])
			pix[off] = uint8((sr*255 + dr*invA + 127) / 255)
			pix[off+1] = uint8((sg*255 + dg*invA + 127) / 255)
			pix[off+2] = uint8((sb*255 + db*invA + 127) / 255)
			pix[off+3] = uint8((sa*255 + da*invA + 127) / 255)
			off += 4
		}
	}
}

// buildAudioSheet builds the audio mixing movie sheet by pre-scaling the static base tile once
// and updating only the VU meter and playhead dirty regions per frame.
func buildAudioSheet() *image.RGBA {
	return buildAudioSheetWith(nil)
}

func buildAudioSheetWith(sc *displayScratch) *image.RGBA {
	const width, height = movieTileWidth, movieTileHeight
	const navy, slate, white, cyan, green, gold, coral = 0x101626, 0x202b43, 0xf2f4fc, 0x65c9ff, 0x62e5c1, 0xffca79, 0xff8392
	var buf *image.RGBA
	if sc != nil {
		buf = sc.getCanvas()
	} else {
		buf = getRGBA768x432()
		defer putRGBA768x432(buf)
	}
	fillRGBARect(buf, 0, 0, 768, 432, navy)
	fillRGBARect(buf, 0, 0, 768, 38, slate)
	drawBasicLabel(buf, 17, 6, 2, white, "YLDM")
	drawBasicLabel(buf, 651, 7, 2, cyan, "STUDIO")
	drawBasicLabel(buf, 132, 7, 2, white, "MIX   /   DEMO   48 kHz")
	trackColors := [4]int{cyan, gold, green, coral}
	for i, track := range [4]string{"DIALOG", "FOLEY", "AMBIENCE", "SCORE"} {
		y := 60 + i*84
		c := trackColors[i]
		drawBasicLabel(buf, 16, y+18, 2, c, track)
		fillRGBARect(buf, 154, y, 584, 74, slate)
		for j := range 190 {
			h := 2 + ((j*43+i*21)%31)*((j+37*i)%29)/29
			fillRGBARect(buf, 162+j*3, y+37-h, 2, h*2, c)
		}
	}
	baseTile := sc.getTile(width, height)
	scaleNN768x432ToMovieTile(baseTile, 0, 0, buf)

	vuRect := image.Rect(18, 120, 18+4*29, 120+3*84+6)
	vuDX0, vuDY0, vuDX1, vuDY1 := dstBoundsForSrc768x432(vuRect)
	var vuSave, headSave *image.RGBA
	if sc != nil {
		vuSave = sc.getSave(&sc.save, vuRect)
		restoreRGBARect(vuSave, buf, vuRect)
		headSave = sc.getSave(&sc.save2, image.Rect(0, 0, 14, 357))
	} else {
		vuSave = copyRectToNewRGBA(buf, vuRect)
		headSave = image.NewRGBA(image.Rect(0, 0, 14, 357))
	}

	sheet := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
	for i := range movieFrames {
		if i > 0 {
			restoreRGBARect(buf, vuSave, vuRect)
		}
		for track := range 4 {
			level := int(16 + 12*math.Sin(float64(i)*math.Pi*8/movieFrames+float64(track)*2))
			for j := range level {
				tone := green
				if j > 21 {
					tone = gold
				}
				fillRGBARect(buf, 18+4*j, 120+track*84, 3, 6, tone)
			}
		}
		headX := 157 + i*568/movieFrames
		headRect := image.Rect(headX, 43, headX+14, 400)
		// Save only the 14x357 strip under the playhead before drawing, then restore right after scaling.
		headSave.Rect = headRect
		restoreRGBARect(headSave, buf, headRect)
		fillRGBARect(buf, 162+i*568/movieFrames, 47, 4, 353, white)
		fillRGBARect(buf, headX, 43, 14, 9, white)

		x, y := i%movieColumns*width, i/movieColumns*height
		copyMovieTile(sheet, x, y, baseTile)
		scaleNN768x432ToMovieTileRegion(sheet, x, y, buf, vuDX0, vuDY0, vuDX1, vuDY1)
		hDX0, hDY0, hDX1, hDY1 := dstBoundsForSrc768x432(headRect)
		scaleNN768x432ToMovieTileRegion(sheet, x, y, buf, hDX0, hDY0, hDX1, hDY1)
		restoreRGBARect(buf, headSave, headRect)
	}
	return sheet
}

// buildMarketingSheet builds the game-studio gem turntable movie sheet by pre-scaling the static grid once
// and only updating the gem and angle-readout dirty regions per frame.
func buildMarketingSheet() *image.RGBA {
	return buildMarketingSheetWith(nil)
}

func buildMarketingSheetWith(sc *displayScratch) *image.RGBA {
	const width, height = movieTileWidth, movieTileHeight
	const navy, slate, white, cyan = 0x101626, 0x202b43, 0xf2f4fc, 0x65c9ff
	var buf *image.RGBA
	if sc != nil {
		buf = sc.getCanvas()
	} else {
		buf = getRGBA768x432()
		defer putRGBA768x432(buf)
	}
	fillRGBARect(buf, 0, 0, 768, 432, navy)
	fillRGBARect(buf, 0, 0, 768, 38, slate)
	drawBasicLabel(buf, 17, 6, 2, white, "YLDM")
	drawBasicLabel(buf, 651, 7, 2, cyan, "STUDIO")
	drawBasicLabel(buf, 155, 6, 2, white, "STARPORT  /  GEM TURNTABLE")
	for i := range 16 {
		fillRGBARect(buf, 10+i*36, 46, 1, 338, slate)
	}
	for i := range 10 {
		fillRGBARect(buf, 0, 54+i*36, 564, 1, slate)
	}
	drawBasicLabel(buf, 604, 98, 2, cyan, "PREVIEW")

	baseTile := sc.getTile(width, height)
	scaleNN768x432ToMovieTile(baseTile, 0, 0, buf)

	gemRect := image.Rect(134, 45, 434, 395)
	degRect := image.Rect(606, 177, 606+2*7*7, 177+2*14)
	gDX0, gDY0, gDX1, gDY1 := dstBoundsForSrc768x432(gemRect)
	dDX0, dDY0, dDX1, dDY1 := dstBoundsForSrc768x432(degRect)
	var gemSave, degSave *image.RGBA
	if sc != nil {
		gemSave = sc.getSave(&sc.save, gemRect)
		restoreRGBARect(gemSave, buf, gemRect)
		degSave = sc.getSave(&sc.save2, degRect)
		restoreRGBARect(degSave, buf, degRect)
	} else {
		gemSave = copyRectToNewRGBA(buf, gemRect)
		degSave = copyRectToNewRGBA(buf, degRect)
	}

	raster := sc.getRaster()
	var localMask displayScratch
	maskScratch := sc
	if maskScratch == nil {
		maskScratch = &localMask
	}
	sheet := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
	for i := range movieFrames {
		if i > 0 {
			restoreRGBARect(buf, gemSave, gemRect)
			restoreRGBARect(buf, degSave, degRect)
		}
		drawBasicLabel(buf, 606, 177, 2, white, degLabel(i))
		drawGemWith(buf, i, raster, maskScratch)
		x, y := i%movieColumns*width, i/movieColumns*height
		copyMovieTile(sheet, x, y, baseTile)
		scaleNN768x432ToMovieTileRegion(sheet, x, y, buf, gDX0, gDY0, gDX1, gDY1)
		scaleNN768x432ToMovieTileRegion(sheet, x, y, buf, dDX0, dDY0, dDX1, dDY1)
	}
	return sheet
}

// buildCompanyMarketingSheet builds the marketing movie sheet for non-game companies
// without allocating per-frame full-size 768x432 buffers.
func buildCompanyMarketingSheet(company string) *image.RGBA {
	return buildCompanyMarketingSheetWith(company, nil)
}

func buildCompanyMarketingSheetWith(company string, sc *displayScratch) *image.RGBA {
	const width, height = movieTileWidth, movieTileHeight
	sheet := image.NewRGBA(image.Rect(0, 0, movieColumns*width, movieFrames/movieColumns*height))
	if company == protocol.StudioKindContent {
		var canvas *image.RGBA
		if sc != nil {
			canvas = sc.getCanvas()
		} else {
			canvas = getRGBA768x432()
			defer putRGBA768x432(canvas)
		}
		s := newSketch(canvas, company)
		for i := range movieFrames {
			contentFrame("marketing", s, i)
			x, y := i%movieColumns*width, i/movieColumns*height
			scaleNN768x432ToMovieTile(sheet, x, y, canvas)
		}
		return sheet
	}
	// Software and agency marketing screens have a completely static left panel;
	// only the right turntable card and degree readout change across frames.
	var buf *image.RGBA
	if sc != nil {
		buf = sc.getCanvas()
	} else {
		buf = getRGBA768x432()
		defer putRGBA768x432(buf)
	}
	bs := newSketch(buf, company)
	if company == protocol.StudioKindAgency {
		bs.header("SOCIAL   /   CAMPAIGN")
		for k := range 9 {
			x, y := 24+k%3*172, 50+k/3*124
			if k%2 == 0 {
				bs.backdrop(x, y, 160, 114, float64(k)/8)
			} else {
				bs.rect(x, y, 160, 114, []int{scrCoral, scrGold, scrBlue, scrGreen}[k/2%4])
				bs.rect(x+16, y+40, 110, 14, scrPaper)
			}
		}
	} else {
		bs.header("LANDING PAGE   /   BUILDER")
		bs.rect(24, 52, 520, 360, 0xe9eef7)
		bs.rect(24, 52, 520, 150, scrBlue)
		bs.rect(48, 84, 280, 22, scrWhite)
		bs.rect(48, 118, 210, 12, 0xb9c6da)
		bs.rect(48, 150, 120, 34, scrGold)
		for k := range 3 {
			bs.rect(48+k*166, 224, 150, 160, 0xffffff)
			bs.disc(float32(78+k*166), 256, 16, []int{scrCyan, scrGreen, scrCoral}[k])
			bs.lines(62+k*166, 290, 120, 4, 20, 0xb9c6da, k)
		}
	}
	bs.label(604, 98, 2, scrCyan, "PREVIEW")

	baseTile := sc.getTile(width, height)
	scaleNN768x432ToMovieTile(baseTile, 0, 0, buf)

	turnRect := image.Rect(595, 175, 730, 365)
	tDX0, tDY0, tDX1, tDY1 := dstBoundsForSrc768x432(turnRect)
	var turnSave *image.RGBA
	if sc != nil {
		turnSave = sc.getSave(&sc.save, turnRect)
		restoreRGBARect(turnSave, buf, turnRect)
	} else {
		turnSave = copyRectToNewRGBA(buf, turnRect)
	}

	s := newSketch(buf, company)
	for i := range movieFrames {
		if i > 0 {
			restoreRGBARect(buf, turnSave, turnRect)
		}
		if company == protocol.StudioKindAgency {
			turn(s, i, func(w int, front bool) {
				c := scrCoral
				if !front {
					c = scrGold
				}
				s.rect(660-w/2, 200, w, 160, c)
				s.rect(660-w/2, 190, w, 10, scrPaper)
			})
		} else {
			turn(s, i, func(w int, front bool) {
				s.rect(660-w/2, 210, w, 150, 0x2a3550)
				if front {
					s.rect(660-w/2+6, 218, max(0, w-12), 134, scrCyan)
				}
			})
		}
		x, y := i%movieColumns*width, i/movieColumns*height
		copyMovieTile(sheet, x, y, baseTile)
		scaleNN768x432ToMovieTileRegion(sheet, x, y, buf, tDX0, tDY0, tDX1, tDY1)
	}
	return sheet
}

const (
	staticDisplayWidth  = 512
	staticDisplayHeight = 288
)

// workstationDisplay is the texture of one screen program for a company type. The texture keeps the slot's name and layout (movie sheet, panned image or status rows) for every type, so setDisplayFrame and the live feeds animate it the same way.
func workstationDisplay(company, kind string, art map[string]image.Image) *scenemodel.Texture {
	return workstationDisplayWith(company, kind, art, nil)
}

func workstationDisplayWith(company, kind string, art map[string]image.Image, sc *displayScratch) *scenemodel.Texture {
	tex := &scenemodel.Texture{Name: "studio-" + kind, Mipmaps: true}
	switch kind {
	case "lobby", "play", "wall4":
		if !gameKind(company) {
			tex.Image = companyFilmWith(company, kind, sc)
			break
		}
		tex.Image = flightFilmWith(kind, art, sc)
	case "audio":
		tex.Image = buildAudioSheetWith(sc)
	case "marketing":
		if gameKind(company) {
			tex.Image = buildMarketingSheetWith(sc)
			break
		}
		tex.Image = buildCompanyMarketingSheetWith(company, sc)
	case "engineering", "ops", "security":
		canvas := sc.getCanvas()
		displayFrameIntoWith(canvas, company, kind, art, 12, sc)
		out := image.NewRGBA(image.Rect(0, 0, staticDisplayWidth, staticDisplayHeight))
		scaleRGBA3to2(out, canvas)
		tex.Image = out
	case "print-mira", "print-ken", "print-luna":
		if gameKind(company) {
			out := image.NewRGBA(image.Rect(0, 0, staticDisplayWidth, staticDisplayHeight))
			fillRGBARect(out, 0, 0, staticDisplayWidth, staticDisplayHeight, 0xffe8c9)
			if src := art["party-"+strings.TrimPrefix(kind, "print-")]; src != nil {
				xdraw.ApproxBiLinear.Scale(out, out.Bounds(), src, src.Bounds(), draw.Over, nil)
			}
			tex.Image = out
			break
		}
		canvas := sc.getCanvas()
		displayFrameIntoWith(canvas, company, kind, art, 0, sc)
		out := image.NewRGBA(image.Rect(0, 0, staticDisplayWidth, staticDisplayHeight))
		scaleRGBA3to2(out, canvas)
		tex.Image = out
	default:
		// Status atlases return a freshly allocated pages sheet and discard the 768x432 base canvas.
		switch kind {
		case "wall0", "wall1", "wall2", "data", "build", "milestones", "review", "support", "product":
			canvas := sc.getCanvas()
			tex.Image = displayFrameIntoWith(canvas, company, kind, art, 0, sc)
		case "device":
			canvas := sc.getCanvas()
			displayFrameIntoWith(canvas, company, kind, art, 0, sc)
			rect := image.Rect(0, 0, 284, 432)
			out := image.NewRGBA(rect)
			restoreRGBARect(out, canvas, rect)
			tex.Image = out
		default:
			canvas := sc.getCanvas()
			displayFrameIntoWith(canvas, company, kind, art, 0, sc)
			out := image.NewRGBA(image.Rect(0, 0, staticDisplayWidth, staticDisplayHeight))
			scaleRGBA3to2(out, canvas)
			tex.Image = out
		}
	}
	return tex
}

func atlasRows(kind string) int {
	switch kind {
	case "wall2", "product", "milestones":
		return 5 + len(protocol.StudioCycle) + 1
	}
	return len(displayPhases)
}

func setDisplayFrame(m *scenemodel.Material, row int, elapsed float32) {
	setDisplayFrameKind(m, strings.TrimPrefix(m.BaseColorTexture.Name, "studio-"), row, elapsed)
}

func setDisplayFrameKind(m *scenemodel.Material, kind string, row int, elapsed float32) {
	uv := &m.UVTransform
	switch {
	case kind == "audio" || kind == "marketing" || kind == "lobby" || kind == "play" || kind == "wall4":
		const rows = movieFrames / movieColumns
		i := int(elapsed*movieRate) % movieFrames
		uv.Scale = [2]float32{1.0 / movieColumns, 1.0 / rows}
		uv.Offset = [2]float32{float32(i%movieColumns) / movieColumns, float32(i/movieColumns) / rows}
	case reel(kind):
		x, y := float32(.045), float32(.045)
		switch kind {
		case "engineering", "security", "ops":
			x, y = 0, .08
		case "wall3", "wall5":
			x, y = .25, .12
		}
		uv.Scale = [2]float32{1 - x, 1 - y}
		uv.Offset = [2]float32{x * (.5 + .5*sin(elapsed*.71)), y * (.5 - .5*cos(elapsed*.91))}
	default:
		uv.Scale = [2]float32{1, 1.0 / float32(atlasRows(kind))}
		uv.Offset = [2]float32{0, float32(row) / float32(atlasRows(kind))}
	}
}

func drawGem(dst *image.RGBA, frame int) {
	drawGemWith(dst, frame, vector.NewRasterizer(0, 0), nil)
}

func drawGemWith(dst *image.RGBA, frame int, raster *vector.Rasterizer, sc *displayScratch) {
	var localScratch displayScratch
	if sc == nil {
		sc = &localScratch
	}
	var ring [7][2]float32
	for i := range 6 {
		angle := 2 * math.Pi * (float64(frame)/movieFrames + float64(i)/6)
		ring[i] = [2]float32{284 + 136*float32(math.Sin(angle)), 191 + 39*float32(math.Cos(angle))}
	}
	ring[6] = ring[0]
	gemClip := image.Rect(134, 45, 434, 395)
	dPix, dStride := dst.Pix, dst.Stride
	dMinX, dMinY := dst.Rect.Min.X, dst.Rect.Min.Y
	for i := range 6 {
		a, b := ring[i], ring[i+1]
		for j, y := range [2]float32{62, 387} {
			if ((b[0]-a[0])*(y-a[1])-(b[1]-a[1])*(284-a[0]) > 0) != (j == 1) {
				continue
			}
			minX := min(a[0], b[0], 284)
			maxX := max(a[0], b[0], 284)
			minY := min(a[1], b[1], y)
			maxY := max(a[1], b[1], y)
			tb := image.Rect(
				int(math.Floor(float64(minX))),
				int(math.Floor(float64(minY))),
				int(math.Ceil(float64(maxX))),
				int(math.Ceil(float64(maxY))),
			).Intersect(gemClip)
			if tb.Empty() {
				continue
			}
			tw, th := tb.Dx(), tb.Dy()
			ox, oy := float32(tb.Min.X), float32(tb.Min.Y)
			raster.Reset(tw, th)
			raster.DrawOp = draw.Src
			raster.MoveTo(a[0]-ox, a[1]-oy)
			raster.LineTo(b[0]-ox, b[1]-oy)
			raster.LineTo(284-ox, y-oy)
			raster.ClosePath()
			mask := sc.getAlphaMask(tw, th)
			// Rasterizing into an *image.Alpha with DrawOp=Src hits x/image/vector's SIMD fast path
			// instead of scalar per-pixel divisions in rasterizeDstRGBASrcUniformOpOver.
			raster.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
			v := uint8(45 + int(b[0]-a[0]+136)/2)
			var sr, sg, sb uint8 = v / 2, v, 239
			if j == 0 {
				sr, sg, sb = v, 215, 255
			}
			if i == 2 {
				sr, sg, sb = 255, v, 90
			}
			sr32, sg32, sb32 := uint32(sr), uint32(sg), uint32(sb)
			mPix := mask.Pix
			for dy := range th {
				mRow := mPix[dy*tw : (dy+1)*tw]
				dOff := (tb.Min.Y+dy-dMinY)*dStride + (tb.Min.X-dMinX)*4
				for _, ma := range mRow {
					if ma == 0 {
						dOff += 4
						continue
					}
					if ma == 255 {
						dPix[dOff] = sr
						dPix[dOff+1] = sg
						dPix[dOff+2] = sb
						dPix[dOff+3] = 255
						dOff += 4
						continue
					}
					a32 := uint32(ma)
					invA := 255 - a32
					dPix[dOff] = uint8((sr32*a32 + uint32(dPix[dOff])*invA + 127) / 255)
					dPix[dOff+1] = uint8((sg32*a32 + uint32(dPix[dOff+1])*invA + 127) / 255)
					dPix[dOff+2] = uint8((sb32*a32 + uint32(dPix[dOff+2])*invA + 127) / 255)
					dPix[dOff+3] = 255
					dOff += 4
				}
			}
		}
	}
}
