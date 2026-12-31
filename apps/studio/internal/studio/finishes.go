package studio

import (
	"image"
	"math"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

var (
	surfaceMapCache sync.Map // map[string]*scenemodel.Texture
	// droppedDisplayPlaceholder backs studio-milestones / studio-review templates whose live feeds always replace them with progressTexture before upload.
	droppedDisplayPlaceholder = image.NewRGBA(image.Rect(0, 0, 1, 1))
)

// Small tileable surfaces, drawn once. Keep the room palette and the evening tint in the material multiplier. Each scene gets a texture of its own over the shared picture, which it may drop.
func surfaceMap(kind string) *scenemodel.Texture {
	cached, ok := surfaceMapCache.Load(kind)
	if !ok {
		cached, _ = surfaceMapCache.LoadOrStore(kind, buildSurfaceMap(kind))
	}
	tex := *cached.(*scenemodel.Texture)
	return &tex
}

func buildSurfaceMap(kind string) *scenemodel.Texture {
	const size = 256
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	pix := img.Pix
	stride := img.Stride
	rng := rand.New(rand.NewSource(97))
	switch kind {
	case "satin":
		var colBase [size]int
		for x := range size {
			u := float64(x) / size
			colBase[x] = int(181 + 32*math.Exp(-42*(u-.33)*(u-.33)) + 15*math.Exp(-75*(u-.86)*(u-.86)))
		}
		for y := range size {
			grain := rng.Intn(15) - 7
			row := pix[y*stride:]
			for x := range size {
				_ = rng.Intn(10)
				value := colBase[x] + grain + rng.Intn(7) - 3
				off := x * 4
				row[off] = uint8(value + 4)
				row[off+1] = uint8(value + 12)
				row[off+2] = uint8(value - 6)
				row[off+3] = 255
			}
		}
	case "woven":
		for y := range size {
			row := pix[y*stride:]
			dy := absf(float32(y%64) - 32)
			for x := range size {
				_ = rng.Intn(10)
				warp := x
				if x/8%2 != 0 {
					warp = -x
				}
				value := 218 + rng.Intn(17)
				if (y+warp)&3 < 2 {
					value += 15
				}
				diamond := absf(float32(x%64)-32) + dy
				if diamond < 22 || diamond > 42 {
					value -= 9
				}
				if absf(diamond-32) < 1.2 {
					value -= 15
				}
				c := uint8(min(255, value))
				off := x * 4
				row[off], row[off+1], row[off+2], row[off+3] = c, c, c, 255
			}
		}
	case "parquet":
		for y := range size {
			row := pix[y*stride:]
			for x := range size {
				_ = rng.Intn(10)
				lane, u := x/64, x%64
				if lane%2 == 1 {
					u = 63 - u
				}
				v := (y + 256 - u) % 256
				board := float64(lane*16 + v/16)
				grain := float64(v%16)*1.94 + 3*math.Sin(float64(u)*.098+board) + 1.7*math.Sin(float64(u)*.26+board)
				value := 218 + int(12*math.Sin(board*7.7)+5*math.Sin(grain)+3*math.Sin(grain*2.5)) + rng.Intn(9)
				if v%16 == 0 || u == 0 {
					value -= 45
				} else if v%16 == 1 || u == 63 {
					value += 18
				}
				c := uint8(min(255, value))
				off := x * 4
				row[off], row[off+1], row[off+2], row[off+3] = c, c, c, 255
			}
		}
	case "oak":
		var sinX [size]float64
		for x := range size {
			sinX[x] = 2 * math.Sin(float64(x)*math.Pi/64)
		}
		for y := range size {
			row := pix[y*stride:]
			yTerm := float64(y) * 1.28
			for x := range size {
				_ = rng.Intn(10)
				grain := yTerm + sinX[x] + math.Sin(float64(x+y)*math.Pi/16)
				value := 225 + int(12*math.Sin(grain)+6*math.Sin(3*grain)) + rng.Intn(12)
				c := uint8(min(255, value))
				off := x * 4
				row[off], row[off+1], row[off+2], row[off+3] = c, c, c, 255
			}
		}
	case "stone":
		for y := range size {
			row := pix[y*stride:]
			v := float64(y) * math.Pi / 128
			sin4v := 3 * math.Sin(4*v)
			yEdge := y % 128
			for x := range size {
				_ = rng.Intn(10)
				u := float64(x) * math.Pi / 128
				seam := math.Sin(2*u + 3*v + .45*math.Sin(7*u-v) + .14*math.Sin(24*v+3*u))
				value := 236 + rng.Intn(12) + int(5*math.Cos(u-2*v)+sin4v)
				if math.Abs(seam) < .038 {
					value -= 12
				}
				xEdge := x % 128
				if xEdge == 0 || yEdge == 0 {
					value = 197
				} else if xEdge == 1 || yEdge == 1 {
					value = 255
				}
				c := uint8(min(255, value))
				off := x * 4
				row[off], row[off+1], row[off+2], row[off+3] = c, c, c, 255
			}
		}
	default:
		for y := range size {
			row := pix[y*stride:]
			for x := range size {
				c := uint8(min(255, 245+rng.Intn(10)))
				off := x * 4
				row[off], row[off+1], row[off+2], row[off+3] = c, c, c, 255
			}
		}
	}
	tex := &scenemodel.Texture{Name: "finish-" + kind, Image: img, Mipmaps: true}
	switch kind {
	case "parquet", "stone", "woven":
		tex.Sampler = render3d.SamplerLinearRepeat()
	}
	return tex
}

// canonicalDisplayContent maps screen slots that render identical programs, status rows, and live feed scopes onto one shared texture.
func canonicalDisplayContent(company, content string) string {
	switch content {
	case "ops", "security":
		return "engineering"
	case "support":
		return "wall1"
	case "product":
		return "wall2"
	case "lounge":
		return "wall0"
	case "launch":
		if gameKind(company) {
			return "design"
		}
	}
	return content
}

func isLiveOnlyDisplay(content string) bool {
	return content == "milestones" || content == "review"
}

func droppedDisplay(content string) *scenemodel.Texture {
	return &scenemodel.Texture{
		Name:    "studio-" + content,
		Image:   render3d.NewDroppedImage(droppedDisplayPlaceholder),
		Mipmaps: true,
	}
}

type surfaceFinishJob struct {
	company         string
	maps            map[string]*scenemodel.Texture
	art             map[string]image.Image
	pendingDisplays []pendingDisplayPart
	pendingPosters  []pendingPosterPart
	done            chan struct{}
}

type pendingDisplayPart struct {
	part    *scenemodel.Part
	content string
}

type pendingPosterPart struct {
	part *scenemodel.Part
	key  string
	room string
	node string
}

func (j *surfaceFinishJob) apply() (func(string) *scenemodel.Texture, func([]string)) {
	<-j.done
	for _, pd := range j.pendingDisplays {
		m := &pd.part.Material
		m.BaseColorTexture = j.maps["display-"+pd.content]
		if !strings.HasPrefix(m.BaseColorTexture.Name, "studio-print-") {
			setDisplayFrame(m, 0, 0)
		}
	}
	for _, pp := range j.pendingPosters {
		pp.part.Material.BaseColorTexture = j.maps[pp.key]
	}
	prewarm := func(contents []string) {
		var missing []string
		seen := map[string]bool{}
		for _, raw := range contents {
			c := canonicalDisplayContent(j.company, raw)
			key := "display-" + c
			if j.maps[key] != nil || seen[c] {
				continue
			}
			if isLiveOnlyDisplay(c) {
				j.maps[key] = droppedDisplay(c)
				continue
			}
			seen[c] = true
			missing = append(missing, c)
		}
		if len(missing) == 0 {
			return
		}
		results := make([]*scenemodel.Texture, len(missing))
		workers := min(len(missing), runtime.GOMAXPROCS(0), 6)
		if workers <= 1 {
			var sc displayScratch
			for i, c := range missing {
				results[i] = workstationDisplayWith(j.company, c, j.art, &sc)
			}
		} else {
			work := make(chan int, len(missing))
			for i := range missing {
				work <- i
			}
			close(work)
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					var sc displayScratch
					for idx := range work {
						results[idx] = workstationDisplayWith(j.company, missing[idx], j.art, &sc)
					}
				}()
			}
			wg.Wait()
		}
		for i, c := range missing {
			j.maps["display-"+c] = results[i]
		}
	}
	display := func(content string) *scenemodel.Texture {
		content = canonicalDisplayContent(j.company, content)
		key := "display-" + content
		if j.maps[key] == nil {
			if isLiveOnlyDisplay(content) {
				j.maps[key] = droppedDisplay(content)
			} else {
				j.maps[key] = workstationDisplay(j.company, content, j.art)
			}
		}
		return j.maps[key]
	}
	return display, prewarm
}

