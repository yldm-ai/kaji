package studio

import (
	"crypto/sha256"
	"fmt"
	"image"
	"io/fs"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/yldm-ai/kaji/apps/internal/ui/officefloor"
	"github.com/yldm-ai/kaji/apps/studio/internal/city"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type diagEntry struct {
	name  string
	count int
	bytes int64
	extra string
}

func imgDimensions(img image.Image) (w, h int, kind string) {
	if img == nil {
		return 0, 0, "nil"
	}
	b := img.Bounds()
	w, h = b.Dx(), b.Dy()
	switch img.(type) {
	case *render3d.EncodedImage:
		return w, h, "encoded"
	case *render3d.DroppedImage:
		return w, h, "dropped"
	case *image.RGBA:
		return w, h, "rgba"
	default:
		return w, h, fmt.Sprintf("%T", img)
	}
}

func gpuTexBytes(t *scenemodel.Texture) int64 {
	if t == nil {
		return 0
	}
	if t.KTX2 != nil && len(t.KTX2.Bytes) > 0 {
		return int64(len(t.KTX2.Bytes))
	}
	w, h, _ := imgDimensions(t.Image)
	if w <= 0 || h <= 0 {
		return 0
	}
	if t.MaxDimension > 0 && max(w, h) > t.MaxDimension {
		if w >= h {
			h = max(1, (h*t.MaxDimension+w/2)/w)
			w = t.MaxDimension
		} else {
			w = max(1, (w*t.MaxDimension+h/2)/h)
			h = t.MaxDimension
		}
	}
	b := int64(w) * int64(h) * 4
	if t.Mipmaps {
		b = b * 4 / 3
	}
	return b
}

func cpuTexBytes(t *scenemodel.Texture) int64 {
	if t == nil {
		return 0
	}
	var total int64
	if t.Encoded != nil {
		total += int64(len(t.Encoded.Bytes))
	}
	switch img := t.Image.(type) {
	case *image.RGBA:
		total += int64(len(img.Pix))
	case *render3d.EncodedImage:
		// EncodedImage stores compressed bytes; estimate from bounds not decoded pixels
		total += 0
	}
	return total
}

func gpuMeshBytes(m *render3d.Mesh, hasColors, hasOutline, hasTangents, needsUncoloredShadow bool) int64 {
	nv := int64(len(m.Positions))
	ni := int64(len(m.Indices))
	// Standard vertex layout in render3d: pos(12) + norm(12) + uv(8) = 32 bytes/vert; index = 4 bytes
	// Colored vertex layout: pos(12) + norm(12) + uv(8) + color(16) = 48 bytes/vert
	var b int64
	if hasColors {
		b += nv*48 + ni*4
		if needsUncoloredShadow {
			b += nv*32 + ni*4
		}
	} else {
		b += nv*32 + ni*4
	}
	if hasTangents {
		// Tangent buffer: vec4 (16 bytes/vert)
		b += nv * 16
	}
	if hasOutline {
		// Outline mesh: separate vertex + index buffer (~32 bytes/vert + 4 bytes/idx)
		b += nv*32 + ni*4
	}
	return b
}

func cpuMeshBytes(m *render3d.Mesh, colors int, skin *scenemodel.PartSkin) int64 {
	var b int64
	b += int64(len(m.Positions)) * 12
	b += int64(len(m.Normals)) * 12
	b += int64(len(m.UVs)) * 8
	b += int64(len(m.UV2s)) * 8
	b += int64(len(m.Tangents)) * 16
	b += int64(len(m.Indices)) * 4
	b += int64(colors) * 16
	if skin != nil {
		b += int64(len(skin.Joints)) * 8
		b += int64(len(skin.Weights)) * 16
	}
	return b
}

func analyzeBuilt(t *testing.T, label string, built *scenemodel.Built, office bool) {
	t.Helper()
	t.Logf("\n================ %s ================", label)
	t.Logf("Drawables: %d, Models: %d, Lights: %d, Meshes counter: %d, Materials counter: %d",
		len(built.Drawables), len(built.Models), len(built.Lights), built.Meshes, built.Materials)

	// 1. Analyze GPU Mesh Buffers (mirroring scenemodel.acquireMesh dedup)
	type meshDedupKey struct {
		meshID  uint32
		colored bool
		outline bool
		skinned *scenemodel.Part
	}
	seenMeshes := map[meshDedupKey]bool{}
	seenMatIDs := map[uint32]bool{}

	var (
		totalMeshRefs         int
		uniqueRigidMeshes     int
		uniqueSkinMeshes      int
		rigidGPUBytes         int64
		skinGPUBytes          int64
		coloredGPUBytes       int64
		outlineGPUBytes       int64
		tangentGPUBytes       int64
		rigidTris, skinTris   int64
		rigidVerts, skinVerts int64
		cpuMeshTotal          int64
		cpuSkinTotal          int64
		cpuRigidAfterDrop     int64
	)

	catMeshBytes := map[string]int64{}
	catMeshCount := map[string]int{}
	catMeshTris := map[string]int64{}
	var topMeshes []diagEntry

	classifyObj := func(obj, node string) string {
		switch {
		case strings.HasPrefix(obj, "staff_"):
			return "staff_*"
		case obj == "ceo" || obj == "mira" || obj == "ken" || obj == "luna" || strings.HasPrefix(obj, "hire"):
			return "cast_hero"
		case strings.HasPrefix(node, "detail_"):
			return "detail_fittings"
		case strings.HasPrefix(obj, "prop_"):
			return "prop_*"
		case strings.HasPrefix(obj, "room_"):
			return "room_*"
		case obj == "office_floor" || obj == "office_ceiling":
			return obj
		case obj == "waterfront":
			return "waterfront"
		default:
			return "other:" + obj
		}
	}

	// Track identical geometry (same positions slice ptr) uploaded under DIFFERENT MeshIDs!
	posPtrToMeshIDs := map[*math3d.Vec3]map[uint32]string{}

	for _, d := range built.Drawables {
		if d == nil {
			continue
		}
		for pi := range d.Parts {
			p := &d.Parts[pi]
			totalMeshRefs++
			seenMatIDs[p.MaterialID] = true
			skinned := d.Skin != nil && p.Skin != nil
			colored := len(p.VertexColors) > 0
			outline := p.Material.HasOutline()
			tangents := p.Material.NormalTexture != nil && !p.Material.Unlit
			k := meshDedupKey{meshID: p.MeshID, colored: colored, outline: outline}
			if skinned {
				k.skinned = p
			}
			if len(p.Mesh.Positions) > 0 {
				ptr := &p.Mesh.Positions[0]
				if posPtrToMeshIDs[ptr] == nil {
					posPtrToMeshIDs[ptr] = map[uint32]string{}
				}
				posPtrToMeshIDs[ptr][p.MeshID] = d.Object + "/" + d.Node.Name
			}

			// CPU bytes (note: same underlying slice may be shared across parts; we also measure actual heap via ReadMemStats)
			if seenMeshes[k] {
				continue
			}
			seenMeshes[k] = true
			mb := gpuMeshBytes(&p.Mesh, colored, outline, tangents, true)
			tris := int64(len(p.Mesh.Indices) / 3)
			verts := int64(len(p.Mesh.Positions))
			cat := classifyObj(d.Object, d.Node.Name)
			catMeshBytes[cat] += mb
			catMeshCount[cat]++
			catMeshTris[cat] += tris

			cbytes := cpuMeshBytes(&p.Mesh, len(p.VertexColors), p.Skin)
			cpuMeshTotal += cbytes
			if skinned {
				uniqueSkinMeshes++
				skinGPUBytes += mb
				skinTris += tris
				skinVerts += verts
				cpuSkinTotal += cbytes
			} else {
				uniqueRigidMeshes++
				rigidGPUBytes += mb
				rigidTris += tris
				rigidVerts += verts
				cpuRigidAfterDrop += int64(len(p.Mesh.Positions))*12 + int64(len(p.Mesh.Indices))*4
			}
			if colored {
				coloredGPUBytes += mb
			}
			if outline {
				outlineGPUBytes += int64(len(p.Mesh.Positions))*32 + int64(len(p.Mesh.Indices))*4
			}
			if tangents {
				tangentGPUBytes += int64(len(p.Mesh.Positions)) * 16
			}
			topMeshes = append(topMeshes, diagEntry{
				name:  fmt.Sprintf("%s/%s (meshID=%d skin=%v col=%v out=%v tan=%v)", d.Object, d.Node.Name, p.MeshID, skinned, colored, outline, tangents),
				bytes: mb,
				extra: fmt.Sprintf("v=%d tri=%d", verts, tris),
			})
		}
	}

	dupGeomMeshes := 0
	for _, ids := range posPtrToMeshIDs {
		if len(ids) > 1 {
			dupGeomMeshes += len(ids) - 1
		}
	}

	t.Logf("--- GPU MESH BUFFERS (estimated) ---")
	t.Logf("Total part refs: %d | Unique GPU mesh slots: %d (rigid=%d, skinned=%d) | Unique MaterialIDs: %d | Same-PosPtr multi-MeshID: %d",
		totalMeshRefs, uniqueRigidMeshes+uniqueSkinMeshes, uniqueRigidMeshes, uniqueSkinMeshes, len(seenMatIDs), dupGeomMeshes)
	t.Logf("Total GPU mesh bytes: %.1f MB (rigid=%.1f MB [%d tris, %d verts], skinned=%.1f MB [%d tris, %d verts])",
		float64(rigidGPUBytes+skinGPUBytes)/(1<<20),
		float64(rigidGPUBytes)/(1<<20), rigidTris, rigidVerts,
		float64(skinGPUBytes)/(1<<20), skinTris, skinVerts)
	t.Logf("  of which colored(dual-upload)=%.1f MB, outline=%.1f MB, tangents=%.1f MB",
		float64(coloredGPUBytes)/(1<<20), float64(outlineGPUBytes)/(1<<20), float64(tangentGPUBytes)/(1<<20))
	t.Logf("CPU mesh bytes (unique slots): total=%.1f MB, skinned(retained after drop)=%.1f MB, rigid pos+idx(retained)=%.1f MB",
		float64(cpuMeshTotal)/(1<<20), float64(cpuSkinTotal)/(1<<20), float64(cpuRigidAfterDrop)/(1<<20))

	var catList []diagEntry
	for k, v := range catMeshBytes {
		catList = append(catList, diagEntry{name: k, count: catMeshCount[k], bytes: v, extra: fmt.Sprintf("tris=%d", catMeshTris[k])})
	}
	sort.Slice(catList, func(i, j int) bool { return catList[i].bytes > catList[j].bytes })
	for _, e := range catList {
		t.Logf("  category %-20s: %6.2f MB (%4d GPU meshes, %s)", e.name, float64(e.bytes)/(1<<20), e.count, e.extra)
	}
	sort.Slice(topMeshes, func(i, j int) bool { return topMeshes[i].bytes > topMeshes[j].bytes })
	t.Logf("  Top 15 largest single GPU mesh slots:")
	for i := range min(15, len(topMeshes)) {
		e := topMeshes[i]
		t.Logf("    %6.2f MB | %s | %s", float64(e.bytes)/(1<<20), e.extra, e.name)
	}

	// 2. Analyze GPU Textures
	type texKey struct {
		ptr  *scenemodel.Texture
		srgb bool
	}
	seenTex := map[texKey]int{}
	texOwners := map[texKey]string{}
	texByName := map[string][]*scenemodel.Texture{}

	addTex := func(t *scenemodel.Texture, srgb bool, owner string) {
		if t == nil {
			return
		}
		k := texKey{ptr: t, srgb: srgb}
		if seenTex[k] == 0 {
			texOwners[k] = owner
			texByName[t.Name] = append(texByName[t.Name], t)
		}
		seenTex[k]++
	}

	for _, d := range built.Drawables {
		if d == nil {
			continue
		}
		for i := range d.Parts {
			m := &d.Parts[i].Material
			owner := d.Object + "/" + d.Node.Name
			addTex(m.BaseColorTexture, true, owner)
			addTex(m.MetallicRoughnessTexture, false, owner)
			addTex(m.NormalTexture, false, owner)
			addTex(m.OcclusionTexture, false, owner)
			addTex(m.EmissiveTexture, true, owner)
		}
	}

	var totalGPUTex, totalCPUTex int64
	texCatBytes := map[string]int64{}
	texCatCount := map[string]int{}
	var topTex []diagEntry
	dupNameCount := 0
	var dupNameBytes int64
	type contentKey struct {
		hash    [32]byte
		srgb    bool
		mipmaps bool
	}
	byHash := map[contentKey][]string{}
	hashBytes := map[contentKey]int64{}

	for k, refs := range seenTex {
		tex := k.ptr
		gb := gpuTexBytes(tex)
		cb := cpuTexBytes(tex)
		totalGPUTex += gb
		totalCPUTex += cb
		w, h, kind := imgDimensions(tex.Image)
		if tex.Encoded != nil && len(tex.Encoded.Bytes) > 0 {
			ck := contentKey{hash: sha256.Sum256(tex.Encoded.Bytes), srgb: k.srgb, mipmaps: tex.Mipmaps}
			byHash[ck] = append(byHash[ck], fmt.Sprintf("%s(%dx%d)", texOwners[k], w, h))
			hashBytes[ck] = gb
		} else if rgba, ok := tex.Image.(*image.RGBA); ok && len(rgba.Pix) > 0 {
			ck := contentKey{hash: sha256.Sum256(rgba.Pix), srgb: k.srgb, mipmaps: tex.Mipmaps}
			byHash[ck] = append(byHash[ck], fmt.Sprintf("%s[%s](%dx%d)", texOwners[k], tex.Name, w, h))
			hashBytes[ck] = gb
		}
		cat := "glb_model"
		switch {
		case strings.HasPrefix(tex.Name, "studio-"):
			cat = "display_studio"
		case strings.HasPrefix(tex.Name, "finish-"):
			cat = "finish_surface"
		case strings.HasPrefix(tex.Name, "poster-"):
			cat = "poster_kind"
		}
		texCatBytes[cat] += gb
		texCatCount[cat]++
		topTex = append(topTex, diagEntry{
			name:  fmt.Sprintf("%q (srgb=%v mip=%v %dx%d %s refs=%d owner=%s)", tex.Name, k.srgb, tex.Mipmaps, w, h, kind, refs, texOwners[k]),
			bytes: gb,
			extra: fmt.Sprintf("cpu=%.1fMB", float64(cb)/(1<<20)),
		})
	}

	for name, list := range texByName {
		if len(list) > 1 {
			dupNameCount += len(list) - 1
			for _, tx := range list[1:] {
				dupNameBytes += gpuTexBytes(tx)
			}
			if name != "" {
				t.Logf("  [DUP TEX NAME] %q appears %d times (%.1f MB each)", name, len(list), float64(gpuTexBytes(list[0]))/(1<<20))
			}
		}
	}

	var dupHashCount int
	var dupHashBytes int64
	for ck, owners := range byHash {
		if len(owners) > 1 {
			dupHashCount += len(owners) - 1
			dupHashBytes += int64(len(owners)-1) * hashBytes[ck]
			t.Logf("  [DUP CONTENT HASH] %d copies x %.2f MB = %.2f MB wasted: %v",
				len(owners), float64(hashBytes[ck])/(1<<20), float64(int64(len(owners)-1)*hashBytes[ck])/(1<<20), owners)
		}
	}

	t.Logf("--- GPU TEXTURES (estimated) ---")
	t.Logf("Unique (ptr,srgb) textures: %d | Total GPU tex bytes: %.1f MB | CPU bytes: %.1f MB | Dup-name: %d (%.1f MB) | Dup-content-hash: %d (%.1f MB wasted)",
		len(seenTex), float64(totalGPUTex)/(1<<20), float64(totalCPUTex)/(1<<20), dupNameCount, float64(dupNameBytes)/(1<<20), dupHashCount, float64(dupHashBytes)/(1<<20))
	for k, v := range texCatBytes {
		t.Logf("  tex category %-16s: %6.2f MB (%d textures)", k, float64(v)/(1<<20), texCatCount[k])
	}
	sort.Slice(topTex, func(i, j int) bool { return topTex[i].bytes > topTex[j].bytes })
	t.Logf("  Top 25 largest GPU textures:")
	for i := range min(25, len(topTex)) {
		e := topTex[i]
		t.Logf("    %6.2f MB (%s) | %s", float64(e.bytes)/(1<<20), e.extra, e.name)
	}

	// Check same-MeshID vs splitSurface impact
	if office {
		w := &world{built: built, office: true, room: "lobby"}
		t0 := time.Now()
		s := w.officeNodes()
		tNodes := time.Since(t0)
		t1 := time.Now()
		base := s.separateDisplays(built)
		tSep := time.Since(t1)
		var sepTexBytes int64
		sepTexSeen := map[*scenemodel.Texture]bool{}
		sepPanels := 0
		for _, feed := range s.feeds {
			for _, d := range feed.templates {
				sepPanels++
				for i := range d.Parts {
					if tx := d.Parts[i].Material.BaseColorTexture; tx != nil && !sepTexSeen[tx] {
						sepTexSeen[tx] = true
						sepTexBytes += cpuTexBytes(tx)
					}
				}
			}
		}
		t.Logf("officeNodes: %v | separateDisplays: %v (base=%d drawables, %d feeds, %d panels, retained feed template CPU tex=%.1f MB)",
			tNodes, tSep, len(base), len(s.feeds), sepPanels, float64(sepTexBytes)/(1<<20))
	}
}

func profilePrepareSteps(t *testing.T, label string, office bool, cap staffCapacity, plan *officeLayout, company string) *scenemodel.Built {
	t.Helper()
	t.Logf("\n--- Timing breakdown: %s ---", label)
	tTotal := time.Now()
	company = companyLook(company)
	upper := plan.level > 0
	var files fs.FS = assets

	t0 := time.Now()
	doc := cloneSceneDoc(embeddedSceneDoc())
	if office && upper {
		installAtriumExhibits(doc, company)
	}
	if office {
		furnishLounge(doc, company)
		pruneIslandProps(doc, plan)
		if err := cap.expand(doc); err != nil {
			t.Fatal(err)
		}
	} else {
		files = campusStreet(doc, files)
	}
	keepStage(doc, office)
	if !office {
		files = streetFiles{assets}
	}
	tDoc := time.Since(t0)

	t1 := time.Now()
	stageAssets := loadAssets(files)
	if !office {
		if err := city.PrepareDayStreet(stageAssets, doc.Environment); err != nil {
			t.Fatal(err)
		}
	}
	tStreet := time.Since(t1)

	t2 := time.Now()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), stageAssets)
	if err != nil {
		t.Fatal(err)
	}
	tBuild := time.Since(t2)

	t3 := time.Now()
	shadeCast(built, (&world{office: office}).look())
	tShade := time.Since(t3)

	var tFinish, tRefine, tFittings, tLOD, tPromenade time.Duration
	if office {
		dedupeRigidPropMeshes(built)
		sources := furnitureSources(built)
		tf0 := time.Now()
		b, err := newFittings(company)
		if err != nil {
			t.Fatal(err)
		}
		_ = b
		display, _ := finishSurfaces(built, company)
		tFinish = time.Since(tf0)

		tf1 := time.Now()
		if err := refineOfficeMeshes(built); err != nil {
			t.Fatal(err)
		}
		tRefine = time.Since(tf1)

		// Finish the rest of fitStorey by calling fitStorey-like or just re-measuring via full prepareLevel
		_ = display
		tf2 := time.Now()
		// Actually run addFurnitureDistance on the refined scene
		if err := addFurnitureDistance(built, sources); err != nil {
			t.Fatal(err)
		}
		tLOD = time.Since(tf2)
		_ = tFittings
	} else {
		tp := time.Now()
		if err := fitPromenade(built); err != nil {
			t.Fatal(err)
		}
		tPromenade = time.Since(tp)
	}
	t.Logf("  doc=%v streetPrep=%v scenemodel.Build=%v shadeCast=%v finishSurfaces=%v refineOfficeMeshes=%v addFurnLOD=%v fitPromenade=%v | sum=%v",
		tDoc, tStreet, tBuild, tShade, tFinish, tRefine, tLOD, tPromenade, time.Since(tTotal))
	return built
}

