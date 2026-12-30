package studio

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// Static fittings share a single indexed mesh per room, inheriting its visibility and lighting.
type fittings struct {
	mesh                             render3d.Mesh
	colors                           []math3d.Vec4
	origin                           vec
	yaw                              float32
	cube, round, disc, leaf, cushion render3d.Mesh
	// company is the company type the storey is furnished for (companyLook).
	company     string
	countOnly   bool
	wantVerts   int
	wantIndices int
}

func (b *fittings) reserve(verts, indices int) {
	if verts > 0 {
		b.mesh.Positions = make([]vec, 0, verts)
		b.mesh.Normals = make([]vec, 0, verts)
		b.colors = make([]math3d.Vec4, 0, verts)
	}
	if indices > 0 {
		b.mesh.Indices = make([]uint32, 0, indices)
	}
}

func (b *fittings) resetPart() {
	b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
	b.countOnly, b.wantVerts, b.wantIndices = false, 0, 0
}

var linearByteLUT = func() (lut [256]float32) {
	for i := range lut {
		lut[i] = float32(math.Pow(float64(i)/255, 2.2))
	}
	return lut
}()

func linearTint(rgb int) math3d.Vec4 {
	return math3d.Vec4{X: linearByteLUT[(rgb>>16)&255], Y: linearByteLUT[(rgb>>8)&255], Z: linearByteLUT[rgb&255], W: 1}
}

func (b *fittings) place(shape *render3d.Mesh, tint int, x, y, z, w, h, d, pitch, yaw, roll float32) {
	if b.countOnly {
		b.wantVerts += len(shape.Positions)
		b.wantIndices += len(shape.Indices)
		return
	}
	var center vec
	if b.yaw == 0 {
		center = vec{X: b.origin.X + x, Y: b.origin.Y + y, Z: b.origin.Z + z}
	} else {
		center = b.origin.Add(frame{yaw: b.yaw}.turn(vec{X: x, Y: y, Z: z}))
	}
	base := uint32(len(b.mesh.Positions))
	nVerts := len(shape.Positions)
	nIdx := len(shape.Indices)
	if cap(b.mesh.Positions)-len(b.mesh.Positions) < nVerts {
		b.mesh.Positions = slices.Grow(b.mesh.Positions, nVerts)
		b.mesh.Normals = slices.Grow(b.mesh.Normals, nVerts)
		b.colors = slices.Grow(b.colors, nVerts)
	}
	if cap(b.mesh.Indices)-len(b.mesh.Indices) < nIdx {
		b.mesh.Indices = slices.Grow(b.mesh.Indices, nIdx)
	}
	vStart := len(b.mesh.Positions)
	b.mesh.Positions = b.mesh.Positions[:vStart+nVerts]
	b.mesh.Normals = b.mesh.Normals[:vStart+nVerts]
	b.colors = b.colors[:vStart+nVerts]
	dstPos := b.mesh.Positions[vStart : vStart+nVerts]
	dstNrm := b.mesh.Normals[vStart : vStart+nVerts]
	dstCol := b.colors[vStart : vStart+nVerts]
	srcPos := shape.Positions
	srcNrm := shape.Normals
	color := linearTint(tint)
	isUnitCube := shape == &b.cube && w > 0 && h > 0 && d > 0
	if pitch == 0 && yaw == 0 && b.yaw == 0 && roll == 0 {
		if isUnitCube {
			for i, v := range srcPos {
				dstPos[i] = vec{X: center.X + v.X*w, Y: center.Y + v.Y*h, Z: center.Z + v.Z*d}
				dstNrm[i] = srcNrm[i]
				dstCol[i] = color
			}
		} else {
			invW, invH, invD := 1/w, 1/h, 1/d
			for i, v := range srcPos {
				n := srcNrm[i]
				dstPos[i] = vec{X: center.X + v.X*w, Y: center.Y + v.Y*h, Z: center.Z + v.Z*d}
				dstNrm[i] = vec{X: n.X * invW, Y: n.Y * invH, Z: n.Z * invD}.Norm()
				dstCol[i] = color
			}
		}
	} else if pitch == 0 && roll == 0 {
		sy64, cy64 := math.Sincos(float64(yaw + b.yaw))
		sy, cy := float32(sy64), float32(cy64)
		if isUnitCube {
			for i, v := range srcPos {
				px, py, pz := v.X*w, v.Y*h, v.Z*d
				n := srcNrm[i]
				dstPos[i] = vec{X: center.X + px*cy + pz*sy, Y: center.Y + py, Z: center.Z + pz*cy - px*sy}
				dstNrm[i] = vec{X: n.X*cy + n.Z*sy, Y: n.Y, Z: n.Z*cy - n.X*sy}
				dstCol[i] = color
			}
		} else {
			invW, invH, invD := 1/w, 1/h, 1/d
			for i, v := range srcPos {
				px, py, pz := v.X*w, v.Y*h, v.Z*d
				n := srcNrm[i]
				nn := vec{X: n.X * invW, Y: n.Y * invH, Z: n.Z * invD}.Norm()
				dstPos[i] = vec{X: center.X + px*cy + pz*sy, Y: center.Y + py, Z: center.Z + pz*cy - px*sy}
				dstNrm[i] = vec{X: nn.X*cy + nn.Z*sy, Y: nn.Y, Z: nn.Z*cy - nn.X*sy}
				dstCol[i] = color
			}
		}
	} else {
		invW, invH, invD := 1/w, 1/h, 1/d
		q := math3d.QuatFromEuler(pitch, yaw+b.yaw, roll)
		if isUnitCube {
			for i, v := range srcPos {
				point := q.RotateVec3(vec{X: v.X * w, Y: v.Y * h, Z: v.Z * d})
				dstPos[i] = center.Add(point)
				dstNrm[i] = q.RotateVec3(srcNrm[i])
				dstCol[i] = color
			}
		} else {
			for i, v := range srcPos {
				n := srcNrm[i]
				point := q.RotateVec3(vec{X: v.X * w, Y: v.Y * h, Z: v.Z * d})
				normal := q.RotateVec3(vec{X: n.X * invW, Y: n.Y * invH, Z: n.Z * invD}.Norm())
				dstPos[i] = center.Add(point)
				dstNrm[i] = normal
				dstCol[i] = color
			}
		}
	}
	iStart := len(b.mesh.Indices)
	b.mesh.Indices = b.mesh.Indices[:iStart+nIdx]
	dstIdx := b.mesh.Indices[iStart : iStart+nIdx]
	for i, j := range shape.Indices {
		dstIdx[i] = base + j
	}
}

func (b *fittings) box(c int, x, y, z, w, h, d float32) {
	b.place(&b.cube, c, x, y, z, w, h, d, 0, 0, 0)
}
func (b *fittings) trim(c int, x, y, z, w, h, d float32) {
	b.place(&b.round, c, x, y, z, w, h, d, 0, 0, 0)
}
func (b *fittings) cylinder(c int, x, y, z, w, h float32) {
	b.place(&b.disc, c, x, y, z, w, h, w, 0, 0, 0)
}

var (
	fittingsShapesOnce sync.Once
	fittingsBaseShapes struct {
		cube, round, disc, leaf, cushion render3d.Mesh
		err                              error
	}
)

