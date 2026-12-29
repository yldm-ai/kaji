//go:build !js

package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// backgroundOutputBytes is how much of the end of an output is read.
const backgroundOutputBytes = 32 << 10

var bgOutputReadPool = sync.Pool{
	New: func() any {
		b := make([]byte, backgroundOutputBytes)
		return &b
	},
}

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
	size := info.Size()
	from := max(size-limit, 0)
	toRead := size - from
	if toRead <= 0 {
		return "", from > 0, nil
	}
	var (
		raw []byte
		bp  *[]byte
	)
	if toRead <= backgroundOutputBytes {
		bp = bgOutputReadPool.Get().(*[]byte)
		raw = (*bp)[:toRead]
		defer bgOutputReadPool.Put(bp)
	} else {
		raw = make([]byte, toRead)
	}
	n := 0
	for n < len(raw) {
		nr, rerr := f.ReadAt(raw[n:], from+int64(n))
		n += nr
		if rerr != nil {
			if !errors.Is(rerr, io.EOF) {
				err = rerr
			}
			break
		}
		if nr == 0 {
			break
		}
	}
	return string(raw[:n]), from > 0, err
}

func mayContainANSI(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x1b || c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			return true
		}
	}
	return false
}

// shownOutput is text without escape codes, with only the last state of a line that was written over, as progress bars do.
func shownOutput(text string) string {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "")
	}
	if mayContainANSI(text) {
		text = ansi.Strip(text)
	}
	if strings.IndexByte(text, '\r') < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for {
		nl := strings.IndexByte(text, '\n')
		var line string
		if nl >= 0 {
			line = text[:nl]
		} else {
			line = text
		}
		line = strings.TrimRight(line, "\r")
		if cr := strings.LastIndexByte(line, '\r'); cr >= 0 {
			line = line[cr+1:]
		}
		b.WriteString(line)
		if nl < 0 {
			break
		}
		b.WriteByte('\n')
		text = text[nl+1:]
	}
	return b.String()
}
