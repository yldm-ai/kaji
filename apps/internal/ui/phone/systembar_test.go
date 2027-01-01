//go:build !js

package phone

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/palette"
)

// iPhone is one with the version of iOS that major is.
func iPhone(major int) core.Environment {
	return core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: major}, HeaderHeight: 44, SafeArea: core.Edges{Top: 47, Bottom: 34}}
}

// TestSystemBarTakesTheHeader has the same page on both sides of iOS 26: its header is the system's bar from there on and drawn before it, with the same way back.
func TestSystemBarTakesTheHeader(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    core.Environment
		system bool
	}{
		{"iOS 26", iPhone(26), true},
		{"iOS 18", iPhone(18), false},
		{"Android", core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, OSVersion: core.OSVersion{Major: 36}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left := 0
			var between *core.Signal[bool]
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				between = core.NewSignal(cx, false)
				nav := base.NewNav(cx, "page")
				return nav.Stack(Fill, func(cx *core.Scope, _ string, _ func() int) base.NavPage {
					p := base.NavPage{HeaderHidden: true, TestID: "page"}
					UseSystemBar(cx, &p)
					if p.HeaderHidden == tc.system {
						t.Errorf("the system's bar hides: %v", p.HeaderHidden)
					}
					p.Children = []core.Node{core.Func(func(cx *core.Scope) core.Node {
						return ListPage(cx, func(cx *core.Scope) core.Node {
							return core.View{Style: Fill, Children: []core.Node{
								PushHeader{Title: func() string { return "Report" }, Back: func() { left++ }, Trailing: core.Text{TestID: "trailing", Content: "More"}},
								UnderBar(cx, Column("list", core.View{TestID: "first", Style: core.Style{Height: core.Pt(2000)}}), between.Get),
							}}
						})
					})}
					return p
				})
			}, nsgotest.Environment(tc.env), nsgotest.Size(390, 844))
			app.WaitFor("text:Report", time.Second)
			app.Find("id:trailing")
			app.Press("id:btn-mobile-back")
			if left != 1 {
				t.Fatalf("back left the page %d times", left)
			}
			top := func() core.Points { return app.Find("id:list").WindowFrame().Origin.Y }
			if tc.system != (top() == 0) {
				t.Errorf("the list starts at %v", top())
			}
			app.Post(func() { between.Set(true) })
			app.Settle()
			if top() <= 0 {
				t.Errorf("with something between, the list starts at %v", top())
			}
		})
	}
}

// TestSystemBarShowsTheLastShownHeader has two tabs and a level under one bar.
func TestSystemBarShowsTheLastShownHeader(t *testing.T) {
	var second, level *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		second, level = core.NewSignal(cx, false), core.NewSignal(cx, false)
		nav := base.NewNav(cx, "root")
		return nav.Stack(Fill, func(cx *core.Scope, _ string, _ func() int) base.NavPage {
			p := base.NavPage{HeaderHidden: true}
			UseSystemBar(cx, &p)
			header := func(title string) core.Node {
				return PushHeader{Title: func() string { return title }, Back: func() {}}
			}
			tab := func(title string, shown func() bool) core.Node {
				return core.Func(func(cx *core.Scope) core.Node {
					ProvideShown(cx, shown)
					return header(title)
				})
			}
			p.Children = []core.Node{
				tab("One", func() bool { return !second.Get() }), tab("Two", second.Get),
				core.Show{When: level.Get, Then: func(*core.Scope) core.Node { return header("Level") }},
				core.Func(func(cx *core.Scope) core.Node {
					return Sheet{Open: func() bool { return true }, OnClose: func() {}, Title: func() string { return "A sheet" }, Children: []core.Node{header("In the sheet")}}
				}),
			}
			return p
		})
	}, nsgotest.Environment(iPhone(26)), nsgotest.Size(390, 844))
	only := func(want string) {
		t.Helper()
		app.Settle()
		for _, title := range []string{"One", "Two", "Level"} {
			if got := app.Exists("text:" + title); got != (title == want) {
				t.Errorf("with %s in the bar, %s shows: %v", want, title, got)
			}
		}
		// A sheet lies over the bar, so what it holds draws its own header.
		if !app.Exists("text:In the sheet") {
			t.Error("the sheet lost its header")
		}
	}
	only("One")
	app.Post(func() { second.Set(true) })
	only("Two")
	app.Post(func() { level.Set(true) })
	only("Level")
	app.Post(func() { level.Set(false); second.Set(false) })
	only("One")
}

