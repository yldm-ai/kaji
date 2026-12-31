//go:build !js

package pictures

import (
	"bytes"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func startViewer(t *testing.T, env core.Environment) (*nsgotest.App, *state.AppState) {
	t.Helper()
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return Viewer(cx, st)
	}, nsgotest.Environment(env))
	return app, st
}

func TestViewerOnTheDesktop(t *testing.T) {
	app, st := startViewer(t, core.Environment{Idiom: core.IdiomDesktop, Locale: "en"})
	st.OpenPictures([]state.Picture{{Name: "one.png", Data: pngOf(t, 4000, 3000)}, {Name: "two.png", Data: pngOf(t, 40, 30)}, {Name: "gone.png"}}, 0)
	app.Settle()
	app.Find("id:picture-viewer >> text:1 / 3")
	fitted := app.Find("id:picture-scale").Text
	if fitted == "100%" {
		t.Errorf("a picture larger than the window shows at %s", fitted)
	}
	app.Press("id:picture-zoom-in")
	if got := app.Find("id:picture-scale").Text; got == fitted {
		t.Errorf("the zoom stays at %s", got)
	}
	app.Press("id:picture-fit")
	if got := app.Find("id:picture-scale").Text; got != fitted {
		t.Errorf("fitted at %s, before %s", got, fitted)
	}
	if !app.Find("id:picture-previous").Props.Disabled {
		t.Error("there is a picture before the first")
	}
	app.Key("right")
	app.Find("id:picture-viewer >> text:two.png")
	if got := app.Find("id:picture-scale").Text; got != "100%" {
		t.Errorf("a small picture shows at %s", got)
	}
	app.Press("id:picture-copy")
	if len(app.ClipboardImage) == 0 {
		t.Error("nothing was copied")
	}
	app.Press("id:picture-next")
	app.WaitFor("id:picture-unreadable", 5*time.Second)
	if !app.Find("id:picture-next").Props.Disabled || !app.Find("id:picture-save").Props.Disabled {
		t.Error("the last picture has a next one, or one that cannot be read can be saved")
	}
	app.Key("escape")
	app.Settle()
	if st.PictureShow.GetUntracked() != nil {
		t.Error("Escape leaves the viewer open")
	}
}

// TestViewerKeepsClearOfTheWindowsButtons opens a picture in a window on an iPad, whose own buttons lie over the start of the bar, and makes the window fill the screen while the picture shows.
func TestViewerKeepsClearOfTheWindowsButtons(t *testing.T) {
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, Locale: "en", TitleBar: core.Edges{Left: 66}}
	app, st := startViewer(t, env)
	st.OpenPictures([]state.Picture{{Name: "one.png", Data: pngOf(t, 40, 30)}}, 0)
	app.Settle()
	in := app.Find("id:picture-close").WindowFrame().Origin.X
	env.TitleBar = core.Edges{}
	app.SetEnvironment(env)
	app.Settle()
	if full := app.Find("id:picture-close").WindowFrame().Origin.X; in != full+66 {
		t.Errorf("the bar starts at %v in a window and at %v in full screen", in, full)
	}
}

// TestViewerDragsAPictureToAnotherApp lifts the picture on screen as the file it is saved as. One not read yet stays.
func TestViewerDragsAPictureToAnotherApp(t *testing.T) {
	app, st := startViewer(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, Locale: "en"})
	first, second := pngOf(t, 40, 30), pngOf(t, 30, 40)
	st.OpenPictures([]state.Picture{{Name: "one", Data: first}, {Name: "two.png", Data: second}, {Name: "gone.png"}}, 0)
	app.Settle()
	pages := app.Query("id:picture-page")
	if len(pages) != 3 {
		t.Fatalf("%d pages, want 3", len(pages))
	}
	for i, want := range []struct {
		name string
		data []byte
	}{{"one.png", first}, {"two.png", second}} {
		files := pages[i].Props.DragFileList()
		if len(files) != 1 || filepath.Base(files[0]) != want.name {
			t.Fatalf("picture %d is dragged as %v, want %s", i+1, files, want.name)
		}
		if err := (*pages[i].Props.LoadDragFile)(t.Context(), files[0]); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(files[0]); err != nil || !bytes.Equal(got, want.data) {
			t.Errorf("%s arrived with %d bytes (%v), want %d", want.name, len(got), err, len(want.data))
		}
	}
	if files := pages[2].Props.DragFileList(); len(files) != 0 {
		t.Errorf("a picture that was not read is dragged as %v", files)
	}
}