func loadFittingsShapes() error {
	fittingsShapesOnce.Do(func() {
		cube, err := scenemodel.PrimitiveMesh("box")
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		rounded, err := csg.RoundedBox(vec{X: 1, Y: 1, Z: 1}, .09, 1)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		disc, err := csg.Cylinder(.5, 1, 16)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		leaf, err := csg.Sphere(.5, 8, 5)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		pillow, err := csg.Sphere(.5, 14, 8)
		if err != nil {
			fittingsBaseShapes.err = err
			return
		}
		cushion := pillow.ToMesh().Mesh
		// A superellipsoid has a soft rectangular silhouette and a convex centre. Transform normals with the inverse Jacobian.
		soft := func(v float32) float32 { return float32(math.Copysign(math.Sqrt(math.Abs(float64(v)*.5)), float64(v))) }
		for i, v := range cushion.Positions {
			y, z := soft(v.Y), soft(v.Z)
			cushion.Positions[i] = vec{X: v.X, Y: y, Z: z}
			cushion.Normals[i] = vec{X: v.X, Y: 4 * v.Y * absf(y), Z: 4 * v.Z * absf(z)}.Norm()
		}
		fittingsBaseShapes.cube = cube
		fittingsBaseShapes.round = rounded.ToMesh().Mesh
		fittingsBaseShapes.disc = disc.ToMesh().Mesh
		fittingsBaseShapes.leaf = leaf.ToMesh().Mesh
		fittingsBaseShapes.cushion = cushion
	})
	return fittingsBaseShapes.err
}

func newFittings(company string) (fittings, error) {
	if err := loadFittingsShapes(); err != nil {
		return fittings{}, err
	}
	return fittings{
		cube:    fittingsBaseShapes.cube,
		round:   fittingsBaseShapes.round,
		disc:    fittingsBaseShapes.disc,
		leaf:    fittingsBaseShapes.leaf,
		cushion: fittingsBaseShapes.cushion,
		company: company,
	}, nil
}

func attachFittingMesh(scene *scenemodel.Built, parent *scene3d.Node, object, name string, mesh render3d.Mesh, colors []math3d.Vec4, bounds math3d.AABB) error {
	if parent == nil || len(colors) == 0 {
		return fmt.Errorf("missing studio detail anchor or geometry: %s", name)
	}
	node := scene3d.NewNode("detail_" + name)
	node.SetLocalBounds(bounds)
	if err := parent.AddChild(node); err != nil {
		return err
	}
	part := scenemodel.Part{Mesh: mesh, MeshID: uint32(scene.Meshes), MaterialID: uint32(scene.Materials), VertexColors: colors, Material: scenemodel.Material{BaseColor: linearTint(0xffffff), Roughness: .52}}
	scene.Meshes++
	scene.Materials++
	shadow := render3d.ShadowOn
	if name == "canopy" || name == "roofs" || strings.HasPrefix(name, "eave") || strings.HasPrefix(name, "district") {
		shadow = render3d.ShadowOff
	}
	scene.Drawables = append(scene.Drawables, &scenemodel.Drawable{Object: object, Node: node, Parts: []scenemodel.Part{part}, Shadow: shadow})
	return nil
}

func (b *fittings) attach(scene *scenemodel.Built, parent *scene3d.Node, object, name string) error {
	if parent == nil || len(b.colors) == 0 {
		return fmt.Errorf("missing studio detail anchor or geometry: %s", name)
	}
	bounds := b.mesh.Bounds()
	err := attachFittingMesh(scene, parent, object, name, b.mesh, b.colors, bounds)
	b.mesh, b.colors, b.origin, b.yaw = render3d.Mesh{}, nil, vec{}, 0
	return err
}

