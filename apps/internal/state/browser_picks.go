package state

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserPickArea is the Kind of a pick that is a part of the page the user drew, whose Tag and Selector are those of the innermost element around it.
const BrowserPickArea = "area"

// browserPickMargin is how much of the page the picture of an element shows around it, in the page's pixels.
const browserPickMargin = 120

// A page can send picks itself while design mode is on, so their number and the length of what each says are bounded.
const (
	maxBrowserPicks     = 50
	maxBrowserPickLine  = 300
	maxBrowserPickStyle = 80
	maxBrowserPickHTML  = 600
	maxBrowserPickRules = 30
)

// BrowserElementPick captures visual + structural context of a clicked DOM element, or of an area of the page, with what the user wants changed there.
type BrowserElementPick struct {
	Kind     string            `json:"kind"`
	Tag      string            `json:"tag"`
	ID       string            `json:"id"`
	Classes  string            `json:"classes"`
	Selector string            `json:"selector"`
	Text     string            `json:"text"`
	HTML     string            `json:"html"`
	Styles   map[string]string `json:"styles"`
	// Rect is where it is in the page's viewport, View the size of that, and Scroll how far the page was scrolled.
	Rect struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
		W float64 `json:"w"`
		H float64 `json:"h"`
	} `json:"rect"`
	View struct {
		W float64 `json:"w"`
		H float64 `json:"h"`
	} `json:"view"`
	Scroll struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	} `json:"scroll"`
	URL string `json:"url"`

	// ScreenshotData is the picture Kaji took, Key tells picks apart, and Note is what to change. None of them comes from the page.
	ScreenshotData string `json:"-"`
	Key            int    `json:"-"`
	Note           string `json:"-"`
}

// AddBrowserPick puts p behind the picks that wait to be sent and returns its key, or 0 when no more fit. An element that waits already keeps its place and note.
func (s *AppState) AddBrowserPick(p BrowserElementPick) int {
	picks := slices.Clone(s.BrowserSelectedPicks.GetUntracked())
	for i, old := range picks {
		if old.URL == p.URL && old.Kind == p.Kind && old.Selector == p.Selector && old.Rect == p.Rect && old.Scroll == p.Scroll {
			p.Key, p.Note = old.Key, old.Note
			picks[i] = p
			s.BrowserSelectedPicks.Set(picks)
			return p.Key
		}
	}
	if len(picks) >= maxBrowserPicks {
		return 0
	}
	p.Key = 1
	for _, old := range picks {
		p.Key = max(p.Key, old.Key+1)
	}
	s.BrowserSelectedPicks.Set(append(picks, p))
	return p.Key
}

// updateBrowserPick changes the pick with key, if it still waits.
func (s *AppState) updateBrowserPick(key int, change func(*BrowserElementPick)) {
	picks := slices.Clone(s.BrowserSelectedPicks.GetUntracked())
	if i := slices.IndexFunc(picks, func(p BrowserElementPick) bool { return p.Key == key }); i >= 0 {
		change(&picks[i])
		s.BrowserSelectedPicks.Set(picks)
	}
}

// NoteBrowserPick says what to change in the pick with key.
func (s *AppState) NoteBrowserPick(key int, note string) {
	s.updateBrowserPick(key, func(p *BrowserElementPick) { p.Note = note })
}

// PictureBrowserPick gives the pick with key its picture, a PNG in base64.
func (s *AppState) PictureBrowserPick(key int, data string) {
	s.updateBrowserPick(key, func(p *BrowserElementPick) { p.ScreenshotData = data })
}

// RemoveBrowserPick drops the pick with key.
func (s *AppState) RemoveBrowserPick(key int) {
	s.BrowserSelectedPicks.Set(slices.DeleteFunc(slices.Clone(s.BrowserSelectedPicks.GetUntracked()), func(p BrowserElementPick) bool { return p.Key == key }))
}

// CropBrowserPick cuts shot, a picture of the page's viewport, to what p shows: an area as it was drawn, an element with some of the page around it. It returns shot itself when p does not say where in it.
func CropBrowserPick(shot []byte, p BrowserElementPick) []byte {
	if p.View.W <= 0 || p.Rect.W <= 0 || p.Rect.H <= 0 {
		return shot
	}
	img, err := png.Decode(bytes.NewReader(shot))
	if err != nil {
		return shot
	}
	margin := 0.0
	if p.Kind != BrowserPickArea {
		margin = browserPickMargin
	}
	b := img.Bounds()
	scale := float64(b.Dx()) / p.View.W
	at := func(v float64) int { return int(v * scale) }
	cut := image.Rect(at(p.Rect.X-margin), at(p.Rect.Y-margin), at(p.Rect.X+p.Rect.W+margin)+1, at(p.Rect.Y+p.Rect.H+margin)+1).Add(b.Min).Intersect(b)
	if cut.Empty() || cut == b {
		return shot
	}
	out := image.NewNRGBA(image.Rect(0, 0, cut.Dx(), cut.Dy()))
	draw.Draw(out, out.Bounds(), img, cut.Min, draw.Src)
	var buf bytes.Buffer
	if png.Encode(&buf, out) != nil {
		return shot
	}
	return buf.Bytes()
}

