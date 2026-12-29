package studio

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMinimapRestsWithThePlayer checks that the map is not drawn again on every frame while nobody moves. Each drawing reads the floor once more.
func TestMinimapRestsWithThePlayer(t *testing.T) {
	reads := func(title string) int {
		n := 0
		a := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			var crews [12]Crew
			for i, r := range layout.Rooms {
				crews[i].Room, crews[i].Title = r.ID, r.ID
			}
			f := Floor{Office: true, Explore: true, Floors: 1, Room: "lobby", Crews: &crews, MapTitle: title}
			return core.View{Style: core.Style{Width: core.Pt(1200), Height: core.Pt(800)}, Children: []core.Node{
				View(cx, func() Floor { n++; return f }, func(int) {}, func(string) {}),
			}}
		}, nsgotest.Size(1200, 800))
		a.Settle()
		if got := a.Exists("id:studio-map"); got != (title != "") {
			t.Fatalf("map shown: %v", got)
		}
		a.Advance(3 * time.Second)
		n = 0
		a.Advance(2 * time.Second)
		return n
	}
	without, with := reads(""), reads("Map")
	if without == 0 {
		t.Fatal("the scene does not run")
	}
	if with > without+without/20 {
		t.Errorf("the floor is read %d times in two seconds with the map and %d times without it", with, without)
	}
}
