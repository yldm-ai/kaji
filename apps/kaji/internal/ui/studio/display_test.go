package studio

import (
	"image"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/officefloor"
	"github.com/yldm-ai/kaji/packages/protocol"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// Every company type's programs keep the slot's movie sheet or panned image, so they animate on the same UV path.
func TestMovingDisplays(t *testing.T) {
	for _, company := range protocol.StudioKinds {
		for _, kind := range []string{"audio", "play", "engineering", "design", "lobby", "wall3", "meeting", "marketing", "lineup"} {
			tex := workstationDisplay(company, kind, nil)
			mat := scenemodel.Material{BaseColorTexture: tex}
			for i := range movieFrames {
				prev := mat.UVTransform
				setDisplayFrame(&mat, 0, (float32(i)+.1)/movieRate)
				uv := mat.UVTransform
				if uv == prev {
					t.Fatalf("%s %s stalled at %d", company, kind, i)
				}
				for axis := range 2 {
					if uv.Offset[axis] < 0 || uv.Offset[axis]+uv.Scale[axis] > 1.00001 {
						t.Fatalf("%s %s sampled outside display at %d", company, kind, i)
					}
				}
			}
		}
	}
}

// A film takes two seconds, however many pictures its sheet holds.
func TestFilmsKeepTheirPace(t *testing.T) {
	for _, kind := range []string{"lobby", "play", "wall4", "audio", "marketing"} {
		offset := func(elapsed float32) [2]float32 {
			var mat scenemodel.Material
			setDisplayFrameKind(&mat, kind, 0, elapsed)
			return mat.UVTransform.Offset
		}
		if offset(.002) == offset(1.002) {
			t.Errorf("%s starts again after one second", kind)
		}
		if offset(.002) != offset(2.002) {
			t.Errorf("%s does not start again after two seconds", kind)
		}
	}
}

// The heading of a team's report screen names the team and its state, and both have to fit.
func TestReportHeadingsFit(t *testing.T) {
	for _, kind := range protocol.StudioKinds {
		for level := range 5 {
			for _, room := range officeRooms {
				for _, phase := range displayPhases {
					heading := strings.ToUpper(protocol.StudioDiscipline(kind, room, level)) + "  /  " + phase
					img := progressTexture(ScreenReport{}, heading, "").Image.(*image.RGBA)
					b := img.Bounds()
					margin := img.RGBAAt(b.Max.X-1, 0)
					for y := range b.Dy() / 6 {
						for x := b.Max.X - 12; x < b.Max.X; x++ {
							if img.RGBAAt(x, y) != margin {
								t.Fatalf("%q runs off the screen", heading)
							}
						}
					}
				}
			}
		}
	}
}

func TestStatusPanelsFollowData(t *testing.T) {
	for _, company := range protocol.StudioKinds {
		for _, kind := range []string{"data", "build", "milestones", "wall0", "wall1", "wall2"} {
			testStatusPanel(t, company, kind)
		}
	}
}

func testStatusPanel(t *testing.T, company, kind string) {
	t.Helper()
	mat := scenemodel.Material{BaseColorTexture: workstationDisplay(company, kind, nil)}
	setDisplayFrame(&mat, 0, 0)
	idle := mat.UVTransform
	setDisplayFrame(&mat, 0, 3.5)
	if mat.UVTransform != idle {
		t.Fatalf("%s %s flipped without a status change", company, kind)
	}
	setDisplayFrame(&mat, 2, 3.5)
	if mat.UVTransform.Offset[1] != float32(2)/float32(atlasRows(kind)) {
		t.Fatalf("%s %s missed status update", company, kind)
	}
}

func TestScreenScope(t *testing.T) {
	report := ScreenReport{Number: 84, Source: "TERMINAL", Output: officefloor.TerminalExcerpt("one\ntwo")}
	f := Floor{Room: "ops", FirstPerson: true, Crews: &[12]Crew{{Room: "ops", Report: report}}}
	if r, _ := f.reportFor("ops"); r != report {
		t.Fatal("missing local output")
	}
	if r, _ := f.reportFor("lobby"); r.Number != 84 || r.Output != [4]string{} {
		t.Fatal("lobby must show aggregate data only")
	}
	f.Room = "data"
	if r, _ := f.reportFor("ops"); r.Output != [4]string{} {
		t.Fatal("left room with private output still visible")
	}
	f.Room = "ops"
	f.FirstPerson = false
	if r, _ := f.reportFor("ops"); r.Output != [4]string{} {
		t.Fatal("third person exposed output")
	}
	f.Crews = nil
	if r, phase := f.reportFor("ops"); r != (ScreenReport{}) || phase != "" {
		t.Fatal("old workspace data retained")
	}
}

func TestIndependentMonitorPrograms(t *testing.T) {
	scene := buildStudio(t)
	if err := fitStorey(scene, &research, ""); err != nil {
		t.Fatal(err)
	}
	bindings := map[uint32]string{}
	found := false
	for _, d := range scene.Drawables {
		for _, p := range d.Parts {
			tex := p.Material.BaseColorTexture
			if tex == nil {
				continue
			}
			if tex.Name == "studio-marketing" {
				found = true
			}
			if tex.Name != "studio-marketing" && tex.Name != "studio-product" && tex.Name != "studio-design" {
				continue
			}
			if other, ok := bindings[p.MaterialID]; ok && other != tex.Name {
				t.Fatalf("shared monitor material %d between %s and %s", p.MaterialID, other, tex.Name)
			}
			bindings[p.MaterialID] = tex.Name
		}
	}
	if !found {
		t.Fatal("turntable missing from animation desks")
	}
}

func TestProductionWallScope(t *testing.T) {
	a := Crew{Room: "engineering", Job: "same", Report: ScreenReport{Number: 15, Tasks: 3, Integrated: 1, Running: 1, Blocked: 1, Source: "terminal", Output: officefloor.TerminalExcerpt("private"), Check: "FAILED", Revision: "1234"}}
	b := a
	b.Room = "meeting"
	a.Workload = Workload{Tasks: 3, Integrated: 1, Running: 1, Blocked: 1}
	c := Crew{Room: "design", Job: "other", Workload: Workload{Tasks: 2, Integrated: 2}, Report: ScreenReport{Tasks: 2, Integrated: 2}}
	f := Floor{Upper: true, Crews: &[12]Crew{a, b, c}, Accepted: [4]bool{true, false, true, false}}
	got, approved := f.productionTotals()
	if got != (ScreenReport{Tasks: 5, Integrated: 3, Running: 1, Blocked: 1}) || approved != "2 / 4" {
		t.Fatalf("unexpected production figures %+v %s", got, approved)
	}
	f.Crews = nil
	if cleared, _ := f.productionTotals(); cleared != (ScreenReport{}) {
		t.Fatal("retained previous workspace")
	}
	w := officeWorld("lobby")
	w.upper = true
	w.built = buildStudio(t)
	if err := fitStorey(w.built, &research, ""); err != nil {
		t.Fatal(err)
	}
	s := w.officeNodes()
	s.separateDisplays(w.built)
	if s.feeds["@production"] == nil || s.feeds["lobby"] == nil {
		t.Fatal("the production and build panels must have independent reports")
	}
	for _, room := range research.Rooms {
		if room.ID == "lobby" || room.ID == "lounge" {
			continue
		}
		if s.feeds["@"+room.ID] == nil || protocol.StudioDiscipline(protocol.StudioKindGame, room.ID, 1) == "" {
			t.Fatalf("missing room report for %s", room.ID)
		}
	}
}
