//go:build !js

package providers

import (
	"bytes"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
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

var (
	codexMetaOriginatorBytes = []byte(`"originator"`)
	codexMetaSourceBytes     = []byte(`"source"`)
	codexMetaCwdBytes        = []byte(`"cwd"`)
	codexMetaUserBytes       = []byte(`"user`)
)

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
		if !bytes.Contains(line, codexMetaOriginatorBytes) &&
			!bytes.Contains(line, codexMetaSourceBytes) &&
			(cwd != "" || !bytes.Contains(line, codexMetaCwdBytes)) &&
			(title != "" || !bytes.Contains(line, codexMetaUserBytes)) &&
			!bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
			continue
		}
		if bytes.Contains(trimmed, codexMetaOriginatorBytes) || bytes.Contains(trimmed, unicodeEscapeBytes) {
			if orig := gjson.GetBytes(trimmed, "payload.originator"); orig.Type == gjson.String && orig.Str == codexClientName {
				return "", "", true
			}
		}
		if bytes.Contains(trimmed, codexMetaSourceBytes) || bytes.Contains(trimmed, unicodeEscapeBytes) {
			if src := gjson.GetBytes(trimmed, "payload.source"); src.IsObject() && strings.Contains(src.Raw, `"subagent"`) {
				return "", "", true
			}
		}
		if cwd == "" && (bytes.Contains(trimmed, codexMetaCwdBytes) || bytes.Contains(trimmed, unicodeEscapeBytes)) {
			if c := gjson.GetBytes(trimmed, "cwd"); c.Type == gjson.String && c.Str != "" {
				cwd = c.Str
			} else if c := gjson.GetBytes(trimmed, "payload.cwd"); c.Type == gjson.String && c.Str != "" {
				cwd = c.Str
			}
		}
		if title == "" && (bytes.Contains(trimmed, codexMetaUserBytes) || bytes.Contains(trimmed, unicodeEscapeBytes)) {
			pType := gjson.GetBytes(trimmed, "payload.type").Str
			var text string
			if pType == "message" && gjson.GetBytes(trimmed, "payload.role").Str == "user" {
				text = extractTextBlocksResult(gjson.GetBytes(trimmed, "payload.content"), true)
				// The model's copy also has the project's instructions and the environment as messages of the user.
				if strings.HasPrefix(text, "# AGENTS.md") {
					text = ""
				}
			} else if pType == "user_message" {
				text = gjson.GetBytes(trimmed, "payload.message").Str
			}
			if text != "" {
				title = firstAsk(text)
			}
		}
	}
	return withoutExtendedPrefix(cwd), title, false
}

// firstAsk is text as a title, or "" for what an agent wrote in the user's place, which starts with a tag.
func firstAsk(text string) string {
	const maxRunes = 72
	// Skip leading whitespace before allocating or copying.
	i := 0
	for i < len(text) {
		c := text[i]
		if c < utf8.RuneSelf {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
				i++
				continue
			}
			break
		}
		r, sz := utf8.DecodeRuneInString(text[i:])
		if !unicode.IsSpace(r) {
			break
		}
		i += sz
	}
	if i >= len(text) || text[i] == '<' {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(text)-i, maxRunes+4))
	runes := 0
	inSpace := false
	for i < len(text) {
		var r rune
		var sz int
		if c := text[i]; c < utf8.RuneSelf {
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f' {
				inSpace = true
				i++
				continue
			}
			r, sz = rune(c), 1
		} else {
			r, sz = utf8.DecodeRuneInString(text[i:])
			if unicode.IsSpace(r) {
				inSpace = true
				i += sz
				continue
			}
		}
		if inSpace {
			if runes == maxRunes {
				b.WriteString("…")
				return b.String()
			}
			b.WriteByte(' ')
			runes++
			inSpace = false
		}
		if runes == maxRunes {
			b.WriteString("…")
			return b.String()
		}
		b.WriteString(text[i : i+sz])
		runes++
		i += sz
	}
	return b.String()
}