func fitStorey(scene *scenemodel.Built, layout *officeLayout, company string) error {
	company = companyLook(company)
	b, err := newFittings(company)
	if err != nil {
		return err
	}
	// Pre-collect station display kinds so background display synthesis builds all room, prop,
	// and station textures in one batch while refineOfficeMeshes and fittings run on the main thread.
	var extraDisplays []string
	b.countOnly = true
	for _, room := range layout.Rooms {
		for _, p := range b.stations(room) {
			extraDisplays = append(extraDisplays, p.kind)
		}
	}
	b.resetPart()
	surfaces := startFinishSurfaces(scene, company, extraDisplays)
	if err := refineOfficeMeshes(scene); err != nil {
		_, _ = surfaces.apply()
		return err
	}
	attachPart := func(parent *scene3d.Node, object, name string, buildFn func() []stationPanel) ([]stationPanel, error) {
		b.resetPart()
		b.countOnly = true
		_ = buildFn()
		verts, indices := b.wantVerts, b.wantIndices
		b.resetPart()
		b.reserve(verts, indices)
		panels := buildFn()
		mesh, colors := b.mesh, b.colors
		bounds := mesh.Bounds()
		err := attachFittingMesh(scene, parent, object, name, mesh, colors, bounds)
		b.resetPart()
		if err != nil {
			return nil, err
		}
		return panels, nil
	}
	type pendingPanels struct {
		drawable *scenemodel.Drawable
		panels   []stationPanel
	}
	var allPanels []pendingPanels
	var panelKinds []string
	propsByRoom := indexRoomProps(scene)
	for _, room := range layout.Rooms {
		key := "room_" + room.ID
		root := scene.Objects[key]
		root.SetPosition(room.frame().origin)
		props := propsByRoom[room.ID]
		equipRoomWith(scene, room, company, props)
		vacateSeatsWith(scene, room, props)
		panels, err := attachPart(root, key, room.ID, func() []stationPanel {
			b.room(room)
			b.origin, b.yaw = vec{}, 0
			return b.stations(room)
		})
		if err != nil {
			_, _ = surfaces.apply()
			return err
		}
		if len(panels) > 0 {
			allPanels = append(allPanels, pendingPanels{drawable: scene.Drawables[len(scene.Drawables)-1], panels: panels})
			for _, p := range panels {
				panelKinds = append(panelKinds, p.kind)
			}
		}
		if room.level == 3 && room.ID == "meeting" {
			if _, err := attachPart(root, key, "vocal", func() []stationPanel {
				b.vocalBooth()
				return nil
			}); err != nil {
				_, _ = surfaces.apply()
				return err
			}
			if _, err := attachPart(root, key, "glass", func() []stationPanel {
				b.box(0x78acc2, 2.54, 1.54, -.94, .018, 1.18, 1.94)
				return nil
			}); err != nil {
				_, _ = surfaces.apply()
				return err
			}
			glass := &scene.Drawables[len(scene.Drawables)-1].Parts[0].Material
			glass.BaseColor.W = .22
			glass.AlphaMode = render3d.AlphaBlend
			for i, name := range []string{"boothA", "boothB"} {
				idx := i
				if _, err := attachPart(root, key, name, func() []stationPanel {
					b.boothDoor(idx)
					return nil
				}); err != nil {
					_, _ = surfaces.apply()
					return err
				}
			}
		}
	}
	floor := scene.Objects["office_floor"]
	if _, err := attachPart(floor, "office_floor", "atrium", func() []stationPanel {
		b.atrium()
		if layout.level >= 2 {
			tint := []int{0, 0, 0x26758b, 0xc27949, 0x5968b3}[layout.level]
			for _, x := range layout.Lifts {
				// The lobby faces +Z. Right-hand strokes are on the negative X side.
				z := layout.Bounds.Max[1] + .103
				x -= .06
				for segment, on := range []string{"", "", "1101101", "0111100", "1011101"}[layout.level] {
					if on != '1' {
						continue
					}
					switch segment {
					case 0, 3, 6:
						b.box(ice, x, 2.54-float32(segment/3)*.055, z, .086, .016, .006)
					default:
						dx, dy := float32(-.034), float32(2.512)
						if segment == 2 || segment == 5 {
							dx = -dx
						}
						if segment == 4 || segment == 5 {
							dy -= .055
						}
						b.box(ice, x+dx, dy, z, .017, .047, .006)
					}
				}
			}
			for _, r := range layout.Rooms {
				at := r.at(r.Doorway)
				b.box(tint, at.X, .022, at.Z, 1.32, .004, .11)
				for j := 0; j <= layout.level; j++ {
					b.box(tint, at.X-.58+.16*float32(j), .022, at.Z+.16, .09, .004, .12)
				}
			}
		}
		if layout.level == 3 {
			// The creative wing uses warm timber between the art and animation bays.
			b.box(0xab8563, -16.75, .012, 10.2, 4.01, .006, 4.78)
			for i := range 15 {
				b.box(0x785844, -18.506+float32(i)*.25, .016, 10.2, .008, .002, 4.76)
			}
		} else if layout.level == 4 {
			// A continuous service lane joins the two test entrances without blocking the lifts.
			for _, x := range []float32{15.34, 15.66} {
				b.box(teal, x, .017, 0, .06, .003, 10.2)
			}
			for _, z := range []float32{-5.1, 5.1} {
				b.box(teal, 18.2, .017, z, 11.4, .003, .08)
				for _, x := range []float32{12.5, 15.5, 23.9} {
					b.cylinder(ice, x, .021, z, .33, .004)
				}
			}
		} else if layout.level > 0 {
			// Follow the two main production runs, terminating at the department entrances.
			color := []int{0, 0xc79242, 0x23919a}[layout.level]
			for _, room := range layout.Rooms {
				if room.Kind != "desk" {
					continue
				}
				entry := room.at(room.Doorway)
				b.box(color, entry.X, .017, entry.Z, 1.4, .005, .12)
				for k := range 3 {
					b.box(color, entry.X-.56+float32(k)*.56, .017, entry.Z-.22, .36, .005, .06)
				}
			}
		} else {
			// A shared exhibition floor connects the scale model, artwork and playable preview.
			b.box(0xd5c4ae, 0, .017, -10.2, 26, .003, 5.04)
			for _, z := range []float32{-12.63, -7.77} {
				b.box(brass, 0, .021, z, 26, .003, .055)
			}
			for _, x := range []float32{-10, 0, 10} {
				b.cylinder(0x344456, x, .023, -10.5, 4.22, .004)
				b.cylinder(brass, x, .026, -10.5, 4.08, .003)
				b.cylinder(0x24344b, x, .029, -10.5, 4.01, .003)
			}
		}
		return nil
	}); err != nil {
		_, _ = surfaces.apply()
		return err
	}
	rooftopIndex := indexRooftopDrawables(scene)
	if _, err := attachPart(floor, "office_floor", "roofs", func() []stationPanel {
		b.rooftopsWith(scene, rooftopIndex)
		return nil
	}); err != nil {
		_, _ = surfaces.apply()
		return err
	}
	if _, err := attachPart(floor, "office_floor", "eaveRing", func() []stationPanel {
		for side := range 4 {
			b.eave(side, layout)
		}
		return nil
	}); err != nil {
		_, _ = surfaces.apply()
		return err
	}
	if _, err := attachPart(floor, "office_floor", "eaveLift", func() []stationPanel {
		b.box(0xbcc6ca, liftCenter(), ceilingY+.17, layout.Bounds.Max[1]-1.14, 6.45, .24, 2.06)
		b.box(graphite, liftCenter(), ceilingY+.302, layout.Bounds.Max[1]-1.14, 6.22, .024, 1.84)
		for _, x := range layout.Lifts {
			b.box(0x879ba6, x, ceilingY+.344, layout.Bounds.Max[1]-1.14, 2.57, .06, 1.62)
		}
		return nil
	}); err != nil {
		_, _ = surfaces.apply()
		return err
	}
	if _, err := attachPart(scene.Objects["office_ceiling"], "office_ceiling", "canopy", func() []stationPanel {
		b.roofDeck()
		b.canopy(layout)
		if layout.level == 3 {
			room, _ := layout.room("meeting")
			b.origin = room.frame().origin
			b.box(0x29384a, 3.38, 2.81, -.97, 1.82, .09, 2.73)
			for i := range 5 {
				b.trim(0x434d60, 3.38, 2.735, -1.82+.42*float32(i), 1.48, .08, .36)
			}
			b.origin = vec{}
		}
		return nil
	}); err != nil {
		_, _ = surfaces.apply()
		return err
	}
	for i := range 4 {
		idx := i
		if _, err := attachPart(floor, "office_floor", fmt.Sprintf("district%d", i), func() []stationPanel {
			b.district(idx)
			return nil
		}); err != nil {
			_, _ = surfaces.apply()
			return err
		}
	}
	display, prewarmDisplays := surfaces.apply()
	prewarmDisplays(panelKinds)
	for _, group := range allPanels {
		for _, panel := range group.panels {
			panel.mountOn(scene, group.drawable, &b, display)
		}
	}
	return nil
}

// dedupeRigidPropMeshes merges byte-identical rigid geometries loaded from distinct prop GLBs
// (such as prop_beanbag_jade/rose/gold and prop_monitor_dual/prop_monitor_dual_bare) onto one
// shared MeshID so subdivision, far-LOD generation, and GPU vertex/index buffers are built once
// while preserving each part's independent MaterialID.
func dedupeRigidPropMeshes(scene *scenemodel.Built) {
	type meshEntry struct {
		meshID    uint32
		mesh      render3d.Mesh
		colors    []math3d.Vec4
		hasNormal bool
	}
	sameMesh := func(a, b render3d.Mesh, ca, cb []math3d.Vec4, na, nb bool) bool {
		return na == nb &&
			slices.Equal(a.Positions, b.Positions) &&
			slices.Equal(a.Normals, b.Normals) &&
			slices.Equal(a.UVs, b.UVs) &&
			slices.Equal(a.UV2s, b.UV2s) &&
			slices.Equal(a.Tangents, b.Tangents) &&
			slices.Equal(a.Indices, b.Indices) &&
			slices.Equal(ca, cb)
	}
	type meshShapeKey struct {
		pos, norm, uv, uv2, tan, idx, col int
		hasNormal                         bool
	}
	shapeOf := func(m render3d.Mesh, colors []math3d.Vec4, hasNormal bool) meshShapeKey {
		return meshShapeKey{
			pos:       len(m.Positions),
			norm:      len(m.Normals),
			uv:        len(m.UVs),
			uv2:       len(m.UV2s),
			tan:       len(m.Tangents),
			idx:       len(m.Indices),
			col:       len(colors),
			hasNormal: hasNormal,
		}
	}

	byShape := make(map[meshShapeKey][]meshEntry, 64)
	resolved := make(map[uint32]meshEntry, 64)
	for _, d := range scene.Drawables {
		if d.Skin != nil || !strings.HasPrefix(d.Object, "prop_") {
			continue
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			if len(p.Mesh.Positions) == 0 {
				continue
			}
			hasNormal := p.Material.NormalTexture != nil
			if canonical, ok := resolved[p.MeshID]; ok {
				if canonical.meshID != p.MeshID && canonical.hasNormal == hasNormal {
					p.MeshID = canonical.meshID
					p.Mesh = canonical.mesh
					if len(canonical.colors) > 0 {
						p.VertexColors = canonical.colors
					}
				}
				continue
			}
			key := shapeOf(p.Mesh, p.VertexColors, hasNormal)
			var matched *meshEntry
			for j := range byShape[key] {
				cand := &byShape[key][j]
				if sameMesh(cand.mesh, p.Mesh, cand.colors, p.VertexColors, cand.hasNormal, hasNormal) {
					matched = cand
					break
				}
			}
			if matched != nil {
				resolved[p.MeshID] = *matched
				p.MeshID = matched.meshID
				p.Mesh = matched.mesh
				if len(matched.colors) > 0 {
					p.VertexColors = matched.colors
				}
			} else {
				entry := meshEntry{meshID: p.MeshID, mesh: p.Mesh, colors: p.VertexColors, hasNormal: hasNormal}
				byShape[key] = append(byShape[key], entry)
				resolved[p.MeshID] = entry
			}
		}
	}
}

