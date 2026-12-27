//go:build !js

package providers

import (
	"encoding/json"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// pastSessionLimit is how many conversations an agent lists for the import, newest first.
	pastSessionLimit = 100
	// pastSessionHeadLines is how far into a file the first message of the user is looked for, behind what the agent writes ahead of it.
	pastSessionHeadLines = 60
)

type pastSessionFile struct {
	path, id string
	updated  time.Time
}

// newestPastSessions reads the files from the newest on until the list is full; read says whether a file holds a conversation of the user.
func newestPastSessions(files []pastSessionFile, read func(pastSessionFile) (protocol.ProviderSessionSummary, bool)) []protocol.ProviderSessionSummary {
	slices.SortFunc(files, func(a, b pastSessionFile) int { return b.updated.Compare(a.updated) })
	var out []protocol.ProviderSessionSummary
	for _, f := range files {
		if len(out) == pastSessionLimit {
			break
		}
		if s, ok := read(f); ok {
			s.ProviderSessionID, s.UpdatedAt = f.id, f.updated.UTC()
			out = append(out, s)
		}
	}
	return out
}

// sameFolder reports whether a conversation begun in dir belongs to want; "" stands for any folder.
func sameFolder(dir, want string) bool {
	if want == "" {
		return true
	}
	if isWindowsFolder(dir) && isWindowsFolder(want) {
		return strings.EqualFold(cleanWindowsFolder(dir), cleanWindowsFolder(want))
	}
	return filepath.Clean(dir) == filepath.Clean(want)
}

// isWindowsFolder goes by the path itself: a drive or a share.
func isWindowsFolder(dir string) bool {
	return len(dir) > 2 && dir[1] == ':' && (dir[2] == '\\' || dir[2] == '/') || strings.HasPrefix(dir, `\\`)
}

// cleanWindowsFolder is dir without the differences that mean nothing there, except for its letter case.
func cleanWindowsFolder(dir string) string {
	return path.Clean(strings.ReplaceAll(dir, `\`, "/"))
}

// readCodexSessionMeta reads where a rollout file's thread runs and what the user asked first. byKaji is set for a thread Kaji started or another thread did, which nobody began in Codex.
func readCodexSessionMeta(path string) (cwd, title string, byKaji bool) {
	f, err := openCodexRollout(path)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	lines := 0
	// A picture in the first message makes a line of megabytes.
	for line := range stdiorpc.NewLineReader(f).Lines() {
		if lines++; lines > pastSessionHeadLines || cwd != "" && title != "" {
			break
		}
		var row struct {
			Cwd     string `json:"cwd"`
			Payload struct {
				Type       string          `json:"type"`
				Role       string          `json:"role"`
				Cwd        string          `json:"cwd"`
				Message    string          `json:"message"`
				Content    json.RawMessage `json:"content"`
				Originator string          `json:"originator"`
				Source     json.RawMessage `json:"source"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &row) != nil {
			continue
		}
		p := row.Payload
		if p.Originator == codexClientName || strings.HasPrefix(string(p.Source), "{") && strings.Contains(string(p.Source), `"subagent"`) {
			return "", "", true
		}
		if cwd == "" {
			cwd = row.Cwd
		}
		if cwd == "" {
			cwd = p.Cwd
		}
		text := p.Message
		if p.Type == "message" && p.Role == "user" {
			text = extractCodexMessageContentRaw(p.Content)
			// The model's copy also has the project's instructions and the environment as messages of the user.
			if strings.HasPrefix(text, "# AGENTS.md") {
				text = ""
			}
		} else if p.Type != "user_message" {
			text = ""
		}
		if title == "" {
			title = firstAsk(text)
		}
	}
	return withoutExtendedPrefix(cwd), title, false
}

// firstAsk is text as a title, or "" for what an agent wrote in the user's place, which starts with a tag.
func firstAsk(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if strings.HasPrefix(text, "<") {
		return ""
	}
	return sessionTitle(text)
}
