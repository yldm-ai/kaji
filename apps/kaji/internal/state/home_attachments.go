package state

import (
	"context"
	"errors"
	"mime"
	"path/filepath"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func (h *HomeState) HasUnassigned() bool {
	return h.Project() != nil && h.dispatches.Get().Drafts[homeKey(h.app.ActiveHostID.Get(), nil)] != ""
}

// CarryUnassigned appends only on explicit request when a destination already has text.
func (h *HomeState) CarryUnassigned() { h.carryUnassigned(true) }

func (h *HomeState) carryUnassigned(merge bool) {
	if !h.HasUnassigned() {
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	src, dst := homeKey(host, nil), homeKey(host, h.Project())
	b := h.dispatches.GetUntracked().copy()
	if b.Drafts[dst] != "" || len(b.Attachments[dst]) > 0 {
		if !merge {
			return
		}
		if b.Drafts[dst] != "" {
			b.Drafts[dst] += "\n"
		}
	}
	b.Drafts[dst] += b.Drafts[src]
	b.Selected[host] = h.Project().ID
	delete(b.Drafts, src)
	h.save(b)
}

func (h *HomeState) Attachments() []protocol.SessionAttachment {
	return h.dispatches.Get().Attachments[homeKey(h.app.ActiveHostID.Get(), h.Project())]
}

// Uploading reports whether a file has not arrived in the task's draft, also one that failed (tracked).
func (h *HomeState) Uploading() bool { return len(h.Uploads()) > 0 }

// Uploads are the files that have not arrived in the task's draft (tracked).
func (h *HomeState) Uploads() []ComposerUpload {
	return h.app.Chat.filterUploads(h.app.Chat.uploads.Get(), homeUploadKey(homeKey(h.app.ActiveHostID.Get(), h.Project())))
}

// homeUploadKey names Home's draft key among the drafts of the conversations.
func homeUploadKey(key string) string { return "home:" + key }

func (h *HomeState) addAttachment(key string, att protocol.SessionAttachment) {
	b := h.dispatches.GetUntracked().copy()
	b.Attachments[key] = append(slices.Clone(b.Attachments[key]), att)
	h.save(b)
}

func (h *HomeState) RemoveAttachment(att protocol.SessionAttachment) {
	h.Undo().note(att)
	key := homeKey(h.app.ActiveHostID.Get(), h.Project())
	b := h.dispatches.GetUntracked().copy()
	b.Attachments[key] = slices.DeleteFunc(slices.Clone(b.Attachments[key]), func(a protocol.SessionAttachment) bool { return a == att })
	h.save(b)
}

func (h *HomeState) Paste(p core.PasteEvent) {
	for _, f := range p.Files {
		if len(f.Data) > 0 {
			h.upload(pastedFileName(f), f.MIME, slices.Clone(f.Data), "")
		}
	}
	h.DropFiles(p.URIs)
}

func (h *HomeState) DropFiles(uris []string) {
	for _, uri := range uris {
		if f, err := core.FileFromURL(uri); err == nil && f.Path != "" {
			h.AttachFile(f.Path)
		}
	}
}

// AttachFile sends the file at path with the task.
func (h *HomeState) AttachFile(path string) {
	if h.app.checkUploadSize(path) {
		h.upload(filepath.Base(path), mime.TypeByExtension(filepath.Ext(path)), nil, path)
	}
}

func (h *HomeState) upload(name, mimeType string, data []byte, local string) {
	p := h.Project()
	if p == nil {
		h.app.NotifyError(locales.HomeProject(h.app.Scope))
		return
	}
	if len(data) > FileUploadMaxBytes {
		h.app.NotifyError(locales.ComposerAttachmentTooLarge(h.app.Scope, name, formatMegabytes(FileUploadMaxBytes)))
		return
	}
	host := h.app.ActiveHostID.GetUntracked()
	key := homeKey(host, p)
	h.project.Set(p.ID)
	h.interaction++
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	send, attachment := h.app.projectUpload(host, *p, name, mimeType)
	h.app.trackUpload(homeUploadKey(key), name, mimeType, data, local, func() (func([]byte) error, error) { return send, nil }, func(_ string, data []byte) {
		h.addAttachment(key, attachment(data))
	})
}

// projectUpload copies a file to the uploads of project p on the computer host, for work that has no working directory yet: send copies what the file holds, and attachment refers to the copy.
func (s *AppState) projectUpload(host string, p protocol.Project, name, mimeType string) (send func([]byte) error, attachment func([]byte) protocol.SessionAttachment) {
	// Keep the original name for display, but never overwrite another draft's bytes.
	return s.uploadTo(host, p.ID, p.Path, protocol.AttachmentUploadPath(uuid.NewString()+"-"+filepath.Base(name)), name, mimeType)
}

// uploadTo copies a file to rel in the directory dir of a project on the computer host, as projectUpload does.
func (s *AppState) uploadTo(host, projectID, dir, rel, name, mimeType string) (send func([]byte) error, attachment func([]byte) protocol.SessionAttachment) {
	limit := locales.ComposerAttachmentTooLarge(s.Scope, name, formatMegabytes(FileUploadMaxBytes))
	call := s.callFor(host, projectID)
	send = func(data []byte) error {
		if len(data) > FileUploadMaxBytes {
			return errors.New(limit)
		}
		return call(30*time.Second, func(ctx context.Context, cl *client.Client) error {
			return cl.UploadFile(ctx, dir, rel, mimeType, data)
		})
	}
	return send, func(data []byte) protocol.SessionAttachment {
		// A worktree or arena lane has a different working directory. Reference the host's project upload by its full path.
		att := attachmentFor(name, mimeType, JoinHostPath(dir, rel), data)
		att.Data = ""
		return att
	}
}