// skinnedSubdivKey is a mesh that several parts share.
type skinnedSubdivKey struct {
	posPtr     *vec
	posLen     int
	idxLen     int
	jointCount int
}

// Preserve the facial morph topology and the inexpensive distant staff rigs. Smooth the active cast with the engine's skin-aware Loop implementation.
func refineOfficeMeshes(scene *scenemodel.Built) error {
	type rigidJob struct {
		meshID    uint32
		nodeName  string
		src       render3d.Mesh
		hasNormal bool
		parts     []*scenemodel.Part
		out       render3d.Mesh
		err       error
	}
	type skinnedJob struct {
		nodeName   string
		srcMesh    render3d.Mesh
		srcSkin    *scenemodel.PartSkin
		parts      []*scenemodel.Part
		jointCount int
		outMesh    render3d.Mesh
		outSkin    *scenemodel.PartSkin
		err        error
	}

	rigidJobsByID := map[uint32]*rigidJob{}
	skinnedJobsByKey := map[skinnedSubdivKey]*skinnedJob{}
	var rigidJobs []*rigidJob
	var skinnedJobs []*skinnedJob

	for _, d := range scene.Drawables {
		if strings.HasPrefix(d.Object, "prop_") || (d.Skin == nil && !strings.HasPrefix(d.Object, "staff_")) {
			for i := range d.Parts {
				p := &d.Parts[i]
				switch d.Node.Name {
				case "sofa", "sofa_long", "beanbag_jade", "beanbag_rose", "beanbag_gold", "chair", "round_table", "plant", "coat", "cuffL", "cuffR", "shoeL", "shoeR", "bootL", "bootR", "armL", "armR", "legL", "legR":
					if job, ok := rigidJobsByID[p.MeshID]; ok {
						job.parts = append(job.parts, p)
						continue
					}
					src := p.Mesh
					hasNormal := p.Material.NormalTexture != nil
					if !hasNormal && len(src.Tangents) > 0 {
						// Avoid regenerating tangents inside Subdivide for meshes without a normal map.
						src.Tangents = nil
					}
					job := &rigidJob{
						meshID:    p.MeshID,
						nodeName:  d.Node.Name,
						src:       src,
						hasNormal: hasNormal,
						parts:     []*scenemodel.Part{p},
					}
					rigidJobsByID[p.MeshID] = job
					rigidJobs = append(rigidJobs, job)
				}
			}
			continue
		}
		if d.Skin == nil || strings.HasPrefix(d.Object, "staff_") {
			continue
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			// Smooth only coarse skinned ornament parts (<10k tris); already-dense 20k-100k hero body/cape sculpts do not benefit from 4x subdivision and otherwise add ~2.4M triangles (~180 MB GPU + ~140 MB CPU heap).
			if p.Skin == nil || p.Material.Unlit || len(p.VertexColors) > 0 || len(p.Mesh.Indices) < 300 || len(p.Mesh.Indices) >= 30_000 {
				continue
			}
			m := p.Mesh
			var cacheKey skinnedSubdivKey
			if len(m.Positions) > 0 {
				cacheKey = skinnedSubdivKey{
					posPtr:     &m.Positions[0],
					posLen:     len(m.Positions),
					idxLen:     len(m.Indices),
					jointCount: len(d.Skin.Joints),
				}
				if job, ok := skinnedJobsByKey[cacheKey]; ok {
					job.parts = append(job.parts, p)
					continue
				}
			}
			job := &skinnedJob{
				nodeName:   d.Node.Name,
				srcMesh:    m,
				srcSkin:    p.Skin,
				parts:      []*scenemodel.Part{p},
				jointCount: len(d.Skin.Joints),
			}
			if cacheKey.posPtr != nil {
				skinnedJobsByKey[cacheKey] = job
			}
			skinnedJobs = append(skinnedJobs, job)
		}
	}

	totalJobs := len(rigidJobs) + len(skinnedJobs)
	if totalJobs == 0 {
		return nil
	}
	workers := min(totalJobs, runtime.GOMAXPROCS(0))
	if workers <= 1 {
		for _, job := range rigidJobs {
			mesh, err := job.src.Subdivide(1)
			if err != nil {
				return fmt.Errorf("smooth %s: %w", job.nodeName, err)
			}
			if job.hasNormal {
				for k := range mesh.Tangents {
					mesh.Tangents[k].W *= -1
				}
			}
			job.out = mesh
		}
		for _, job := range skinnedJobs {
			m := job.srcMesh
			fine, err := render3d.SubdivideSkinned(render3d.SkinnedMesh{Positions: m.Positions, Normals: m.Normals, Indices: m.Indices, UVs: m.UVs, UV2s: m.UV2s, Tangents: m.Tangents, Joints: job.srcSkin.Joints, Weights: job.srcSkin.Weights, JointCount: job.jointCount}, 1)
			if err != nil {
				return fmt.Errorf("smooth %s: %w", job.nodeName, err)
			}
			job.outMesh = render3d.Mesh{Positions: fine.Positions, Normals: fine.Normals, Indices: fine.Indices, UVs: fine.UVs, UV2s: fine.UV2s, Tangents: fine.Tangents}
			job.outSkin = &scenemodel.PartSkin{Joints: fine.Joints, Weights: fine.Weights}
		}
	} else {
		work := make(chan int, totalJobs)
		for i := range totalJobs {
			work <- i
		}
		close(work)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for idx := range work {
					if idx < len(rigidJobs) {
						job := rigidJobs[idx]
						mesh, err := job.src.Subdivide(1)
						if err != nil {
							job.err = fmt.Errorf("smooth %s: %w", job.nodeName, err)
							continue
						}
						if job.hasNormal {
							for k := range mesh.Tangents {
								mesh.Tangents[k].W *= -1
							}
						}
						job.out = mesh
					} else {
						job := skinnedJobs[idx-len(rigidJobs)]
						m := job.srcMesh
						fine, err := render3d.SubdivideSkinned(render3d.SkinnedMesh{Positions: m.Positions, Normals: m.Normals, Indices: m.Indices, UVs: m.UVs, UV2s: m.UV2s, Tangents: m.Tangents, Joints: job.srcSkin.Joints, Weights: job.srcSkin.Weights, JointCount: job.jointCount}, 1)
						if err != nil {
							job.err = fmt.Errorf("smooth %s: %w", job.nodeName, err)
							continue
						}
						job.outMesh = render3d.Mesh{Positions: fine.Positions, Normals: fine.Normals, Indices: fine.Indices, UVs: fine.UVs, UV2s: fine.UV2s, Tangents: fine.Tangents}
						job.outSkin = &scenemodel.PartSkin{Joints: fine.Joints, Weights: fine.Weights}
					}
				}
			}()
		}
		wg.Wait()
	}

	for _, job := range rigidJobs {
		if job.err != nil {
			return job.err
		}
		for _, p := range job.parts {
			p.Mesh = job.out
		}
	}
	for _, job := range skinnedJobs {
		if job.err != nil {
			return job.err
		}
		for _, p := range job.parts {
			p.Mesh = job.outMesh
			p.Skin = job.outSkin
		}
	}
	return nil
}

