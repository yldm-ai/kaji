package state

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestDesignPickCutsHTMLBetweenCharacters sends an element whose HTML is over the limit in the middle of a character.
func TestDesignPickCutsHTMLBetweenCharacters(t *testing.T) {
	s, d, _ := newPromptTestState(t)
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", Cwd: "/work"}})
	s.BrowserSelectedPicks, s.BrowserDesignMode, s.ActivePane = core.NewSignalFunc(s.Scope, []BrowserElementPick(nil), nil), core.NewSignal(s.Scope, true), core.NewSignal(s.Scope, PaneBrowser)
	s.NoteBrowserPick(s.AddBrowserPick(BrowserElementPick{Tag: "button", Selector: "#pay", HTML: "x" + strings.Repeat("字", 400)}), "make it bigger")
	s.SendBrowserPicks()
	var req protocol.SendSessionMessageRequest
	d.next(t, &req)
	if !strings.Contains(req.Text, "#pay") || !utf8.ValidString(req.Text) || strings.ContainsRune(req.Text, utf8.RuneError) {
		t.Fatalf("sent %q", req.Text)
	}
}

// TestSeveralPicksGoOutAsOneMessage gives each place its own number, request and picture.
func TestSeveralPicksGoOutAsOneMessage(t *testing.T) {
	button := BrowserElementPick{Kind: "element", Tag: "button", Selector: "#pay", URL: "http://localhost/", Styles: map[string]string{"font-size": "12px", "color": "red"}, ScreenshotData: "aGk=", Note: "make it bigger"}
	area := BrowserElementPick{Kind: BrowserPickArea, Tag: "main", Selector: "main", URL: "http://localhost/cart", Note: "more space"}
	area.Rect.W, area.Rect.H = 300, 200
	plain := BrowserElementPick{Kind: "element", Tag: "a", Selector: "#help", ScreenshotData: "aGk="}
	text, pictures := browserPicksPrompt([]BrowserElementPick{button, area, plain})
	at := 0
	for _, want := range []string{"3 places", "## 1", "http://localhost/\n", "Selector: `#pay`", "- color: red\n- font-size: 12px", "Requested change: make it bigger", "attached as design-mode-1.png", "## 2", "http://localhost/cart", "Area inside: `main`", "300x200", "Requested change: more space", "## 3", "`#help`", "Please inspect", "attached as design-mode-3.png"} {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("%q is missing or out of order in\n%s", want, text)
		}
		at += i
	}
	if len(pictures) != 2 || pictures[0].Name != "design-mode-1.png" || pictures[1].Name != "design-mode-3.png" {
		t.Fatalf("the pictures are %+v", pictures)
	}
	if text, pictures = browserPicksPrompt([]BrowserElementPick{button}); strings.Contains(text, "## 1") || pictures[0].Name != "design-mode.png" {
		t.Fatalf("one place became %q with %q", text, pictures[0].Name)
	}
}

// TestCropBrowserPick cuts a picture that has two pixels for each of the page's.
func TestCropBrowserPick(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2000, 1600))
	img.Set(600, 400, color.NRGBA{R: 255, A: 255})
	var shot bytes.Buffer
	if err := png.Encode(&shot, img); err != nil {
		t.Fatal(err)
	}
	pick := BrowserElementPick{Kind: BrowserPickArea}
	pick.Rect.X, pick.Rect.Y, pick.Rect.W, pick.Rect.H = 300, 200, 100, 50
	if got := CropBrowserPick(shot.Bytes(), pick); !bytes.Equal(got, shot.Bytes()) {
		t.Fatal("a pick without the page's size was cut")
	}
	pick.View.W, pick.View.H = 1000, 800
	for _, tc := range []struct {
		kind       string
		w, h, x, y int
	}{{BrowserPickArea, 201, 101, 0, 0}, {"element", 681, 581, 240, 240}} {
		pick.Kind = tc.kind
		got, err := png.Decode(bytes.NewReader(CropBrowserPick(shot.Bytes(), pick)))
		if err != nil {
			t.Fatal(err)
		}
		if b := got.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h {
			t.Fatalf("the picture of the %s is %v", tc.kind, b)
		}
		if r, _, _, _ := got.At(tc.x, tc.y).RGBA(); r == 0 {
			t.Fatalf("the picture of the %s does not start where it should", tc.kind)
		}
	}
	pick.Rect.X = 5000
	if got := CropBrowserPick(shot.Bytes(), pick); !bytes.Equal(got, shot.Bytes()) {
		t.Fatal("a pick outside the picture was cut")
	}
}