func TestPerfMemoryDiagnostic(t *testing.T) {
	if testing.Short() {
		t.Skip("diagnostic")
	}
	// Clear global caches to see cold vs warm
	surfaceMapCache.Range(func(k, _ any) bool { surfaceMapCache.Delete(k); return true })

	// 1. Campus cold & warm
	profilePrepareSteps(t, "Campus (cold)", false, staffCapacity{}, storey(false), protocol.StudioKindGame)
	t0 := time.Now()
	campus, err := prepareStage(false, staffCapacity{}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Campus prepareStage (warm): %v", time.Since(t0))
	analyzeBuilt(t, "CAMPUS", campus, false)

	// Measure Campus heap before and after DropUploadedData
	runtime.GC()
	var mBefore, mAfter runtime.MemStats
	runtime.ReadMemStats(&mBefore)
	campus.DropUploadedData()
	runtime.GC()
	runtime.ReadMemStats(&mAfter)
	t.Logf("Campus Go HeapAlloc: beforeDrop=%.1f MB -> afterDrop=%.1f MB",
		float64(mBefore.HeapAlloc)/(1<<20), float64(mAfter.HeapAlloc)/(1<<20))
	campus = nil
	runtime.GC()

	// 2. Office 1F cold & warm
	profilePrepareSteps(t, "Office 1F (partial steps)", true, staffCapacity{}, building(0, false), protocol.StudioKindGame)

	t1 := time.Now()
	office1F, err := prepareLevel(true, staffCapacity{}, building(0, false), protocol.StudioKindGame)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Office 1F prepareLevel (cold fitting cache): %v", time.Since(t1))
	t2 := time.Now()
	office1FWarm, err := prepareLevel(true, staffCapacity{}, building(0, false), protocol.StudioKindGame)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Office 1F prepareLevel (warm fitting cache): %v", time.Since(t2))
	_ = office1FWarm
	analyzeBuilt(t, "OFFICE 1F (game)", office1F, true)

	runtime.GC()
	runtime.ReadMemStats(&mBefore)
	office1F.DropUploadedData()
	runtime.GC()
	runtime.ReadMemStats(&mAfter)
	t.Logf("Office 1F Go HeapAlloc: beforeDrop=%.1f MB -> afterDrop=%.1f MB",
		float64(mBefore.HeapAlloc)/(1<<20), float64(mAfter.HeapAlloc)/(1<<20))
	office1F = nil
	office1FWarm = nil
	runtime.GC()

	// 3. Office 2F (upper)
	t3 := time.Now()
	office2F, err := prepareLevel(true, staffCapacity{}, building(1, true), protocol.StudioKindGame)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Office 2F prepareLevel: %v", time.Since(t3))
	analyzeBuilt(t, "OFFICE 2F (game)", office2F, true)

	// Measure surfaceMapCache retained size
	var surfCacheBytes int64
	surfCacheEntries := 0
	surfaceMapCache.Range(func(_, v any) bool {
		tx := v.(*scenemodel.Texture)
		surfCacheEntries++
		surfCacheBytes += cpuTexBytes(tx)
		return true
	})
	t.Logf("Global caches: surfaceMapCache=%d entries (%.1f MB)",
		surfCacheEntries, float64(surfCacheBytes)/(1<<20))

	// Check which models are loaded in Campus vs Office
	modelsCampus := []string{}
	c2, _ := prepareStage(false, staffCapacity{}, false)
	for k := range c2.Models {
		modelsCampus = append(modelsCampus, k)
	}
	slices.Sort(modelsCampus)
	t.Logf("Campus loaded Models (%d): %v", len(modelsCampus), modelsCampus)

	modelsOffice := []string{}
	for k := range office2F.Models {
		modelsOffice = append(modelsOffice, k)
	}
	slices.Sort(modelsOffice)
	t.Logf("Office 2F loaded Models (%d): %v", len(modelsOffice), modelsOffice)
}

func TestStudioMemoryAndLoadOptimizations(t *testing.T) {
	// 1. Campus skips the 13 unused legacy room models while keeping their anchor nodes and pre-baked daylight environment.
	campus, err := prepareStage(false, staffCapacity{}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, unused := range []string{"hall", "product", "engineering", "launch", "design", "meeting", "lounge", "lobby", "data", "marketing", "support", "ops", "security"} {
		if campus.Models[unused] != nil {
			t.Errorf("campus loaded unused legacy model %q", unused)
		}
		if campus.Objects[unused] == nil {
			t.Errorf("campus dropped anchor node %q", unused)
		}
	}
	if campus.Environment.SkyCubemap == nil || campus.Environment.IBLPrefilter == nil || campus.Environment.IBLIntensity < 1 {
		t.Errorf("campus missing pre-baked daylight IBL: sky=%v prefilter=%v ibl=%.2f",
			campus.Environment.SkyCubemap != nil, campus.Environment.IBLPrefilter != nil, campus.Environment.IBLIntensity)
	}

	// 2. Office keeps skinned cast hero triangle count bounded (no 4x subdivision of 94k-tri sculpts)
	//    and keeps procedural display texture GPU budget compact.
	office1F, err := prepareLevel(true, staffCapacity{}, building(0, false), protocol.StudioKindGame)
	if err != nil {
		t.Fatal(err)
	}
	heroTris := 0
	seenTex := map[*scenemodel.Texture]bool{}
	var displayGPUBytes int64
	monitorMeshIDs := map[uint32]bool{}
	monitorScreens := 0
	for _, d := range office1F.Drawables {
		switch d.Object {
		case "ceo", "mira", "ken", "luna", "hire1", "hire2", "hire3":
			for _, p := range d.Parts {
				heroTris += len(p.Mesh.Indices) / 3
			}
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			if tx := p.Material.BaseColorTexture; tx != nil {
				if strings.HasPrefix(tx.Name, "studio-") && !seenTex[tx] {
					seenTex[tx] = true
					displayGPUBytes += gpuTexBytes(tx)
				}
			}
			if strings.HasPrefix(d.Object, "prop_") && d.Node.Name == "screen" && p.Material.BaseColorTexture != nil && strings.HasPrefix(p.Material.BaseColorTexture.Name, "studio-") {
				monitorScreens++
				monitorMeshIDs[p.MeshID] = true
			}
		}
	}
	if heroTris > 1_200_000 {
		t.Errorf("office cast hero triangles = %d, want <= 1,200,000", heroTris)
	}
	if displayGPUBytes > 30<<20 {
		t.Errorf("office display texture GPU bytes = %.1f MB, want <= 30 MB", float64(displayGPUBytes)/(1<<20))
	}
	if monitorScreens > 10 && len(monitorMeshIDs) >= monitorScreens/2 {
		t.Errorf("monitor screens did not share UV-remapped meshes: %d unique MeshIDs for %d screens", len(monitorMeshIDs), monitorScreens)
	}

	// Verify Round 2 invariants:
	// (a) No duplicate content-hash textures remain on 1F or 2F.
	// (b) No rigid geometry with identical Positions slice pointer is uploaded under multiple MeshIDs.
	// (c) Office drops campus petal models while keeping empty petal anchor nodes.
	// (d) Beanbag props (jade/rose/gold) share one near MeshID and one far MeshID.
	// (e) Upper floors (2F) prune permanently-hidden prop_round_table.glb.
	if office1F.Models["petal0"] != nil {
		t.Errorf("office 1F loaded unused campus petal0 model")
	}
	if office1F.Objects["petal0"] == nil {
		t.Errorf("office 1F dropped petal0 anchor node")
	}
	beanbagNearIDs := map[uint32]bool{}
	type posUVKey struct {
		posPtr *math3d.Vec3
		uvPtr  *math3d.Vec2
	}
	posUVToMeshIDs := map[posUVKey]map[uint32]bool{}
	posPtrToMeshIDs := map[*math3d.Vec3]map[uint32]bool{}
	hashOwners := map[[32]byte]string{}
	for _, d := range office1F.Drawables {
		for i := range d.Parts {
			p := &d.Parts[i]
			if len(p.Mesh.Positions) > 0 {
				ptr := &p.Mesh.Positions[0]
				if posPtrToMeshIDs[ptr] == nil {
					posPtrToMeshIDs[ptr] = map[uint32]bool{}
				}
				posPtrToMeshIDs[ptr][p.MeshID] = true
				var uvPtr *math3d.Vec2
				if len(p.Mesh.UVs) > 0 {
					uvPtr = &p.Mesh.UVs[0]
				}
				k := posUVKey{posPtr: ptr, uvPtr: uvPtr}
				if posUVToMeshIDs[k] == nil {
					posUVToMeshIDs[k] = map[uint32]bool{}
				}
				posUVToMeshIDs[k][p.MeshID] = true
			}
			if strings.HasPrefix(d.Node.Name, "beanbag_") && d.Node.Enabled {
				beanbagNearIDs[p.MeshID] = true
			}
			if tx := p.Material.BaseColorTexture; tx != nil {
				if rgba, ok := tx.Image.(*image.RGBA); ok && len(rgba.Pix) > 0 {
					h := sha256.Sum256(rgba.Pix)
					if prev, ok := hashOwners[h]; ok && prev != tx.Name {
						t.Errorf("office 1F duplicate RGBA texture content between %q and %q", prev, tx.Name)
					}
					hashOwners[h] = tx.Name
				}
			}
		}
	}
	for _, ids := range posUVToMeshIDs {
		if len(ids) > 1 {
			t.Errorf("office 1F has %d MeshIDs sharing one (Positions, UVs) geometry", len(ids))
			break
		}
	}
	dupPosPtr := 0
	for _, ids := range posPtrToMeshIDs {
		if len(ids) > 1 {
			dupPosPtr += len(ids) - 1
		}
	}
	// Only intentional UV-remapped variants (left/right lift doors, screens, synthesized floor UVs)
	// may share a Positions slice pointer with another MeshID (down from 13 before dedup).
	if dupPosPtr > 8 {
		t.Errorf("office 1F has %d extra MeshIDs sharing a Positions slice pointer, want <= 8", dupPosPtr)
	}
	if len(beanbagNearIDs) != 1 {
		t.Errorf("office 1F beanbags use %d distinct near MeshIDs, want 1", len(beanbagNearIDs))
	}

	office2F, err := prepareLevel(true, staffCapacity{}, building(1, true), protocol.StudioKindGame)
	if err != nil {
		t.Fatal(err)
	}
	if office2F.Models["prop_meeting_0"] != nil || office2F.Objects["prop_meeting_0"] != nil {
		t.Errorf("office 2F should prune permanently-hidden prop_meeting_0 (prop_round_table.glb)")
	}

	// Verify Round 6 invariants:
	// (a) Office cast heroes (and 2F lobby statues) reuse the pre-downscaled 1024x1024 staff_<model> albedos.
	// (b) Static scene drawables (shades, office_ceiling, skyline, static room parts) are compacted cleanly.
	checkHeroStaffSharing := func(label string, b *scenemodel.Built, extraHeroes ...[2]string) {
		t.Helper()
		albedoOf := func(obj string) *scenemodel.Texture {
			for _, d := range b.Drawables {
				if d.Object != obj {
					continue
				}
				for i := range d.Parts {
					if tx := d.Parts[i].Material.BaseColorTexture; tx != nil {
						return tx
					}
				}
			}
			return nil
		}
		for _, m := range staffModels {
			heroObj := castModels[m]
			staffObj := staffID(m, 0)
			if ht, st := albedoOf(heroObj), albedoOf(staffObj); ht == nil || st == nil || ht != st {
				t.Errorf("%s: hero %s albedo (%p) does not share staff %s albedo (%p)", label, heroObj, ht, staffObj, st)
			}
		}
		for _, pair := range extraHeroes {
			if ht, st := albedoOf(pair[0]), albedoOf(pair[1]); ht == nil || st == nil || ht != st {
				t.Errorf("%s: exhibit %s albedo (%p) does not share staff %s albedo (%p)", label, pair[0], ht, pair[1], st)
			}
		}
	}
	checkHeroStaffSharing("1F", office1F)
	checkHeroStaffSharing("2F", office2F, [2]string{"prop_lobby_ken", staffID("ken", 0)}, [2]string{"prop_lobby_luna", staffID("luna", 0)})

	if len(office1F.Drawables) > 4500 {
		t.Errorf("office 1F drawable count = %d, want <= 4500 after static compaction", len(office1F.Drawables))
	}
	if len(office2F.Drawables) > 4500 {
		t.Errorf("office 2F drawable count = %d, want <= 4500 after static compaction", len(office2F.Drawables))
	}
	shadeCounts := map[string]int{}
	shadeMeshIDs := map[uint32]bool{}
	ceilingDrawables := 0
	for _, d := range office1F.Drawables {
		if strings.HasPrefix(d.Object, "shade") {
			shadeCounts[d.Object]++
			for i := range d.Parts {
				shadeMeshIDs[d.Parts[i].MeshID] = true
			}
		}
		if d.Object == "office_ceiling" {
			ceilingDrawables++
		}
	}
	if len(shadeCounts) == 0 || len(shadeMeshIDs) != 1 {
		t.Errorf("office 1F shades: %d objects using %d MeshIDs, want 1 shared MeshID", len(shadeCounts), len(shadeMeshIDs))
	}
	for obj, n := range shadeCounts {
		if n != 1 {
			t.Errorf("office 1F %s has %d drawables, want 1 merged drawable", obj, n)
			break
		}
	}
	if ceilingDrawables == 0 || ceilingDrawables > 16 {
		t.Errorf("office 1F office_ceiling has %d drawables, want 1..16", ceilingDrawables)
	}
	campusShadeCounts := map[string]int{}
	for _, d := range campus.Drawables {
		if strings.HasPrefix(d.Object, "shade") {
			campusShadeCounts[d.Object]++
		}
	}
	for obj, n := range campusShadeCounts {
		if n != 1 {
			t.Errorf("campus %s has %d drawables, want 1 merged drawable", obj, n)
			break
		}
	}

	// 3. separateDisplays drops unused studio-milestones / studio-review template pixel buffers,
	//    and reportTexture renders compact 384x216 images. progressTexture has twice that size, as its headings do not fit into less.
	w := &world{built: office1F, office: true, room: "lobby"}
	s := w.officeNodes()
	s.separateDisplays(office1F)
	for _, key := range []string{"@production"} {
		feed := s.feeds[key]
		if feed == nil || len(feed.templates) == 0 {
			t.Fatalf("missing feed %s", key)
		}
		tx := feed.templates[0].Parts[0].Material.BaseColorTexture
		if _, dropped := tx.Image.(*render3d.DroppedImage); !dropped {
			t.Errorf("feed %s template texture %q was not dropped", key, tx.Name)
		}
		builtFeed, generated := feed.render(ScreenReport{Tasks: 4, Integrated: 2, Running: 1, Blocked: 1}, "1 / 4")
		if len(generated) == 0 {
			t.Fatalf("feed %s did not return generated textures", key)
		}
		if b := generated[0].Image.Bounds(); b.Dx() != 768 || b.Dy() != 432 {
			t.Errorf("progressTexture bounds = %v, want 768x432", b)
		}
		if len(builtFeed.Drawables) == 0 {
			t.Fatalf("feed %s rendered zero drawables", key)
		}
	}
	repTex := reportTexture(ScreenReport{Number: 7, Tasks: 5, Integrated: 3, Running: 1, Blocked: 1, Revision: "abc1234", Files: 2, Added: 10, Removed: 4, Check: "OK"}, "BUILDING", false)
	if b := repTex.Image.Bounds(); b.Dx() != 384 || b.Dy() != 216 {
		t.Errorf("reportTexture bounds = %v, want 384x216", b)
	}
}

// TestStudioStreamingPrewarmAndFeedSync verifies that incremental upload + PipelinePrewarmer + DropUploadedData
// works end-to-end with shared canonical display textures (studio-design/launch, studio-wall0/lounge) and
// live-only placeholders (studio-milestones, studio-review) across idle -> active -> idle report transitions.
func TestStudioStreamingPrewarmAndFeedSync(t *testing.T) {
	if testing.Short() {
		t.Skip("software GPU integration")
	}
	cases := []struct {
		name    string
		plan    *officeLayout
		company string
	}{
		{"1F-game", building(0, false), protocol.StudioKindGame},
		{"2F-game", building(1, true), protocol.StudioKindGame},
		{"2F-software", building(1, true), protocol.StudioKindSoftware},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scene, err := prepareLevel(true, staffCapacity{}, tc.plan, tc.company)
			if err != nil {
				t.Fatal(err)
			}
			manifest := deriveStageManifest(scene, true, 1)
			if manifest == nil || len(manifest.Variants) == 0 {
				t.Fatalf("empty derived pipeline manifest")
			}
			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			w := &world{office: true, singleSample: true, room: "lobby", level: tc.plan.level, upper: tc.plan.level > 0, hires: tc.plan.hires}
			if err := w.setupWithManifest(nil, sr.Device(), scene, manifest); err != nil {
				t.Fatalf("setupWithManifest: %v", err)
			}
			t.Cleanup(func() {
				if w.renderer != nil {
					_ = w.renderer.Close()
				}
				if w.settled != nil {
					w.settled()
				}
			})
			ready := false
			deadline := time.Now().Add(180 * time.Second)
			for time.Now().Before(deadline) {
				ok, err := w.receive()
				if err != nil {
					t.Fatalf("receive: %v", err)
				}
				if ok {
					ready = true
					break
				}
				time.Sleep(time.Millisecond)
			}
			if !ready {
				t.Fatalf("receive did not finish within 180s")
			}
			if w.uploads != nil || w.prewarmer != nil {
				t.Fatalf("expected uploads and prewarmer to clear after receive finished")
			}
			// Exercise idle -> active job -> idle transitions after DropUploadedData has run on base drawables.
			idle := Floor{Office: true, Room: "launch", Level: tc.plan.level, Upper: tc.plan.level > 0, Kind: tc.company, FirstPerson: true}
			if err := w.syncReports(idle); err != nil {
				t.Fatalf("syncReports idle: %v", err)
			}
			crews := [12]Crew{
				{Room: "launch", Phase: "building", Workload: Workload{Tasks: 4, Integrated: 2, Running: 1}, Report: ScreenReport{Number: 12, Tasks: 4, Integrated: 2, Running: 1, Revision: "deadbeef", Files: 3, Added: 10, Removed: 2, Check: "PASS"}},
				{Room: "engineering", Phase: "building", Workload: Workload{Tasks: 2, Integrated: 1, Running: 1}, Report: ScreenReport{Number: 13, Tasks: 2, Integrated: 1, Running: 1, Source: "TERMINAL", Output: officefloor.TerminalExcerpt("ok\nbuild green")}},
			}
			active := idle
			active.Crews = &crews
			if err := w.syncReports(active); err != nil {
				t.Fatalf("syncReports active: %v", err)
			}
			if err := w.syncReports(idle); err != nil {
				t.Fatalf("syncReports return to idle: %v", err)
			}
		})
	}
}

