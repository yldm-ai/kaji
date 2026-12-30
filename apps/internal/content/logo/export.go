package logo

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/jackmordaunt/icns/v3"
	"github.com/nsgo-dev/nsgo/image/svg"
	goico "github.com/sergeymakinen/go-ico"
)

// androidDensities are the folders of a layer's bitmaps and the pixels its 108 units take there.
var androidDensities = []struct {
	name string
	side int
}{{"mdpi", 108}, {"hdpi", 162}, {"xhdpi", 216}, {"xxhdpi", 324}, {"xxxhdpi", 432}}

const adaptiveIcon = `<?xml version="1.0" encoding="utf-8"?>
<adaptive-icon xmlns:android="http://schemas.android.com/apk/res/android">
    <background android:drawable="@mipmap/ic_launcher_background" />
    <foreground android:drawable="@mipmap/ic_launcher_foreground" />
</adaptive-icon>
`

// macIcons are the pictures of an .icns. The 16 and 32 px entries at the normal scale are left out: macOS shows PNGs scrambled there and takes them from the ones for a sharp screen.
var macIcons = []icns.OsType{
	{ID: "ic11", Size: 32}, {ID: "ic12", Size: 64}, {ID: "ic07", Size: 128}, {ID: "ic08", Size: 256},
	{ID: "ic13", Size: 256}, {ID: "ic09", Size: 512}, {ID: "ic14", Size: 512}, {ID: "ic10", Size: 1024},
}

var (
	windowsSides = []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	faviconSides = []int{16, 32, 48}
)

type pngBufferPool struct {
	pool sync.Pool
}

func (p *pngBufferPool) Get() *png.EncoderBuffer {
	if v := p.pool.Get(); v != nil {
		return v.(*png.EncoderBuffer)
	}
	return nil
}

func (p *pngBufferPool) Put(b *png.EncoderBuffer) {
	p.pool.Put(b)
}

var (
	fastPNGEncoder = png.Encoder{
		CompressionLevel: png.BestSpeed,
		BufferPool:       &pngBufferPool{},
	}
	rgbaArenaPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 8*1024*1024)
			return &b
		},
	}
	macAxisSpans = buildAxisSpans(Canvas, macContent)
)

// Static rounded-corner alpha masks cached once per process so Export derives Mac and Rounded
// directly from the rasterized Master image without re-parsing SVG or re-rasterizing the bezier clip path.
var (
	macCornerMask = sync.OnceValues(func() ([]uint8, error) {
		const margin = (Canvas - macContent) / 2
		m, err := svg.Rasterize(Concept{background: macScaleOpen + `<path d="` + corners + `"/></g>`}.Master(), Canvas, Canvas)
		if err != nil {
			return nil, err
		}
		mask := make([]uint8, macContent*macContent)
		for y := range macContent {
			srcRow := (y + margin) * m.Stride
			dstRow := y * macContent
			for x := range macContent {
				mask[dstRow+x] = m.Pix[srcRow+(x+margin)*4+3]
			}
		}
		return mask, nil
	})
	roundedCornerMask256 = sync.OnceValues(func() ([]uint8, error) {
		m, err := svg.Rasterize(Concept{background: `<path d="` + corners + `"/>`}.Master(), 256, 256)
		if err != nil {
			return nil, err
		}
		mask := make([]uint8, 256*256)
		for y := range 256 {
			srcRow := y * m.Stride
			dstRow := y * 256
			for x := range 256 {
				mask[dstRow+x] = m.Pix[srcRow+x*4+3]
			}
		}
		return mask, nil
	})
)

// FileName is the name of the archive Export writes.
func (c Concept) FileName() string {
	const suffix = "-icons.zip"
	var stackBuf [96]byte
	out := stackBuf[:0]
	if len(c.Name)+len(suffix) > len(stackBuf) {
		out = make([]byte, 0, len(c.Name)+len(suffix))
	}
	needDash := false
	ascii := true
	for i := 0; i < len(c.Name); i++ {
		ch := c.Name[i]
		if ch >= 0x80 {
			ascii = false
			break
		}
		if ch >= 'A' && ch <= 'Z' {
			ch += 'a' - 'A'
		}
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			if needDash && len(out) > 0 {
				out = append(out, '-')
			}
			out = append(out, ch)
			needDash = false
		} else {
			needDash = true
		}
	}
	if !ascii {
		var b strings.Builder
		b.Grow(len(c.Name) + len(suffix))
		needDash = false
		for _, r := range c.Name {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				if needDash && b.Len() > 0 {
					b.WriteByte('-')
				}
				b.WriteRune(unicode.ToLower(r))
				needDash = false
			} else {
				needDash = true
			}
		}
		if b.Len() == 0 {
			return "logo-icons.zip"
		}
		b.WriteString(suffix)
		return b.String()
	}
	if len(out) == 0 {
		return "logo-icons.zip"
	}
	out = append(out, suffix...)
	return string(out)
}

