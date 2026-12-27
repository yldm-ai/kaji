//go:build !js

package providers

import (
	"bytes"
	"encoding/json/jsontext"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolInputSink is implemented by sinks that show the text a call writes into a file while the model still writes the call. It is optional so existing sinks keep compiling.
type ToolInputSink interface {
	// OnToolInput adds text to what call callID is going to write. The first one opens the call. OnToolCallStart follows with the whole input, or OnToolCallUpdate when the model never finished it.
	OnToolInput(callID, name string, detail *protocol.ToolCallDetail, text string)
}

// claudeInputPace is how often the input of a call is read while the model writes it.
var claudeInputPace = 200 * time.Millisecond

// claudeWrites names the input of Claude Code's tools that holds the text for a file.
var claudeWrites = map[string]string{"Write": "content", "Edit": "new_string"}

// claudeLiveTool is a call whose input the model still writes.
type claudeLiveTool struct {
	index    int
	id, name string
	input    []byte
	read     time.Time
	// opened says that the sink shows the call, with the first given bytes of its text.
	opened bool
	given  int
}

// startTool follows the input of a call that writes a file.
func (l *claudeLiveMessage) startTool(index int, id, name string) {
	if id != "" && claudeWrites[name] != "" {
		l.tools = append(l.tools, &claudeLiveTool{index: index, id: id, name: name})
	}
}

// addInput takes the next piece of the input of the call at index and passes on what it adds to the text for the file.
func (l *claudeLiveMessage) addInput(turn *claudeTurn, index int, piece string) {
	i := slices.IndexFunc(l.tools, func(t *claudeLiveTool) bool { return t.index == index })
	if i < 0 || turn == nil {
		return
	}
	t := l.tools[i]
	t.input = append(t.input, piece...)
	live, ok := turn.sink.(ToolInputSink)
	if !ok || time.Since(t.read) < claudeInputPace {
		return
	}
	t.read = time.Now()
	path, text := partialWrite(t.input, claudeWrites[t.name])
	if path == "" || t.opened && len(text) <= t.given {
		return
	}
	detail := normalizeToolDetail(t.name, map[string]any{"file_path": path})
	detail.RawInput = nil
	live.OnToolInput(t.id, t.name, detail, text[t.given:])
	t.opened, t.given = true, len(text)
}

// finishTool forgets the call id, whose complete frame came.
func (l *claudeLiveMessage) finishTool(id string) {
	l.tools = slices.DeleteFunc(l.tools, func(t *claudeLiveTool) bool { return t.id == id })
}

// dropTools ends the calls the model never finished, as when Claude Code asks it again.
func (l *claudeLiveMessage) dropTools(turn *claudeTurn) {
	for _, t := range l.tools {
		if t.opened && turn != nil {
			turn.sink.OnToolCallUpdate(t.id, protocol.ToolCallCanceled, nil)
		}
	}
	l.tools = nil
}

// partialWrite returns the file and the text in field out of the beginning of a JSON object. The path is "" until it is there as a whole; the text is what has come of it.
func partialWrite(input []byte, field string) (path, text string) {
	dec := jsontext.NewDecoder(bytes.NewReader(input))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != jsontext.KindBeginObject {
		return "", ""
	}
	for {
		name, err := dec.ReadToken()
		if err != nil || name.Kind() != jsontext.KindString {
			return path, text
		}
		key, from := name.String(), dec.InputOffset()
		value, err := dec.ReadValue()
		if err != nil {
			if key == field {
				text = partialString(input[from:])
			}
			return path, text
		}
		if value.Kind() != jsontext.KindString {
			continue
		}
		whole, err := jsontext.AppendUnquote(nil, value)
		if err != nil {
			return path, text
		}
		switch key {
		case "file_path":
			path = string(whole)
		case field:
			text = string(whole)
		}
	}
}

// longestEscape is the length of a character that JSON writes as two halves.
const longestEscape = len(`\ud83d\ude00`)

// partialString reads the beginning of a JSON string that follows the name of its field. An escape that is not there as a whole is left out.
func partialString(rest []byte) string {
	_, rest, ok := bytes.Cut(rest, []byte{'"'})
	if !ok {
		return ""
	}
	quoted := make([]byte, 0, len(rest)+2)
	quoted = append(append(quoted, '"'), rest...)
	for cut := 0; cut < longestEscape && cut <= len(rest); cut++ {
		if whole, err := jsontext.AppendUnquote(nil, append(quoted[:1+len(rest)-cut], '"')); err == nil {
			return string(whole)
		}
	}
	return ""
}
