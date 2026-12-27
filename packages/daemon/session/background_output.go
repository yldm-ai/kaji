//go:build !js

package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// backgroundOutputBytes is how much of the end of an output is read.
const backgroundOutputBytes = 32 << 10

// BackgroundWorkOutput reads the end of what a background work item has written so far.
func (m *Manager) BackgroundWorkOutput(req protocol.BackgroundWorkOutputRequest) (protocol.BackgroundWorkOutputResponse, error) {
	var out protocol.BackgroundWorkOutputResponse
	snap, ok := m.Get(req.SessionID)
	if !ok {
		return out, fmt.Errorf("session %q not found", req.SessionID)
	}
	m.bg.mu.Lock()
	path := m.bg.outputs[req.SessionID][req.ItemID]
	m.bg.mu.Unlock()
	if path == "" {
		return out, errors.New("this background work has no output to read, or it has ended")
	}
	raw, cut, err := readFileEnd(path, backgroundOutputBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// The command has not written anything yet.
			return out, nil
		}
		return out, err
	}
	red := m.redactorFor(snap.WorkspaceID)
	if cut {
		// What is read may begin in the middle of a secret and of a line.
		raw = raw[red.CutTail(raw):]
		if _, rest, whole := strings.Cut(raw, "\n"); whole {
			raw = rest
		}
	}
	return protocol.BackgroundWorkOutputResponse{Output: shownOutput(red.Redact(raw)), Cut: cut}, nil
}

// readFileEnd reads up to limit bytes from the end of the regular file at path. cut says that there is more before them.
func readFileEnd(path string, limit int64) (text string, cut bool, err error) {
	// A link or a pipe is not what a background command writes to.
	if info, err := os.Lstat(path); err != nil {
		return "", false, err
	} else if !info.Mode().IsRegular() {
		return "", false, errors.New("the output of this background work is not a file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	from := max(info.Size()-limit, 0)
	raw, err := io.ReadAll(io.NewSectionReader(f, from, limit))
	return string(raw), from > 0, err
}

// shownOutput is text without escape codes, with only the last state of a line that was written over, as progress bars do.
func shownOutput(text string) string {
	text = ansi.Strip(strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\r\n", "\n"))
	if !strings.Contains(text, "\r") {
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		lines[i] = line[strings.LastIndexByte(line, '\r')+1:]
	}
	return strings.Join(lines, "\n")
}
