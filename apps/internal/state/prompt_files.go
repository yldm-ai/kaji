package state

import (
	"cmp"
	"context"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Files of saved prompts: those that go along with a prompt from its file and picture fields, and the prompts themselves as files.

// PromptImport is prompt files that would take the place of prompts the host has.
type PromptImport struct {
	Files     []protocol.PromptFile
	Conflicts []string
}

// AttachFiles copies files to the workspace wsID for a field of the form that open returns. added runs on the graph goroutine with the path the field has for each one that arrived, while that form is still open.
func (p *PromptsState) AttachFiles(open func() *PromptForm, wsID string, field protocol.PromptField, files []CardFile, added func(path string)) {
	form := core.Untracked(p.app.Scope, open)
	if form == nil {
		return
	}
	ws := p.app.workspaceByID(wsID)
	if ws == nil {
		p.app.NotifyError(locales.SavedPromptNeedsWorkspace(p.app.Scope))
		return
	}
	var take []CardFile
	for _, f := range files {
		if name := path.Base(filepath.ToSlash(cmp.Or(f.Name, f.Path))); field.Type == protocol.PromptFieldImage && !namesPicture(name, f.MIME) {
			p.app.NotifyError(locales.SavedPromptNotPicture(p.app.Scope, name))
			continue
		}
		take = append(take, f)
	}
	host := p.app.ActiveHostID.GetUntracked()
	p.Sending.Update(func(names []string) []string {
		return append(slices.Clone(names), slices.Repeat([]string{field.Name}, len(take))...)
	})
	p.app.readFiles(take, func(name, mimeType string) (func([]byte) error, func([]byte) protocol.SessionAttachment) {
		rel := protocol.AttachmentUploadPath(uuid.NewString()[:8] + "-" + path.Base(filepath.ToSlash(name)))
		send, _ := p.app.uploadTo(host, ws.ProjectID, ws.Cwd, rel, name, mimeType)
		return send, func(data []byte) protocol.SessionAttachment {
			return attachmentFor(name, mimeType, JoinHostPath(ws.Cwd, rel), data)
		}
	}, func(att protocol.SessionAttachment, ok bool) {
		p.Sending.Update(func(names []string) []string {
			i := slices.Index(names, field.Name)
			return slices.Delete(slices.Clone(names), i, i+1)
		})
		if ok && core.Untracked(p.app.Scope, open) == form {
			p.sent[att.Path] = att
			added(att.Path)
		}
	})
}

// WorkspaceDir is the directory of the workspace id, "" for none.
func (p *PromptsState) WorkspaceDir(id string) string {
	if ws := p.app.workspaceByID(id); ws != nil {
		return ws.Cwd
	}
	return ""
}

// PasteField is the field that takes pasted files: for pictures the first picture field that is empty, or else any that takes them.
func (f PromptForm) PasteField(values map[string]string, files []CardFile) (protocol.PromptField, bool) {
	pictures := !slices.ContainsFunc(files, func(c CardFile) bool { return !namesPicture(cmp.Or(c.Name, c.Path), c.MIME) })
	var out protocol.PromptField
	rank := 0
	for _, field := range f.Prompt.Fields {
		n := 0
		switch {
		case field.Type == protocol.PromptFieldImage && pictures && values[field.Name] == "":
			n = 3
		case field.Type == protocol.PromptFieldImage && pictures:
			n = 2
		case field.Type == protocol.PromptFieldFile:
			n = 1
		}
		if n > rank {
			out, rank = field, n
		}
	}
	return out, rank > 0
}

// FieldFile is the file a field has the path at for.
func (p *PromptsState) FieldFile(at string) protocol.SessionAttachment {
	if att, ok := p.sent[at]; ok {
		return att
	}
	att := protocol.SessionAttachment{Type: "uploaded_file", Name: protocol.PromptFileName(at), Path: at}
	if namesPicture(att.Name, "") {
		att.Type = "image"
	}
	return att
}

// Export saves the prompt name as a file where the user chooses.
func (p *PromptsState) Export(name string) {
	cl := p.app.Client()
	if cl == nil {
		p.app.NotifyError(locales.DaemonNotConnected(p.app.Scope))
		return
	}
	wsID := p.app.SelectedWorkspaceID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		file, err := cl.ExportPrompt(ctx, name, wsID)
		p.app.Scope.Post(func() {
			if err != nil {
				p.app.NotifyError(err.Error())
				return
			}
			p.app.SaveHere(file.Name, []byte(file.Content))
		})
	}()
}

// ImportFiles adds prompt files the user picked to the host's prompts. It asks first when they would take the place of some.
func (p *PromptsState) ImportFiles(picked []CardFile) {
	if len(picked) == 0 {
		return
	}
	go func() {
		var files []protocol.PromptFile
		for _, f := range picked {
			name, _ := f.kind()
			size := f.size
			var err error
			if f.Path != "" {
				var info os.FileInfo
				if info, err = os.Stat(f.Path); err == nil {
					size = info.Size()
				}
			}
			var data []byte
			if err == nil && size <= protocol.PromptFileMaxBytes {
				data, err = f.read()
				size = int64(len(data))
			}
			if err != nil {
				p.app.Scope.Post(func() { p.app.NotifyError(err.Error()) })
				return
			}
			if size > protocol.PromptFileMaxBytes {
				p.app.Scope.Post(func() {
					p.app.NotifyError(locales.SavedPromptFileTooLarge(p.app.Scope, name, protocol.FormatBytes(protocol.PromptFileMaxBytes)))
				})
				return
			}
			files = append(files, protocol.PromptFile{Name: name, Content: string(data)})
		}
		p.app.Scope.Post(func() { p.importFiles(files, false) })
	}()
}

// ConfirmReplace runs the import waiting in Replacing.
func (p *PromptsState) ConfirmReplace() {
	in := p.Replacing.GetUntracked()
	p.Replacing.Set(nil)
	if in != nil {
		p.importFiles(in.Files, true)
	}
}

func (p *PromptsState) importFiles(files []protocol.PromptFile, replace bool) {
	cl := p.app.Client()
	if cl == nil {
		p.app.NotifyError(locales.DaemonNotConnected(p.app.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		resp, err := cl.ImportPrompts(ctx, files, replace)
		p.app.Scope.Post(func() {
			switch {
			case err != nil:
				p.app.NotifyError(locales.SavedPromptImportFailed(p.app.Scope, p.app.FailureReason(err)))
			case len(resp.Conflicts) > 0:
				p.Replacing.Set(&PromptImport{Files: files, Conflicts: resp.Conflicts})
			default:
				p.app.NotifyInfo(locales.SavedPromptImported(p.app.Scope, len(resp.Prompts)))
				p.Refresh()
			}
		})
	}()
}

// namesPicture reports whether a file is a picture by its type or, when that is not known, its name. Not every system knows the photos of a phone.
func namesPicture(name, mimeType string) bool {
	if mimeType == "" {
		mimeType = mime.TypeByExtension(path.Ext(name))
	}
	if strings.HasPrefix(strings.ToLower(mimeType), "image/") {
		return true
	}
	ext := strings.ToLower(path.Ext(name))
	return ext == ".heic" || ext == ".heif"
}