// describe writes what the session needs to find p in the project's code. Everything the page says goes in as code, which it cannot leave, so that it does not read as a part of the user's request.
func (p BrowserElementPick) describe(b *strings.Builder) {
	if p.URL != "" {
		fmt.Fprintf(b, "Page URL: %s\n", CodeSpan(p.URL, maxBrowserPickLine))
	}
	what := "Selector"
	if p.Kind == BrowserPickArea {
		what = "Area inside"
	}
	fmt.Fprintf(b, "%s: %s", what, CodeSpan(p.Selector, maxBrowserPickLine))
	if p.Tag != "" {
		fmt.Fprintf(b, " (%s)", CodeSpan("<"+p.Tag+">", maxBrowserPickStyle))
	}
	b.WriteByte('\n')
	if p.Rect.W > 0 || p.Rect.H > 0 {
		fmt.Fprintf(b, "Bounds: %.0fx%.0f at (%.0f, %.0f)\n", p.Rect.W, p.Rect.H, p.Rect.X, p.Rect.Y)
	}
	var rules []string
	for _, k := range slices.Sorted(maps.Keys(p.Styles)) {
		if v := p.Styles[k]; v != "" && len(rules) < maxBrowserPickRules {
			rules = append(rules, "- "+CodeSpan(k+": "+v, maxBrowserPickStyle)+"\n")
		}
	}
	if len(rules) > 0 {
		b.WriteString("Computed Styles:\n" + strings.Join(rules, ""))
	}
	if html := strings.TrimSpace(p.HTML); html != "" {
		if len(html) > maxBrowserPickHTML {
			html = strings.ToValidUTF8(html[:maxBrowserPickHTML], "") + "…"
		}
		b.WriteString("\n" + CodeBlock("html", html) + "\n")
	}
}

// browserPicksPrompt is the message for picks and the pictures that go with it.
func browserPicksPrompt(picks []BrowserElementPick) (string, []protocol.SessionAttachment) {
	var b strings.Builder
	var pictures []protocol.SessionAttachment
	b.WriteString("[Browser Design Mode Capture]\n")
	many := len(picks) > 1
	if many {
		fmt.Fprintf(&b, "%d places of the page, each with its own request. Work through all of them.\n", len(picks))
	}
	for i, p := range picks {
		if many {
			fmt.Fprintf(&b, "\n## %d\n", i+1)
		}
		p.describe(&b)
		if note := strings.TrimSpace(p.Note); note != "" {
			fmt.Fprintf(&b, "\nRequested change: %s\n", note)
		} else {
			b.WriteString("\nPlease inspect this UI element and help improve its styling/behavior.\n")
		}
		if _, err := base64.StdEncoding.DecodeString(p.ScreenshotData); p.ScreenshotData == "" || err != nil {
			continue
		}
		name := "design-mode.png"
		if many {
			name = "design-mode-" + strconv.Itoa(i+1) + ".png"
		}
		fmt.Fprintf(&b, "\nIts picture is attached as %s.\n", name)
		pictures = append(pictures, protocol.SessionAttachment{Type: "image", Name: name, MimeType: "image/png", Data: p.ScreenshotData})
	}
	return b.String(), pictures
}

// SendBrowserPicks sends what was picked in the browser's design mode, with its notes, as one message to the session on screen. It reports whether that went out: while an upload is under way or the message before waits for one nothing does, and the picks stay for another try. A message that is refused goes back into the composer.
func (s *AppState) SendBrowserPicks() bool {
	picks := s.BrowserSelectedPicks.GetUntracked()
	if key := s.Chat.ActiveDraftKey(); len(picks) == 0 || s.Chat.waitsForUpload(key) || s.Chat.waitsBehindHeld(key) {
		return false
	}
	text, pictures := browserPicksPrompt(picks)
	attachments := append(slices.Clone(s.PendingAttachments.GetUntracked()), pictures...)
	s.PendingAttachments.Set(nil)
	s.BrowserSelectedPicks.Set(nil)
	s.BrowserDesignMode.Set(false)
	s.ActivePane.Set(PaneChat)
	s.dispatchPrompt(text, attachments, true, sendForeground)
	return true
}