// finishSurfaces textures the office surfaces and programs its screens for a company type (companyLook), returning the display program cache and a parallel prewarmer for station panels.
func finishSurfaces(scene *scenemodel.Built, company string) (func(string) *scenemodel.Texture, func([]string)) {
	return startFinishSurfaces(scene, company, nil).apply()
}

// startFinishSurfaces performs the fast scene-graph UV/material pass synchronously and launches
// art decoding, display synthesis, and poster synthesis in the background so they overlap with
// mesh refinement and procedural fittings construction.
func startFinishSurfaces(scene *scenemodel.Built, company string, extraDisplays []string) *surfaceFinishJob {
	maps := map[string]*scenemodel.Texture{}
	art := map[string]image.Image{}
	type artJob struct {
		name   string
		img    image.Image
		packed *render3d.EncodedImage
	}
	var artJobs []artJob
	if gameKind(company) {
		seenArt := map[string]bool{}
		for _, d := range scene.Drawables {
			if (d.Object == "room_lobby" || d.Object == "room_marketing") && (strings.HasPrefix(d.Node.Name, "guide-") || strings.HasPrefix(d.Node.Name, "party-") || d.Node.Name == "harbor") {
				for _, p := range d.Parts {
					if t := p.Material.BaseColorTexture; t != nil && t.Image != nil && !seenArt[d.Node.Name] {
						seenArt[d.Node.Name] = true
						packed, _ := t.Image.(*render3d.EncodedImage)
						artJobs = append(artJobs, artJob{name: d.Node.Name, img: t.Image, packed: packed})
					}
				}
			}
		}
	}

	type screenMesh struct {
		meshID uint32
		uvs    []math3d.Vec2
	}
	type doorMeshKey struct {
		meshID uint32
		right  bool
	}
	var pendingDisplays []pendingDisplayPart
	var pendingDisplayContents []string
	var pendingPosters []pendingPosterPart
	screenMeshes := make(map[uint32]screenMesh, 16)
	doorMeshes := make(map[doorMeshKey]screenMesh, 4)
	synthMeshes := make(map[uint32]screenMesh, 8)
	defaultSynthUVs := make(map[uint32][]math3d.Vec2, 16)
	wallPanels := map[string]int{}
	const (
		flagChecked uint8 = 1 << iota
		flagDual
		flagKiosk
	)
	objFlags := make(map[string]uint8, 64)
	getObjFlags := func(obj string) uint8 {
		if fl, ok := objFlags[obj]; ok {
			return fl
		}
		fl := flagChecked
		if n := scene.Objects[obj]; n != nil {
			if n.FindByName("monitor_dual_bare") != nil {
				fl |= flagDual
			}
			if n.FindByName("kiosk") != nil {
				fl |= flagKiosk
			}
		}
		objFlags[obj] = fl
		return fl
	}
	officeParts(scene, func(d *scenemodel.Drawable, i int, name string) {
		p := &d.Parts[i]
		m := &p.Material
		room, _ := officeRoom(d.Object)
		scale := d.Node.Local.Scale
		board := name == "snow" && scale.X > 2 && scale.Y > 1 && strings.HasPrefix(d.Node.Name, "decor.") && (room == "design" || room == "product" || room == "support")
		parent := d.Node.Parent()
		isDoor := parent != nil && (parent.Name == "lift0Left" || parent.Name == "lift0Right" || parent.Name == "lift1Left" || parent.Name == "lift1Right")
		var screenBounds math3d.AABB
		isScreen := board
		if !isScreen && (name == "screen" || (name == "screenoff" && (room == "engineering" || room == "data"))) {
			screenBounds = p.Mesh.Bounds()
			isScreen = screenBounds.Size().Y*scale.Y > .11
		}
		kind := ""
		switch {
		case room == "floor" && isDoor:
			if name != "nickel" {
				return
			}
			kind = "satin"
			m.BaseColor = linearTint(0xffffff)
			m.Metallic = .23
			m.Roughness = .57
			m.Emissive = vec{X: .078, Y: .077, Z: .072}
			isRight := strings.HasSuffix(parent.Name, "Right")
			dk := doorMeshKey{meshID: p.MeshID, right: isRight}
			if cached, ok := doorMeshes[dk]; ok {
				splitMaterialWithMesh(scene, p, cached.meshID)
				p.Mesh.UVs = cached.uvs
			} else {
				splitSurface(scene, p)
				start := float32(0)
				if isRight {
					start = .5
				}
				bounds := p.Mesh.Bounds()
				uvs := make([]math3d.Vec2, len(p.Mesh.Positions))
				for j, v := range p.Mesh.Positions {
					u := (v.X - bounds.Min.X) / bounds.Size().X
					uvs[j] = math3d.Vec2{X: start + u*.5, Y: (v.Y - bounds.Min.Y) / bounds.Size().Y}
				}
				p.Mesh.UVs = uvs
				doorMeshes[dk] = screenMesh{meshID: p.MeshID, uvs: uvs}
			}
		case isScreen:
			content := room
			flags := getObjFlags(d.Object)
			if strings.HasPrefix(d.Object, "room_") && d.Node.Name != "screen" && room != "meeting" {
				// The release countdown uses physical digits.
				if room == "launch" {
					return
				}
				// Project the display in front of the old raised bar meshes.
				pos := d.Node.Local.Pos
				pos.Z += .042
				d.Node.SetPosition(pos)
				content = "wall" + strconv.Itoa(wallPanels[room]%6)

				if board {
					content = room
					if room == "design" {
						content = "lineup"
					}
				}
				if room == "data" && scale.X > 2 {
					content = "data"
				}
				wallPanels[room]++
			} else if flags&flagDual != 0 {
				content = "data"
				if room == "data" || room == "product" {
					content = "engineering"
				}
			}
			if !board && room == "design" && d.Node.Local.Pos.X > 0 {
				content = "gallery"
			}
			// The kiosk that stands in for the arcade cabinet plays the company's demo; on a lobby pedestal it shows the product on a device.
			if flags&flagKiosk != 0 {
				content = "play"
				if room == "lobby" {
					content = "device"
				}
			}
			content = canonicalDisplayContent(company, content)
			// Screen meshes can be atlas-mapped or unwrapped at different rotations.
			// Identical monitor geometries across rooms share one UV-remapped GPU mesh slot while keeping independent materials.
			origMeshID := p.MeshID
			if cached, ok := screenMeshes[origMeshID]; ok {
				splitMaterialWithMesh(scene, p, cached.meshID)
				p.Mesh.UVs = cached.uvs
			} else {
				if board {
					screenBounds = p.Mesh.Bounds()
				}
				span := screenBounds.Size()
				if span.X <= 0 || span.Y <= 0 {
					return
				}
				uvs := make([]math3d.Vec2, len(p.Mesh.Positions))
				for j, pos := range p.Mesh.Positions {
					uvs[j] = math3d.Vec2{X: (pos.X - screenBounds.Min.X) / span.X, Y: 1 - (pos.Y-screenBounds.Min.Y)/span.Y}
				}
				splitSurface(scene, p)
				p.Mesh.UVs = uvs
				screenMeshes[origMeshID] = screenMesh{meshID: p.MeshID, uvs: uvs}
			}
			m.BaseColor = linearTint(0xffffff)
			m.Emissive = vec{}
			m.Unlit = true
			pendingDisplays = append(pendingDisplays, pendingDisplayPart{part: p, content: content})
			pendingDisplayContents = append(pendingDisplayContents, content)
			return
		case !gameKind(company) && strings.HasPrefix(d.Object, "room_") && characterArt(d.Node.Name) && m.BaseColorTexture != nil:
			// Another company type hangs its own posters in the game studio's character art frames, keeping each frame's shape.
			splitMaterial(scene, p)
			key := "poster-" + room + "-" + d.Node.Name
			pendingPosters = append(pendingPosters, pendingPosterPart{part: p, key: key, room: room, node: d.Node.Name})
			return
		case m.BaseColorTexture != nil:
			return
		case room != "floor" && scale.X > 3 && scale.Z > 3 && scale.Y < .025:
			kind = "woven"
		case room == "floor" && name == "vellum" && scale.X > 3 && scale.Z > 3 && scale.Y < .025:
			kind = "parquet"
			m.Clearcoat, m.ClearcoatRoughness = .18, .31
		case room == "floor" && (name == "stone" || name == "tile") && scale.X > 2 && scale.Z > 2:
			kind = "stone"
			m.Clearcoat, m.ClearcoatRoughness = .22, .39
		case name == "vellum" || name == "oak" || name == "walnut" || name == "bark":
			kind = "oak"
		case name == "brass" || name == "champagne" || name == "bronze" || name == "steel":
			m.Clearcoat, m.ClearcoatRoughness = .32, .24
		}
		if kind == "" {
			return
		}
		synthesizedUV := len(p.Mesh.UVs) == 0
		origMeshID := p.MeshID
		// Each floor plane has unit UVs regardless of room dimensions. Specify repeat counts in metres, independently from the display atlas transforms.
		switch kind {
		case "stone", "parquet", "woven":
			if synthesizedUV {
				if cached, ok := synthMeshes[origMeshID]; ok {
					splitMaterialWithMesh(scene, p, cached.meshID)
					p.Mesh.UVs = cached.uvs
				} else {
					uvs := make([]math3d.Vec2, len(p.Mesh.Positions))
					for k, v := range p.Mesh.Positions {
						normal := p.Mesh.Normals[k]
						u, t := v.X, v.Y
						if absf(normal.Y) > .7 {
							t = v.Z
						} else if absf(normal.X) > .7 {
							u = v.Z
						}
						uvs[k] = math3d.Vec2{X: u + .5, Y: t + .5}
					}
					splitSurface(scene, p)
					p.Mesh.UVs = uvs
					synthMeshes[origMeshID] = screenMesh{meshID: p.MeshID, uvs: uvs}
				}
			} else {
				splitMaterial(scene, p)
			}
			span := float32(2.4)
			if kind == "woven" {
				span = 1.6
			}
			m.UVTransform.Scale = [2]float32{scale.X / span, scale.Z / span}
		default:
			if synthesizedUV {
				if cached, ok := defaultSynthUVs[origMeshID]; ok {
					p.Mesh.UVs = cached
				} else {
					uvs := make([]math3d.Vec2, len(p.Mesh.Positions))
					for k, v := range p.Mesh.Positions {
						normal := p.Mesh.Normals[k]
						u, t := v.X, v.Y
						if absf(normal.Y) > .7 {
							t = v.Z
						} else if absf(normal.X) > .7 {
							u = v.Z
						}
						uvs[k] = math3d.Vec2{X: u + .5, Y: t + .5}
					}
					p.Mesh.UVs = uvs
					defaultSynthUVs[origMeshID] = uvs
				}
			}
		}
		if maps[kind] == nil {
			maps[kind] = surfaceMap(kind)
		}
		m.BaseColorTexture = maps[kind]
	})

	pendingDisplayContents = append(pendingDisplayContents, extraDisplays...)
	var missingDisplays []string
	seenDisplay := map[string]bool{}
	for _, raw := range pendingDisplayContents {
		c := canonicalDisplayContent(company, raw)
		key := "display-" + c
		if maps[key] != nil || seenDisplay[c] {
			continue
		}
		if isLiveOnlyDisplay(c) {
			maps[key] = droppedDisplay(c)
			continue
		}
		seenDisplay[c] = true
		missingDisplays = append(missingDisplays, c)
	}
	type posterJob struct {
		key, room, node string
		tex             *scenemodel.Texture
	}
	var posterJobs []posterJob
	if len(pendingPosters) > 0 {
		seenPoster := map[string]bool{}
		for _, pp := range pendingPosters {
			if seenPoster[pp.key] {
				continue
			}
			seenPoster[pp.key] = true
			posterJobs = append(posterJobs, posterJob{key: pp.key, room: pp.room, node: pp.node})
		}
	}

	job := &surfaceFinishJob{
		company:         company,
		maps:            maps,
		art:             art,
		pendingDisplays: pendingDisplays,
		pendingPosters:  pendingPosters,
		done:            make(chan struct{}),
	}

	go func() {
		defer close(job.done)
		if len(artJobs) > 1 {
			workers := min(len(artJobs), runtime.GOMAXPROCS(0))
			work := make(chan int, len(artJobs))
			for i := range artJobs {
				work <- i
			}
			close(work)
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for idx := range work {
						if artJobs[idx].packed != nil {
							if img, err := artJobs[idx].packed.Decode(); err == nil {
								artJobs[idx].img = img
							}
						}
					}
				}()
			}
			wg.Wait()
		} else if len(artJobs) == 1 && artJobs[0].packed != nil {
			if img, err := artJobs[0].packed.Decode(); err == nil {
				artJobs[0].img = img
			}
		}
		for _, aj := range artJobs {
			art[aj.name] = aj.img
		}

		totalTasks := len(missingDisplays) + len(posterJobs)
		if totalTasks == 0 {
			return
		}
		displayResults := make([]*scenemodel.Texture, len(missingDisplays))
		// Cap display synthesis concurrency and give each worker a local reusable scratch canvas
		// so GOGC=30 city.LoadLean cycles do not churn sync.Pool buffers and zero memory is retained after load.
		workers := min(totalTasks, runtime.GOMAXPROCS(0), 6)
		if workers <= 1 {
			var sc displayScratch
			for i, c := range missingDisplays {
				displayResults[i] = workstationDisplayWith(company, c, art, &sc)
			}
			for i := range posterJobs {
				posterJobs[i].tex = companyPoster(company, posterJobs[i].room, posterJobs[i].node)
			}
		} else {
			work := make(chan int, totalTasks)
			for i := range totalTasks {
				work <- i
			}
			close(work)
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					var sc displayScratch
					for idx := range work {
						if idx < len(missingDisplays) {
							displayResults[idx] = workstationDisplayWith(company, missingDisplays[idx], art, &sc)
						} else {
							pj := &posterJobs[idx-len(missingDisplays)]
							pj.tex = companyPoster(company, pj.room, pj.node)
						}
					}
				}()
			}
			wg.Wait()
		}
		for i, c := range missingDisplays {
			maps["display-"+c] = displayResults[i]
		}
		for _, pj := range posterJobs {
			maps[pj.key] = pj.tex
		}
	}()

	return job
}

