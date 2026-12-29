package studio

import (
	"strings"
	"testing"
)

// TestStagesLoadTheirOwnModels keeps the furniture and staff of the office off the campus, and the campus out of the office: a hidden model costs as much memory as a visible one.
func TestStagesLoadTheirOwnModels(t *testing.T) {
	crews := fullCrews()
	capacity := staffCapacity{}.grow(Floor{Office: true, Room: "product", Crews: &crews})
	for _, office := range []bool{false, true} {
		scene, err := prepareStage(office, capacity, false)
		if err != nil {
			t.Fatal(err)
		}
		staff := 0
		for _, d := range scene.Drawables {
			_, room := officeRoom(d.Object)
			member := strings.HasPrefix(d.Object, "staff_")
			if member {
				staff++
			}
			if !office && (room || member || strings.HasPrefix(d.Object, "office_")) {
				t.Fatalf("the campus loads %s", d.Object)
			}
			if office && (d.Object == "horizon" || d.Object == "garden" || d.Object == "hall" || campusIndex(d.Object) >= 0) {
				t.Fatalf("the office loads %s", d.Object)
			}
		}
		if office && staff == 0 {
			t.Error("the office has no staff")
		}
		for _, id := range []string{"horizon", "bay", "garden", "hall", "sunlight", "office_sun", "office_floor", "office_ceiling", "room_lobby"} {
			if scene.Objects[id] == nil {
				t.Errorf("office %v: %s is gone, which the scene goes through", office, id)
			}
		}
	}
}
