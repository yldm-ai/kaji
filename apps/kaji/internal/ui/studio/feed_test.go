package studio

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestScreensFollowRoomLight checks that the screens drawn over a room's monitors go dark and light with the room when no report on them changes.
func TestScreensFollowRoomLight(t *testing.T) {
	w := officeWorld("lobby")
	w.built = buildStudio(t)
	if err := fitStorey(w.built, &layout, ""); err != nil {
		t.Fatal(err)
	}
	s := w.officeNodes()
	s.separateDisplays(w.built)
	dev := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(dev.Close)
	var err error
	if w.renderer, err = scenemodel.NewRenderer(nil, dev.Device(), &scenemodel.Built{}, scenemodel.RendererOptions{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.renderer.Close() })

	crews := func(name string) Floor {
		var c [12]Crew
		for i, r := range layout.Rooms {
			c[i].Room = r.ID
		}
		for i := range c {
			if c[i].Room == "engineering" {
				c[i].Names[1] = name
			}
		}
		return Floor{Office: true, Room: "lobby", Crews: &c}
	}
	brightness := func(f Floor) float32 {
		w.sceneMode(f)
		if err := w.syncReports(f); err != nil {
			t.Fatal(err)
		}
		feed := s.feeds["engineering"]
		if feed == nil || len(feed.live.Drawables) == 0 {
			t.Fatal("engineering has no screens")
		}
		return feed.live.Drawables[0].Parts[0].Material.BaseColor.X
	}
	empty := brightness(crews(""))
	if occupied := brightness(crews("Ada")); occupied <= empty {
		t.Errorf("the screens stay at %.2f after somebody sat down, %.2f in the empty room", occupied, empty)
	}
	if again := brightness(crews("")); again != empty {
		t.Errorf("the screens stay at %.2f after everybody left, want %.2f", again, empty)
	}
}

// TestLaunchScreensShowTheirRoomsReport checks that a game studio's launch screens outside the launch room follow the room's job, although they share their picture with the design monitors, which keep it.
func TestLaunchScreensShowTheirRoomsReport(t *testing.T) {
	screens := func(level int) map[string]bool {
		scene, err := prepareLevel(true, staffCapacity{}, building(level, true), protocol.StudioKindGame)
		if err != nil {
			t.Fatal(err)
		}
		w := officeWorld("lobby")
		w.built, w.level, w.upper = scene, level, true
		s := w.officeNodes()
		s.separateDisplays(scene)
		live := map[string]bool{}
		for room, feed := range s.feeds {
			for _, d := range feed.templates {
				if d.Parts[0].Material.BaseColorTexture.Name == "studio-design" {
					live[room] = true
				}
			}
		}
		return live
	}
	publishing := screens(4)
	for _, room := range []string{"lobby", "meeting", "security"} {
		if !publishing[room] {
			t.Errorf("the launch screen in %s of the publishing floor never shows the room's report", room)
		}
	}
	if publishing["design"] {
		t.Error("the design monitors of the publishing floor lost their picture to a report")
	}
	if creative := screens(3); creative["security"] || creative["support"] || creative["design"] {
		t.Errorf("the design screens of the creative floor show reports: %v", creative)
	}
}