// A copied glTF part retains its private instancing keys. Give displays, lift panels and floor finishes independent UVs and bindings.
func splitSurface(scene *scenemodel.Built, p *scenemodel.Part) {
	*p = scenemodel.Part{Mesh: p.Mesh, Material: p.Material, MeshID: uint32(scene.Meshes), MaterialID: uint32(scene.Materials), VertexColors: p.VertexColors}
	scene.Materials++
	scene.Meshes++
}

// splitMaterial gives p an independent MaterialID while keeping its existing MeshID so identical geometry still shares one GPU buffer.
func splitMaterial(scene *scenemodel.Built, p *scenemodel.Part) {
	*p = scenemodel.Part{Mesh: p.Mesh, Material: p.Material, MeshID: p.MeshID, MaterialID: uint32(scene.Materials), VertexColors: p.VertexColors}
	scene.Materials++
}

// splitMaterialWithMesh gives p an independent MaterialID and binds it to an existing shared MeshID.
func splitMaterialWithMesh(scene *scenemodel.Built, p *scenemodel.Part, meshID uint32) {
	*p = scenemodel.Part{Mesh: p.Mesh, Material: p.Material, MeshID: meshID, MaterialID: uint32(scene.Materials), VertexColors: p.VertexColors}
	scene.Materials++
}

