package studio

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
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
