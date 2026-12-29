//go:build !js

package prompts

import (
	"errors"
	"fmt"
	"maps"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// takeFiles finds the files of p's file and image fields for a checkout at cwd of ws, and returns the values with their paths as the agent finds them and the files as attachments. A file outside the checkout and the workspace is refused, so that a prompt does not take along whatever this computer has.
func takeFiles(p protocol.SavedPrompt, values map[string]string, ws *protocol.Workspace, cwd string) (map[string]string, []protocol.SessionAttachment, error) {
	roots := []string{cwd}
	if ws != nil {
		roots = append(roots, ws.Cwd)
	}
	var out []protocol.SessionAttachment
	taken := map[string]bool{}
	cloned := false
	for _, f := range p.Fields {
		paths := protocol.PromptFieldPaths(values[f.Name])
		if !f.TakesFiles() || len(paths) == 0 {
			continue
		}
		if cwd == "" {
			return nil, nil, fmt.Errorf("field %s: a file needs a workspace", f.Name)
		}
		for i, path := range paths {
			full, err := fileIn(roots, path)
			if err != nil {
				return nil, nil, fmt.Errorf("field %s: %w", f.Name, err)
			}
			kind := fileType(full)
			if f.Type == protocol.PromptFieldImage && !strings.HasPrefix(kind, "image/") {
				return nil, nil, fmt.Errorf("field %s: %q is not a picture", f.Name, path)
			}
			paths[i] = full
			if rel, err := filepath.Rel(cwd, full); err == nil && filepath.IsLocal(rel) {
				paths[i] = filepath.ToSlash(rel)
			}
			if taken[full] {
				continue
			}
			taken[full] = true
			att := protocol.SessionAttachment{Type: "uploaded_file", Name: shownName(full), Path: full, MimeType: kind}
			if strings.HasPrefix(kind, "image/") {
				att.Type = "image"
			}
			if out = append(out, att); len(out) > protocol.PromptFilesMax {
				return nil, nil, fmt.Errorf("a prompt takes at most %d files", protocol.PromptFilesMax)
			}
		}
		if !cloned {
			values, cloned = maps.Clone(values), true
		}
		values[f.Name] = strings.Join(paths, "\n")
	}
	return values, out, nil
}

// fileIn is the file at path inside one of roots, relative to the first of them or absolute.
func fileIn(roots []string, path string) (string, error) {
	full := filepath.FromSlash(path)
	if !filepath.IsAbs(full) {
		full = filepath.Join(roots[0], full)
	}
	inside := false
	for _, root := range roots {
		rel, err := filepath.Rel(root, full)
		inside = inside || err == nil && filepath.IsLocal(rel)
	}
	if !inside {
		return "", fmt.Errorf("%q is outside the workspace", path)
	}
	// A link in the workspace can lead out of it.
	root, _, err := realpath.OpenIn(full, roots...)
	if err != nil {
		return "", fmt.Errorf("%q is outside the workspace: %w", path, err)
	}
	_ = root.Close()
	info, err := os.Stat(full)
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("there is no file %q", path)
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a file", path)
	}
	return filepath.Clean(full), nil
}

// uploadMark is what the app and the command line put before the name of an uploaded file, so that files of one name do not replace each other.
var uploadMark = regexp.MustCompile(`^([0-9a-f]{8}|[0-9a-f]{12})-(.)`)

// shownName is the name a file is attached under: its own, and that of an upload as it was before it was sent.
func shownName(path string) string {
	name := filepath.Base(path)
	if strings.HasSuffix(filepath.ToSlash(filepath.Dir(path)), "/"+protocol.AttachmentUploadDir) {
		name = uploadMark.ReplaceAllString(name, "$2")
	}
	return name
}

// fileType is the media type of a file by its name. Not every system knows the photos of a phone.
func fileType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".heic", ".heif":
		return "image/" + ext[1:]
	}
	kind, _, _ := strings.Cut(mime.TypeByExtension(ext), ";")
	if kind = strings.TrimSpace(kind); kind != "" {
		return kind
	}
	return "application/octet-stream"
}
