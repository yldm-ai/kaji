//go:build !js

package session

import (
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A model can take a minute to write a long file, and its call only runs once the file is written. So the call's row opens with the first line, and the clients see the last lines of the text as they come. The row is saved without them: the finished call replaces it.

// What clients see of the text at once.
const (
	writtenTailLines = 12
	writtenTailBytes = 2400
)

// writtenCall is a call the model still writes.
type writtenCall struct {
	// secrets holds back what could be the start of a secret; nil without any.
	secrets *secrets.Stream
	tail    string
	lines   int
	// settled is set when the row has the whole call from before a daemon restart, or ended.
	settled bool
}

// add takes the next piece of the text.
func (c *writtenCall) add(text string) {
	if text == "" {
		return
	}
	c.lines += strings.Count(text, "\n")
	c.tail += text
	from := len(c.tail)
	for range writtenTailLines + 1 { // one more for the empty line after the last break
		from = strings.LastIndexByte(c.tail[:from], '\n')
		if from < 0 {
			break
		}
	}
	from = max(from+1, len(c.tail)-writtenTailBytes)
	for from < len(c.tail) && !utf8.RuneStart(c.tail[from]) {
		from++
	}
	c.tail = c.tail[from:]
}

// shown is what the clients see of the text so far.
func (c *writtenCall) shown() *protocol.ToolWriting {
	w := &protocol.ToolWriting{Tail: strings.Clone(c.tail), Lines: c.lines}
	if c.tail != "" && !strings.HasSuffix(c.tail, "\n") {
		w.Lines++
	}
	return w
}

func (s *managerSink) OnToolInput(callID, name string, detail *protocol.ToolCallDetail, text string) {
	s.markOutput()
	s.markToolUse()
	s.mu.Lock()
	defer s.mu.Unlock()
	if detail == nil || s.turnCut() {
		return
	}
	call := s.writing[callID]
	if call == nil {
		if s.tools[callID] != nil {
			return
		}
		opened := *s.red.RedactDetail(detail)
		opened.Writing = &protocol.ToolWriting{}
		row, err := s.openCallLocked(callID, name, &opened)
		if err != nil {
			return
		}
		call = &writtenCall{settled: row.Item.Detail == nil || row.Item.Detail.Writing == nil || !unfinishedTool(row.Item.ToolStatus)}
		if s.red != nil {
			call.secrets = s.red.NewStream()
		}
		if s.writing == nil {
			s.writing = map[string]*writtenCall{}
		}
		s.writing[callID], s.tools[callID] = call, &row
		s.thinking.calledTool()
		s.updateLastSeq(row.Sequence)
		s.noteCallLocked(row.Item)
	}
	if call.settled {
		return
	}
	if call.secrets != nil {
		text = call.secrets.Write(text)
	}
	call.add(text)
	// The clients may still read the detail they were sent last.
	row := *s.tools[callID]
	shown := *row.Item.Detail
	shown.Writing = call.shown()
	row.Item.Detail = &shown
	s.mgr.broadcastStream(protocol.SessionStreamEvent{Type: protocol.StreamTimeline, SessionID: s.sessionID, TurnID: s.turnID, Row: &row, Timestamp: time.Now().UTC()})
}

// writtenDetail is d of a call that is no longer written.
func writtenDetail(d *protocol.ToolCallDetail) *protocol.ToolCallDetail {
	if d == nil || d.Writing == nil {
		return d
	}
	out := *d
	out.Writing = nil
	return &out
}