// Both meshes inherit visibility, picking identity and motion from the authored prop.
type furnitureDistance struct {
	far     *scene3d.Node
	distant bool
}

func furnitureSources(scene *scenemodel.Built) map[uint32]render3d.Mesh {
	sources := map[uint32]render3d.Mesh{}
	for _, d := range scene.Drawables {
		if d.Skin != nil || !strings.HasPrefix(d.Object, "prop_") || len(d.Node.Children()) != 0 {
			continue
		}
		switch d.Node.Name {
		case "chair", "plant", "sofa", "sofa_long", "round_table", "beanbag_jade", "beanbag_rose", "beanbag_gold":
			for _, p := range d.Parts {
				sources[p.MeshID] = p.Mesh
			}
		}
	}
	return sources
}

func addFurnitureDistance(scene *scenemodel.Built, sources map[uint32]render3d.Mesh) error {
	ids := map[uint32]uint32{}
	for _, d := range scene.Drawables {
		if len(d.Parts) == 0 || d.Skin != nil || !strings.HasPrefix(d.Object, "prop_") || len(d.Node.Children()) != 0 {
			continue
		}
		if m, ok := sources[d.Parts[0].MeshID]; !ok || len(m.Indices) >= len(d.Parts[0].Mesh.Indices) {
			continue
		}
		parent := d.Node
		far := *d
		far.Parts = append([]scenemodel.Part(nil), d.Parts...)
		for i := range far.Parts {
			p := &far.Parts[i]
			m, ok := sources[p.MeshID]
			if !ok {
				return fmt.Errorf("missing original geometry for %s", d.Object)
			}
			id, ok := ids[p.MeshID]
			if !ok {
				id = uint32(scene.Meshes)
				scene.Meshes++
				ids[p.MeshID] = id
			}
			p.MeshID, p.Mesh = id, m
		}
		near, low := scene3d.NewNode(parent.Name), scene3d.NewNode(parent.Name)
		for _, child := range []*scene3d.Node{near, low} {
			child.Layer = parent.Layer
			child.SetLocalBounds(parent.LocalBounds)
			if err := parent.AddChild(child); err != nil {
				return err
			}
		}
		near.UserData = &furnitureDistance{far: low}
		low.SetEnabled(false)
		d.Node, far.Node = near, low
		scene.Drawables = append(scene.Drawables, &far)
	}
	return nil
}

// deferShadeModels keeps models/shadow.glb on the first shade object so scenemodel.Build
// parses and builds its 32 concentric rings once, while clearing the model path on all other
// shade* copies so compactShadeDrawables can attach the single merged mesh directly without
// creating and discarding 2,240+ throwaway nodes and drawables.
func deferShadeModels(doc *sceneformat.SceneDoc) []string {
	var deferred []string
	keptTemplate := false
	for li := range doc.Layers {
		layer := &doc.Layers[li]
		for oi := range layer.Objects {
			o := &layer.Objects[oi]
			if !strings.HasPrefix(o.ID, "shade") || o.Model != "models/shadow.glb" || len(o.Children) > 0 {
				continue
			}
			if !keptTemplate {
				keptTemplate = true
				continue
			}
			o.Model = ""
			deferred = append(deferred, o.ID)
		}
	}
	return deferred
}

// compactSceneDrawables merges large sets of immutable static rigid drawables
// (blob shadow concentric rings, office_ceiling slab grids, unnamed office_floor
// skyline blocks, and static room parts) and prunes permanently hidden room
// geometry after fitStorey/fitPromenade have finished reading per-node metadata.
// This cuts Office scene drawables by ~75%, reducing setup, per-frame PrepareScene
// CPU time, and GPU uniform buffer overhead with identical geometry and materials.
func compactSceneDrawables(scene *scenemodel.Built, office bool, deferredShades ...[]string) {
	if scene == nil || len(scene.Drawables) == 0 {
		return
	}
	var extraShades []string
	if len(deferredShades) > 0 {
		extraShades = deferredShades[0]
	}
	removed := make([]bool, len(scene.Drawables))
	removedCount := 0
	detachedNodes := make(map[*scene3d.Node]bool, 256)
	var added []*scenemodel.Drawable

	// 1. Merge each shade* object's 32 concentric alpha-blended rings into one shared
	// vertex-colored mesh and material (2,272 -> 71 drawables in office; 160 -> 5 in campus).
	removedCount += compactShadeDrawables(scene, extraShades, removed, detachedNodes, &added)

	if office {
		// 2. Merge static glTF office_ceiling drawables by (MaterialID, Shadow, UV layout) (1,845 -> 7 drawables).
		if ceilRoot := scene.Objects["office_ceiling"]; ceilRoot != nil {
			removedCount += mergeStaticChildDrawables(scene, ceilRoot, "office_ceiling", "merged_ceiling", false, false,
				func(d *scenemodel.Drawable) bool {
					if d.Object != "office_ceiling" || d.Skin != nil || len(d.Parts) != 1 || d.Node == nil {
						return false
					}
					if strings.HasPrefix(d.Node.Name, "detail_") || d.Node.Parent() != ceilRoot {
						return false
					}
					p := &d.Parts[0]
					return d.Node.Visible && d.Node.Enabled && len(d.Node.Children()) == 0 &&
						len(p.VertexColors) == 0 && p.Material.BaseColorTexture == nil && p.Material.NormalTexture == nil
				},
				removed, detachedNodes, &added,
			)
		}

		// 3. Merge unnamed office_floor skyline blocks into spatial quadrants by (MaterialID, Shadow, UV layout) (3,218 -> ~56 drawables).
		if floorRoot := scene.Objects["office_floor"]; floorRoot != nil {
			removedCount += mergeStaticChildDrawables(scene, floorRoot, "office_floor", "merged_skyline", true, false,
				func(d *scenemodel.Drawable) bool {
					if d.Object != "office_floor" || d.Skin != nil || len(d.Parts) != 1 || d.Node == nil {
						return false
					}
					if d.Node.Name != "" || d.Node.Parent() != floorRoot {
						return false
					}
					p := &d.Parts[0]
					return d.Node.Visible && d.Node.Enabled && len(d.Node.Children()) == 0 &&
						len(p.VertexColors) == 0 && p.Material.NormalTexture == nil && len(p.Mesh.Positions) <= 256
				},
				removed, detachedNodes, &added,
			)
		}

		// 4. Prune permanently-hidden room_* drawables (hidden by equipRoomWith/vacateSeatsWith)
		// and merge remaining static non-wall, non-screen, non-art low-poly room parts per room.
		removedCount += compactRoomDrawables(scene, removed, detachedNodes, &added)
	}

	if removedCount == 0 && len(added) == 0 {
		return
	}

	// Detach merged/pruned child nodes from their parents in reverse child order.
	parents := make(map[*scene3d.Node]bool, 128)
	for n := range detachedNodes {
		if p := n.Parent(); p != nil {
			parents[p] = true
		}
	}
	for p := range parents {
		children := p.Children()
		for i := len(children) - 1; i >= 0; i-- {
			if detachedNodes[children[i]] {
				p.RemoveChild(children[i])
			}
		}
	}

	kept := make([]*scenemodel.Drawable, 0, len(scene.Drawables)-removedCount+len(added))
	for i, d := range scene.Drawables {
		if !removed[i] {
			kept = append(kept, d)
		}
	}
	kept = append(kept, added...)
	scene.Drawables = kept
}