type rasterVariant uint8

const (
	variantMaster rasterVariant = iota
	variantRounded
	variantMac
	variantAndroidBG
	variantAndroidFG
	variantCount
)

type rasterKey struct {
	variant rasterVariant
	side    int
}

type rasterJob struct {
	key   rasterKey
	img   *image.RGBA
	nrgba *image.NRGBA
}

type exportEntry struct {
	name   string
	data   []byte
	err    error
	store  bool
	encode func() ([]byte, error)
}

// Export returns a zip archive with the master drawing and the files of every format in Ready. c comes from Check.
func (c Concept) Export() ([]byte, error) {
	ready := c.Ready()
	if len(ready) == 0 {
		return nil, errors.New("no format can be exported")
	}

	master := c.Master()
	var sources [variantCount][]byte
	sources[variantMaster] = master

	getSource := func(v rasterVariant) []byte {
		if sources[v] != nil {
			return sources[v]
		}
		switch v {
		case variantRounded:
			sources[v] = c.Rounded()
		case variantMac:
			sources[v] = c.Mac()
		case variantAndroidBG:
			sources[v] = c.AndroidBackground()
		case variantAndroidFG:
			sources[v] = c.AndroidForeground()
		}
		return sources[v]
	}

	jobIndex := make(map[rasterKey]int, 32)
	jobs := make([]rasterJob, 0, 28)
	var variantJobs [variantCount][]int
	needRaster := func(v rasterVariant, side int) int {
		k := rasterKey{variant: v, side: side}
		if idx, ok := jobIndex[k]; ok {
			return idx
		}
		idx := len(jobs)
		jobIndex[k] = idx
		jobs = append(jobs, rasterJob{key: k})
		variantJobs[v] = append(variantJobs[v], idx)
		return idx
	}

	entries := make([]exportEntry, 0, 20)
	entries = append(entries, exportEntry{name: "logo.svg", data: master})

	for _, f := range ready {
		switch f {
		case MacOS:
			idxs := make([]int, len(macIcons))
			for i, kind := range macIcons {
				idxs[i] = needRaster(variantMac, int(kind.Size))
			}
			entries = append(entries, exportEntry{
				name:  "macos/AppIcon.icns",
				store: true,
				encode: func() ([]byte, error) {
					return encodeICNS(jobs, idxs)
				},
			})
		case IOS:
			idx := needRaster(variantMaster, Canvas)
			entries = append(entries, exportEntry{
				name:  "ios/AppIcon-1024.png",
				store: true,
				encode: func() ([]byte, error) {
					return encodeOpaquePNG("ios/AppIcon-1024.png", jobs[idx].img)
				},
			})
		case Android:
			const res = "android/res/"
			entries = append(entries, exportEntry{
				name: res + "mipmap-anydpi-v26/ic_launcher.xml",
				data: []byte(adaptiveIcon),
			})
			for _, d := range androidDensities {
				bgIdx := needRaster(variantAndroidBG, d.side)
				fgIdx := needRaster(variantAndroidFG, d.side)
				entries = append(entries,
					exportEntry{
						name:  res + "mipmap-" + d.name + "/ic_launcher_background.png",
						store: true,
						encode: func() ([]byte, error) {
							return encodePNG(jobs[bgIdx].img)
						},
					},
					exportEntry{
						name:  res + "mipmap-" + d.name + "/ic_launcher_foreground.png",
						store: true,
						encode: func() ([]byte, error) {
							return encodePNG(jobs[fgIdx].nrgba)
						},
					},
				)
			}
		case Windows:
			idxs := make([]int, len(windowsSides))
			for i, side := range windowsSides {
				idxs[i] = needRaster(variantRounded, side)
			}
			entries = append(entries, exportEntry{
				name: "windows/app.ico",
				encode: func() ([]byte, error) {
					return encodeICO(jobs, idxs)
				},
			})
		case Web:
			idxs := make([]int, len(faviconSides))
			for i, side := range faviconSides {
				idxs[i] = needRaster(variantRounded, side)
			}
			rounded := getSource(variantRounded)
			touchIdx := needRaster(variantMaster, 180)
			entries = append(entries,
				exportEntry{
					name: "web/favicon.ico",
					encode: func() ([]byte, error) {
						return encodeICO(jobs, idxs)
					},
				},
				exportEntry{
					name: "web/favicon.svg",
					data: rounded,
				},
				exportEntry{
					name:  "web/apple-touch-icon.png",
					store: true,
					encode: func() ([]byte, error) {
						return encodeOpaquePNG("web/apple-touch-icon.png", jobs[touchIdx].img)
					},
				},
			)
		}
	}

	// Sort each variant's jobs descending by side.
	for v := range variantCount {
		idxs := variantJobs[v]
		if len(idxs) > 1 {
			slices.SortFunc(idxs, func(a, b int) int {
				return jobs[b].key.side - jobs[a].key.side
			})
		}
	}

	// Determine whether Mac/Rounded can be derived from Master (saves 2 full SVG parses and
	// eliminates per-export kaji-corners bezier clipPath rasterization).
	needMasterFromMac := len(variantJobs[variantMac]) > 0
	needMasterFromRounded := len(variantJobs[variantRounded]) > 0 && jobs[variantJobs[variantRounded][0]].key.side == 256
	masterRootSide := 0
	if len(variantJobs[variantMaster]) > 0 {
		masterRootSide = jobs[variantJobs[variantMaster][0]].key.side
	}
	if needMasterFromMac && masterRootSide < Canvas {
		masterRootSide = Canvas
	}
	if needMasterFromRounded && masterRootSide < 256 {
		masterRootSide = 256
	}

	// Phase 1a: rasterize only the independent SVG roots (at most 3: Master, AndroidBG, AndroidFG) concurrently.
	type rootTask struct {
		kind int // 0=master, 1=androidBG, 2=androidFG, 3=roundedDirect
		side int
		src  []byte
	}
	rootTasks := make([]rootTask, 0, 4)
	if masterRootSide > 0 {
		rootTasks = append(rootTasks, rootTask{kind: 0, side: masterRootSide, src: master})
	}
	if len(variantJobs[variantAndroidBG]) > 0 {
		rootTasks = append(rootTasks, rootTask{kind: 1, side: jobs[variantJobs[variantAndroidBG][0]].key.side, src: getSource(variantAndroidBG)})
	}
	if len(variantJobs[variantAndroidFG]) > 0 {
		rootTasks = append(rootTasks, rootTask{kind: 2, side: jobs[variantJobs[variantAndroidFG][0]].key.side, src: getSource(variantAndroidFG)})
	}
	if len(variantJobs[variantRounded]) > 0 && !needMasterFromRounded {
		rootTasks = append(rootTasks, rootTask{kind: 3, side: jobs[variantJobs[variantRounded][0]].key.side, src: getSource(variantRounded)})
	}

	var masterRoot, bgRoot, fgRoot, roundedDirectRoot *image.RGBA
	rootErrs := make([]error, len(rootTasks))
	runParallel(len(rootTasks), func(ti int) {
		t := rootTasks[ti]
		img, err := svg.Rasterize(t.src, t.side, t.side)
		if err != nil {
			rootErrs[ti] = err
			return
		}
		switch t.kind {
		case 0:
			masterRoot = img
		case 1:
			bgRoot = img
		case 2:
			fgRoot = img
		case 3:
			roundedDirectRoot = img
		}
	})
	for _, err := range rootErrs {
		if err != nil {
			return nil, err
		}
	}

	// Phase 1b: allocate one pooled pixel arena for all derived images (disjoint sub-slices assigned up front),
	// then derive each variant's pyramid and unpremultiply transparent variants concurrently.
	var deriveVariants []rasterVariant
	arenaBytes := 0
	for v := range variantCount {
		idxs := variantJobs[v]
		if len(idxs) == 0 {
			continue
		}
		deriveVariants = append(deriveVariants, v)
		var rootSide int
		switch v {
		case variantMaster:
			rootSide = masterRoot.Rect.Dx()
		case variantAndroidBG:
			rootSide = bgRoot.Rect.Dx()
		case variantAndroidFG:
			rootSide = fgRoot.Rect.Dx()
		case variantRounded:
			if !needMasterFromRounded {
				rootSide = roundedDirectRoot.Rect.Dx()
			}
		}
		for _, idx := range idxs {
			side := jobs[idx].key.side
			if side == rootSide {
				continue
			}
			arenaBytes += side * side * 4
		}
	}

	var arenaPtr *[]byte
	var arena []byte
	if arenaBytes > 0 {
		arenaPtr = rgbaArenaPool.Get().(*[]byte)
		arena = *arenaPtr
		if cap(arena) < arenaBytes {
			arena = make([]byte, arenaBytes)
		} else {
			arena = arena[:arenaBytes]
		}
		defer func() {
			*arenaPtr = arena[:0]
			rgbaArenaPool.Put(arenaPtr)
		}()
	}

	// Pre-assign disjoint *image.RGBA backing slices from arena before launching workers.
	arenaOff := 0
	for _, v := range deriveVariants {
		var rootSide int
		switch v {
		case variantMaster:
			rootSide = masterRoot.Rect.Dx()
		case variantAndroidBG:
			rootSide = bgRoot.Rect.Dx()
		case variantAndroidFG:
			rootSide = fgRoot.Rect.Dx()
		case variantRounded:
			if !needMasterFromRounded {
				rootSide = roundedDirectRoot.Rect.Dx()
			}
		}
		for _, idx := range variantJobs[v] {
			side := jobs[idx].key.side
			if side == rootSide {
				continue
			}
			n := side * side * 4
			jobs[idx].img = &image.RGBA{
				Pix:    arena[arenaOff : arenaOff+n],
				Stride: side * 4,
				Rect:   image.Rect(0, 0, side, side),
			}
			arenaOff += n
		}
	}

	deriveErrs := make([]error, len(deriveVariants))
	runParallel(len(deriveVariants), func(di int) {
		v := deriveVariants[di]
		idxs := variantJobs[v]
		var rootImg *image.RGBA
		switch v {
		case variantMaster:
			rootImg = masterRoot
		case variantMac:
			mask, err := macCornerMask()
			if err != nil {
				deriveErrs[di] = err
				return
			}
			deriveMacFromMasterInto(jobs[idxs[0]].img, masterRoot, mask)
			rootImg = jobs[idxs[0]].img
		case variantRounded:
			if needMasterFromRounded {
				mask, err := roundedCornerMask256()
				if err != nil {
					deriveErrs[di] = err
					return
				}
				deriveRounded256FromMasterInto(jobs[idxs[0]].img, masterRoot, mask)
				rootImg = jobs[idxs[0]].img
			} else {
				rootImg = roundedDirectRoot
			}
		case variantAndroidBG:
			rootImg = bgRoot
		case variantAndroidFG:
			rootImg = fgRoot
		}

		rootSide := rootImg.Rect.Dx()
		for k, dstIdx := range idxs {
			dstSide := jobs[dstIdx].key.side
			if dstSide == rootSide {
				jobs[dstIdx].img = rootImg
				continue
			}
			dst := jobs[dstIdx].img
			var halfSrc *image.RGBA
			for j := k - 1; j >= 0; j-- {
				if jobs[idxs[j]].key.side == dstSide*2 {
					halfSrc = jobs[idxs[j]].img
					break
				}
			}
			if halfSrc != nil {
				downsampleHalfRGBAInto(dst, halfSrc)
			} else if rootSide == dstSide*2 {
				downsampleHalfRGBAInto(dst, rootImg)
			} else if rootSide == dstSide*4 {
				downsampleQuarterRGBAInto(dst, rootImg)
			} else {
				downsampleBoxRGBAInto(dst, rootImg)
			}
		}

		// Unpremultiply transparent variants in-place AFTER downsampling so all box averaging stays premultiplied.
		if v == variantMac || v == variantAndroidFG || v == variantRounded {
			for _, idx := range idxs {
				jobs[idx].nrgba = rgbaToNRGBAInPlace(jobs[idx].img)
			}
		}
	})
	for _, err := range deriveErrs {
		if err != nil {
			return nil, err
		}
	}

	// Phase 2: encode all PNG, ICNS, and ICO entries concurrently using stdlib image/png, icns/v3, and go-ico.
	runParallel(len(entries), func(i int) {
		if entries[i].encode != nil {
			entries[i].data, entries[i].err = entries[i].encode()
		}
	})
	for i := range entries {
		if entries[i].err != nil {
			return nil, entries[i].err
		}
	}

	// Phase 3: write entries sequentially in deterministic order.
	// Store already-compressed PNG and ICNS payloads uncompressed to avoid redundant deflate work.
	var totalBytes int
	for i := range entries {
		totalBytes += len(entries[i].data)
	}
	var buf bytes.Buffer
	buf.Grow(totalBytes + len(entries)*128)
	zw := zip.NewWriter(&buf)
	now := time.Now()
	for i := range entries {
		method := zip.Deflate
		if entries[i].store {
			method = zip.Store
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: entries[i].name, Method: method, Modified: now})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(entries[i].data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type axisSpan struct {
	start, end int
	wFirst     uint32
	wLast      uint32
}

func buildAxisSpans(srcSide, dstSide int) []axisSpan {
	spans := make([]axisSpan, dstSide)
	for d := range dstSide {
		s0 := d * srcSide
		s1 := s0 + srcSide
		start := s0 / dstSide
		end := (s1 - 1) / dstSide
		if start == end {
			spans[d] = axisSpan{start: start, end: end, wFirst: uint32(srcSide)}
		} else {
			wFirst := uint32((start+1)*dstSide - s0)
			wLast := uint32(s1 - end*dstSide)
			spans[d] = axisSpan{start: start, end: end, wFirst: wFirst, wLast: wLast}
		}
	}
	return spans
}

// deriveMacFromMasterInto scales master (1024x1024) directly into dst's centered 824x824 content box and applies the cached corner mask in one pass.
func deriveMacFromMasterInto(dst, master *image.RGBA, mask []uint8) {
	const margin = (Canvas - macContent) / 2
	srcSide := master.Rect.Dx()
	spans := macAxisSpans
	if srcSide != Canvas {
		spans = buildAxisSpans(srcSide, macContent)
	}
	fullW := uint32(macContent)
	totalArea := uint64(srcSide) * uint64(srcSide)
	// Fixed-point reciprocal avoids 4 slow 64-bit divisions per pixel; exact for all sums <= 255*1024*1024.
	invArea := ((uint64(1) << 36) + totalArea - 1) / totalArea
	const halfShift = uint64(1) << 35

	sp := master.Pix
	dp := dst.Pix
	sStride := master.Stride
	dStride := dst.Stride

	// Clear only the top/bottom transparent bands here; left/right margins and masked corners are cleared per stripe.
	clear(dp[:margin*dStride])
	clear(dp[(margin+macContent)*dStride:])

	stripes := min(8, max(runtime.GOMAXPROCS(0), 1))
	rowsPerStripe := (macContent + stripes - 1) / stripes
	runParallel(stripes, func(st int) {
		yStart := st * rowsPerStripe
		yEnd := min(yStart+rowsPerStripe, macContent)
		for dy := yStart; dy < yEnd; dy++ {
			ys := spans[dy]
			rowBase := (dy + margin) * dStride
			clear(dp[rowBase : rowBase+margin*4])
			clear(dp[rowBase+(margin+macContent)*4 : rowBase+dStride])
			dRow := dp[rowBase+margin*4 : rowBase+(margin+macContent)*4]
			mRow := mask[dy*macContent : (dy+1)*macContent]
			yTwoTap := ys.end == ys.start+1
			r0 := ys.start * sStride
			r1 := r0 + sStride
			wy0, wy1 := ys.wFirst, ys.wLast
			var sr0, sr1 []byte
			if yTwoTap {
				sr0 = sp[r0 : r0+sStride]
				sr1 = sp[r1 : r1+sStride]
			}
			for dx := range macContent {
				di := dx * 4
				mv := mRow[dx]
				if mv == 0 {
					dRow[di] = 0
					dRow[di+1] = 0
					dRow[di+2] = 0
					dRow[di+3] = 0
					continue
				}
				xs := spans[dx]
				var sr, sg, sb, sa uint32
				if yTwoTap && xs.end == xs.start+1 {
					w00, w01 := xs.wFirst*wy0, xs.wLast*wy0
					w10, w11 := xs.wFirst*wy1, xs.wLast*wy1
					x0 := xs.start * 4
					p0 := sr0[x0 : x0+8]
					p1 := sr1[x0 : x0+8]
					sr = uint32(p0[0])*w00 + uint32(p0[4])*w01 + uint32(p1[0])*w10 + uint32(p1[4])*w11
					sg = uint32(p0[1])*w00 + uint32(p0[5])*w01 + uint32(p1[1])*w10 + uint32(p1[5])*w11
					sb = uint32(p0[2])*w00 + uint32(p0[6])*w01 + uint32(p1[2])*w10 + uint32(p1[6])*w11
					sa = uint32(p0[3])*w00 + uint32(p0[7])*w01 + uint32(p1[3])*w10 + uint32(p1[7])*w11
				} else {
					for sy := ys.start; sy <= ys.end; sy++ {
						wy := fullW
						if sy == ys.start {
							wy = ys.wFirst
						} else if sy == ys.end {
							wy = ys.wLast
						}
						rowOff := sy * sStride
						for sx := xs.start; sx <= xs.end; sx++ {
							wx := fullW
							if sx == xs.start {
								wx = xs.wFirst
							} else if sx == xs.end {
								wx = xs.wLast
							}
							w := wx * wy
							off := rowOff + sx*4
							sr += uint32(sp[off]) * w
							sg += uint32(sp[off+1]) * w
							sb += uint32(sp[off+2]) * w
							sa += uint32(sp[off+3]) * w
						}
					}
				}
				r := uint32((uint64(sr)*invArea + halfShift) >> 36)
				g := uint32((uint64(sg)*invArea + halfShift) >> 36)
				b := uint32((uint64(sb)*invArea + halfShift) >> 36)
				a := uint32((uint64(sa)*invArea + halfShift) >> 36)
				if mv == 0xff {
					dRow[di] = uint8(r)
					dRow[di+1] = uint8(g)
					dRow[di+2] = uint8(b)
					dRow[di+3] = uint8(a)
				} else {
					m32 := uint32(mv)
					dRow[di] = uint8((r*m32 + 127) / 255)
					dRow[di+1] = uint8((g*m32 + 127) / 255)
					dRow[di+2] = uint8((b*m32 + 127) / 255)
					dRow[di+3] = uint8((a*m32 + 127) / 255)
				}
			}
		}
	})
}

// deriveRounded256FromMasterInto downsamples master to 256x256 into dst and applies the cached rounded-corner alpha mask.
func deriveRounded256FromMasterInto(dst, master *image.RGBA, mask []uint8) {
	switch master.Rect.Dx() {
	case 256:
		copy(dst.Pix, master.Pix)
	case 1024:
		downsampleQuarterRGBAInto(dst, master)
	default:
		downsampleBoxRGBAInto(dst, master)
	}
	dp := dst.Pix
	stride := dst.Stride
	for y := range 256 {
		dRow := y * stride
		mRow := y * 256
		for x := range 256 {
			mv := mask[mRow+x]
			if mv == 0xff {
				continue
			}
			di := dRow + x*4
			if mv == 0 {
				dp[di] = 0
				dp[di+1] = 0
				dp[di+2] = 0
				dp[di+3] = 0
				continue
			}
			m32 := uint32(mv)
			dp[di] = uint8((uint32(dp[di])*m32 + 127) / 255)
			dp[di+1] = uint8((uint32(dp[di+1])*m32 + 127) / 255)
			dp[di+2] = uint8((uint32(dp[di+2])*m32 + 127) / 255)
			dp[di+3] = uint8((uint32(dp[di+3])*m32 + 127) / 255)
		}
	}
}

func runParallel(n int, fn func(int)) {
	if n <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	workers := min(n, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers - 1)
	worker := func() {
		for {
			i := int(next.Add(1) - 1)
			if i >= n {
				return
			}
			fn(i)
		}
	}
	for range workers - 1 {
		go func() {
			defer wg.Done()
			worker()
		}()
	}
	worker()
	wg.Wait()
}

// downsampleHalfRGBAInto writes a side/2 x side/2 image by exact 2x2 box averaging of premultiplied RGBA pixels.
func downsampleHalfRGBAInto(dst, src *image.RGBA) {
	dstSide := dst.Rect.Dx()
	sp := src.Pix
	dp := dst.Pix
	sStride := src.Stride
	dStride := dst.Stride
	sRowBytes := dstSide * 8
	dRowBytes := dstSide * 4
	for y := range dstSide {
		r0 := (y * 2) * sStride
		s0 := sp[r0 : r0+sRowBytes]
		s1 := sp[r0+sStride : r0+sStride+sRowBytes]
		dRow := dp[y*dStride : y*dStride+dRowBytes]
		for x := range dstSide {
			sx := x * 8
			do := x * 4
			p0 := s0[sx : sx+8]
			p1 := s1[sx : sx+8]
			dRow[do] = uint8((uint32(p0[0]) + uint32(p0[4]) + uint32(p1[0]) + uint32(p1[4]) + 2) >> 2)
			dRow[do+1] = uint8((uint32(p0[1]) + uint32(p0[5]) + uint32(p1[1]) + uint32(p1[5]) + 2) >> 2)
			dRow[do+2] = uint8((uint32(p0[2]) + uint32(p0[6]) + uint32(p1[2]) + uint32(p1[6]) + 2) >> 2)
			dRow[do+3] = uint8((uint32(p0[3]) + uint32(p0[7]) + uint32(p1[3]) + uint32(p1[7]) + 2) >> 2)
		}
	}
}

// downsampleQuarterRGBAInto writes a side/4 x side/4 image by exact 4x4 box averaging of premultiplied RGBA pixels.
func downsampleQuarterRGBAInto(dst, src *image.RGBA) {
	dstSide := dst.Rect.Dx()
	sp := src.Pix
	dp := dst.Pix
	sStride := src.Stride
	dStride := dst.Stride
	sRowBytes := dstSide * 16
	dRowBytes := dstSide * 4
	for y := range dstSide {
		baseRow := (y * 4) * sStride
		s0 := sp[baseRow : baseRow+sRowBytes]
		s1 := sp[baseRow+sStride : baseRow+sStride+sRowBytes]
		s2 := sp[baseRow+2*sStride : baseRow+2*sStride+sRowBytes]
		s3 := sp[baseRow+3*sStride : baseRow+3*sStride+sRowBytes]
		dRow := dp[y*dStride : y*dStride+dRowBytes]
		for x := range dstSide {
			bc := x * 16
			do := x * 4
			p0, p1, p2, p3 := s0[bc:bc+16], s1[bc:bc+16], s2[bc:bc+16], s3[bc:bc+16]
			sr := uint32(p0[0]) + uint32(p0[4]) + uint32(p0[8]) + uint32(p0[12]) +
				uint32(p1[0]) + uint32(p1[4]) + uint32(p1[8]) + uint32(p1[12]) +
				uint32(p2[0]) + uint32(p2[4]) + uint32(p2[8]) + uint32(p2[12]) +
				uint32(p3[0]) + uint32(p3[4]) + uint32(p3[8]) + uint32(p3[12])
			sg := uint32(p0[1]) + uint32(p0[5]) + uint32(p0[9]) + uint32(p0[13]) +
				uint32(p1[1]) + uint32(p1[5]) + uint32(p1[9]) + uint32(p1[13]) +
				uint32(p2[1]) + uint32(p2[5]) + uint32(p2[9]) + uint32(p2[13]) +
				uint32(p3[1]) + uint32(p3[5]) + uint32(p3[9]) + uint32(p3[13])
			sb := uint32(p0[2]) + uint32(p0[6]) + uint32(p0[10]) + uint32(p0[14]) +
				uint32(p1[2]) + uint32(p1[6]) + uint32(p1[10]) + uint32(p1[14]) +
				uint32(p2[2]) + uint32(p2[6]) + uint32(p2[10]) + uint32(p2[14]) +
				uint32(p3[2]) + uint32(p3[6]) + uint32(p3[10]) + uint32(p3[14])
			sa := uint32(p0[3]) + uint32(p0[7]) + uint32(p0[11]) + uint32(p0[15]) +
				uint32(p1[3]) + uint32(p1[7]) + uint32(p1[11]) + uint32(p1[15]) +
				uint32(p2[3]) + uint32(p2[7]) + uint32(p2[11]) + uint32(p2[15]) +
				uint32(p3[3]) + uint32(p3[7]) + uint32(p3[11]) + uint32(p3[15])
			dRow[do] = uint8((sr + 8) >> 4)
			dRow[do+1] = uint8((sg + 8) >> 4)
			dRow[do+2] = uint8((sb + 8) >> 4)
			dRow[do+3] = uint8((sa + 8) >> 4)
		}
	}
}

// downsampleBoxRGBAInto writes a dstSide x dstSide image by exact integer area-box averaging of premultiplied RGBA pixels.
func downsampleBoxRGBAInto(dst, src *image.RGBA) {
	srcSide := src.Rect.Dx()
	dstSide := dst.Rect.Dx()
	if srcSide == dstSide {
		copy(dst.Pix, src.Pix)
		return
	}
	if srcSide == dstSide*2 {
		downsampleHalfRGBAInto(dst, src)
		return
	}
	if srcSide == dstSide*4 {
		downsampleQuarterRGBAInto(dst, src)
		return
	}
	sp := src.Pix
	dp := dst.Pix
	sStride := src.Stride
	dStride := dst.Stride
	spans := buildAxisSpans(srcSide, dstSide)

	fullW := uint32(dstSide)
	totalArea := uint64(srcSide) * uint64(srcSide)
	invArea := ((uint64(1) << 36) + totalArea - 1) / totalArea
	const halfShift = uint64(1) << 35

	for dy := range dstSide {
		ys := spans[dy]
		do := dy * dStride
		for dx := range dstSide {
			xs := spans[dx]
			var sr, sg, sb, sa uint32
			for sy := ys.start; sy <= ys.end; sy++ {
				wy := fullW
				if sy == ys.start {
					wy = ys.wFirst
				} else if sy == ys.end {
					wy = ys.wLast
				}
				rowOff := sy * sStride
				for sx := xs.start; sx <= xs.end; sx++ {
					wx := fullW
					if sx == xs.start {
						wx = xs.wFirst
					} else if sx == xs.end {
						wx = xs.wLast
					}
					w := wx * wy
					off := rowOff + sx*4
					sr += uint32(sp[off]) * w
					sg += uint32(sp[off+1]) * w
					sb += uint32(sp[off+2]) * w
					sa += uint32(sp[off+3]) * w
				}
			}
			dp[do] = uint8((uint64(sr)*invArea + halfShift) >> 36)
			dp[do+1] = uint8((uint64(sg)*invArea + halfShift) >> 36)
			dp[do+2] = uint8((uint64(sb)*invArea + halfShift) >> 36)
			dp[do+3] = uint8((uint64(sa)*invArea + halfShift) >> 36)
			do += 4
		}
	}
}

// rgbaToNRGBAInPlace unpremultiplies m's pixels in place, matching color.NRGBAModel.Convert exactly.
func rgbaToNRGBAInPlace(m *image.RGBA) *image.NRGBA {
	pix := m.Pix
	unpremulRange := func(slice []byte) {
		for i := 0; i < len(slice); i += 4 {
			a := slice[i+3]
			if a == 0xff {
				continue
			}
			if a == 0 {
				if slice[i]|slice[i+1]|slice[i+2] != 0 {
					slice[i] = 0
					slice[i+1] = 0
					slice[i+2] = 0
				}
				continue
			}
			au := uint32(a)
			slice[i] = uint8(((uint32(slice[i]) * 0xffff) / au) >> 8)
			slice[i+1] = uint8(((uint32(slice[i+1]) * 0xffff) / au) >> 8)
			slice[i+2] = uint8(((uint32(slice[i+2]) * 0xffff) / au) >> 8)
		}
	}
	if len(pix) >= 512*512*4 {
		stripes := min(8, max(runtime.GOMAXPROCS(0), 1))
		chunkPixels := (len(pix)/4 + stripes - 1) / stripes
		runParallel(stripes, func(st int) {
			lo := st * chunkPixels * 4
			if lo >= len(pix) {
				return
			}
			hi := min(lo+chunkPixels*4, len(pix))
			unpremulRange(pix[lo:hi])
		})
	} else {
		unpremulRange(pix)
	}
	return &image.NRGBA{Pix: pix, Stride: m.Stride, Rect: m.Rect}
}

func encodePNG(m image.Image) ([]byte, error) {
	var buf bytes.Buffer
	b := m.Bounds()
	buf.Grow(min(max(b.Dx()*b.Dy()/2, 4096), 256<<10))
	if err := fastPNGEncoder.Encode(&buf, m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeOpaquePNG(name string, m *image.RGBA) ([]byte, error) {
	if !m.Opaque() {
		return nil, fmt.Errorf("%s is transparent", name)
	}
	return encodePNG(m)
}

func encodeICNS(jobs []rasterJob, idxs []int) ([]byte, error) {
	icons := make([]*icns.Icon, len(macIcons))
	for i, kind := range macIcons {
		icons[i] = &icns.Icon{Type: kind, Image: jobs[idxs[i]].nrgba}
	}
	// Pre-encode each icns.Icon in parallel; Icon.WriteTo caches its PNG payload so IconSet.WriteTo reuses it directly.
	errs := make([]error, len(icons))
	var sizes [8]int64
	runParallel(len(icons), func(i int) {
		sizes[i], errs[i] = icons[i].WriteTo(io.Discard)
	})
	var total int64 = 8
	for i, err := range errs {
		if err != nil {
			return nil, err
		}
		total += sizes[i]
	}
	set := icns.IconSet{Icons: icons}
	var buf bytes.Buffer
	buf.Grow(int(total))
	if _, err := set.WriteTo(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeICO(jobs []rasterJob, idxs []int) ([]byte, error) {
	images := make([]image.Image, len(idxs))
	for i, idx := range idxs {
		images[i] = jobs[idx].nrgba
	}
	var buf bytes.Buffer
	buf.Grow(32 << 10)
	if err := goico.EncodeAll(&buf, images); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Find returns the index of the concept with that name, or 0.
func Find(concepts []Concept, name string) int {
	return max(0, slices.IndexFunc(concepts, func(c Concept) bool { return c.Name == name }))
}
