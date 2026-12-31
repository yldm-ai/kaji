//go:build !js

package thread

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneFoldersKeepTheirPlace opens a folder and a file from far down a long folder: the other folder starts at its top, and the first one is where it was left.
func TestPhoneFoldersKeepTheirPlace(t *testing.T) {
	var shown *core.Signal[bool]
	s, host := startLive(t, nil, pushed(func(cx *core.Scope, app *state.AppState) core.Node {
		shown = core.NewSignal(cx, false)
		return core.Show{When: shown.Get, Then: func(cx *core.Scope) core.Node { return phoneFilesPage(cx, app) }}
	}))
	host.answer(protocol.MsgFileListReq, func(data json.RawMessage) any {
		var req struct{ Path string }
		_ = json.Unmarshal(data, &req)
		var out []protocol.FileEntry
		for i := range 60 {
			name := fmt.Sprintf("d%02d", i)
			if req.Path != "" {
				name = "in-" + name
			}
			out = append(out, protocol.FileEntry{Name: name, Path: req.Path + "/" + name, IsDir: i < 40})
		}
		if req.Path == "" {
			for i := range out {
				out[i].Path = out[i].Name
			}
		}
		return out
	})
	host.answer(protocol.MsgFileReadReq, protocol.FileReadResponse{Path: "d45", Content: "one\n"})
	const list = "id:explorer-files"
	y := func() core.Points { return s.Find(list).Offset.Y }
	shown.Set(true)
	s.WaitFor("id:explorer-entry-d59", 5*time.Second)
	s.ScrollTo(list, core.Point{Y: 1500})
	s.Settle()

	s.Press("id:explorer-entry-d35")
	s.WaitFor("id:explorer-entry-in-d59", 5*time.Second)
	s.Settle()
	if got := y(); got > 1 {
		t.Errorf("the folder opens %v down", got)
	}
	s.Press("id:btn-mobile-back")
	s.WaitFor("id:explorer-entry-d35", 5*time.Second)
	s.Settle()
	if got := y(); got < 1490 || got > 1510 {
		t.Errorf("back from the folder the list is at %v, want 1500", got)
	}

	s.ScrollTo(list, core.Point{Y: 1800})
	s.Settle()
	s.Press("id:explorer-entry-d45")
	s.WaitFor("id:editor-more", 5*time.Second)
	s.Press("id:btn-mobile-back")
	s.WaitFor("id:explorer-entry-d45", 5*time.Second)
	s.Settle()
	if got := y(); got < 1790 || got > 1810 {
		t.Errorf("back from the file the list is at %v, want 1800", got)
	}
}

// TestPhoneSwipesPastAFileListedTwice swipes through a diff whose middle file has staged and unstaged changes.
func TestPhoneSwipesPastAFileListedTwice(t *testing.T) {
	var c *phoneChanges
	s, _ := startLive(t, nil, func(cx *core.Scope, app *state.AppState) core.Node {
		c = newPhoneChanges(cx, app)
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{c.render(cx)}}
	})
	staged := goFile("b.go")
	staged.Staged = true
	s.showFiles("a.go", goFile("a.go"), staged, goFile("b.go"), goFile("c.go"))
	for i, step := range []struct {
		by   int
		want string
	}{{1, "b.go"}, {1, "b.go"}, {1, "c.go"}, {1, "c.go"}, {-1, "b.go"}, {-1, "b.go"}, {-1, "a.go"}, {-1, "a.go"}} {
		s.Post(func() { c.step(step.by) })
		s.Settle()
		if got := s.state.SelectedDiffPath.GetUntracked(); got != step.want {
			t.Fatalf("step %d shows %s, want %s", i, got, step.want)
		}
	}
}

func TestAttachmentOfAWindowsComputerGoesByItsFile(t *testing.T) {
	if got, _ := attachmentWords(protocol.SessionAttachment{Type: "uploaded_file", Path: `C:\src\app\notes.txt`}); got != "notes.txt" {
		t.Errorf("the attachment is called %q", got)
	}
}