// TestDrawnBarKeepsClearOfTheWindowsButtons puts the bars that the app draws itself into a window on an iPad, whose own buttons lie over the start of what the app draws. In full screen there are none, and a sheet does not reach them.
func TestDrawnBarKeepsClearOfTheWindowsButtons(t *testing.T) {
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomTablet, OSVersion: core.OSVersion{Major: 18}, SafeArea: core.Edges{Top: 24}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		header := func(id string) core.Node {
			return core.View{TestID: id, Children: []core.Node{PushHeader{Title: func() string { return "Report" }, Back: func() {}}}}
		}
		return core.View{Style: Fill, Children: []core.Node{
			header("page"),
			TopBar(cx, IconButton{TestID: "shrink", Icon: lucide.X, Label: func() string { return "Smaller" }}),
			Sheet{Open: func() bool { return true }, OnClose: func() {}, Title: func() string { return "A sheet" }, Children: []core.Node{header("sheet")}},
		}}
	}, nsgotest.Environment(env), nsgotest.Size(834, 600))
	starts := func() (at [3]core.Points) {
		app.Settle()
		for i, id := range []string{"id:page >> id:btn-mobile-back", "id:shrink", "id:sheet >> id:btn-mobile-back"} {
			at[i] = app.Find(id).WindowFrame().Origin.X
		}
		return at
	}
	full := starts()
	env.TitleBar = core.Edges{Left: 66}
	app.SetEnvironment(env)
	if got, want := starts(), [3]core.Points{full[0] + 66, full[1] + 66, full[2]}; got != want {
		t.Errorf("in a window the bars start at %v, want %v", got, want)
	}
	env.TitleBar = core.Edges{}
	app.SetEnvironment(env)
	if got := starts(); got != full {
		t.Errorf("back in full screen the bars start at %v, want %v", got, full)
	}
}

// TestGlassStyle keeps the material where the system has it and what stands in for it elsewhere, and gives both up for more contrast.
func TestGlassStyle(t *testing.T) {
	contrast := iPhone(26)
	contrast.IncreaseContrast = true
	for _, tc := range []struct {
		name                string
		env                 core.Environment
		glass, blur, opaque bool
	}{
		{"iOS 26", iPhone(26), true, false, false},
		{"iOS 18", iPhone(18), true, true, false},
		{"Increase Contrast", contrast, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s, card core.Style
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				cx.SetTheme(palette.PhoneTheme(""))
				colors := ColorsOf(cx)
				return core.View{StyleFunc: func() core.Style { s, card = GlassStyle(cx, colors), GlassCard(cx, colors); return s }}
			}, nsgotest.Environment(tc.env))
			app.Settle()
			if got := s.GlassEffect == core.GlassRegular; got != tc.glass {
				t.Errorf("glass: %v", got)
			}
			if got := len(s.BackdropFilters) > 0; got != tc.blur {
				t.Errorf("blur: %v", got)
			}
			if len(card.BackdropFilters) > 0 || card.GlassEffect != s.GlassEffect || card.Background != s.Background {
				t.Errorf("a card is on another glass: %+v", card)
			}
			if _, _, _, a := s.Background.Components(); (a == 1) != tc.opaque {
				t.Errorf("background %v", s.Background)
			}
		})
	}
}

// The system draws the selected tab in the theme's accent, and a blue that carries white text is too dark to be text on dark glass.
func TestTheSelectedTabIsReadable(t *testing.T) {
	bar := barTheme(palette.PhoneTheme(""))
	for name, p := range map[string]core.Palette{"light": bar.Light, "dark": bar.Dark} {
		if got := contrast(p.Accent, p.Surface); got < 4.5 {
			t.Errorf("%s: the selected tab has a contrast of %.2f with the bar", name, got)
		}
	}
}
