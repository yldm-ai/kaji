//go:build !js

package acceptance

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// sliding reports whether the view of sel is on its way to where it is laid out.
func sliding(app *nsgotest.App, sel string) bool {
	v := app.Find(sel)
	return v.ShownFrame != v.Frame
}

func slideOptions() []nsgotest.Option {
	if fixture.Headless() {
		return []nsgotest.Option{nsgotest.ManualFrames()}
	}
	return nil
}

// SlidesStayInTheirPlace folds and unfolds a section of the sidebar and opens and closes the find bar, while the composer takes another height in the same moment, and then opens and closes the files. What the section or the files push slides, and the composer beside the section or under the find bar lands at once. In a window it takes a picture on the way.
func SlidesStayInTheirPlace(t *testing.T) {
	app, _, get := startShellNavApp(t, 1280, 820, slideOptions()...)
	st := get()
	app.WaitFor("id:welcome-start-demo", 5*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface >> text:Analysis for", fixture.DemoStart)
	fixture.NewSessionDraft(app)
	app.WaitForGone("id:workspace-surface >> text:Analysis for", 5*time.Second)
	section := fixture.ReadState(app, func() string { return st.Shell.SidebarSections()[0].Key })
	const composer, pane = "id:session-composer", "id:primary-pane-host"
	group := "id:sidebar-group-" + section
	app.WaitFor(group, 3*time.Second)
	app.Advance(time.Second)
	step := func(name, moves string, change func()) {
		t.Helper()
		was, before := app.Find(moves).Frame, app.Find(composer).Frame
		app.Post(func() { st.Scope.Batch(change) })
		app.Advance(60 * time.Millisecond)
		if !fixture.Headless() {
			app.Screenshot("slides-" + name)
			app.Advance(time.Second)
			return
		}
		if app.Find(moves).Frame == was || !sliding(app, moves) {
			t.Errorf("%s: %s does not slide from %v to %v", name, moves, was, app.Find(moves).Frame)
		}
		if v := app.Find(composer); moves == group && (v.Frame == before || sliding(app, composer)) {
			t.Errorf("%s: the composer shows at %v on its way from %v to %v", name, v.ShownFrame, before, v.Frame)
		}
		app.Advance(time.Second)
		if sliding(app, moves) {
			t.Errorf("%s: %s does not arrive", name, moves)
		}
	}
	draft := func(lines int) { st.UpdateComposerDraft(strings.Repeat("line\n", lines)) }
	step("section-folds", group, func() { st.Shell.ToggleSection(section); draft(4) })
	step("section-unfolds", group, func() { st.Shell.ToggleSection(section); draft(0) })
	if fixture.Headless() {
		for _, on := range []bool{true, false} {
			before := app.Find(composer).Frame
			app.Post(func() {
				st.Scope.Batch(func() {
					st.PaneFindOpen.Set(on)
					draft(map[bool]int{true: 4, false: 0}[on])
				})
			})
			app.Advance(60 * time.Millisecond)
			if v := app.Find(composer); v.Frame == before || sliding(app, composer) {
				t.Errorf("find open %v: the composer shows at %v on its way from %v to %v", on, v.ShownFrame, before, v.Frame)
			}
			app.Advance(time.Second)
		}
	}
	open := fixture.ReadState(app, st.ExplorerOpen.GetUntracked)
	names := map[bool]string{true: "files-open", false: "files-close"}
	for _, on := range []bool{!open, open} {
		step(names[on], pane, func() { st.ExplorerOpen.Set(on) })
	}
}
