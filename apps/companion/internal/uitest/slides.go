//go:build !js

package mobile

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	mobileui "github.com/yldm-ai/kaji/apps/companion/internal/mobile"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
)

// ComposerSlidesOpen opens the phone's composer and puts it back to rest: the card slides both ways and arrives. In a window it takes a picture on the way.
func ComposerSlidesOpen(t *testing.T) {
	var opts []nsgotest.Option
	if fixture.Headless() {
		opts = append(opts, nsgotest.ManualFrames())
	}
	d := fixture.StartTestDaemon(t)
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return mobileui.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
	}, append(opts, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone))...)
	fixture.StartPhoneDemo(app)
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Advance(time.Second)
	const field = "id:session-composer-input"
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"composer-opens", func() { app.Focus(field) }},
		{"composer-rests", func() { app.Post(scope.DismissKeyboard) }},
	} {
		was := app.Find(field).WindowFrame()
		step.do()
		app.Advance(60 * time.Millisecond)
		if !fixture.Headless() {
			app.Screenshot("slides-" + step.name)
			app.Advance(time.Second)
			continue
		}
		card := app.Find(field)
		for card.ShownFrame == card.Frame && card.Parent != nil {
			card = card.Parent
		}
		if app.Find(field).WindowFrame() == was || card.Parent == nil {
			t.Errorf("%s: nothing slides on the way from %v to %v", step.name, was, app.Find(field).WindowFrame())
		}
		app.Advance(time.Second)
		for v := app.Find(field); v != nil; v = v.Parent {
			if v.ShownFrame != v.Frame {
				t.Errorf("%s: a view shows at %v, laid out at %v", step.name, v.ShownFrame, v.Frame)
			}
		}
	}
}
