package company

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func sameIcon(a, b func() *core.SVG) bool { return reflect.DeepEqual(a(), b()) }

func TestStationIconsCoverEveryKind(t *testing.T) {
	for _, kind := range protocol.StudioKinds {
		table, ok := stationIcons[kind]
		if !ok {
			t.Fatalf("%s has no station icons", kind)
		}
		rooms := protocol.StudioKindSpecs[kind].Disciplines
		if len(table) != len(rooms) {
			t.Errorf("%s has icons for %d rooms, want %d", kind, len(table), len(rooms))
		}
		for room := range rooms {
			for level := range protocol.StudioFloors {
				icon := StationIcon(kind, room, level)
				if icon == nil || icon() == nil {
					t.Fatalf("%s %s has no icon on %dF", kind, room, level+1)
				}
				if kind != protocol.StudioKindGame && sameIcon(icon, lucide.Gamepad2) {
					t.Errorf("%s %s shows a gamepad on %dF", kind, room, level+1)
				}
			}
		}
		for level := 1; level < protocol.StudioFloors; level++ {
			if !sameIcon(StationIcon(kind, "@ceo", level), table["lobby"][level]) {
				t.Errorf("%s executive desk on %dF must share the lobby icon", kind, level+1)
			}
		}
	}
}

func TestStationIconsKeepTheGameStudio(t *testing.T) {
	for _, kind := range []string{"", "unknown", protocol.StudioKindGame} {
		if !sameIcon(StationIcon(kind, "product", 0), lucide.Gamepad2) || !sameIcon(StationIcon(kind, "lounge", 1), lucide.Gamepad2) || !sameIcon(StationIcon(kind, "@ceo", 3), lucide.Image) {
			t.Errorf("%q must read as a game studio", kind)
		}
		if !sameIcon(KindIcon(kind), lucide.Gamepad2) {
			t.Errorf("%q Studio icon must be the gamepad", kind)
		}
	}
	for _, kind := range []string{protocol.StudioKindSoftware, protocol.StudioKindAgency, protocol.StudioKindContent} {
		if !sameIcon(KindIcon(kind), lucide.Building) {
			t.Errorf("%s Studio icon must be the office building", kind)
		}
	}
	if !sameIcon(StationIcon(protocol.StudioKindSoftware, "@board", 2), lucide.NotebookPen) {
		t.Error("hubs without a station row keep their room icon")
	}
}