func compactRoomDrawables(scene *scenemodel.Built, removed []bool, detached map[*scene3d.Node]bool, added *[]*scenemodel.Drawable) int {
	walls := cutWalls(scene)
	wallNodes := make(map[*scene3d.Node]bool, len(walls))
	for i := range walls {
		wallNodes[walls[i].node] = true
	}
	// Protect any room_* drawable whose glTF material is a screen/lamp/sign (e.g. desk status strips).
	protected := make(map[*scenemodel.Drawable]bool, 128)
	officeParts(scene, func(d *scenemodel.Drawable, _ int, material string) {
		if strings.HasPrefix(d.Object, "room_") && (material == "screen" || material == "screenoff" || glowing(material)) {
			protected[d] = true
		}
	})

	removedCount := 0
	// First pass: prune drawables permanently hidden inside their room (by equipRoomWith/vacateSeatsWith)
	// and collect candidates per room in a single linear pass.
	type indexedDrawable struct {
		idx int
		d   *scenemodel.Drawable
	}
	byRoom := make(map[string][]indexedDrawable, len(officeRooms))
	roomObjs := make([]string, 0, len(officeRooms))
	wallMatIDs := make(map[uint32]bool, 64)
	for i, d := range scene.Drawables {
		if d == nil || removed[i] || d.Skin != nil || !strings.HasPrefix(d.Object, "room_") || d.Node == nil {
			continue
		}
		if strings.HasPrefix(d.Node.Name, "detail_") {
			continue
		}
		root := scene.Objects[d.Object]
		if root == nil {
			continue
		}
		hidden := false
		underWall := false
		reachedRoot := false
		for n := d.Node; n != nil; n = n.Parent() {
			if n == root {
				reachedRoot = true
				break
			}
			if !n.Visible || !n.Enabled {
				hidden = true
				break
			}
			if wallNodes[n] {
				underWall = true
			}
		}
		if hidden {
			removed[i] = true
			removedCount++
			if len(d.Node.Children()) == 0 {
				detached[d.Node] = true
			}
			continue
		}
		if underWall {
			for pi := range d.Parts {
				wallMatIDs[d.Parts[pi].MaterialID] = true
			}
			continue
		}
		if !reachedRoot || protected[d] || len(d.Parts) != 1 || len(d.Node.Children()) != 0 {
			continue
		}
		name := d.Node.Name
		if name == "screen" || name == "screenoff" || name == "vellum" || name == "YLDM" || characterArt(name) {
			continue
		}
		p := &d.Parts[0]
		if len(p.Mesh.Positions) == 0 || len(p.Mesh.Indices) == 0 || len(p.VertexColors) != 0 || p.Material.NormalTexture != nil || len(p.Mesh.Positions) > 256 {
			continue
		}
		if tx := p.Material.BaseColorTexture; tx != nil && (strings.HasPrefix(tx.Name, "studio-") || strings.HasPrefix(tx.Name, "poster-")) {
			continue
		}
		if _, seen := byRoom[d.Object]; !seen {
			roomObjs = append(roomObjs, d.Object)
		}
		byRoom[d.Object] = append(byRoom[d.Object], indexedDrawable{idx: i, d: d})
	}

	type batchKey struct {
		matID  uint32
		shadow render3d.ShadowMode
		layer  uint32
		hasUV  bool
		hasUV2 bool
	}
	for _, obj := range roomObjs {
		root := scene.Objects[obj]
		items := byRoom[obj]
		if root == nil || len(items) <= 1 {
			continue
		}
		groups := make(map[batchKey][]indexedDrawable, 16)
		var keys []batchKey
		for _, item := range items {
			p := &item.d.Parts[0]
			k := batchKey{
				matID:  p.MaterialID,
				shadow: item.d.Shadow,
				layer:  item.d.Node.Layer,
				hasUV:  len(p.Mesh.UVs) == len(p.Mesh.Positions),
				hasUV2: len(p.Mesh.UV2s) == len(p.Mesh.Positions),
			}
			if _, seen := groups[k]; !seen {
				keys = append(keys, k)
			}
			groups[k] = append(groups[k], item)
		}
		for ki, k := range keys {
			list := groups[k]
			if len(list) <= 1 {
				continue
			}
			totalVerts, totalIdx := 0, 0
			for _, item := range list {
				totalVerts += len(item.d.Parts[0].Mesh.Positions)
				totalIdx += len(item.d.Parts[0].Mesh.Indices)
			}
			var merged render3d.Mesh
			merged.Positions = make([]vec, 0, totalVerts)
			merged.Normals = make([]vec, 0, totalVerts)
			merged.Indices = make([]uint32, 0, totalIdx)
			if k.hasUV {
				merged.UVs = make([]math3d.Vec2, 0, totalVerts)
			}
			if k.hasUV2 {
				merged.UV2s = make([]math3d.Vec2, 0, totalVerts)
			}
			for _, item := range list {
				if item.d.Node.Parent() == root {
					appendTransformedMeshLocal(&merged, nil, &item.d.Parts[0].Mesh, item.d.Node.Local, math3d.Vec4{}, false, k.hasUV, k.hasUV2)
				} else {
					xform := relativeToAncestor(item.d.Node, root)
					appendTransformedMesh(&merged, nil, &item.d.Parts[0].Mesh, xform, math3d.Vec4{}, false, k.hasUV, k.hasUV2)
				}
			}
			node := scene3d.NewNode(fmt.Sprintf("merged_%s_%d", obj, ki))
			node.Layer = k.layer
			node.SetLocalBounds(merged.Bounds())
			if err := root.AddChild(node); err != nil {
				continue
			}
			meshID := uint32(scene.Meshes)
			scene.Meshes++
			matID := k.matID
			if wallMatIDs[matID] {
				matID = uint32(scene.Materials)
				scene.Materials++
			}
			for _, item := range list {
				removed[item.idx] = true
				removedCount++
				detached[item.d.Node] = true
			}
			*added = append(*added, &scenemodel.Drawable{
				Object: obj,
				Node:   node,
				Shadow: k.shadow,
				Parts: []scenemodel.Part{{
					Mesh:       merged,
					MeshID:     meshID,
					MaterialID: matID,
					Material:   list[0].d.Parts[0].Material,
				}},
			})
		}
	}
	return removedCount
}

