//go:build !js

package navigation

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// MainWindowOpensAtSavedFrame runs the main function of a client, which appMain is without its options: the saved regular frame remains the restore target without cancelling the launch zoom, and the native controls cover nothing.
func MainWindowOpensAtSavedFrame(t *testing.T, studio bool, appMain func(view func(cx *core.Scope) core.Node) func(app *core.Scope)) {
	if studio {
		fixture.InStudio(t)
	}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.StartApp(t, appMain(func(cx *core.Scope) core.Node {
		return fixture.Root(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}), nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}), fixture.EnglishStorage(map[string]string{
		"kaji.windowState": `{"version":0,"value":{"X":140,"Y":90,"Width":1100,"Height":720,"Maximized":false,"Saved":true}}`,
	}))
	app.WaitFor("id:home-surface", 5*time.Second)
	for _, request := range app.Window {
		if request.Action == nsgotest.WindowSetMaximized && !request.On {
			t.Fatal("a saved normal frame cancelled the startup zoom")
		}
	}
	if fixture.Headless() {
		app.SetWindowEnvironment("", func(env *core.Environment) {
			env.Maximized = true
			env.TitleBar = core.Edges{Top: 28, Left: 78}
		})
		if studio {
			if bar, ribbon := app.Find("id:window-drag").WindowFrame(), app.Find("id:campus-ribbon").WindowFrame(); bar.Size.Height != 28 || ribbon.Origin.Y < 28 {
				t.Fatalf("native controls overlap the journal: drag=%+v ribbon=%+v", bar, ribbon)
			}
		} else if first := app.Find("id:sidebar-brand-mark").WindowFrame(); first.Origin.X < 78 {
			t.Fatalf("native controls overlap the title bar, which starts at %+v", first)
		}
		app.SetWindowEnvironment("", func(env *core.Environment) {
			env.FullScreen = true
			env.TitleBar = core.Edges{}
		})
		if studio {
			if top := app.Find("id:campus-ribbon").WindowFrame().Origin.Y; top != 0 {
				t.Fatalf("full screen retained %v points of title bar", top)
			}
		} else if first := app.Find("id:sidebar-brand-mark").WindowFrame(); first.Origin.X >= 78 {
			t.Fatalf("full screen keeps the room of the native controls: the title bar starts at %+v", first)
		}
	}
	want := core.WindowFrame{X: 140, Y: 90, Move: true, Width: 1100, Height: 720}
	for _, s := range app.Opened {
		if s.Main {
			if s.Frame != want {
				t.Fatalf("the main window opened at %+v, want %+v", s.Frame, want)
			}
			return
		}
	}
	t.Fatal("no main window opened")
}
