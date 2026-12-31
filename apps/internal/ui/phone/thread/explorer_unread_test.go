//go:build !js

package thread

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/explorer"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestExplorerKeepsUnreadFoldersOpen opens a folder and has the host refuse to read it again: it stays open with what it showed and says so, until it is read on request, the host is back, or the folder above it no longer has it.
func TestExplorerKeepsUnreadFoldersOpen(t *testing.T) {
	s, host := startLive(t, nil, func(_ *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{explorer.View{App: app, FullWidth: true}}}
	})
	folder := func(name string) protocol.FileEntry { return protocol.FileEntry{Name: name, Path: name, IsDir: true} }
	var mu sync.Mutex
	lists := map[string][]protocol.FileEntry{"": {folder("docs"), folder("src")}, "docs": {{Name: "a.md", Path: "docs/a.md"}}, "src": {{Name: "b.go", Path: "src/b.go"}}}
	has := func(dir string, list []protocol.FileEntry) {
		mu.Lock()
		defer mu.Unlock()
		lists[dir] = list
	}
	host.answer(protocol.MsgFileListReq, func(data json.RawMessage) any {
		var req struct{ Path string }
		_ = json.Unmarshal(data, &req)
		mu.Lock()
		defer mu.Unlock()
		if list := lists[req.Path]; list != nil {
			return list
		}
		return nil
	})
	refresh := func() {
		s.Post(func() { s.state.WorkspaceFiles.Set([]protocol.FileEntry{folder("docs"), folder("src")}) })
	}
	online := func(status string) {
		s.Post(func() {
			*s.conn = status
			s.state.ConnStatus.Set(status)
		})
	}
	const unread = "id:explorer-unread"

	refresh()
	s.WaitFor("id:explorer-file-docs", 5*time.Second)
	s.Press("id:explorer-file-docs")
	s.Press("id:explorer-file-src")
	s.WaitFor("id:explorer-file-a.md", 5*time.Second)
	s.WaitFor("id:explorer-file-b.go", 5*time.Second)

	docs := lists["docs"]
	has("docs", nil)
	refresh()
	s.WaitFor(unread, 5*time.Second)
	if !s.Exists("id:explorer-file-a.md") {
		t.Fatal("the folder lost what it showed")
	}
	has("docs", docs)
	s.Press(unread)
	s.WaitForGone(unread, 5*time.Second)

	has("docs", nil)
	refresh()
	s.WaitFor(unread, 5*time.Second)
	online("reconnecting")
	s.Settle()
	if s.Exists(unread) || !s.Exists("id:explorer-file-a.md") {
		t.Fatal("a folder with entries should only show them while the host is away")
	}
	has("docs", append(docs, protocol.FileEntry{Name: "c.md", Path: "docs/c.md"}))
	online("connected")
	s.WaitFor("id:explorer-file-c.md", 5*time.Second)
	if s.Exists(unread) {
		t.Fatal("the folder was read once the host was back, and still says it was not")
	}

	has("docs", nil)
	refresh()
	s.WaitFor(unread, 5*time.Second)
	has("", []protocol.FileEntry{folder("src")})
	s.Press(unread)
	s.WaitForGone("id:explorer-file-docs", 5*time.Second)
	s.Settle()
	if s.Exists(unread) || s.Exists("id:explorer-file-a.md") || !s.Exists("id:explorer-file-b.go") {
		t.Fatal("only the deleted folder should go")
	}
}

// linkedFiles is a host with a link to a folder and one to nothing.
func linkedFiles(host *recordingHost) []protocol.FileEntry {
	root := []protocol.FileEntry{
		{Name: "shared", Path: "shared", IsDir: true, Link: protocol.FileLinkFollowed}, {Name: "src", Path: "src", IsDir: true},
		{Name: "gone", Path: "gone", Link: protocol.FileLinkMissing}, {Name: "secret", Path: "secret", Link: protocol.FileLinkRefused},
	}
	lists := map[string][]protocol.FileEntry{"": root, "shared": {{Name: "a.md", Path: "shared/a.md"}}, "src": {{Name: "b.go", Path: "src/b.go"}}}
	host.answer(protocol.MsgFileListReq, func(data json.RawMessage) any {
		var req struct{ Path string }
		_ = json.Unmarshal(data, &req)
		return lists[req.Path]
	})
	return root
}

// TestExplorerOpensALinkedFolder opens the folder behind a link, says of the other links why there is nothing to open, and leaves links closed when all folders are opened, as one may lead back up.
func TestExplorerOpensALinkedFolder(t *testing.T) {
	s, host := startLive(t, nil, func(_ *core.Scope, app *state.AppState) core.Node {
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{explorer.View{App: app, FullWidth: true}}}
	})
	root := linkedFiles(host)
	s.Post(func() { s.state.WorkspaceFiles.Set(root) })
	s.WaitFor("id:explorer-file-shared", 5*time.Second)
	for name, want := range map[string]string{"gone": "gone Broken link", "secret": "secret No access", "shared": "shared"} {
		if got := s.Find("id:explorer-file-" + name).Props.Label; got != want {
			t.Errorf("%s is called %q, want %q", name, got, want)
		}
	}
	s.Press("id:btn-explorer-expand")
	s.WaitFor("id:explorer-file-b.go", 5*time.Second)
	s.Settle()
	if s.Exists("id:explorer-file-a.md") {
		t.Error("opening all folders went through a link")
	}
	s.Press("id:explorer-file-shared")
	s.WaitFor("id:explorer-file-a.md", 5*time.Second)
}

// TestPhoneOpensALinkedFolder does it on the phone.
func TestPhoneOpensALinkedFolder(t *testing.T) {
	s, host := startLive(t, nil, pushed(phoneFilesPage))
	root := linkedFiles(host)
	s.Post(func() { s.state.WorkspaceFiles.Set(root) })
	s.WaitFor("id:explorer-entry-gone", 5*time.Second)
	for name, want := range map[string]string{"gone": "Broken link", "secret": "No access"} {
		if got := s.Find("id:explorer-entry-" + name).Props.Label; !strings.Contains(got, want) {
			t.Errorf("%s is called %q, want %q in it", name, got, want)
		}
	}
	s.Press("id:explorer-entry-shared")
	s.WaitFor("id:explorer-entry-a.md", 5*time.Second)
}