// On a phone the keyboard would stay over the lower half of the picture.
func TestViewerPutsTheKeyboardAway(t *testing.T) {
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{Children: []core.Node{core.Input{TestID: "message"}, Viewer(cx, st)}}
	}, nsgotest.Environment(core.Environment{Idiom: core.IdiomPhone, Locale: "en"}))
	app.Focus("id:message")
	st.OpenPictures([]state.Picture{{Name: "one.png", Data: pngOf(t, 40, 30)}}, 0)
	app.Settle()
	app.Find("id:picture-viewer")
	if app.Find("id:message").Focused {
		t.Error("the keyboard stays open over the picture")
	}
}

func TestViewerOnAPhone(t *testing.T) {
	app, st := startViewer(t, core.Environment{Idiom: core.IdiomPhone, Locale: "en"})
	st.OpenPictures([]state.Picture{{Name: "one.png", Data: pngOf(t, 1200, 2600)}, {Name: "two.png", Data: pngOf(t, 2600, 1200)}}, 1)
	app.Settle()
	app.Find("id:picture-viewer >> text:two.png")
	page := app.Find("id:picture-pages").Frame.Size.Width
	app.Scroll("id:picture-pages", -page)
	app.Settle()
	app.Find("id:picture-viewer >> text:one.png")
	zoom := app.Find("id:picture-zoom >> nth=0")
	fitted := zoom.Scroll.MinZoomScale
	if fitted >= 1 || zoom.ZoomScale != fitted {
		t.Errorf("a large picture starts at %v, its least zoom %v", zoom.ZoomScale, fitted)
	}
	app.PinchZoom("id:picture-zoom >> nth=0", 2)
	if got := app.Find("id:picture-zoom >> nth=0").ZoomScale; got <= fitted {
		t.Errorf("a pinch leaves the zoom at %v", got)
	}
	app.Press("id:picture-close")
	app.Settle()
	if st.PictureShow.GetUntracked() != nil {
		t.Error("the viewer stays open")
	}
}

// TestViewerNamesItsPicture opens pictures that came with and without a name, as every client may send them.
func TestViewerNamesItsPicture(t *testing.T) {
	app, st := startViewer(t, core.Environment{Idiom: core.IdiomDesktop, Locale: "en"})
	data := pngOf(t, 2, 2)
	for _, tc := range []struct{ name, path, want string }{
		{"chart.png", "uploads/1.png", "chart.png"},
		{"", "uploads/1.png", "1.png"},
		{"", filepath.Join("uploads", "2.png"), "2.png"},
		{"", "", "Attachment Preview"},
	} {
		p := state.AttachedPicture(protocol.SessionAttachment{Type: "image", Name: tc.name, Path: tc.path, MimeType: "image/png"}, "")
		p.Data = data
		st.OpenPictures([]state.Picture{p}, 0)
		app.Settle()
		if len(app.Query("id:picture-viewer >> role:image \""+tc.want+"\"")) != 1 {
			t.Errorf("no picture called %q for the name %q at %q", tc.want, tc.name, tc.path)
		}
		st.PictureShow.Set(nil)
		app.Settle()
	}
}

func TestFileName(t *testing.T) {
	for _, tc := range []struct {
		p    state.Picture
		want string
	}{
		{state.Picture{Name: "The chart", Path: "docs/chart.png"}, "chart.png"},
		{state.Picture{Name: "The chart", Path: `C:\shop\docs\chart.png`}, "chart.png"},
		{state.Picture{Name: "The chart", URL: "https://example.com/a/plot.webp?size=2"}, "plot.webp"},
		{state.Picture{Name: "The chart", URL: "data:image/png;base64,AA=="}, "The chart.png"},
		{state.Picture{URL: "https://example.com"}, "picture.png"},
	} {
		if got := fileName(tc.p, "image/png"); got != tc.want {
			t.Errorf("fileName(%+v) = %q, want %q", tc.p, got, tc.want)
		}
	}
}

