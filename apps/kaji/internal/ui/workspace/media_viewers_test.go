//go:build !js

package workspace

import (
	"bytes"
	"fmt"
	"log"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/office"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// TestSoundPlayer plays a sound only when asked, follows it, pauses, and starts again after its end.
func TestSoundPlayer(t *testing.T) {
	const uri = "http://127.0.0.1:1/jingle.wav"
	failed := false
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return soundPlayer(cx, "jingle.wav", audio.Source{URI: uri}, func(error) { failed = true })
	}, nsgotest.Size(600, 300), nsgotest.Environment(core.Environment{Audio: true}), nsgotest.Storage(map[string]string{"app.locale": "en"}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{uri: 65 * time.Second}
	})
	app.WaitFor("text:1:05", 3*time.Second)
	if app.Players[0].Playing {
		t.Fatal("the sound plays by itself")
	}
	app.Press("label:Play")
	app.Advance(2 * time.Second)
	if !app.Players[0].Playing || !slices.Contains(app.Texts(), "0:02") {
		t.Fatalf("after two seconds: playing %v, %q", app.Players[0].Playing, app.Texts())
	}
	app.Press("label:Pause")
	app.Advance(time.Second)
	if app.Players[0].Playing || !slices.Contains(app.Texts(), "0:02") {
		t.Fatalf("paused: playing %v, %q", app.Players[0].Playing, app.Texts())
	}
	app.Press("label:Play")
	app.Advance(70 * time.Second)
	if app.Players[0].Playing || !app.Exists("label:Play") {
		t.Fatal("the sound goes on after its end")
	}
	app.Press("label:Play")
	app.Advance(time.Second)
	if !slices.Contains(app.Texts(), "0:01") || failed {
		t.Fatalf("played again: %q, failed %v", app.Texts(), failed)
	}
}

func TestPlayerTime(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0:00", 65 * time.Second: "1:05", 3725 * time.Second: "1:02:05", 900 * time.Millisecond: "0:00"} {
		if got := playerTime(d); got != want {
			t.Errorf("%v is %q, want %q", d, got, want)
		}
	}
}

func TestArchiveListRecyclesByRowType(t *testing.T) {
	var logBuf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldOut)

	entries := make([]state.ArchiveEntry, 200)
	var totalSize uint64
	files := 0
	for i := range entries {
		if i%5 == 0 {
			entries[i] = state.ArchiveEntry{Name: fmt.Sprintf("dir_%03d/", i), Dir: true}
		} else {
			sz := uint64(1024 * (i + 1))
			entries[i] = state.ArchiveEntry{Name: fmt.Sprintf("dir_%03d/file_%03d.txt", i-(i%5), i), Size: sz}
			totalSize += sz
			files++
		}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return archiveEntriesView(cx, ui.ColorsOf(cx), state.Archive{Entries: entries, Files: files, Size: totalSize})
	}, nsgotest.Size(600, 320), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	if !app.Exists("id:media-archive-row-0") {
		t.Fatal("expected initial row 0")
	}
	for range 12 {
		app.Scroll("id:media-archive-list", 300)
		app.Settle()
	}
	if out := logBuf.String(); strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in media-archive-list: %q", out)
	}
}

func TestOfficePagesRecyclesByRowType(t *testing.T) {
	var logBuf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(oldOut)

	blocks := make([]office.Block, 0, 200)
	for i := range 200 {
		switch i % 10 {
		case 0:
			blocks = append(blocks, office.Block{Slide: i/10 + 1})
		case 1:
			blocks = append(blocks, office.Block{Notes: true})
		case 2:
			blocks = append(blocks, office.Block{Other: "chart"})
		case 3:
			blocks = append(blocks, office.Block{Paragraph: &office.Paragraph{
				Key:    fmt.Sprintf("p-%03d", i),
				Marker: "•",
				Level:  1,
				Runs:   []office.Run{{Text: fmt.Sprintf("Bullet item %d", i)}},
			}})
		default:
			blocks = append(blocks, office.Block{Paragraph: &office.Paragraph{
				Key:     fmt.Sprintf("p-%03d", i),
				Heading: i % 3,
				Runs:    []office.Run{{Text: fmt.Sprintf("Paragraph %d body text", i)}},
			}})
		}
	}
	doc := &office.Document{Kind: office.KindPresentation, Blocks: blocks}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v := &officeView{
			colors:      ui.ColorsOf(cx),
			editable:    true,
			base:        core.NewSignal(cx, doc),
			shown:       core.NewSignalFunc(cx, officeShown{doc: doc}, func(a, b officeShown) bool { return a.doc == b.doc && a.edits == b.edits }),
			edits:       core.NewMemo(cx, func() string { return "" }),
			parsedEdits: core.NewMemoFunc(cx, func() office.Edits { return nil }, nil),
		}
		return v.pages(cx, doc)
	}, nsgotest.Size(800, 400), nsgotest.Storage(map[string]string{"kaji.language": `{"version":0,"value":"en"}`}))
	app.Settle()

	if !app.Exists("id:office-slide-1") {
		t.Fatal("expected initial slide heading")
	}
	for range 12 {
		app.Scroll("id:office-pages", 350)
		app.Settle()
	}
	if out := logBuf.String(); strings.Contains(out, "while reusing") {
		t.Fatalf("unexpected reuse-churn warning in office-pages: %q", out)
	}
}