func relativeToAncestor(node, ancestor *scene3d.Node) math3d.Mat4 {
	if node == nil || node == ancestor {
		return math3d.Mat4Identity()
	}
	if node.Parent() == ancestor {
		return node.Local.ToMat4()
	}
	var chain [8]*scene3d.Node
	n := 0
	for cur := node; cur != nil && cur != ancestor; cur = cur.Parent() {
		if n < len(chain) {
			chain[n] = cur
			n++
		} else {
			// Fallback for deeper hierarchies.
			m := math3d.Mat4Identity()
			var deep []*scene3d.Node
			for c := node; c != nil && c != ancestor; c = c.Parent() {
				deep = append(deep, c)
			}
			for i := len(deep) - 1; i >= 0; i-- {
				m = m.Mul(deep[i].Local.ToMat4())
			}
			return m
		}
	}
	m := chain[n-1].Local.ToMat4()
	for i := n - 2; i >= 0; i-- {
		m = m.Mul(chain[i].Local.ToMat4())
	}
	return m
}

func compactShadeDrawables(scene *scenemodel.Built, deferredShades []string, removed []bool, detached map[*scene3d.Node]bool, added *[]*scenemodel.Drawable) int {
	type indexedDrawable struct {
		idx int
		d   *scenemodel.Drawable
	}
	byObj := make(map[string][]indexedDrawable, 80)
	var order []string
	for i, d := range scene.Drawables {
		if d == nil || removed[i] || d.Skin != nil || !strings.HasPrefix(d.Object, "shade") {
			continue
		}
		if _, seen := byObj[d.Object]; !seen {
			order = append(order, d.Object)
		}
		byObj[d.Object] = append(byObj[d.Object], indexedDrawable{idx: i, d: d})
	}
	if len(order) == 0 {
		return 0
	}

	var (
		template      []indexedDrawable
		mergedMesh    render3d.Mesh
		mergedColors  []math3d.Vec4
		mergedBounds  math3d.AABB
		mergedMat     scenemodel.Material
		mergedShadow  render3d.ShadowMode
		mergedLayer   uint32
		sharedMeshID  uint32
		sharedMatID   uint32
		templateBuilt bool
	)

	canMergeList := func(root *scene3d.Node, list []indexedDrawable) bool {
		if root == nil || len(list) <= 1 {
			return false
		}
		p0 := &list[0].d.Parts[0]
		m0 := p0.Material
		for _, item := range list {
			d := item.d
			if len(d.Parts) != 1 || d.Node == nil || d.Node.Parent() != root || len(d.Node.Children()) != 0 {
				return false
			}
			if !d.Node.Visible || !d.Node.Enabled || d.Shadow != list[0].d.Shadow {
				return false
			}
			p := &d.Parts[0]
			m := p.Material
			if len(p.Mesh.Positions) == 0 || len(p.Mesh.Indices) == 0 || len(p.VertexColors) != 0 {
				return false
			}
			if m.BaseColorTexture != nil || m.NormalTexture != nil || m.MetallicRoughnessTexture != nil || m.OcclusionTexture != nil || m.EmissiveTexture != nil {
				return false
			}
			if m.AlphaMode != m0.AlphaMode || m.Unlit != m0.Unlit || m.DoubleSided != m0.DoubleSided || m.Metallic != m0.Metallic || m.Roughness != m0.Roughness || m.Emissive != m0.Emissive || m.Shading != m0.Shading {
				return false
			}
		}
		return true
	}

	sameShadeTemplate := func(a, b []indexedDrawable) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i].d.Node.Local != b[i].d.Node.Local || a[i].d.Parts[0].Material.BaseColor != b[i].d.Parts[0].Material.BaseColor || len(a[i].d.Parts[0].Mesh.Positions) != len(b[i].d.Parts[0].Mesh.Positions) {
				return false
			}
		}
		return true
	}

	removedCount := 0
	for _, obj := range order {
		root := scene.Objects[obj]
		list := byObj[obj]
		if !canMergeList(root, list) {
			continue
		}
		if !templateBuilt {
			totalVerts, totalIdx := 0, 0
			for _, item := range list {
				totalVerts += len(item.d.Parts[0].Mesh.Positions)
				totalIdx += len(item.d.Parts[0].Mesh.Indices)
			}
			mergedMesh.Positions = make([]vec, 0, totalVerts)
			mergedMesh.Normals = make([]vec, 0, totalVerts)
			mergedMesh.Indices = make([]uint32, 0, totalIdx)
			mergedColors = make([]math3d.Vec4, 0, totalVerts)
			for _, item := range list {
				d := item.d
				p := &d.Parts[0]
				appendTransformedMesh(&mergedMesh, &mergedColors, &p.Mesh, d.Node.Local.ToMat4(), p.Material.BaseColor, true, false, false)
			}
			mergedBounds = mergedMesh.Bounds()
			mergedMat = list[0].d.Parts[0].Material
			mergedMat.BaseColor = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
			mergedShadow = list[0].d.Shadow
			mergedLayer = list[0].d.Node.Layer
			sharedMeshID = uint32(scene.Meshes)
			scene.Meshes++
			sharedMatID = uint32(scene.Materials)
			scene.Materials++
			template = list
			templateBuilt = true
		} else if !sameShadeTemplate(template, list) {
			continue
		}
		node := scene3d.NewNode("shade_merged")
		node.Layer = mergedLayer
		node.SetLocalBounds(mergedBounds)
		if err := root.AddChild(node); err != nil {
			continue
		}
		for _, item := range list {
			removed[item.idx] = true
			removedCount++
			detached[item.d.Node] = true
		}
		*added = append(*added, &scenemodel.Drawable{
			Object: obj,
			Node:   node,
			Shadow: mergedShadow,
			Parts: []scenemodel.Part{{
				Mesh:         mergedMesh,
				MeshID:       sharedMeshID,
				MaterialID:   sharedMatID,
				VertexColors: mergedColors,
				Material:     mergedMat,
			}},
		})
	}
	if templateBuilt {
		for _, obj := range deferredShades {
			root := scene.Objects[obj]
			if root == nil {
				continue
			}
			node := scene3d.NewNode("shade_merged")
			node.Layer = mergedLayer
			node.SetLocalBounds(mergedBounds)
			if err := root.AddChild(node); err != nil {
				continue
			}
			*added = append(*added, &scenemodel.Drawable{
				Object: obj,
				Node:   node,
				Shadow: mergedShadow,
				Parts: []scenemodel.Part{{
					Mesh:         mergedMesh,
					MeshID:       sharedMeshID,
					MaterialID:   sharedMatID,
					VertexColors: mergedColors,
					Material:     mergedMat,
				}},
			})
		}
	}
	return removedCount
}

