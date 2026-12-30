package studio

import (
	"bytes"
	"cmp"
	"image"
	"image/draw"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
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

func TestPass8FastScalersBitExactParity(t *testing.T) {
	src := displayFrame(protocol.StudioKindGame, "engineering", nil, 12)

	// 1. 4:1 full image and sub-region vs xdraw.ApproxBiLinear.Scale.
	{
		got := image.NewRGBA(image.Rect(0, 0, movieTileWidth, movieTileHeight))
		want := image.NewRGBA(image.Rect(0, 0, movieTileWidth, movieTileHeight))
		scaleRGBA4x1Region(got, 0, 0, src, 0, 0, 0, 0, movieTileWidth, movieTileHeight)
		xdraw.ApproxBiLinear.Scale(want, want.Bounds(), src, src.Bounds(), draw.Src, nil)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatal("scaleRGBA4x1Region full 768x432 -> 192x108 mismatch vs ApproxBiLinear")
		}

		// Sub-region check placed at an offset inside a larger sheet.
		sheetGot := image.NewRGBA(image.Rect(0, 0, movieTileWidth*2, movieTileHeight*2))
		sheetWant := image.NewRGBA(image.Rect(0, 0, movieTileWidth*2, movieTileHeight*2))
		scaleRGBA4x1Region(sheetGot, movieTileWidth, movieTileHeight, src, 0, 0, 17, 11, 143, 89)
		xdraw.ApproxBiLinear.Scale(sheetWant, image.Rect(movieTileWidth+17, movieTileHeight+11, movieTileWidth+143, movieTileHeight+89), src, image.Rect(17*4, 11*4, 143*4, 89*4), draw.Src, nil)
		if !bytes.Equal(sheetGot.Pix, sheetWant.Pix) {
			t.Fatal("scaleRGBA4x1Region sub-region mismatch vs ApproxBiLinear")
		}
	}

	// 2. 3:1 full image and sub-region vs xdraw.ApproxBiLinear.Scale.
	{
		const w, h = 256, 144
		got := image.NewRGBA(image.Rect(0, 0, w, h))
		want := image.NewRGBA(image.Rect(0, 0, w, h))
		scaleRGBA3x1Region(got, 0, 0, src, 0, 0, w, h)
		xdraw.ApproxBiLinear.Scale(want, want.Bounds(), src, src.Bounds(), draw.Src, nil)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatal("scaleRGBA3x1Region full 768x432 -> 256x144 mismatch vs ApproxBiLinear")
		}

		subGot := image.NewRGBA(image.Rect(0, 0, w, h*2))
		subWant := image.NewRGBA(image.Rect(0, 0, w, h*2))
		scaleRGBA3x1Region(subGot, 0, h, src, 12, 20, 210, 115)
		xdraw.ApproxBiLinear.Scale(subWant, image.Rect(12, h+20, 210, h+115), src, image.Rect(12*3, 20*3, 210*3, 115*3), draw.Src, nil)
		if !bytes.Equal(subGot.Pix, subWant.Pix) {
			t.Fatal("scaleRGBA3x1Region sub-region mismatch vs ApproxBiLinear")
		}
	}

	// 3. 3:2 (768x432 -> 512x288) vs xdraw.ApproxBiLinear.Scale.
	{
		got := image.NewRGBA(image.Rect(0, 0, staticDisplayWidth, staticDisplayHeight))
		want := image.NewRGBA(image.Rect(0, 0, staticDisplayWidth, staticDisplayHeight))
		scaleRGBA3to2(got, src)
		xdraw.ApproxBiLinear.Scale(want, want.Bounds(), src, src.Bounds(), draw.Src, nil)
		if !bytes.Equal(got.Pix, want.Pix) {
			t.Fatal("scaleRGBA3to2 768x432 -> 512x288 mismatch vs ApproxBiLinear")
		}
	}
}

