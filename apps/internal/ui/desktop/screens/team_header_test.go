//go:build (darwin && !ios) || windows || (linux && !android)

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
)

// The smallest window of Kaji Studio leaves the Team page 300 points beside the sidebar, and its last button reached out of it.
func TestTheTeamPagesButtonsStayInThePage(t *testing.T) {
	const page = 300
	r := fakehost.Start(t, nil, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.View{Style: core.Style{Width: core.Pt(page), Height: core.Pt(600)}, Children: []core.Node{BotsScreen(cx, s)}}
	}, nsgotest.Size(600, 700), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "ja"}))
	r.Settle()
	for _, id := range []string{"team-header-projects-btn", "team-header-import-btn", "team-header-new-task-btn"} {
		if f := r.Find("id:" + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > page {
			t.Errorf("%s reaches from %v to %v", id, f.Origin.X, f.Origin.X+f.Size.Width)
		}
	}
}
