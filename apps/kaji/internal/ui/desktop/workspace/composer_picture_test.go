//go:build !js && !android

package workspace

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// pngData is an empty picture size pixels wide and high, as an attachment carries it.
func pngData(t *testing.T, size int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, size, size))); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(b.Bytes())
}

// A picture waiting in a composer shows as a thumbnail that opens it to draw on, any other file and a picture that cannot be read as an icon.
func TestComposerShowsPicturesAsThumbnails(t *testing.T) {
	data := pngData(t, 4)
	picture := func(name, data string) protocol.SessionAttachment {
		return protocol.SessionAttachment{Type: "image", Name: name, MimeType: "image/png", Path: ".kaji/uploads/" + name, Data: data}
	}
	harbor, tower, gone := picture("harbor.png", data), picture("tower.png", data), picture("gone.png", "")
	notes := protocol.SessionAttachment{Type: "uploaded_file", Name: "notes.txt", MimeType: "text/plain", Path: ".kaji/uploads/notes.txt"}

	var s *state.AppState
	opened := ""
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{SkipFirstRun: true})
		return core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{
			core.Each(s.PendingAttachments.Get, state.AttachmentKey, func(cx *core.Scope, item func() protocol.SessionAttachment, _ func() int) core.Node {
				att := item()
				return core.View{TestID: att.Name, Children: []core.Node{workspace.ComposerAttachmentChip(cx, s, "/work", att, func() { opened = att.Name }, func() { s.RemovePendingAttachment(att) })}}
			}),
		}}
	}, nsgotest.Size(900, 100), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en", CanRenderDrawings: true}))
	app.Post(func() { s.PendingAttachments.Set([]protocol.SessionAttachment{harbor, notes, tower, gone}) })
	app.Settle()
	for name, want := range map[string]bool{"harbor.png": true, "tower.png": true, "notes.txt": false, "gone.png": false} {
		if got := app.Exists("id:" + name + " >> id:composer-thumbnail"); got != want {
			t.Errorf("%s shows a thumbnail: %v, want %v", name, got, want)
		}
	}

	app.Press("id:harbor.png >> label:Remove attachment")
	app.Settle()
	var left []protocol.SessionAttachment
	app.Post(func() { left = s.PendingAttachments.GetUntracked() })
	app.Settle()
	if len(left) != 3 || left[1] != tower {
		t.Fatalf("left %+v", left)
	}
	if opened != "" {
		t.Fatal("removing a picture opened it")
	}
	app.Press("id:tower.png >> id:composer-picture")
	if opened != "tower.png" {
		t.Fatalf("pressing tower.png opened %q", opened)
	}
}

// A message in the queue shows its pictures, each of which opens with the others beside it, and names the rest of what it carries.
func TestQueuedMessageShowsItsPictures(t *testing.T) {
	data := pngData(t, 4)
	picture := func(name string) protocol.SessionAttachment {
		return protocol.SessionAttachment{Type: "image", Name: name, MimeType: "image/png", Path: ".kaji/uploads/" + name, Data: data}
	}
	notes := protocol.SessionAttachment{Type: "uploaded_file", Name: "notes.txt", MimeType: "text/plain", Path: ".kaji/uploads/notes.txt"}
	waiting := []protocol.QueuedMessage{
		{ID: "few", Text: "Fix this", Attachments: []protocol.SessionAttachment{picture("harbor.png"), notes, picture("tower.png")}},
		{ID: "many", Attachments: []protocol.SessionAttachment{picture("1.png"), picture("2.png"), picture("3.png"), picture("4.png"), picture("5.png"), picture("6.png")}},
		{ID: "none", Text: "Then this", Attachments: []protocol.SessionAttachment{notes}},
	}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", Cwd: "/work"}})
		var rows []core.Node
		for i := range waiting {
			rows = append(rows, queueRow(cx, s, func() string { return "a" }, func() []protocol.QueuedMessage { return waiting }, func() protocol.QueuedMessage { return waiting[i] }, func() int { return i }))
		}
		return core.View{Children: []core.Node{dragdrop.Area{Children: rows}}}
	}, nsgotest.Size(900, 300))
	app.Settle()
	for id, want := range map[string]struct {
		pictures int
		text     string
	}{"few": {2, "Fix this · notes.txt"}, "many": {4, "1.png · 2.png · 3.png · 4.png · 5.png · 6.png"}, "none": {0, "Then this · notes.txt"}} {
		if got := len(app.QueryMounted("id:queue-row-" + id + " >> id:composer-thumbnail")); got != want.pictures {
			t.Errorf("%s shows %d pictures, want %d", id, got, want.pictures)
		}
		if got := app.Find("id:queue-text-" + id).Text; got != want.text {
			t.Errorf("%s reads %q, want %q", id, got, want.text)
		}
	}
	if !app.Exists("id:queue-row-many >> text:+2") {
		t.Error("nothing says that there are two more pictures")
	}
	app.Press("id:queue-row-few >> id:composer-attachment-picture >> nth=1")
	var show *state.PictureShow
	app.Post(func() { show = s.PictureShow.GetUntracked() })
	app.Settle()
	if show == nil || len(show.Pictures) != 2 || show.At != 1 || show.Pictures[1].Name != "tower.png" {
		t.Fatalf("opened %+v", show)
	}
}

