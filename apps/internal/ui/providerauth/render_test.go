//go:build !js

package providerauth

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

var (
	fontOnce    sync.Once
	regularFont *opentype.Font
	boldFont    *opentype.Font
)

func loadTestFonts() {
	fontOnce.Do(func() {
		regularFont, _ = opentype.Parse(goregular.TTF)
		boldFont, _ = opentype.Parse(gobold.TTF)
	})
}

func makeFace(bold bool, sizePx float64) font.Face {
	loadTestFonts()
	f := regularFont
	if bold && boldFont != nil {
		f = boldFont
	}
	if f == nil {
		return nil
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    sizePx,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil
	}
	return face
}

func coreToRGBA(c core.Color, alphaScale float64) color.NRGBA {
	if c == 0 || c == core.Transparent {
		return color.NRGBA{}
	}
	u := uint32(c & 0xffffffff)
	r := uint8((u >> 24) & 0xff)
	g := uint8((u >> 16) & 0xff)
	b := uint8((u >> 8) & 0xff)
	a := uint8(u & 0xff)
	af := float64(a) * alphaScale
	if af < 0 {
		af = 0
	}
	if af > 255 {
		af = 255
	}
	return color.NRGBA{
		R: r,
		G: g,
		B: b,
		A: uint8(math.Round(af)),
	}
}

func blendPixel(img *image.RGBA, x, y int, src color.NRGBA, cov float64) {
	if cov <= 0 || src.A == 0 {
		return
	}
	if !image.Pt(x, y).In(img.Bounds()) {
		return
	}
	sa := (float64(src.A) / 255.0) * cov
	if sa <= 0 {
		return
	}
	if sa > 1 {
		sa = 1
	}
	off := img.PixOffset(x, y)
	dr := float64(img.Pix[off+0])
	dg := float64(img.Pix[off+1])
	db := float64(img.Pix[off+2])
	da := float64(img.Pix[off+3]) / 255.0

	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	inv := 1 - sa
	img.Pix[off+0] = uint8(math.Round((float64(src.R)*sa + dr*da*inv) / outA))
	img.Pix[off+1] = uint8(math.Round((float64(src.G)*sa + dg*da*inv) / outA))
	img.Pix[off+2] = uint8(math.Round((float64(src.B)*sa + db*da*inv) / outA))
	img.Pix[off+3] = uint8(math.Round(outA * 255.0))
}

func roundRectSDF(px, py, cx, cy, hw, hh, r float64) float64 {
	dx := math.Abs(px-cx) - (hw - r)
	dy := math.Abs(py-cy) - (hh - r)
	ox := math.Max(dx, 0)
	oy := math.Max(dy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(dx, dy), 0) - r
}

func fillRoundRect(img *image.RGBA, clip image.Rectangle, x, y, w, h, r float64, c color.NRGBA) {
	if w <= 0 || h <= 0 || c.A == 0 {
		return
	}
	r = math.Min(r, math.Min(w, h)/2)
	if r < 0 {
		r = 0
	}
	cx, cy := x+w/2, y+h/2
	hw, hh := w/2, h/2
	minX := max(clip.Min.X, int(math.Floor(x-1)))
	maxX := min(clip.Max.X, int(math.Ceil(x+w+1)))
	minY := max(clip.Min.Y, int(math.Floor(y-1)))
	maxY := min(clip.Max.Y, int(math.Ceil(y+h+1)))
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			d := roundRectSDF(float64(px)+0.5, float64(py)+0.5, cx, cy, hw, hh, r)
			cov := clamp01(0.5 - d)
			if cov > 0 {
				blendPixel(img, px, py, c, cov)
			}
		}
	}
}