// dedupeOfficeHeroTextures shares each staff_<model>_0 1024x1024 albedo texture onto the
// matching outlined cast hero (and 2F lobby hero statues) in office mode. Because
// maxStudioTextureDim already caps 2048x2048 hero albedos to 1024x1024 on GPU upload,
// reusing the pre-downscaled 1024x1024 staff texture avoids uploading 6 duplicate 5.33 MB
// textures (-32 MB VRAM) and skips 6x 2048x2048 JPEG decodes + CPU box-downscales.
func dedupeOfficeHeroTextures(scene *scenemodel.Built) {
	staffAlbedo := make(map[string]*scenemodel.Texture, len(staffModels))
	for _, m := range staffModels {
		id := staffID(m, 0)
		for _, d := range scene.Drawables {
			if d.Object != id {
				continue
			}
			for i := range d.Parts {
				if tx := d.Parts[i].Material.BaseColorTexture; tx != nil && tx.Name != "" {
					staffAlbedo[tx.Name] = tx
					break
				}
			}
			break
		}
	}
	if len(staffAlbedo) == 0 {
		return
	}
	for _, d := range scene.Drawables {
		switch d.Object {
		case "mira", "ken", "luna", "hire1", "hire2", "hire3", "prop_lobby_ken", "prop_lobby_luna":
		default:
			continue
		}
		for i := range d.Parts {
			tx := d.Parts[i].Material.BaseColorTexture
			if tx == nil {
				continue
			}
			if shared := staffAlbedo[tx.Name]; shared != nil {
				d.Parts[i].Material.BaseColorTexture = shared
			}
		}
	}
}