// Undo in the message box brings a removed attachment back, and stays the text's while there is typing to undo.
func TestUndoBringsARemovedAttachmentBack(t *testing.T) {
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return dragdrop.Area{Children: []core.Node{ComposerDock(cx, s, nil, func() bool { return true }, func() bool { return true }, nil)}}
	}, nsgotest.Size(900, 710), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Post(func() { s.SelectedSessionID.Set("a") })
	app.Settle()
	app.Post(func() {
		s.PendingAttachments.Set([]protocol.SessionAttachment{{Type: "uploaded_file", Name: "notes.txt", MimeType: "text/plain", Path: ".kaji/uploads/notes.txt"}})
	})
	app.Settle()
	const chip = "id:session-attachments >> text:notes.txt"
	app.Press("id:session-attachments >> label:Remove attachment")
	app.Settle()
	if app.Exists(chip) {
		t.Fatal("the attachment is still there")
	}
	if !app.Find("id:session-composer-input").Focused {
		t.Fatal("the message box does not have the keyboard after an attachment was removed")
	}
	app.Type("id:session-composer", "x")
	app.Key("mod+z")
	app.Settle()
	if app.Exists(chip) {
		t.Fatal("undo went to the attachment before the text")
	}
	app.Clear("id:session-composer")
	app.Key("mod+z")
	app.Settle()
	if !app.Exists(chip) {
		t.Fatal("undo did not bring the attachment back")
	}
}

// Two sessions' drafts can hold different pictures of one name, which are uploaded to one path; each composer shows its own.
func TestComposerPictureFollowsItsSession(t *testing.T) {
	shot := func(data string) []protocol.SessionAttachment {
		return []protocol.SessionAttachment{{Type: "image", Name: "error.png", MimeType: "image/png", Path: ".kaji/uploads/error.png", Data: data}}
	}
	first, second := pngData(t, 4), pngData(t, 8)
	for _, pane := range []struct {
		name  string
		build func(*core.Scope, *state.AppState) core.Node
		show  func(s *state.AppState, session string)
		atts  func(*state.AppState) *core.Signal[[]protocol.SessionAttachment]
	}{
		{"main", func(cx *core.Scope, s *state.AppState) core.Node {
			return ComposerDock(cx, s, nil, func() bool { return true }, func() bool { return true }, nil)
		}, func(s *state.AppState, session string) { s.SelectedSessionID.Set(session) }, func(s *state.AppState) *core.Signal[[]protocol.SessionAttachment] { return s.PendingAttachments }},
		{"split", sessionSplitPane, func(s *state.AppState, session string) {
			s.SplitSessionID.Set(session)
			s.SplitPane.Set(state.PaneSessionChat)
		}, func(s *state.AppState) *core.Signal[[]protocol.SessionAttachment] { return s.SplitAttachments }},
	} {
		t.Run(pane.name, func(t *testing.T) {
			var s *state.AppState
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
				return dragdrop.Area{Children: []core.Node{pane.build(cx, s)}}
			}, nsgotest.Size(900, 600), nsgotest.Idiom(core.IdiomDesktop))
			show := func(session string) {
				app.Post(func() { pane.show(s, session) })
				app.Settle()
			}
			attach := func(data string) {
				app.Post(func() { pane.atts(s).Set(shot(data)) })
				app.Settle()
			}
			show("se-1")
			attach(first)
			show("se-2")
			attach(second)
			show("se-1")
			if shown := app.Find("id:composer-thumbnail").Image.Source.Data; base64.StdEncoding.EncodeToString(shown) != first {
				t.Fatal("the first session's composer shows the picture of the second")
			}
		})
	}
}

// Before a picture goes to a model that cannot see it, the composer says so, unless another model describes it.
func TestComposerWarnsOfUnseenPictures(t *testing.T) {
	yes, no := true, false
	picture := protocol.SessionAttachment{Type: "image", Name: "harbor.png", MimeType: "image/png", Path: ".kaji/uploads/harbor.png"}
	notes := protocol.SessionAttachment{Type: "uploaded_file", Name: "notes.txt", MimeType: "text/plain", Path: ".kaji/uploads/notes.txt"}
	var s *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return workspace.PicturesUnseen(cx, s, s.PendingAttachments.Get)
	}, nsgotest.Size(500, 60), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}))
	app.Post(func() {
		s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: protocol.KajiAgentProviderID, Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{
			{ID: "blind", Label: "Blind", Pictures: &no}, {ID: "seeing", Label: "Seeing", Pictures: &yes}, {ID: "unheard", Label: "Unheard"},
		}}})
		s.ComposerProvider.Set(protocol.KajiAgentProviderID)
	})
	for _, tc := range []struct {
		model, describer string
		attached         protocol.SessionAttachment
		warns            bool
	}{
		{"blind", "", picture, true},
		{"blind", "", notes, false},
		{"seeing", "", picture, false},
		{"unheard", "", picture, false},
		{"blind", "seeing", picture, false},
	} {
		app.Post(func() {
			s.ComposerModel.Set(tc.model)
			s.PendingAttachments.Set([]protocol.SessionAttachment{tc.attached})
			s.DaemonConfig.Set(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{protocol.KajiAgentProviderID: {Options: map[string]any{protocol.KajiAgentOptionPictureModel: tc.describer}}}})
		})
		app.Settle()
		if got := app.Exists("text:Blind can't see pictures. It only learns where they are."); got != tc.warns {
			t.Errorf("%s with %s, described by %q: warns = %v, want %v", tc.model, tc.attached.Name, tc.describer, got, tc.warns)
		}
	}
	app.Post(func() {
		s.ComposerModel.Set("blind")
		s.PendingAttachments.Set([]protocol.SessionAttachment{picture})
		s.DaemonConfig.Set(protocol.DaemonConfig{})
	})
	app.Settle()
	app.Screenshot("composer/pictures-unseen")
}
