//go:build !js

package thread

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneSharesAReply hands a reply to another app from its menu, as it reads but for an access key in it.
func TestPhoneSharesAReply(t *testing.T) {
	turn := loginTurn()
	reply := turn[len(turn)-1].Text
	turn[len(turn)-1].Text = reply + "\n\nThe key was ghp_" + strings.Repeat("a1", 18) + "."
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, turn, PhoneView)
	s.LongPress("text:/Found it: two requests/")
	s.WaitFor("id:message-share", 3*time.Second)
	s.Press("id:message-share")
	s.Settle()
	want := reply + "\n\nThe key was " + protocol.RedactedMarker(protocol.MaskedKey) + "."
	if len(s.Shares) != 1 || s.Shares[0].Text != want || len(s.Shares[0].Files) != 0 {
		t.Fatalf("shared %+v, want the text %q", s.Shares, want)
	}
}

// filesOf mounts the workspace's files with a folder and two files the host hands out.
func filesOf(t *testing.T, over ...func(*state.AppState) core.Node) (phoneScene, *recordingHost) {
	t.Helper()
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, pushed(func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		kids := []core.Node{core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return phoneFilesPage(cx, app) }}}
		for _, o := range over {
			kids = append(kids, o(app))
		}
		return core.View{Style: phone.Fill, Children: kids}
	}))
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "docs", Path: "docs", IsDir: true}, {Name: "report.pdf", Path: "out/report.pdf", Size: 6}, {Name: "notes.txt", Path: "notes.txt", Size: 5}})
	host.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Path: "notes.txt", Content: "notes"})
	host.file("out/report.pdf", []byte("report"))
	host.file("notes.txt", []byte("notes"))
	shown.Set(true)
	s.WaitFor("id:explorer-entry-notes.txt", 5*time.Second)
	return s, host
}

// TestPhoneSharesSeveralFiles chooses files, and shares them in one go. Back ends the choice first.
func TestPhoneSharesSeveralFiles(t *testing.T) {
	s, _ := filesOf(t)
	s.Press("id:explorer-select")
	s.WaitFor("id:explorer-pick-bar", 3*time.Second)
	if s.Enabled("id:explorer-pick-share") {
		t.Error("nothing is chosen and can be shared")
	}
	s.Press("id:explorer-entry-report.pdf")
	s.Press("id:explorer-entry-notes.txt")
	s.Settle()
	if got := s.Find("id:explorer-pick-share").Props.Label; got != "Share 2 files" {
		t.Errorf("the button says %q", got)
	}
	fitsPhone(t, s, 390)
	s.Press("id:explorer-pick-share")
	s.WaitUntil(5*time.Second, func() bool { return len(s.Shares) == 1 })
	files := s.Shares[0].Files
	if len(files) != 2 || files[0].Name != "report.pdf" || string(files[0].Data) != "report" || files[1].Name != "notes.txt" || string(files[1].Data) != "notes" {
		t.Fatalf("shared %+v", files)
	}
	if s.Exists("id:explorer-pick-bar") {
		t.Error("the choice stays after the files were shared")
	}

	s.Press("id:explorer-select")
	s.Press("id:explorer-entry-notes.txt")
	s.Press("id:btn-mobile-back")
	s.Settle()
	if s.Exists("id:explorer-pick-bar") || !s.Exists("id:right-explorer") {
		t.Error("back does not end the choice first")
	}
	s.Press("id:explorer-entry-notes.txt")
	s.WaitFor("id:editor-more", 5*time.Second)
}

// TestPhoneAttachesSeveralFiles chooses from a file's menu and puts what is chosen in the next message.
func TestPhoneAttachesSeveralFiles(t *testing.T) {
	s, _ := filesOf(t)
	s.Press("id:explorer-menu-notes.txt")
	s.WaitFor("id:explorer-pick", 3*time.Second)
	s.Press("id:explorer-pick")
	s.WaitFor("id:explorer-pick-bar", 3*time.Second)
	s.Press("id:explorer-entry-report.pdf")
	s.Press("id:explorer-pick-attach")
	s.Settle()
	var got []string
	for _, a := range s.state.PendingAttachments.GetUntracked() {
		got = append(got, a.Path)
	}
	if want := []string{"/work/notes.txt", "/work/out/report.pdf"}; !slices.Equal(got, want) {
		t.Fatalf("attached %v, want %v", got, want)
	}
}

func TestPhoneKeepsOneAttachmentPerWorkspacePath(t *testing.T) {
	s, _ := filesOf(t)
	first := protocol.SessionAttachment{Type: "file", Name: "notes.txt", Path: "/work/notes.txt"}
	other := protocol.SessionAttachment{Type: "file", Name: "report.pdf", Path: "/work/other/report.pdf"}
	s.state.PendingAttachments.Set([]protocol.SessionAttachment{first, other})
	s.Press("id:explorer-select")
	s.Press("id:explorer-entry-notes.txt")
	s.Press("id:explorer-entry-report.pdf")
	s.Press("id:explorer-pick-attach")
	s.Settle()
	var paths []string
	for _, a := range s.state.PendingAttachments.GetUntracked() {
		paths = append(paths, a.Path)
	}
	want := []string{first.Path, other.Path, "/work/out/report.pdf"}
	if !slices.Equal(paths, want) {
		t.Fatalf("attached %v, want %v", paths, want)
	}
}

// TestPhoneSaysWhichFileCannotBeShared asks for a file that is gone by now.
func TestPhoneSaysWhichFileCannotBeShared(t *testing.T) {
	s, _ := filesOf(t, phone.Toasts)
	s.state.ShareFiles([]protocol.FileEntry{{Path: "notes.txt"}, {Path: "gone.txt"}})
	s.WaitFor("text:Could not share gone.txt: no such file", 5*time.Second)
	if len(s.Shares) != 0 {
		t.Fatalf("shared %+v", s.Shares)
	}
}