func strokeRoundRect(img *image.RGBA, clip image.Rectangle, x, y, w, h, r, strokeW float64, c color.NRGBA) {
	if w <= 0 || h <= 0 || strokeW <= 0 || c.A == 0 {
		return
	}
	r = math.Min(r, math.Min(w, h)/2)
	if r < 0 {
		r = 0
	}
	cx, cy := x+w/2, y+h/2
	hw, hh := w/2, h/2
	minX := max(clip.Min.X, int(math.Floor(x-strokeW-1)))
	maxX := min(clip.Max.X, int(math.Ceil(x+w+strokeW+1)))
	minY := max(clip.Min.Y, int(math.Floor(y-strokeW-1)))
	maxY := min(clip.Max.Y, int(math.Ceil(y+h+strokeW+1)))
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			d := roundRectSDF(float64(px)+0.5, float64(py)+0.5, cx, cy, hw, hh, r)
			outer := clamp01(0.5 - d)
			inner := clamp01(0.5 - (d + strokeW))
			cov := outer - inner
			if cov > 0 {
				blendPixel(img, px, py, c, cov)
			}
		}
	}
}

func applyFrostedGlass(img *image.RGBA, clip image.Rectangle, x, y, w, h, r float64, dark bool) {
	if w <= 0 || h <= 0 {
		return
	}
	// Softly blur existing pixels inside the glass pill bounds to represent frosted Liquid Glass.
	r = math.Min(r, math.Min(w, h)/2)
	cx, cy := x+w/2, y+h/2
	hw, hh := w/2, h/2
	minX := max(clip.Min.X, int(math.Floor(x)))
	maxX := min(clip.Max.X, int(math.Ceil(x+w)))
	minY := max(clip.Min.Y, int(math.Floor(y)))
	maxY := min(clip.Max.Y, int(math.Ceil(y+h)))
	if minX >= maxX || minY >= maxY {
		return
	}
	snap := image.NewRGBA(image.Rect(minX, minY, maxX, maxY))
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			snap.SetRGBA(px, py, img.RGBAAt(px, py))
		}
	}
	const rad = 4
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			d := roundRectSDF(float64(px)+0.5, float64(py)+0.5, cx, cy, hw, hh, r)
			cov := clamp01(0.5 - d)
			if cov <= 0 {
				continue
			}
			var sr, sg, sb, cnt float64
			for dy := -rad; dy <= rad; dy += 2 {
				sy := min(max(py+dy, minY), maxY-1)
				for dx := -rad; dx <= rad; dx += 2 {
					sx := min(max(px+dx, minX), maxX-1)
					p := snap.RGBAAt(sx, sy)
					sr += float64(p.R)
					sg += float64(p.G)
					sb += float64(p.B)
					cnt++
				}
			}
			avg := color.NRGBA{
				R: uint8(sr / cnt),
				G: uint8(sg / cnt),
				B: uint8(sb / cnt),
				A: 255,
			}
			blendPixel(img, px, py, avg, cov*0.85)
		}
	}
	// Specular top rim highlight characteristic of Liquid Glass.
	rim := color.NRGBA{R: 255, G: 255, B: 255, A: 140}
	if dark {
		rim = color.NRGBA{R: 255, G: 255, B: 255, A: 55}
	}
	strokeRoundRect(img, clip, x+1, y+1, w-2, h-2, math.Max(0, r-1), 1.5, rim)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func drawTextBlock(img *image.RGBA, clip image.Rectangle, x, y, w, h float64, text string, face font.Face, col color.NRGBA, align core.TextAlign, lineHeightPx float64, maxLines int) {
	if face == nil || text == "" || col.A == 0 || w <= 0 || h <= 0 {
		return
	}
	metrics := face.Metrics()
	ascent := float64(metrics.Ascent) / 64.0
	descent := float64(metrics.Descent) / 64.0
	lineH := lineHeightPx
	if lineH <= 0 {
		lineH = (ascent + descent) * 1.28
	}

	// Word-wrap to fit w.
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		cur := words[0]
		for _, word := range words[1:] {
			cand := cur + " " + word
			adv := float64(font.MeasureString(face, cand)) / 64.0
			if adv <= w+3 {
				cur = cand
			} else {
				lines = append(lines, cur)
				cur = word
			}
		}
		lines = append(lines, cur)
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		last := lines[maxLines-1]
		for len(last) > 1 && float64(font.MeasureString(face, last+"…"))/64.0 > w+2 {
			runes := []rune(last)
			last = strings.TrimRight(string(runes[:len(runes)-1]), " ,")
		}
		lines[maxLines-1] = last + "…"
	}

	totalH := float64(len(lines)) * lineH
	startY := y
	if totalH < h {
		startY = y + (h-totalH)/2
	}
	drawer := &font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(col),
		Face: face,
	}
	for i, line := range lines {
		lineW := float64(font.MeasureString(face, line)) / 64.0
		lx := x
		switch align {
		case core.TextAlignCenter:
			lx = x + (w-lineW)/2
		case core.TextAlignEnd:
			lx = x + (w - lineW)
		}
		by := startY + float64(i)*lineH + ascent
		if by-ascent > float64(clip.Max.Y) {
			break
		}
		// Render into clipped bounds using a sub-image if needed.
		sub := img.SubImage(clip).(*image.RGBA)
		drawer.Dst = sub
		drawer.Dot = fixed.Point26_6{
			X: fixed.Int26_6(math.Round(lx * 64)),
			Y: fixed.Int26_6(math.Round(by * 64)),
		}
		drawer.DrawString(line)
	}
}

