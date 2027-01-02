//go:build !js

package shell

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Where the app draws its headers itself, before iOS 26 and in a web page, the header of a project in Team lay under the status bar, and its way back could not be pressed.
func TestAProjectInTeamStandsClearOfTheStatusBar(t *testing.T) {
	const top, bottom = 47, 34
	app, s := startRoot(t, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 18}, SafeArea: core.Edges{Top: top, Bottom: bottom}}))
	app.WaitFor("id:tabbar", 3*time.Second)
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "kaji", Name: "Kaji"}})
		navigation.Of(s.Shell).OpenPhoneDetail(navigation.PhoneTeamDetail, "project:kaji")
	})
	app.WaitFor("id:team-project-detail-kaji", 3*time.Second)
	app.Settle()
	if y := app.Find("id:btn-mobile-back").WindowFrame().Origin.Y; y < top {
		t.Errorf("the way back starts at %v, under the status bar of %v", y, core.Points(top))
	}
}

// A computer that does not answer is no computer without projects.
func TestTeamOffersNoImportWhileTheComputerIsAway(t *testing.T) {
	app, s := startRoot(t, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))
	app.WaitFor("id:team-list", 3*time.Second)
	app.Press("id:team-show-projects")
	app.WaitFor("id:team-project-cards", 3*time.Second)
	if app.Exists("id:team-projects-add") {
		t.Error("Team says that there are no projects before the computer answered")
	}
	app.Post(func() { s.ConnStatus.Set("connected") })
	app.WaitFor("id:team-projects-add", 3*time.Second)
}
