//go:build !js

package state

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The browser gives a picked or dropped file without a path, to be read where it is. A card takes it as one from the disk, in the same order, and reads none that is too large to send.
func TestACardTakesFilesWithoutAPath(t *testing.T) {
	d, _ := startPairingDaemon(t)
	s, app := startPairingPhone(t)
	go s.ConnectHost(HostEntry{ID: "far", Name: "Build box", URL: d.WSURL()})
	app.WaitUntil(20*time.Second, func() bool { return s.ConnStatus.GetUntracked() == "connected" })
	project := t.TempDir()
	disk := filepath.Join(t.TempDir(), "disk.txt")
	if err := os.WriteFile(disk, []byte("disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	web := func(name, text string) core.File {
		return core.File{Name: name, MIME: "text/plain", Size: int64(len(text)), Opener: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }}
	}
	read := false
	huge := core.File{Name: "huge.mov", Size: FileUploadMaxBytes + 1, Opener: func() (io.ReadCloser, error) { read = true; return nil, io.ErrUnexpectedEOF }}
	var names, paths []string
	answers := 0
	app.Post(func() {
		s.Projects.Set([]protocol.Project{{ID: "p", Name: "p", Path: project}})
		s.Boards.ProjectID.Set("p")
		files := []CardFile{CardFileOf(web("one.txt", "first")), CardFileOf(core.File{Name: "disk.txt", Path: disk}), CardFileOf(huge), CardFileOf(web("two.txt", "second"))}
		s.Boards.AttachFiles(files, func(att protocol.SessionAttachment, ok bool) {
			answers++
			if ok {
				names, paths = append(names, att.Name), append(paths, att.Path)
			}
		})
	})
	app.WaitUntil(20*time.Second, func() bool { return answers == 4 })
	if got := strings.Join(names, " "); got != "one.txt disk.txt two.txt" {
		t.Fatalf("the card has %q", got)
	}
	for i, want := range []string{"first", "disk", "second"} {
		if got, err := os.ReadFile(paths[i]); err != nil || string(got) != want {
			t.Errorf("%s holds %q, %v", names[i], got, err)
		}
	}
	if read {
		t.Error("a file that is too large was read")
	}
}
