//go:build !js

package prompts

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Export writes a prompt the workspace can use as a file, in the format of a repository's .kaji/prompts.
func (l *Library) Export(req protocol.PromptExportRequest) (protocol.PromptFile, error) {
	ws, err := l.Workspace(req.WorkspaceID)
	if err != nil {
		return protocol.PromptFile{}, err
	}
	p, err := l.Resolve(ws, req.Name)
	if err != nil {
		return protocol.PromptFile{}, err
	}
	content, err := FormatFile(p)
	if err != nil {
		return protocol.PromptFile{}, err
	}
	return protocol.PromptFile{Name: p.Name + ".md", Content: string(content)}, nil
}

// Import saves prompt files in the daemon's library, all of them or, when one cannot be read, none. Without req.Replace it only names the prompts of this host and the built-in ones that they would take the place of, if there are any.
func (l *Library) Import(req protocol.PromptImportRequest) (protocol.PromptImportResponse, error) {
	if len(req.Files) == 0 {
		return protocol.PromptImportResponse{}, errors.New("no prompt file to import")
	}
	if len(req.Files) > protocol.PromptImportMax {
		return protocol.PromptImportResponse{}, fmt.Errorf("%d prompt files, more than %d", len(req.Files), protocol.PromptImportMax)
	}
	var list []protocol.SavedPrompt
	from := map[string]string{}
	var problems []error
	for _, f := range req.Files {
		p, err := readImport(f)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		if other, ok := from[p.Name]; ok {
			problems = append(problems, fmt.Errorf("%s and %s are both the prompt %s", other, f.Name, p.Name))
			continue
		}
		from[p.Name] = f.Name
		list = append(list, p)
	}
	if len(problems) > 0 {
		return protocol.PromptImportResponse{}, errors.Join(problems...)
	}
	if !req.Replace {
		have, _, err := l.List(nil)
		if err != nil {
			return protocol.PromptImportResponse{}, err
		}
		var conflicts []string
		for _, p := range list {
			if slices.ContainsFunc(have, func(h protocol.SavedPrompt) bool { return h.Name == p.Name }) {
				conflicts = append(conflicts, p.Name)
			}
		}
		if len(conflicts) > 0 {
			return protocol.PromptImportResponse{Conflicts: conflicts}, nil
		}
	}
	var resp protocol.PromptImportResponse
	for _, p := range list {
		saved, err := l.Save(p)
		if err != nil {
			return resp, fmt.Errorf("%s: %w", from[p.Name], err)
		}
		resp.Prompts = append(resp.Prompts, saved)
	}
	return resp, nil
}

func readImport(f protocol.PromptFile) (protocol.SavedPrompt, error) {
	if len(f.Content) > maxPromptFileBytes {
		return protocol.SavedPrompt{}, fmt.Errorf("%s is larger than %d bytes", f.Name, maxPromptFileBytes)
	}
	title := f.Name
	if ext := len(title) - len(".md"); ext > 0 && strings.EqualFold(title[ext:], ".md") {
		title = title[:ext]
	}
	name := protocol.PromptNameOf(title)
	if name == "" {
		return protocol.SavedPrompt{}, fmt.Errorf("%s: a prompt file is named after its prompt, with letters a to z, digits and dashes", f.Name)
	}
	p, err := parsePromptFile(name, []byte(f.Content), protocol.PromptScopeDaemon, f.Name)
	if err != nil {
		return protocol.SavedPrompt{}, err
	}
	if err := check(p); err != nil {
		return protocol.SavedPrompt{}, fmt.Errorf("%s: %w", f.Name, err)
	}
	return p, nil
}
