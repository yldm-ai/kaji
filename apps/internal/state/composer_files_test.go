//go:build !js

package state

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestComposersTakeFilesWithoutAPath gives files of the browser and of the disk to the message box, the split's and the start page. What arrives is what they hold, and one that is larger than it said is not sent.
func TestComposersTakeFilesWithoutAPath(t *testing.T) {
	d, _ := startPairingDaemon(t)
	s, app := startAwayPhone(t)
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" && s.Home.directoryReady.GetUntracked() })
	folder := t.TempDir()
	disk := filepath.Join(t.TempDir(), "disk.txt")
	if err := os.WriteFile(disk, []byte("disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	read := false
	files := CardFilesOf([]core.File{
		browserFile("one.txt", "first"),
		{Name: "disk.txt", Path: disk},
		{Name: "huge.mov", Size: FileUploadMaxBytes + 1, Opener: func() (io.ReadCloser, error) { read = true; return nil, io.ErrUnexpectedEOF }},
		browserFile("two.txt", "second"),
	})
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "p", Path: folder}})
		s.Workspaces.Set([]protocol.Workspace{{ID: "w", ProjectID: "p", Cwd: folder}})
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Cwd: folder}, {ID: "b", WorkspaceID: "w", Cwd: folder}})
		s.SelectedWorkspaceID.Set("w")
		s.SelectedSessionID.Set("a")
		s.SplitSessionID.Set("b")
		s.SplitPane.Set(PaneSessionChat)
		s.Home.SetProject("p")
	})
	app.Settle()
	for _, place := range []struct {
		name   string
		attach func([]CardFile)
		has    func() []protocol.SessionAttachment
	}{
		{"message box", s.AttachFiles, s.PendingAttachments.GetUntracked},
		{"split", s.AttachSplitFiles, s.SplitAttachments.GetUntracked},
		{"start page", s.Home.AttachFiles, s.Home.Attachments},
	} {
		app.Post(func() { place.attach(files) })
		app.Settle()
		// Every upload has arrived or failed once none is under way.
		for end := time.Now().Add(20 * time.Second); time.Now().Before(end) && slices.ContainsFunc(s.Chat.uploads.GetUntracked(), func(up ComposerUpload) bool { return up.Error == "" }); app.Settle() {
			time.Sleep(10 * time.Millisecond)
		}
		got := place.has()
		var names []string
		for _, att := range got {
			names = append(names, att.Name)
		}
		if !slices.Equal(names, []string{"one.txt", "disk.txt", "two.txt"}) {
			t.Errorf("%s: the files are %q", place.name, names)
			for _, up := range s.Chat.uploads.GetUntracked() {
				t.Errorf("%s: %s did not arrive in %q: %q", place.name, up.Name, up.key, up.Error)
			}
			continue
		}
		for i, want := range []string{"first", "disk", "second"} {
			at := got[i].Path
			if !filepath.IsAbs(at) {
				at = filepath.Join(folder, filepath.FromSlash(at))
			}
			if b, err := os.ReadFile(at); err != nil || string(b) != want {
				t.Errorf("%s: %s holds %q, %v", place.name, names[i], b, err)
			}
		}
	}
	if read {
		t.Error("a file that is too large was read")
	}
	grown := CardFileOf(core.File{Name: "grown.bin", Size: 1, Opener: func() (io.ReadCloser, error) {
		return io.NopCloser(io.LimitReader(zeros{}, FileUploadMaxBytes+10)), nil
	}})
	app.Post(func() { s.AttachFiles([]CardFile{grown}) })
	app.WaitUntil(20*time.Second, func() bool {
		ups := s.Chat.Uploads()
		return len(ups) == 1 && ups[0].Error != ""
	})
	if n := len(s.PendingAttachments.GetUntracked()); n != 3 {
		t.Errorf("the message has %d files", n)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