func drawSegmentAA(img *image.RGBA, clip image.Rectangle, x0, y0, x1, y1, width float64, c color.NRGBA) {
	if c.A == 0 || width <= 0 {
		return
	}
	half := width / 2.0
	minX := max(clip.Min.X, int(math.Floor(math.Min(x0, x1)-half-1)))
	maxX := min(clip.Max.X, int(math.Ceil(math.Max(x0, x1)+half+1)))
	minY := max(clip.Min.Y, int(math.Floor(math.Min(y0, y1)-half-1)))
	maxY := min(clip.Max.Y, int(math.Ceil(math.Max(y0, y1)+half+1)))
	dx, dy := x1-x0, y1-y0
	lenSq := dx*dx + dy*dy
	for py := minY; py < maxY; py++ {
		for px := minX; px < maxX; px++ {
			fx, fy := float64(px)+0.5, float64(py)+0.5
			t := 0.0
			if lenSq > 1e-6 {
				t = clamp01(((fx-x0)*dx + (fy-y0)*dy) / lenSq)
			}
			dist := math.Hypot(fx-(x0+t*dx), fy-(y0+t*dy))
			cov := clamp01(half + 0.5 - dist)
			if cov > 0 {
				blendPixel(img, px, py, c, cov)
			}
		}
	}
}