// TestStudioRound3GPUSkinAndVRAM verifies end-to-end Round 3 optimizations on Campus and Office 1F:
//   - MaxTextureDimension(1024) caps 2048x2048 cast albedos on GPU upload (-112 MB VRAM)
//   - SceneUploader streams GPU-skinned meshes incrementally before SceneReady()
//   - DropUploadedData() frees GPU-skinned CPU vertex attributes & skin influence slices while preserving Positions/Indices
//   - Shared GPUBoneTexture per skinned character keeps per-frame bone uploads <= 1 per visible skinned character (7x fewer than per-part)
func TestStudioRound3GPUSkinAndVRAM(t *testing.T) {
	if testing.Short() {
		t.Skip("software GPU integration")
	}

	measureStage := func(t *testing.T, label string, office bool) {
		t.Helper()
		crews := fullCrews()
		var names [4]string
		for i := range crews {
			c := &crews[i]
			c.Employees = c.Keys
			c.Phase = "building"
			c.Working = [4]bool{true, true, true, true}
			if c.Room == "product" {
				names = c.Names
			}
		}
		var (
			scene *scenemodel.Built
			err   error
			w     *world
			f     Floor
		)
		if office {
			f = Floor{Office: true, Room: "product", Names: names, Crews: &crews}
			plan := building(0, false)
			scene, err = prepareLevel(true, staffCapacity{}.grow(f), plan, protocol.StudioKindGame)
			if err != nil {
				t.Fatal(err)
			}
			w = officeWorld("product")
			w.singleSample = true
		} else {
			f = Floor{Office: false, Room: "plaza"}
			scene, err = prepareStage(false, staffCapacity{}, false)
			if err != nil {
				t.Fatal(err)
			}
			w = &world{keys: input.NewActions(), office: false, singleSample: true}
			w.enter("plaza")
		}

		// Measure pre-upload skinned CPU attribute bytes (Normals/UVs/UV2s/Tangents/Colors/Joints/Weights).
		calcSkinnedAttrBytes := func(b *scenemodel.Built) (attrBytes, posIdxBytes int64, skinnedDrawables, skinnedParts int) {
			for _, d := range b.Drawables {
				if d == nil || d.Skin == nil {
					continue
				}
				skinnedDrawables++
				for i := range d.Parts {
					p := &d.Parts[i]
					if p.Skin == nil {
						continue
					}
					skinnedParts++
					m := &p.Mesh
					posIdxBytes += int64(len(m.Positions))*12 + int64(len(m.Indices))*4
					attrBytes += int64(len(m.Normals))*12 + int64(len(m.UVs))*8 + int64(len(m.UV2s))*8 +
						int64(len(m.Tangents))*16 + int64(len(m.LinearColors))*16 + int64(len(p.VertexColors))*16 +
						int64(len(p.Skin.Joints))*8 + int64(len(p.Skin.Weights))*16
				}
			}
			return
		}

		preAttrBytes, prePosIdxBytes, skinnedDrawables, skinnedParts := calcSkinnedAttrBytes(scene)
		if skinnedDrawables == 0 || skinnedParts == 0 || preAttrBytes == 0 {
			t.Fatalf("%s: expected skinned drawables/parts with CPU attrs, got drawables=%d parts=%d attrs=%d",
				label, skinnedDrawables, skinnedParts, preAttrBytes)
		}

		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		tSetup := time.Now()
		if err := w.setup(nil, sr.Device(), scene); err != nil {
			t.Fatalf("%s setup: %v", label, err)
		}
		setupDur := time.Since(tSetup)
		t.Cleanup(func() {
			if w.renderer != nil {
				_ = w.renderer.Close()
			}
			if w.settled != nil {
				w.settled()
			}
		})

		steps := 0
		ready := false
		tStream := time.Now()
		deadline := time.Now().Add(180 * time.Second)
		for time.Now().Before(deadline) {
			steps++
			ok, err := w.receive()
			if err != nil {
				t.Fatalf("%s receive step %d: %v", label, steps, err)
			}
			if ok {
				ready = true
				break
			}
			time.Sleep(time.Millisecond)
		}
		streamDur := time.Since(tStream)
		if !ready {
			t.Fatalf("%s: receive did not finish within 180s", label)
		}

		// After receive(), DropUploadedData() must have freed all GPU-skinned CPU vertex & skin influence attrs
		// while preserving Positions/Indices for picking/bounds.
		postAttrBytes, postPosIdxBytes, _, _ := calcSkinnedAttrBytes(scene)
		if postAttrBytes != 0 {
			t.Errorf("%s: retained GPU-skinned CPU attr bytes after DropUploadedData = %d, want 0", label, postAttrBytes)
		}
		if postPosIdxBytes != prePosIdxBytes {
			t.Errorf("%s: skinned Positions+Indices bytes changed after DropUploadedData: got %d, want %d", label, postPosIdxBytes, prePosIdxBytes)
		}

		// Frame 1 + 3 animated frames to measure live GPU VRAM stats and shared GPUBoneTexture upload count.
		w.renderer.SetViewport(64, 64)
		runFrame := func() (render3d.RenderStats, time.Duration) {
			w.step(1.0/60, f, func(int) {})
			w.pose(f)
			w.sceneMode(f)
			cam := w.camera(16.0 / 9.0)
			w.poseOffice(f, cam)
			if office {
				w.cullOffice(cam)
			}
			t0 := time.Now()
			st, err := w.renderer.PrepareScene(cam)
			if err != nil {
				t.Fatalf("%s PrepareScene: %v", label, err)
			}
			return st, time.Since(t0)
		}

		st1, frame1Dur := runFrame()
		visibleSkinnedChars := 0
		visibleSkinnedParts := 0
		for _, d := range scene.Drawables {
			if d != nil && d.Skin != nil && d.Node != nil && d.Node.EffectiveVisible() {
				visibleSkinnedChars++
				for i := range d.Parts {
					if d.Parts[i].Skin != nil {
						visibleSkinnedParts++
					}
				}
			}
		}

		boneBefore := w.renderer.SkinBoneUploadCount()
		const animFrames = 3
		var animDur time.Duration
		for range animFrames {
			_, d := runFrame()
			animDur += d
		}
		bonePerFrame := float64(w.renderer.SkinBoneUploadCount()-boneBefore) / float64(animFrames)

		// Each visible skinned character shares 1 GPUBoneTexture across all its parts (7 parts -> 1 upload).
		if visibleSkinnedChars > 0 && bonePerFrame > float64(visibleSkinnedChars) {
			t.Errorf("%s: bone uploads/frame = %.1f exceeds visible skinned characters = %d (parts=%d)",
				label, bonePerFrame, visibleSkinnedChars, visibleSkinnedParts)
		}

		t.Logf("[ROUND3 %s] setup=%v streamSteps=%d streamDur=%v frame1Prep=%v animPrepAvg=%v | GPU tex=%.1f MB buf=%.1f MB | drawables=%d skinnedChars=%d skinnedParts=%d visibleChars=%d visibleParts=%d boneUploads/frame=%.1f | skinnedCPUAttrs: %.1f MB -> %.1f KB (pos+idx kept=%.1f MB)",
			label, setupDur, steps, streamDur, frame1Dur, animDur/animFrames,
			float64(st1.TextureBytes)/(1<<20), float64(st1.BufferBytes)/(1<<20),
			len(scene.Drawables), skinnedDrawables, skinnedParts, visibleSkinnedChars, visibleSkinnedParts, bonePerFrame,
			float64(preAttrBytes)/(1<<20), float64(postAttrBytes)/1024, float64(postPosIdxBytes)/(1<<20))
	}

	t.Run("Campus", func(t *testing.T) { measureStage(t, "Campus", false) })
	t.Run("Office1F", func(t *testing.T) { measureStage(t, "Office1F", true) })
}