func mergeStaticChildDrawables(
	scene *scenemodel.Built,
	parent *scene3d.Node,
	object, prefix string,
	splitQuadrants, allowNested bool,
	match func(*scenemodel.Drawable) bool,
	removed []bool,
	detached map[*scene3d.Node]bool,
	added *[]*scenemodel.Drawable,
) int {
	type indexedDrawable struct {
		idx int
		d   *scenemodel.Drawable
	}
	type batchKey struct {
		matID    uint32
		shadow   render3d.ShadowMode
		layer    uint32
		quadrant uint8
		hasUV    bool
		hasUV2   bool
	}
	groups := make(map[batchKey][]indexedDrawable, 32)
	var keys []batchKey
	for i, d := range scene.Drawables {
		if d == nil || removed[i] || !match(d) {
			continue
		}
		p := &d.Parts[0]
		if len(p.Mesh.Positions) == 0 || len(p.Mesh.Indices) == 0 {
			continue
		}
		var q uint8
		if splitQuadrants {
			pos := d.Node.Local.Pos
			if pos.X >= 0 {
				q |= 1
			}
			if pos.Z >= 0 {
				q |= 2
			}
		}
		k := batchKey{
			matID:    p.MaterialID,
			shadow:   d.Shadow,
			layer:    d.Node.Layer,
			quadrant: q,
			hasUV:    len(p.Mesh.UVs) == len(p.Mesh.Positions),
			hasUV2:   len(p.Mesh.UV2s) == len(p.Mesh.Positions),
		}
		if _, seen := groups[k]; !seen {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], indexedDrawable{idx: i, d: d})
	}
	removedCount := 0
	for ki, k := range keys {
		list := groups[k]
		if len(list) <= 1 {
			continue
		}
		totalVerts, totalIdx := 0, 0
		for _, item := range list {
			totalVerts += len(item.d.Parts[0].Mesh.Positions)
			totalIdx += len(item.d.Parts[0].Mesh.Indices)
		}
		var merged render3d.Mesh
		merged.Positions = make([]vec, 0, totalVerts)
		merged.Normals = make([]vec, 0, totalVerts)
		merged.Indices = make([]uint32, 0, totalIdx)
		if k.hasUV {
			merged.UVs = make([]math3d.Vec2, 0, totalVerts)
		}
		if k.hasUV2 {
			merged.UV2s = make([]math3d.Vec2, 0, totalVerts)
		}
		for _, item := range list {
			d := item.d
			if allowNested && d.Node.Parent() != parent {
				xform := relativeToAncestor(d.Node, parent)
				appendTransformedMesh(&merged, nil, &d.Parts[0].Mesh, xform, math3d.Vec4{}, false, k.hasUV, k.hasUV2)
			} else {
				appendTransformedMeshLocal(&merged, nil, &d.Parts[0].Mesh, d.Node.Local, math3d.Vec4{}, false, k.hasUV, k.hasUV2)
			}
		}
		node := scene3d.NewNode(fmt.Sprintf("%s_%d", prefix, ki))
		node.Layer = k.layer
		node.SetLocalBounds(merged.Bounds())
		if err := parent.AddChild(node); err != nil {
			continue
		}
		meshID := uint32(scene.Meshes)
		scene.Meshes++
		for _, item := range list {
			removed[item.idx] = true
			removedCount++
			detached[item.d.Node] = true
		}
		*added = append(*added, &scenemodel.Drawable{
			Object: object,
			Node:   node,
			Shadow: k.shadow,
			Parts: []scenemodel.Part{{
				Mesh:       merged,
				MeshID:     meshID,
				MaterialID: k.matID,
				Material:   list[0].d.Parts[0].Material,
			}},
		})
	}
	return removedCount
}

func appendTransformedMeshLocal(dst *render3d.Mesh, dstColors *[]math3d.Vec4, src *render3d.Mesh, local math3d.Transform, tint math3d.Vec4, writeColors, copyUV, copyUV2 bool) {
	if local.Rot != math3d.QuatIdentity() || local.Scale.X <= 0 || local.Scale.Y <= 0 || local.Scale.Z <= 0 {
		appendTransformedMesh(dst, dstColors, src, local.ToMat4(), tint, writeColors, copyUV, copyUV2)
		return
	}
	base := uint32(len(dst.Positions))
	nVerts := len(src.Positions)
	vStart := len(dst.Positions)
	if cap(dst.Positions)-vStart < nVerts {
		dst.Positions = slices.Grow(dst.Positions, nVerts)
		dst.Normals = slices.Grow(dst.Normals, nVerts)
	}
	dst.Positions = dst.Positions[:vStart+nVerts]
	dst.Normals = dst.Normals[:vStart+nVerts]
	dstPos := dst.Positions[vStart : vStart+nVerts]
	dstNrm := dst.Normals[vStart : vStart+nVerts]
	pos, sc := local.Pos, local.Scale
	hasNormals := len(src.Normals) == nVerts
	uniform := sc.X == sc.Y && sc.Y == sc.Z
	invSX, invSY, invSZ := 1/sc.X, 1/sc.Y, 1/sc.Z
	for i, v := range src.Positions {
		dstPos[i] = vec{X: pos.X + v.X*sc.X, Y: pos.Y + v.Y*sc.Y, Z: pos.Z + v.Z*sc.Z}
		if hasNormals {
			n := src.Normals[i]
			if !uniform {
				// Axis-aligned normals (the common case for boxes) stay unchanged under positive non-uniform scale.
				if !((n.X == 0 && n.Y == 0) || (n.Y == 0 && n.Z == 0) || (n.X == 0 && n.Z == 0)) {
					n = vec{X: n.X * invSX, Y: n.Y * invSY, Z: n.Z * invSZ}
					if n.LenSq() > 0 {
						n = n.Norm()
					}
				} else if n.LenSq() > 0 && n.LenSq() != 1 {
					n = n.Norm()
				}
			} else if n.LenSq() > 0 && n.LenSq() != 1 {
				n = n.Norm()
			}
			dstNrm[i] = n
		} else {
			dstNrm[i] = vec{Y: 1}
		}
	}
	if writeColors && dstColors != nil {
		cStart := len(*dstColors)
		if cap(*dstColors)-cStart < nVerts {
			*dstColors = slices.Grow(*dstColors, nVerts)
		}
		*dstColors = (*dstColors)[:cStart+nVerts]
		dc := (*dstColors)[cStart : cStart+nVerts]
		for i := range dc {
			dc[i] = tint
		}
	}
	if copyUV {
		dst.UVs = append(dst.UVs, src.UVs...)
	}
	if copyUV2 {
		dst.UV2s = append(dst.UV2s, src.UV2s...)
	}
	iStart := len(dst.Indices)
	if cap(dst.Indices)-iStart < len(src.Indices) {
		dst.Indices = slices.Grow(dst.Indices, len(src.Indices))
	}
	dst.Indices = dst.Indices[:iStart+len(src.Indices)]
	di := dst.Indices[iStart : iStart+len(src.Indices)]
	for i, idx := range src.Indices {
		di[i] = base + idx
	}
}

func appendTransformedMesh(dst *render3d.Mesh, dstColors *[]math3d.Vec4, src *render3d.Mesh, xform math3d.Mat4, tint math3d.Vec4, writeColors, copyUV, copyUV2 bool) {
	base := uint32(len(dst.Positions))
	nrmMat := xform
	if inv, ok := xform.Inverse(); ok {
		nrmMat = inv.Transpose()
	}
	flip := xform.Det() < 0
	hasNormals := len(src.Normals) == len(src.Positions)
	for i, v := range src.Positions {
		dst.Positions = append(dst.Positions, xform.TransformPoint(v))
		if hasNormals {
			n := nrmMat.TransformDir(src.Normals[i])
			if n.LenSq() > 0 {
				n = n.Norm()
			}
			dst.Normals = append(dst.Normals, n)
		} else {
			dst.Normals = append(dst.Normals, vec{Y: 1})
		}
		if writeColors && dstColors != nil {
			*dstColors = append(*dstColors, tint)
		}
	}
	if copyUV {
		dst.UVs = append(dst.UVs, src.UVs...)
	}
	if copyUV2 {
		dst.UV2s = append(dst.UV2s, src.UV2s...)
	}
	if flip {
		for j := 0; j+2 < len(src.Indices); j += 3 {
			dst.Indices = append(dst.Indices, base+src.Indices[j], base+src.Indices[j+2], base+src.Indices[j+1])
		}
		return
	}
	for _, idx := range src.Indices {
		dst.Indices = append(dst.Indices, base+idx)
	}
}
