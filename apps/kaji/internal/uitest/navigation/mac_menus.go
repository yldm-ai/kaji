//go:build !js

package navigation

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// MacMenus covers the menus every Mac app has: Minimize, Zoom and the windows in Window, Hide and Services in the app's own menu, About with the page of Settings; another system shows none of them.
func MacMenus(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("the menu bar of a real window server is not read")
	}
	roles := func(menu nsgotest.MenuItem) []core.MenuRole {
		var out []core.MenuRole
		for _, it := range menu.Items {
			if it.Role != core.MenuRoleNone {
				out = append(out, it.Role)
			}
		}
		return out
	}
	a := startWindowApp(t, core.Environment{OS: core.OSMacOS}, nil)
	a.WaitFor("id:home-surface", 5*time.Second)
	n := len(a.Menu)
	if n < 2 || a.Menu[n-1].Role != core.MenuHelpMenu || a.Menu[n-2].Role != core.MenuWindowMenu || a.Menu[n-2].Label != "Window" {
		t.Fatalf("the menu bar does not end with Window and Help: %+v", a.Menu)
	}
	if got, want := roles(a.Menu[n-2]), []core.MenuRole{core.MenuMinimize, core.MenuZoom, core.MenuBringAllToFront}; !slices.Equal(got, want) {
		t.Fatalf("Window has the roles %v, want %v", got, want)
	}
	if got, want := roles(a.Menu[0]), []core.MenuRole{core.MenuAbout, core.MenuServices, core.MenuHide, core.MenuHideOthers, core.MenuShowAll, core.MenuQuit}; !slices.Equal(got, want) {
		t.Fatalf("the app's menu has the roles %v, want %v", got, want)
	}
	a.ChooseMenu(core.App().Name, "About "+core.App().Name)
	a.WaitFor("id:settings-whats-new", 5*time.Second)

	b := startWindowApp(t, core.Environment{OS: core.OSLinux}, nil)
	b.WaitFor("id:home-surface", 5*time.Second)
	for _, menu := range b.Menu {
		if menu.Role == core.MenuWindowMenu || slices.Contains(roles(menu), core.MenuHide) || slices.Contains(roles(menu), core.MenuAbout) {
			t.Fatalf("Linux shows the menu %+v", menu)
		}
	}
}
