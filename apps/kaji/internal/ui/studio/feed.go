package studio

import (
	"fmt"
	"image"
	"strings"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/officefloor"
	"github.com/yldm-ai/kaji/packages/protocol"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func (f Floor) productionTotals() (ScreenReport, string) {
	var totals ScreenReport
	if f.Crews != nil {
		for _, c := range f.Crews {
			totals.Tasks += c.Workload.Tasks
			totals.Integrated += c.Workload.Integrated
			totals.Running += c.Workload.Running
			totals.Blocked += c.Workload.Blocked
		}
	}
	return totals, f.Progress()
}

// ActiveFloors is the number of floors the company uses, 1 to protocol.StudioFloors.
func (f Floor) ActiveFloors() int {
	if f.Floors < 1 || f.Floors > protocol.StudioFloors {
		return protocol.StudioFloors
	}
	return f.Floors
}

// ActiveHires is the number of specialist desks per desk room, 1 to protocol.MaxStudioHires.
func (f Floor) ActiveHires() int { return officefloor.ActiveHires(f.Hires) }

// StageLevel is the floor that hosts a cycle stage in this company: protocol.StudioProfile.StageLevel for the floors in use.
func (f Floor) StageLevel(stage int) int {
	return protocol.StudioProfile{Floors: f.ActiveFloors()}.StageLevel(stage)
}

type roomFeed struct {
	templates []*scenemodel.Drawable
	live      *scenemodel.Built
	handle    scenemodel.Handle
	last      ScreenReport
	phase     string
}

// Split only the surfaces with job data. The original nodes retain transforms, visibility and picking; swapping a report never rebuilds the office.
func (s *officeScene) separateDisplays(scene *scenemodel.Built) []*scenemodel.Drawable {
	base := make([]*scenemodel.Drawable, 0, len(scene.Drawables))
	s.feeds = map[string]*roomFeed{}
	for _, d := range scene.Drawables {
		room, ok := officeRoom(d.Object)
		if !ok {
			base = append(base, d)
			continue
		}
		start := 0
		for i := range d.Parts {
			tex := d.Parts[i].Material.BaseColorTexture
			if tex == nil {
				continue
			}
			switch tex.Name {
			case "studio-engineering", "studio-security", "studio-ops", "studio-data", "studio-build", "studio-support", "studio-product", "studio-launch", "studio-meeting", "studio-milestones", "studio-review":
			case "studio-wall0":
				// The lounge arcade shares studio-wall0 with room status walls; keep it in base so lounge has no live feed and studio-wall0 stays GPU-resident after DropUploadedData.
				if room == "lounge" {
					continue
				}
			case "studio-design":
				// In game studios, launch screens share studio-design; separate only those so design monitors stay in base and keep studio-design GPU-resident.
				if room != "launch" && d.Parts[i].Material.Name != "studio-launch" {
					continue
				}
			default:
				continue
			}
			if i > start {
				prefix := *d
				prefix.Parts = d.Parts[start:i]
				base = append(base, &prefix)
			}
			panel := *d
			panel.Parts = d.Parts[i : i+1]
			key := room
			if tex.Name == "studio-milestones" {
				key = "@production"
				if tex.Image != nil {
					if _, dropped := tex.Image.(*render3d.DroppedImage); !dropped {
						tex.Image = render3d.NewDroppedImage(tex.Image)
					}
				}
			}
			if tex.Name == "studio-review" {
				key = "@" + room
				if tex.Image != nil {
					if _, dropped := tex.Image.(*render3d.DroppedImage); !dropped {
						tex.Image = render3d.NewDroppedImage(tex.Image)
					}
				}
			}
			if s.feeds[key] == nil {
				s.feeds[key] = &roomFeed{}
			}
			s.feeds[key].templates = append(s.feeds[key].templates, &panel)
			start = i + 1
		}
		if start == 0 {
			base = append(base, d)
		} else if start < len(d.Parts) {
			suffix := *d
			suffix.Parts = d.Parts[start:]
			base = append(base, &suffix)
		}
	}
	return base
}

func (feed *roomFeed) render(report ScreenReport, phase string) (*scenemodel.Built, []*scenemodel.Texture) {
	scene := &scenemodel.Built{}
	var summary, terminal *scenemodel.Texture
	var generated []*scenemodel.Texture
	meshIDs := make(map[*math3d.Vec3]uint32, len(feed.templates))
	for i, d := range feed.templates {
		copyPanel := *d
		p := d.Parts[0]
		if p.Material.BaseColorTexture.Name == "studio-review" {
			tex := progressTexture(report, phase, "")
			generated = append(generated, tex)
			p.Material.BaseColorTexture = tex
		} else if p.Material.BaseColorTexture.Name == "studio-milestones" {
			tex := progressTexture(report, "YLDM   /   PRODUCTION", phase)
			generated = append(generated, tex)
			p.Material.BaseColorTexture = tex
		} else if report != (ScreenReport{}) {
			tex := &summary
			switch p.Material.BaseColorTexture.Name {
			case "studio-engineering", "studio-security", "studio-ops", "studio-data":
				if report.Output != [4]string{} && (p.Material.BaseColorTexture.Name != "studio-data" || d.Object == "room_data") {
					tex = &terminal
				}
			}
			if *tex == nil {
				*tex = reportTexture(report, phase, tex == &terminal)
				generated = append(generated, *tex)
			}
			p.Material.BaseColorTexture = *tex
		}
		var meshID uint32
		if len(p.Mesh.Positions) > 0 {
			ptr := &p.Mesh.Positions[0]
			if id, ok := meshIDs[ptr]; ok {
				meshID = id
			} else {
				meshID = uint32(scene.Meshes)
				scene.Meshes++
				meshIDs[ptr] = meshID
			}
		} else {
			meshID = uint32(scene.Meshes)
			scene.Meshes++
		}
		copyPanel.Parts = []scenemodel.Part{{Mesh: p.Mesh, VertexColors: p.VertexColors, Material: p.Material, MeshID: meshID, MaterialID: uint32(i)}}
		scene.Drawables = append(scene.Drawables, &copyPanel)
	}
	scene.Materials = len(scene.Drawables)
	return scene, generated
}

func (f Floor) reportFor(room string) (ScreenReport, string) {
	source := room
	if room == "lobby" {
		source = "ops"
	}
	c, _ := f.crewFor(source)
	report := c.Report
	if room != f.Room || !f.FirstPerson || room == "lobby" {
		report.Output = [4]string{}
		report.Source = ""
	}
	phase := displayPhases[displayRow("", c, 0)]
	if report == (ScreenReport{}) {
		phase = ""
	}
	return report, phase
}

type reportSyncKey struct {
	crews       *[12]Crew
	room        string
	firstPerson bool
	kind        string
	level       int
	hires       int
	floors      int
	company     bool
	accepted    [4]bool
	stages      [len(protocol.StudioCycle)]bool
}

func (f Floor) reportSyncKey() reportSyncKey {
	return reportSyncKey{
		crews:       f.Crews,
		room:        f.Room,
		firstPerson: f.FirstPerson,
		kind:        f.Kind,
		level:       f.Level,
		hires:       f.Hires,
		floors:      f.Floors,
		company:     f.Company,
		accepted:    f.Accepted,
		stages:      f.Stages,
	}
}

func (w *world) syncReports(f Floor) error {
	s := w.officeNodes()
	key := f.reportSyncKey()
	unchanged := s.reportKeyValid && s.lastReportKey == key
	for room, feed := range s.feeds {
		isSpecial := strings.HasPrefix(room, "@")
		if !unchanged || feed.live == nil {
			report, phase := f.reportFor(room)
			if room == "@production" {
				report, phase = f.productionTotals()
			} else if isSpecial {
				id := room[1:]
				c, _ := f.crewFor(id)
				area := strings.ToUpper(id)
				if name := protocol.StudioDiscipline(f.Kind, id, f.Level); name != "" {
					area = strings.ToUpper(name)
				}
				phase = area + "  /  " + displayPhases[displayRow("", c, 0)]
				report = ScreenReport{Tasks: c.Workload.Tasks, Integrated: c.Workload.Integrated, Running: c.Workload.Running, Blocked: c.Workload.Blocked}
			}
			if feed.live == nil || feed.last != report || feed.phase != phase {
				next, generated := feed.render(report, phase)
				h, err := w.renderer.Add(next)
				if err != nil {
					return fmt.Errorf("screen %s: %w", room, err)
				}
				for _, tx := range generated {
					if tx != nil && tx.Image != nil {
						tx.Image = render3d.NewDroppedImage(tx.Image)
					}
				}
				w.renderer.Remove(feed.handle)
				feed.live, feed.handle, feed.last, feed.phase = next, h, report, phase
			}
		}
		// The room's light changes the colors of the templates, and the copies have to follow.
		for i, d := range feed.live.Drawables {
			m, lit := &d.Parts[0].Material, &feed.templates[i].Parts[0].Material
			m.BaseColor, m.Emissive = lit.BaseColor, lit.Emissive
		}
		if !isSpecial && feed.last == (ScreenReport{}) {
			for i, d := range feed.live.Drawables {
				d.Parts[0].Material.UVTransform = feed.templates[i].Parts[0].Material.UVTransform
			}
		} else {
			for _, d := range feed.live.Drawables {
				m := &d.Parts[0].Material
				m.UVTransform.Scale = [2]float32{1, 1}
				m.UVTransform.Offset = [2]float32{}
			}
		}
	}
	s.lastReportKey = key
	s.reportKeyValid = true
	return nil
}

func progressTexture(r ScreenReport, heading, approved string) *scenemodel.Texture {
	const width, height = 768, 432
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	const (
		navy  = 0x0e1a2d
		muted = 0x9bb9d2
		white = 0xeef6ff
		green = 0x5ce2bd
		gold  = 0xffbe64
		track = 0x354d67
	)
	fillRGBARect(img, 0, 0, width, height, navy)
	// The letters are 7 pixels wide and grow by whole numbers only.
	scale := 3
	if 36+7*len(heading)*scale > width-36 {
		scale = 2
	}
	drawBasicLabel(img, 36, 25, scale, green, heading)
	if approved != "" {
		drawBasicLabel(img, 36, 96, 2, muted, "MILESTONES")
		drawBasicLabel(img, 36, 130, 7, white, approved)
		drawBasicLabel(img, 386, 96, 2, muted, "INTEGRATED TASKS")
		drawBasicLabel(img, 386, 142, 4, white, fmt.Sprintf("%d / %d", r.Integrated, r.Tasks))
	} else {
		drawBasicLabel(img, 36, 96, 2, muted, "INTEGRATED TASKS")
		if r.Tasks == 0 {
			drawBasicLabel(img, 36, 148, 4, white, "NO TASKS ASSIGNED")
		} else {
			drawBasicLabel(img, 36, 132, 6, white, fmt.Sprintf("%d / %d", r.Integrated, r.Tasks))
		}
	}
	fillRGBARect(img, 36, 249, 696, 12, track)
	if r.Tasks > 0 {
		fillRGBARect(img, 36, 249, 696*r.Integrated/r.Tasks, 12, green)
	}
	drawBasicLabel(img, 36, 306, 2, muted, "RUNNING")
	drawBasicLabel(img, 36, 337, 4, green, fmt.Sprint(r.Running))
	drawBasicLabel(img, 386, 306, 2, muted, "BLOCKED")
	blockedColor := gold
	if r.Blocked == 0 {
		blockedColor = white
	}
	drawBasicLabel(img, 386, 337, 4, blockedColor, fmt.Sprint(r.Blocked))
	return &scenemodel.Texture{Name: "studio-production", Image: img, Mipmaps: true}
}

func reportTexture(r ScreenReport, phase string, terminal bool) *scenemodel.Texture {
	const width, height = 384, 216
	sheet := image.NewRGBA(image.Rect(0, 0, width, height))
	const (
		bg     = 0x0e1729
		header = 0x1f344d
		track  = 0x3a4b60
		white  = 0xe6edff
		aqua   = 0x6ae7d2
		orange = 0xffab6e
	)
	text := func(y int, col int, line string) {
		drawBasicLabel(sheet, 15, y-11, 1, col, line[:min(len(line), 50)])
	}
	fillRGBARect(sheet, 0, 0, width, height, bg)
	fillRGBARect(sheet, 0, 0, width, 36, header)
	text(23, aqua, fmt.Sprintf("YLDM    /    JOB %d     %s", r.Number, phase))
	if terminal {
		text(59, orange, r.Source)
		for i, line := range r.Output {
			text(85+i*26, white, line)
		}
	} else {
		text(60, white, fmt.Sprintf("TASKS     %d / %d INTEGRATED", r.Integrated, r.Tasks))
		fillRGBARect(sheet, 16, 73, 350, 6, track)
		if r.Tasks > 0 {
			fillRGBARect(sheet, 16, 73, 350*r.Integrated/r.Tasks, 6, aqua)
		}
		text(103, aqua, fmt.Sprintf("RUNNING   %d          BLOCKED   %d", r.Running, r.Blocked))
		if r.Revision != "" {
			text(134, white, fmt.Sprintf("%s   %d FILES    +%d  -%d", r.Revision, r.Files, r.Added, r.Removed))
		}
		if r.Check != "" {
			text(171, orange, "CHECK   /   "+r.Check)
		} else {
			text(171, white, "CHECK   /   NO RESULT")
		}
	}

	return &scenemodel.Texture{Name: "studio-job", Image: sheet, Mipmaps: true}
}
