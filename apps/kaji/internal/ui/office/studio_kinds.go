package office

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"

	// A company type relabels the fixed rooms: every room on 2F to 5F, and the three showcase rooms on 1F. Room IDs, the cycle and the scene stay the same, and an unknown type reads as a game studio. The tables follow levelLabels and departmentPitches: index 0 of a level row is the floor title and the rest follow the rooms order.
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/officefloor"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
)

// studioFloorLabel names a floor of a company type, such as "2F · Product planning".
func studioFloorLabel(cx *core.Scope, kind string, index int) string {
	return fmt.Sprintf("%dF · %s", index+1, companydata.StudioLevelLabels(kind)[index][0](cx))
}

func aimHints(cx *core.Scope) officefloor.AimHints {
	return officefloor.AimHints{
		Back: locales.StudioAimBack(cx), StandUp: locales.StudioAimStandUp(cx), LiveBoard: locales.StudioAimLiveBoard(cx),
		Sculpture: locales.StudioAimSculpture(cx), Artwork: locales.StudioAimArtwork(cx), Board: locales.StudioAimBoard(cx),
		Seat: locales.StudioAimSeat(cx), Department: locales.StudioAimDepartment(cx), Company: locales.StudioAimCompany(cx), Closer: locales.StudioAimCloser(cx),
	}
}

func seatLabels(cx *core.Scope) officefloor.SeatLabels {
	label := func(st companydata.ControlStatus) string { return controlStatusLabel(cx, st) }
	return officefloor.SeatLabels{
		Idle: label(companydata.CtrlIdle), Working: label(companydata.CtrlWorking), Thinking: label(companydata.CtrlThinking),
		Attention: label(companydata.CtrlAttention), Error: label(companydata.CtrlError), Celebrating: label(companydata.CtrlCelebrating),
	}
}
