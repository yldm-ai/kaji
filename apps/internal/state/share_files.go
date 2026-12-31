package state

import (
	"context"
	"path"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShareFiles hands files of the workspace to another app of this device, as copies their host sends. The system asks which app once all have come, and none goes when one is missing.
func (s *AppState) ShareFiles(files []protocol.FileEntry) {
	cl, ws := s.askedClient(), s.SelectedWorkspace()
	if cl == nil || ws == nil || len(files) == 0 {
		return
	}
	for _, e := range files {
		if e.Size > protocol.MaxFileDownloadBytes {
			s.NotifyError(locales.ExplorerSaveTooLarge(s.Scope, path.Base(e.Path), FormatBytes(uint64(e.Size)), FormatBytes(protocol.MaxFileDownloadBytes)))
			return
		}
	}
	s.NotifyInfo(locales.ExplorerShareDownloading(s.Scope, len(files)))
	cwd := ws.Cwd
	go func() {
		// Long enough for the largest file over a slow link.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		shared := make([]core.SharedFile, 0, len(files))
		var name string
		var err error
		for _, e := range files {
			var data []byte
			name = path.Base(e.Path)
			if data, err = cl.DownloadFile(ctx, cwd, e.Path); err != nil {
				break
			}
			if data == nil {
				data = []byte{}
			}
			shared = append(shared, core.SharedFile{Name: name, Data: data})
		}
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(locales.ExplorerShareFailed(s.Scope, name, s.FailureReason(err)))
				return
			}
			s.share(core.ShareOptions{Files: shared})
		})
	}()
}

// ShareText hands a text to another app of this device, without the access keys in it.
func (s *AppState) ShareText(text string) { s.share(core.ShareOptions{Text: protocol.MaskKeys(text)}) }

func (s *AppState) share(o core.ShareOptions) {
	s.Scope.Share(o, func(_ bool, err error) {
		if err != nil {
			s.NotifyError(err.Error())
		}
	})
}

// AttachWorkspaceFiles adds references to files already on the host. Use the same identity as removal and undo, including when a preview supplies an absolute path.
func (s *AppState) AttachWorkspaceFiles(files ...protocol.FileEntry) {
	ws := core.Untracked(s.Scope, s.SelectedWorkspace)
	prev := s.PendingAttachments.GetUntracked()
	seen := make(map[string]bool, len(prev)+len(files))
	for _, att := range prev {
		seen[AttachmentKey(att)] = true
	}
	next := slices.Clone(prev)
	for _, e := range files {
		full := e.Path
		if ws != nil {
			full = FullPath(*ws, e.Path)
		}
		if seen[full] {
			continue
		}
		seen[full] = true
		name := e.Name
		if name == "" {
			name = path.Base(e.Path)
		}
		next = append(next, protocol.SessionAttachment{Type: "file", Name: name, Path: full})
	}
	if len(next) != len(prev) {
		s.PendingAttachments.Set(next)
	}
	s.ActivePane.Set(PaneChat)
}

// AttachDropped attaches the files another app dropped on a conversation, and returns how many.
func (s *AppState) AttachDropped(uris []string) int {
	files := CardFilesAt(uris)
	s.AttachFiles(files)
	return len(files)
}