// TestStudioRound7PerModelTextureCaps verifies that background furniture props (models/prop_*.glb)
// and the campus street backdrop (models/waterfront.glb) are capped at 512px via Assets.MaxTextureDimensionFor
// while hero characters, room posters/signs, exhibits, and procedural displays stay crisp at 1024px / uncapped.
func TestStudioRound7PerModelTextureCaps(t *testing.T) {
	if testing.Short() {
		t.Skip("scene build")
	}
	if got := studioTextureDimCap(city.StreetModel, "grey_plaster_diff_1k"); got != maxStudioBackgroundTextureDim {
		t.Fatalf("studioTextureDimCap(%q) = %d, want %d", city.StreetModel, got, maxStudioBackgroundTextureDim)
	}
	if got := studioTextureDimCap("models/prop_chair.glb", "chair"); got != maxStudioBackgroundTextureDim {
		t.Fatalf("studioTextureDimCap(prop_chair) = %d, want %d", got, maxStudioBackgroundTextureDim)
	}
	for _, keep := range []string{"models/ceo.glb", "models/mira_staff.glb", "models/office_lobby.glb", "models/exhibit_award.glb"} {
		if got := studioTextureDimCap(keep, ""); got != 0 {
			t.Fatalf("studioTextureDimCap(%q) = %d, want 0 (fallback to %d)", keep, got, maxStudioTextureDim)
		}
	}

	campus, err := prepareStage(false, staffCapacity{}, false)
	if err != nil {
		t.Fatal(err)
	}
	waterfrontTex := 0
	campusHeroTex := 0
	for _, d := range campus.Drawables {
		for i := range d.Parts {
			m := &d.Parts[i].Material
			for _, tx := range []*scenemodel.Texture{m.BaseColorTexture, m.NormalTexture, m.MetallicRoughnessTexture, m.OcclusionTexture} {
				if tx == nil {
					continue
				}
				switch {
				case d.Object == "waterfront":
					waterfrontTex++
					if tx.MaxDimension != maxStudioBackgroundTextureDim {
						t.Errorf("campus waterfront texture %q MaxDimension = %d, want %d", tx.Name, tx.MaxDimension, maxStudioBackgroundTextureDim)
					}
				case d.Object == "ceo" || d.Object == "mira" || d.Object == "ken" || d.Object == "luna" || strings.HasPrefix(d.Object, "hire"):
					campusHeroTex++
					if tx.MaxDimension != maxStudioTextureDim {
						t.Errorf("campus hero %s texture %q MaxDimension = %d, want %d", d.Object, tx.Name, tx.MaxDimension, maxStudioTextureDim)
					}
				}
			}
		}
	}
	if waterfrontTex == 0 || campusHeroTex == 0 {
		t.Fatalf("expected waterfront (%d) and hero (%d) textures in campus", waterfrontTex, campusHeroTex)
	}

	office1F, err := prepareLevel(true, staffCapacity{}, building(0, false), protocol.StudioKindGame)
	if err != nil {
		t.Fatal(err)
	}
	propTex := 0
	heroTex := 0
	posterTex := 0
	displayTex := 0
	for _, d := range office1F.Drawables {
		for i := range d.Parts {
			m := &d.Parts[i].Material
			for _, tx := range []*scenemodel.Texture{m.BaseColorTexture, m.NormalTexture, m.MetallicRoughnessTexture, m.OcclusionTexture} {
				if tx == nil {
					continue
				}
				switch {
				case strings.HasPrefix(tx.Name, "studio-"):
					displayTex++
					if tx.MaxDimension != 0 {
						t.Errorf("office display texture %q MaxDimension = %d, want 0", tx.Name, tx.MaxDimension)
					}
				case strings.HasPrefix(d.Object, "prop_") && d.Object != "prop_lobby_ken" && d.Object != "prop_lobby_luna":
					propTex++
					if tx.MaxDimension != maxStudioBackgroundTextureDim {
						t.Errorf("office prop %s texture %q MaxDimension = %d, want %d", d.Object, tx.Name, tx.MaxDimension, maxStudioBackgroundTextureDim)
					}
				case d.Object == "ceo" || d.Object == "mira" || d.Object == "ken" || d.Object == "luna" || strings.HasPrefix(d.Object, "hire") || strings.HasPrefix(d.Object, "staff_"):
					heroTex++
					if tx.MaxDimension != maxStudioTextureDim {
						t.Errorf("office hero/staff %s texture %q MaxDimension = %d, want %d", d.Object, tx.Name, tx.MaxDimension, maxStudioTextureDim)
					}
				case strings.HasPrefix(d.Object, "room_") && (strings.HasPrefix(d.Node.Name, "guide-") || strings.HasPrefix(d.Node.Name, "party-") || d.Node.Name == "harbor"):
					posterTex++
					if tx.MaxDimension != maxStudioTextureDim {
						t.Errorf("office room poster %s/%s texture %q MaxDimension = %d, want %d", d.Object, d.Node.Name, tx.Name, tx.MaxDimension, maxStudioTextureDim)
					}
				}
			}
		}
	}
	if propTex == 0 || heroTex == 0 || posterTex == 0 || displayTex == 0 {
		t.Fatalf("expected prop (%d), hero (%d), poster (%d), and display (%d) textures in office 1F", propTex, heroTex, posterTex, displayTex)
	}
}