func renderCanvasOps(img *image.RGBA, clip image.Rectangle, v *nsgotest.View, frame core.Bounds, scale float64, alpha float64) {
	if len(v.Ops) == 0 {
		return
	}
	type xform struct{ tx, ty, sx, sy float64 }
	cur := xform{tx: float64(frame.Origin.X) * scale, ty: float64(frame.Origin.Y) * scale, sx: scale, sy: scale}
	var stack []xform
	strokeCol := color.NRGBA{R: 120, G: 120, B: 120, A: 255}
	fillCol := color.NRGBA{}
	lineW := 2.0

	type pt struct{ x, y float64 }
	var subpaths [][]pt
	var curPath []pt
	txPt := func(x, y float64) pt {
		return pt{cur.tx + x*cur.sx, cur.ty + y*cur.sy}
	}

	const (
		kSave        = 1
		kRestore     = 2
		kTranslate   = 3
		kScale       = 4
		kBeginPath   = 6
		kMoveTo      = 7
		kLineTo      = 8
		kQuadTo      = 9
		kCubicTo     = 10
		kArc         = 11
		kRect        = 12
		kRoundRect   = 13
		kEllipse     = 14
		kClosePath   = 15
		kFill        = 16
		kStroke      = 17
		kFillColor   = 19
		kStrokeColor = 20
		kLineWidth   = 21
	)

	flushSub := func() {
		if len(curPath) > 0 {
			subpaths = append(subpaths, curPath)
			curPath = nil
		}
	}

	for _, op := range v.Ops {
		switch uint8(op.Kind) {
		case kSave:
			stack = append(stack, cur)
		case kRestore:
			if len(stack) > 0 {
				cur = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
			}
		case kTranslate:
			cur.tx += float64(op.X) * cur.sx
			cur.ty += float64(op.Y) * cur.sy
		case kScale:
			cur.sx *= float64(op.X)
			cur.sy *= float64(op.Y)
		case kBeginPath:
			subpaths = nil
			curPath = nil
		case kMoveTo:
			flushSub()
			curPath = append(curPath, txPt(float64(op.X), float64(op.Y)))
		case kLineTo:
			curPath = append(curPath, txPt(float64(op.X), float64(op.Y)))
		case kQuadTo:
			if len(curPath) > 0 {
				p0 := curPath[len(curPath)-1]
				p1 := txPt(float64(op.X1), float64(op.Y1))
				p2 := txPt(float64(op.X), float64(op.Y))
				for i := 1; i <= 8; i++ {
					t := float64(i) / 8.0
					u := 1 - t
					curPath = append(curPath, pt{
						x: u*u*p0.x + 2*u*t*p1.x + t*t*p2.x,
						y: u*u*p0.y + 2*u*t*p1.y + t*t*p2.y,
					})
				}
			}
		case kCubicTo:
			if len(curPath) > 0 {
				p0 := curPath[len(curPath)-1]
				p1 := txPt(float64(op.X1), float64(op.Y1))
				p2 := txPt(float64(op.X2), float64(op.Y2))
				p3 := txPt(float64(op.X), float64(op.Y))
				for i := 1; i <= 10; i++ {
					t := float64(i) / 10.0
					u := 1 - t
					curPath = append(curPath, pt{
						x: u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
						y: u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y,
					})
				}
			}
		case kArc:
			cx, cy, r := float64(op.X), float64(op.Y), float64(op.X1)
			a0, a1 := float64(op.Y1), float64(op.X2)
			steps := 16
			for i := 0; i <= steps; i++ {
				a := a0 + (a1-a0)*float64(i)/float64(steps)
				curPath = append(curPath, txPt(cx+math.Cos(a)*r, cy+math.Sin(a)*r))
			}
		case kEllipse:
			flushSub()
			cx, cy, rx, ry := float64(op.X), float64(op.Y), float64(op.X1), float64(op.Y1)
			if ry == 0 {
				ry = rx
			}
			const steps = 20
			for i := 0; i <= steps; i++ {
				a := 2 * math.Pi * float64(i) / float64(steps)
				curPath = append(curPath, txPt(cx+math.Cos(a)*rx, cy+math.Sin(a)*ry))
			}
		case kRect, kRoundRect:
			flushSub()
			x, y, w, h := float64(op.X), float64(op.Y), float64(op.W), float64(op.H)
			curPath = append(curPath, txPt(x, y), txPt(x+w, y), txPt(x+w, y+h), txPt(x, y+h), txPt(x, y))
		case kClosePath:
			if len(curPath) > 1 {
				curPath = append(curPath, curPath[0])
			}
			flushSub()
		case kFillColor:
			fillCol = coreToRGBA(op.Color, alpha)
		case kStrokeColor:
			strokeCol = coreToRGBA(op.Color, alpha)
		case kLineWidth:
			lineW = float64(op.W)
		case kStroke:
			flushSub()
			wPx := math.Max(1.4, lineW*math.Min(math.Abs(cur.sx), math.Abs(cur.sy)))
			for _, sp := range subpaths {
				for i := 1; i < len(sp); i++ {
					drawSegmentAA(img, clip, sp[i-1].x, sp[i-1].y, sp[i].x, sp[i].y, wPx, strokeCol)
				}
			}
		case kFill:
			flushSub()
			// For small icon dot fills, paint bounding circle.
			if fillCol.A > 0 {
				for _, sp := range subpaths {
					if len(sp) == 0 {
						continue
					}
					minX, maxX := sp[0].x, sp[0].x
					minY, maxY := sp[0].y, sp[0].y
					for _, p := range sp[1:] {
						minX = math.Min(minX, p.x)
						maxX = math.Max(maxX, p.x)
						minY = math.Min(minY, p.y)
						maxY = math.Max(maxY, p.y)
					}
					fillRoundRect(img, clip, minX, minY, math.Max(2, maxX-minX), math.Max(2, maxY-minY), math.Max(maxX-minX, maxY-minY)/2, fillCol)
				}
			}
		}
	}
}