func TestPass8CompanyFilmBitExactParity(t *testing.T) {
	companies := []string{protocol.StudioKindSoftware, protocol.StudioKindAgency, protocol.StudioKindContent}
	kinds := []string{"lobby", "play", "wall4"}
	for _, company := range companies {
		for _, kind := range kinds {
			got := companyFilm(company, kind).(*image.RGBA)
			w, h := movieTileWidth, movieTileHeight
			crop := image.Rect(0, 0, 768, 432)
			if kind == "lobby" {
				h, crop.Max.Y = movieTileHeight/2, 216
			}
			want := image.NewRGBA(image.Rect(0, 0, w*movieColumns, h*(movieFrames/movieColumns)))
			canvas := image.NewRGBA(image.Rect(0, 0, 768, 432))
			for i := range movieFrames {
				clear(canvas.Pix)
				companyFrame(company, kind, newSketch(canvas, company), i)
				x, y := i%movieColumns*w, i/movieColumns*h
				xdraw.ApproxBiLinear.Scale(want, image.Rect(x, y, x+w, y+h), canvas, crop, draw.Src, nil)
			}
			if !bytes.Equal(got.Pix, want.Pix) {
				t.Fatalf("company=%s kind=%s: companyFilm pixel mismatch vs reference ApproxBiLinear", company, kind)
			}
		}
	}
}

func TestPass8SpreadTagsParity(t *testing.T) {
	refSpread := func(tags []tag) {
		const gap = 4
		order := make([]int, len(tags))
		for i := range order {
			order[i] = i
		}
		slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(tags[b].y, tags[a].y) })
		for k, i := range order {
			a := &tags[i]
			for pass := 0; pass < len(order); pass++ {
				moved := false
				for _, j := range order[:k] {
					b := &tags[j]
					if absf(a.x-b.x) >= (a.w+b.w)/2+gap {
						continue
					}
					top := b.y - tagH - gap
					if b.bubble || b.marked {
						top -= 30
					}
					if a.y > top {
						a.y = top
						moved = true
					}
				}
				if !moved {
					break
				}
			}
		}
	}

	input := []tag{
		{x: 300, y: 200, w: 90, marked: true},
		{x: 310, y: 205, w: 80, bubble: true},
		{x: 305, y: 190, w: 85},
		{x: 600, y: 200, w: 90},
		{x: 315, y: 205, w: 70, bubble: true},
		{x: 295, y: 40, w: 100},
		{x: 295, y: 42, w: 100},
		{x: 100, y: 718, w: 80},
	}
	got := slices.Clone(input)
	want := slices.Clone(input)
	order := make([]int, len(got))
	spreadTagsWith(got, order)
	refSpread(want)
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("tag %d mismatch: got=%+v want=%+v", i, got[i], want[i])
		}
	}
}