// TestTabletDragsAFileToAnotherApp lifts a file of the workspace, which its computer sends only once the other app asks for it.
func TestTabletDragsAFileToAnotherApp(t *testing.T) {
	// The copies lie in the temporary folder, where those of an earlier run of the tests would count as fetched.
	t.Setenv("TMPDIR", t.TempDir())
	s, _ := filesOf(t, phone.Toasts)
	if s.Exists("id:explorer-drag-notes.txt") {
		t.Error("a phone lifts files, where holding one opens its menu")
	}
	s.SetEnvironment(core.Environment{Locale: "en", OS: core.OSIOS, Idiom: core.IdiomTablet})
	s.Press("id:explorer-entry-docs")
	s.WaitFor("id:explorer-drag-notes.txt", 5*time.Second)
	if s.Exists("id:explorer-drag-docs") {
		t.Error("a folder can be dragged, which no computer sends")
	}
	drag := func(name string) (string, error) {
		t.Helper()
		row := s.Find("id:explorer-drag-" + name)
		files := s.DragFilesOut("id:explorer-entry-"+name, core.DragCopied)
		if len(files) != 1 || filepath.Base(files[0]) != name {
			t.Fatalf("the drag of %s carries %v", name, files)
		}
		if _, err := os.Stat(files[0]); err == nil {
			t.Errorf("%s was fetched before anything asked for it", name)
		}
		err := (*row.Props.LoadDragFile)(t.Context(), files[0])
		data, _ := os.ReadFile(files[0])
		return string(data), err
	}
	for name, want := range map[string]string{"notes.txt": "notes", "report.pdf": "report"} {
		if got, err := drag(name); err != nil || got != want {
			t.Errorf("%s arrived holding %q (%v), want %q", name, got, err, want)
		}
	}
	s.LongPress("id:explorer-entry-notes.txt")
	s.Settle()
	if s.Exists("id:explorer-attach") {
		t.Error("holding a file opens its menu over the drag")
	}
	*s.conn = "disconnected"
	s.Post(func() { s.state.ConnStatus.Set("disconnected") })
	s.Settle()
	if files := s.Find("id:explorer-drag-notes.txt").Props.DragFileList(); len(files) != 0 {
		t.Errorf("without a connection %v can be dragged", files)
	}
}

// TestTabletSaysWhichFileCannotBeDragged drops a file that is gone by now.
func TestTabletSaysWhichFileCannotBeDragged(t *testing.T) {
	s, host := filesOf(t, phone.Toasts)
	s.SetEnvironment(core.Environment{Locale: "en", OS: core.OSIOS, Idiom: core.IdiomTablet})
	host.answer(protocol.MsgFileListReq, []protocol.FileEntry{{Name: "gone.txt", Path: "gone.txt", Size: 5}})
	s.Press("id:explorer-entry-docs")
	s.WaitFor("id:explorer-drag-gone.txt", 5*time.Second)
	row := s.Find("id:explorer-drag-gone.txt")
	if err := (*row.Props.LoadDragFile)(t.Context(), row.Props.DragFileList()[0]); err == nil {
		t.Error("a missing file arrived")
	}
	s.WaitFor("text:Could not share gone.txt: no such file", 5*time.Second)
}

// TestPhoneTakesVideosAndDroppedFiles picks a video from the library and drops a picture of another app on an open conversation. Both wait in the message box.
func TestPhoneTakesVideosAndDroppedFiles(t *testing.T) {
	dir := t.TempDir()
	clip, photo := filepath.Join(dir, "clip.mov"), filepath.Join(dir, "photo.png")
	for _, p := range []string{clip, photo} {
		if err := os.WriteFile(p, []byte("content"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, _ := startLive(t, loginTurn(), PhoneView)
	var asked nsgotest.MediaPick
	s.PickMedia = func(r nsgotest.MediaPick) []core.File {
		asked = r
		return []core.File{{Path: clip, Temporary: true}}
	}
	s.Press("id:composer-add")
	s.WaitFor("id:composer-add-video", 3*time.Second)
	s.Press("id:composer-add-video")
	s.WaitUntil(3*time.Second, func() bool { return len(s.state.Chat.Uploads()) == 1 })
	if asked.Kind != core.MediaVideos || asked.Limit < 2 {
		t.Errorf("the library was asked for %+v, want several videos", asked)
	}
	s.DropFiles("id:session-conversation", "file://"+photo)
	s.WaitUntil(3*time.Second, func() bool { return len(s.state.Chat.Uploads()) == 2 })
	names := []string{s.state.Chat.Uploads()[0].Name, s.state.Chat.Uploads()[1].Name}
	if !slices.Equal(names, []string{"clip.mov", "photo.png"}) {
		t.Fatalf("waiting %v", names)
	}
	if s.Exists("id:thread-drop") {
		t.Error("the page still says that files can be dropped")
	}
}

// TestPhoneTakesFilesWithoutAPath picks a file in a browser, which names no path.
func TestPhoneTakesFilesWithoutAPath(t *testing.T) {
	s, _ := startLive(t, loginTurn(), PhoneView)
	s.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Name: "notes.txt", MIME: "text/plain", Size: 5, Opener: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("notes")), nil }}}
	}
	s.Press("id:composer-add")
	s.WaitFor("id:btn-attach-file", 3*time.Second)
	s.Press("id:btn-attach-file")
	s.WaitUntil(3*time.Second, func() bool { return len(s.FilePicks) == 1 })
	s.Settle()
	if ups := s.state.Chat.Uploads(); len(ups) != 1 || ups[0].Name != "notes.txt" {
		t.Fatalf("waiting %+v", ups)
	}
}