func renderPhoneStatusBar(img *image.RGBA, widthPt, heightPt, scale float64, dark bool) {
	fg := color.NRGBA{R: 18, G: 18, B: 20, A: 245}
	island := color.NRGBA{R: 14, G: 14, B: 16, A: 255}
	homeBar := color.NRGBA{R: 20, G: 20, B: 24, A: 180}
	if dark {
		fg = color.NRGBA{R: 245, G: 245, B: 247, A: 245}
		island = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
		homeBar = color.NRGBA{R: 245, G: 245, B: 247, A: 170}
	}
	clip := img.Bounds()

	// Dynamic Island
	fillRoundRect(img, clip, (widthPt/2-58)*scale, 11*scale, 116*scale, 32*scale, 16*scale, island)

	// Time "9:41"
	if face := makeFace(true, 15*scale); face != nil {
		drawTextBlock(img, clip, 26*scale, 15*scale, 64*scale, 22*scale, "9:41", face, fg, core.TextAlignStart, 18*scale, 1)
		_ = face.Close()
	}

	// Signal bars + battery right side
	bx := (widthPt - 78) * scale
	by := 21 * scale
	for i := 0; i < 4; i++ {
		bh := float64(4+i*2) * scale
		fillRoundRect(img, clip, bx+float64(i)*4.5*scale, by+(10*scale-bh), 2.8*scale, bh, 1.2*scale, fg)
	}
	// Battery outline + fill
	batX := (widthPt - 48) * scale
	batY := 20 * scale
	strokeRoundRect(img, clip, batX, batY, 24*scale, 11.5*scale, 3.2*scale, 1.4*scale, fg)
	fillRoundRect(img, clip, batX+2.2*scale, batY+2.2*scale, 18.5*scale, 7.1*scale, 1.8*scale, fg)
	fillRoundRect(img, clip, batX+25*scale, batY+3.5*scale, 1.8*scale, 4.5*scale, 0.9*scale, fg)

	// Home indicator pill
	fillRoundRect(img, clip, (widthPt/2-67)*scale, (heightPt-13)*scale, 134*scale, 5*scale, 2.5*scale, homeBar)
}