func TestPass8FittingsPlaceFastPathParity(t *testing.T) {
	refPlace := func(b *fittings, shape *render3d.Mesh, x, y, z, w, h, d, pitch, yaw, roll float32) ([]vec, []vec) {
		var center vec
		if b.yaw == 0 {
			center = vec{X: b.origin.X + x, Y: b.origin.Y + y, Z: b.origin.Z + z}
		} else {
			center = b.origin.Add(frame{yaw: b.yaw}.turn(vec{X: x, Y: y, Z: z}))
		}
		invW, invH, invD := 1/w, 1/h, 1/d
		q := math3d.QuatFromEuler(pitch, yaw+b.yaw, roll)
		pos := make([]vec, len(shape.Positions))
		nrm := make([]vec, len(shape.Normals))
		for i, v := range shape.Positions {
			n := shape.Normals[i]
			pos[i] = center.Add(q.RotateVec3(vec{X: v.X * w, Y: v.Y * h, Z: v.Z * d}))
			nrm[i] = q.RotateVec3(vec{X: n.X * invW, Y: n.Y * invH, Z: n.Z * invD}.Norm())
		}
		return pos, nrm
	}

	b, err := newFittings(protocol.StudioKindGame)
	if err != nil {
		t.Fatalf("newFittings: %v", err)
	}
	b.origin = vec{X: 2.5, Y: 0.1, Z: -1.5}
	b.yaw = 0.73
	cases := []struct {
		name                             string
		shape                            *render3d.Mesh
		x, y, z, w, h, d, pitch, yaw, rl float32
	}{
		{"cube_yaw_only", &b.cube, 1, 2, 3, 0.8, 1.2, 0.5, 0, 0.45, 0},
		{"round_yaw_only", &b.round, -0.5, 0.7, 1.1, 0.3, 0.9, 0.3, 0, -1.1, 0},
		{"cube_general", &b.cube, 0.2, 0.4, 0.6, 0.4, 0.7, 0.9, 0.3, 0.5, -0.2},
	}
	for _, tc := range cases {
		start := len(b.mesh.Positions)
		b.place(tc.shape, 0xabcdef, tc.x, tc.y, tc.z, tc.w, tc.h, tc.d, tc.pitch, tc.yaw, tc.rl)
		wantPos, wantNrm := refPlace(&b, tc.shape, tc.x, tc.y, tc.z, tc.w, tc.h, tc.d, tc.pitch, tc.yaw, tc.rl)
		gotPos := b.mesh.Positions[start:]
		gotNrm := b.mesh.Normals[start:]
		for i := range wantPos {
			if gotPos[i].Sub(wantPos[i]).Len() > 1e-5 {
				t.Fatalf("%s vertex %d pos mismatch: got=%v want=%v", tc.name, i, gotPos[i], wantPos[i])
			}
			if gotNrm[i].Sub(wantNrm[i]).Len() > 1e-5 {
				t.Fatalf("%s vertex %d nrm mismatch: got=%v want=%v", tc.name, i, gotNrm[i], wantNrm[i])
			}
		}
	}
}

func TestPass8OfficeCrewsPtrsAndTypingRigParity(t *testing.T) {
	floorPlan := &layout
	baseCrews := [12]Crew{
		{Room: "engineering", Names: [4]string{"Alice", "Bob", "Cara", "Dan"}, Active: 1, Phase: "building"},
		{Room: "design", Names: [4]string{"Eve", "Frank", "", ""}, Active: 0, Phase: "review"},
	}
	for _, tc := range []struct {
		name  string
		hires int
		room  string
	}{
		{"full_hires_existing_room", protocol.MaxStudioHires, "engineering"},
		{"full_hires_missing_room", protocol.MaxStudioHires, "ops"},
		{"partial_hires_existing_room", 2, "engineering"},
	} {
		crewsCopy := baseCrews
		f := Floor{
			Room:   tc.room,
			Names:  [4]string{"Override", "Bob", "", ""},
			Active: 0,
			Hires:  tc.hires,
			Crews:  &crewsCopy,
		}
		var s1, s2 [13]Crew
		var ptrs [13]*Crew
		want := officeCrewsPlan(f, floorPlan, &s1)
		got := officeCrewsPtrs(f, floorPlan, &s2, &ptrs)
		if len(got) != len(want) {
			t.Fatalf("%s: len=%d want=%d", tc.name, len(got), len(want))
		}
		for i := range want {
			if *got[i] != want[i] {
				t.Fatalf("%s[%d]: got=%+v want=%+v", tc.name, i, *got[i], want[i])
			}
		}
	}

	// Verify rig.applyWithTyping produces identical joint rotations to rig.apply.
	makeDummyRig := func() *rig {
		root := scene3d.NewNode("root")
		g := &rig{root: root}
		for j, name := range jointNames {
			child := scene3d.NewNode(name)
			root.AddChild(child)
			g.joints[j] = child
		}
		return g
	}
	for _, model := range []string{"ken", "mira"} {
		tf := makeTypingFrame(3.75)
		st := seated(model, 3.75, 1)
		skinnedTypingFrame(&st, model, tf)
		gRef := makeDummyRig()
		gFast := makeDummyRig()
		gRef.apply(st)
		gFast.applyWithTyping(st, &tf)
		for j := range jointNames {
			if gFast.joints[j].Local.Rot != gRef.joints[j].Local.Rot {
				t.Fatalf("model=%s joint=%s: rot=%v want=%v", model, jointNames[j], gFast.joints[j].Local.Rot, gRef.joints[j].Local.Rot)
			}
		}
	}
}