func TestADrawingIsSavedAndSharedAsTheKindChosen(t *testing.T) {
	drawn := func(files bool) state.Picture {
		p := state.Picture{Name: "Diagram", Draw: func(*core.Scope) core.Node { return core.Text{Content: "drawn"} }, Copy: func(*core.Scope) {}}
		if files {
			p.Export = func(_ *core.Scope, svg bool, done func([]byte, error)) {
				if svg {
					done([]byte("<svg/>"), nil)
				} else {
					done([]byte("png"), nil)
				}
			}
		}
		return p
	}
	app, st := startViewer(t, core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en", CanRenderDrawings: true})
	st.OpenPictures([]state.Picture{drawn(true)}, 0)
	app.Settle()
	for _, kind := range []string{"png", "svg"} {
		app.Press("id:picture-save")
		app.Settle()
		app.Press("id:picture-save-" + kind)
		app.Settle()
	}
	app.Key("mod+s")
	app.Settle()
	if len(app.Saves) != 3 || app.Saves[0].Name != "Diagram.png" || string(app.Saves[0].Data) != "png" || app.Saves[1].Name != "Diagram.svg" || string(app.Saves[1].Data) != "<svg/>" || app.Saves[2].Name != "Diagram.png" {
		t.Errorf("saved %+v", app.Saves)
	}
	st.PictureShow.Set(nil)
	app.Settle()
	st.OpenPictures([]state.Picture{drawn(false)}, 0)
	app.Settle()
	if app.Exists("id:picture-save") {
		t.Error("a drawing without a file offers to save it")
	}

	app, st = startViewer(t, core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en", CanRenderDrawings: true})
	st.OpenPictures([]state.Picture{drawn(true)}, 0)
	app.Settle()
	app.Press("id:picture-save")
	app.Settle()
	app.Press("id:picture-save-png")
	app.Settle()
	app.Press("id:picture-share")
	app.Settle()
	app.Press("id:picture-share-svg")
	app.Settle()
	if len(app.Saves) != 1 || !app.Saves[0].Photo {
		t.Errorf("saved %+v, want one photo", app.Saves)
	}
	if len(app.Shares) != 1 || app.Shares[0].Files[0].Name != "Diagram.svg" || app.Shares[0].Files[0].MIME != "image/svg+xml" {
		t.Errorf("shared %+v", app.Shares)
	}
}

// TestViewerLetsGoOfThePicturesItPassed turns through more pictures than a phone could hold at once, and back.
func TestViewerLetsGoOfThePicturesItPassed(t *testing.T) {
	data := pngOf(t, 40, 30)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) }))
	t.Cleanup(srv.Close)
	for _, tc := range []struct {
		name  string
		idiom core.Idiom
	}{{"phone", core.IdiomPhone}, {"desktop", core.IdiomDesktop}} {
		t.Run(tc.name, func(t *testing.T) {
			var v *viewer
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				st := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				v = &viewer{app: st, at: core.NewSignal(cx, 0), read: map[int]*core.Signal[content]{}, scope: cx, touch: tc.idiom == core.IdiomPhone}
				for range 6 {
					v.pictures = append(v.pictures, state.Picture{Name: "one.png", URL: srv.URL})
				}
				return core.Func(v.render)
			}, nsgotest.Environment(core.Environment{Idiom: tc.idiom, Locale: "en"}))
			for _, at := range []int{0, 1, 2, 3, 4, 5, 4, 3, 2, 1, 0} {
				app.Post(func() { v.at.Set(at) })
				app.WaitUntil(5*time.Second, func() bool {
					got := v.read[at]
					return got != nil && got.GetUntracked().ready()
				})
				app.Settle()
				held := 0
				for _, got := range v.read {
					if len(got.GetUntracked().data) > 0 {
						held++
					}
				}
				if held > 3 {
					t.Fatalf("at picture %d the viewer holds %d of them, want only the one on screen and its neighbors", at, held)
				}
			}
		})
	}
}