func renderLayoutTreePNG(app *nsgotest.App, widthPt, heightPt, scale float64, dark bool, outPath string) (*image.RGBA, error) {
	app.Settle()
	wPx := int(math.Round(widthPt * scale))
	hPx := int(math.Round(heightPt * scale))
	img := image.NewRGBA(image.Rect(0, 0, wPx, hPx))

	// Base fill matches light/dark theme canvas.
	base := color.NRGBA{R: 242, G: 242, B: 247, A: 255}
	if dark {
		base = color.NRGBA{R: 24, G: 24, B: 27, A: 255}
	}
	fillRoundRect(img, img.Bounds(), 0, 0, float64(wPx), float64(hPx), 0, base)

	var walk func(n *nsgotest.LayoutNode, clip image.Rectangle, alpha float64)
	walk = func(n *nsgotest.LayoutNode, clip image.Rectangle, alpha float64) {
		if n == nil || n.Hidden || n.View == nil {
			return
		}
		v := n.View
		op := float64(v.Style.Opacity)
		if op <= 0 {
			op = 1.0
		}
		effAlpha := alpha * op
		if effAlpha <= 0.01 {
			return
		}

		x := float64(n.Frame.Origin.X) * scale
		y := float64(n.Frame.Origin.Y) * scale
		w := float64(n.Frame.Size.Width) * scale
		h := float64(n.Frame.Size.Height) * scale
		r := float64(v.Style.CornerRadius) * scale

		if v.Style.Glass != 0 {
			applyFrostedGlass(img, clip, x, y, w, h, r, dark)
		}
		if v.Style.Background != 0 {
			fillRoundRect(img, clip, x, y, w, h, r, coreToRGBA(v.Style.Background, effAlpha))
		}
		if v.Style.BorderWidth > 0 && v.Style.BorderColor != 0 {
			strokeRoundRect(img, clip, x, y, w, h, r, float64(v.Style.BorderWidth)*scale, coreToRGBA(v.Style.BorderColor, effAlpha))
		}
		if v.Style.Borders.Bottom > 0 && v.Style.BorderColors.Bottom != 0 {
			fillRoundRect(img, clip, x, y+h-float64(v.Style.Borders.Bottom)*scale, w, float64(v.Style.Borders.Bottom)*scale, 0, coreToRGBA(v.Style.BorderColors.Bottom, effAlpha))
		}

		switch v.Kind {
		case nsgotest.KindText:
			txt := v.Text
			if txt != "" {
				sz := float64(v.TextStyle.Font.Size)
				if sz <= 0 {
					sz = 14
				}
				bold := v.TextStyle.Font.Weight >= 600
				face := makeFace(bold, sz*scale)
				col := coreToRGBA(v.TextStyle.Color, effAlpha)
				if col.A == 0 {
					col = color.NRGBA{R: 20, G: 20, B: 22, A: 255}
					if dark {
						col = color.NRGBA{R: 245, G: 245, B: 247, A: 255}
					}
				}
				drawTextBlock(img, clip, x, y, w, h, txt, face, col, v.TextStyle.Align, float64(v.TextStyle.LineHeight)*scale, v.MaxLines)
				if face != nil {
					_ = face.Close()
				}
			}
		case nsgotest.KindInput:
			txt := v.Text
			isPlaceholder := false
			if txt == "" {
				txt = v.Input.Placeholder
				isPlaceholder = true
			}
			if txt != "" {
				sz := float64(v.Input.Style.Font.Size)
				if sz <= 0 {
					sz = 14
				}
				face := makeFace(false, sz*scale)
				col := coreToRGBA(v.Input.Style.Color, effAlpha)
				if isPlaceholder {
					if dark {
						col = color.NRGBA{R: 161, G: 161, B: 170, A: 190}
					} else {
						col = color.NRGBA{R: 113, G: 113, B: 122, A: 190}
					}
				} else if col.A == 0 {
					if dark {
						col = color.NRGBA{R: 245, G: 245, B: 247, A: 255}
					} else {
						col = color.NRGBA{R: 20, G: 20, B: 22, A: 255}
					}
				}
				padL := float64(v.Input.Padding.Left) * scale
				if padL == 0 {
					padL = 12 * scale
				}
				drawTextBlock(img, clip, x+padL, y, math.Max(0, w-padL*2), h, txt, face, col, core.TextAlignStart, 0, 1)
				if face != nil {
					_ = face.Close()
				}
			}
		case nsgotest.KindCanvas:
			renderCanvasOps(img, clip, v, n.Frame, scale, effAlpha)
		}

		childClip := clip
		if v.Style.Clip || v.Kind == nsgotest.KindScroll {
			nodeRect := image.Rect(int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+w)), int(math.Ceil(y+h)))
			childClip = clip.Intersect(nodeRect)
		}
		for _, ch := range n.Children {
			walk(ch, childClip, effAlpha)
		}
	}

	walk(app.LayoutTree(), img.Bounds(), 1.0)
	renderPhoneStatusBar(img, widthPt, heightPt, scale, dark)

	if outPath != "" {
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return img, err
		}
		f, err := os.Create(outPath)
		if err != nil {
			return img, err
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			return img, err
		}
	}
	return img, nil
}
