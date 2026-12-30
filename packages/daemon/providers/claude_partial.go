//go:build !js

package providers

import (
	"bytes"
	"log"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
)

// detachSmallString avoids copying a string extracted from an already-owned, small gjson
// sub-object string, while still cloning when the backing JSON string is much larger.
func detachSmallString(s string, parentLen int) string {
	if parentLen > len(s)*2+64 {
		return strings.Clone(s)
	}
	return s
}

// claudePartialFlag makes Claude Code send a reply while the model writes it, as stream_event frames, ahead of the complete assistant frame of each block.
const claudePartialFlag = "--include-partial-messages"

func claudeCommand(bin string, prefix []string) string {
	return strings.Join(append([]string{bin}, prefix...), "\x00")
}

// refusedPartial reports whether the exited process is a release that does not know claudePartialFlag, and remembers it for the next sessions. Such a release exits before it says anything; one that worked may have carried out the prompt, so its turn must not be started again whatever its last words are.
func (s *claudeSession) refusedPartial() bool {
	if s.spoke || !strings.Contains(s.stderr.String(), claudePartialFlag) {
		return false
	}
	store := &s.provider.sessions
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.noPartial == nil {
		store.noPartial = make(map[string]bool)
	}
	store.noPartial[s.command] = true
	return true
}

// claudeLiveMessage is the main thread's message as far as its stream_event frames told it.
type claudeLiveMessage struct {
	id string
	// blocks are the text and thinking blocks whose complete frame has not come, oldest first.
	blocks []*claudeLiveBlock
	// tools are the calls whose input the model still writes.
	tools []*claudeLiveTool
	// cutOff is set when text that is already shown broke off, as when Claude Code asks the model again.
	cutOff bool
}

type claudeLiveBlock struct {
	index int
	kind  string // "text" or "thinking"
	text  strings.Builder
}

// handlePartial shows what the model adds to the main thread's reply. A subagent's timeline takes complete frames only, and the summary a compaction writes is no reply.
func (s *claudeSession) handlePartial(ev map[string]any) {
	if parent, _ := ev["parent_tool_use_id"].(string); parent != "" {
		return
	}
	event, _ := ev["event"].(map[string]any)
	index, _ := event["index"].(float64)
	switch event["type"] {
	case "message_start":
		msg, _ := event["message"].(map[string]any)
		id, _ := msg["id"].(string)
		s.live.dropTools(s.currentTurn())
		s.live.start(id)
	case "content_block_start":
		block, _ := event["content_block"].(map[string]any)
		kind, _ := block["type"].(string)
		if kind != "text" && kind != "thinking" && kind != "tool_use" {
			return
		}
		// Without a turn to show it, the block is left to its complete frame.
		if turn := s.activeTurn(); turn == nil || turn.compacting {
			return
		}
		if kind == "tool_use" {
			callID, _ := block["id"].(string)
			name, _ := block["name"].(string)
			s.live.startTool(int(index), callID, name)
			return
		}
		s.live.blocks = append(s.live.blocks, &claudeLiveBlock{index: int(index), kind: kind})
	case "content_block_delta":
		delta, _ := event["delta"].(map[string]any)
		turn := s.currentTurn()
		if piece, _ := delta["partial_json"].(string); piece != "" {
			s.live.addInput(turn, int(index), piece)
			return
		}
		b := s.live.block(int(index))
		if b == nil || turn == nil {
			return
		}
		text, _ := delta[b.kind].(string)
		if text == "" {
			return
		}
		writeBuilderString2x(&b.text, text)
		if b.kind == "thinking" {
			turn.sink.OnReasoningDelta(text)
			return
		}
		turn.sink.OnAssistantDelta(s.live.separate(text))
	}
}

func (l *claudeLiveMessage) start(id string) {
	l.breakOff()
	l.id, l.blocks = id, nil
}

// breakOff notes the shown text that never got its complete frame.
func (l *claudeLiveMessage) breakOff() {
	if slices.ContainsFunc(l.blocks, func(b *claudeLiveBlock) bool { return b.shown("text") }) {
		l.cutOff = true
	}
}

// separate keeps text apart from a reply that broke off before it.
func (l *claudeLiveMessage) separate(text string) string {
	if l.cutOff {
		l.cutOff = false
		return "\n\n" + text
	}
	return text
}

func (l *claudeLiveMessage) block(index int) *claudeLiveBlock {
	for _, b := range l.blocks {
		if b.index == index {
			return b
		}
	}
	return nil
}

// rest returns what is still to be shown of a complete block of message id. The frame does not say which block it is, so it goes to the oldest one it continues; one that continues none replaces the oldest of its message.
func (l *claudeLiveMessage) rest(id, kind, full string) string {
	for i, b := range l.blocks {
		if more, ok := b.missing(kind, full); ok {
			l.blocks = slices.Delete(l.blocks, i, i+1)
			return more
		}
	}
	if id != l.id {
		l.breakOff()
	} else if i := slices.IndexFunc(l.blocks, func(b *claudeLiveBlock) bool { return b.shown(kind) }); i >= 0 {
		l.blocks = slices.Delete(l.blocks, i, i+1)
		log.Printf("claude: a %s block of message %s differs from what was streamed; showing the complete one", kind, id)
		return "\n\n" + full
	}
	if kind == "text" {
		return l.separate(full)
	}
	return full
}

func (b *claudeLiveBlock) shown(kind string) bool {
	return b.kind == kind && b.text.Len() > 0 && strings.TrimSpace(b.text.String()) != ""
}

// missing returns the end of full that was not streamed, and whether full is this block at all. Claude Code can trim a complete block, and a stopped one can be shorter than what was streamed.
func (b *claudeLiveBlock) missing(kind, full string) (string, bool) {
	if !b.shown(kind) {
		return "", false
	}
	streamed := b.text.String()
	if more, ok := strings.CutPrefix(full, streamed); ok {
		return more, true
	}
	return "", strings.HasPrefix(strings.TrimSpace(streamed), strings.TrimSpace(full))
}

const (
	claudeEvNone uint8 = iota
	claudeEvMessageStart
	claudeEvBlockStart
	claudeEvBlockDelta
	claudeEvIgnored
)

var (
	claudeStreamEventPrefix = []byte(`{"type":"stream_event",`)
	claudeStreamEventValue  = []byte(`"stream_event"`)
	claudeSessionIDKey      = []byte(`"session_id"`)
	claudeParentToolUseKey  = []byte(`"parent_tool_use_id"`)
	claudeParentToolUseNull = []byte(`"parent_tool_use_id":null`)
)

// tryHandleFastStreamEvent parses high-frequency Claude `stream_event` frames
// (`content_block_delta`, `content_block_start`, `message_start`) via gjson.GetBytes
// without copying the full envelope or allocating intermediate maps, returning false
// for any non-matching or complex frame.
func (s *claudeSession) tryHandleFastStreamEvent(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}
	if !bytes.HasPrefix(trimmed, claudeStreamEventPrefix) {
		if !bytes.Contains(trimmed, claudeStreamEventValue) && !bytes.Contains(trimmed, unicodeEscapeBytes) {
			return false
		}
		if t := gjson.GetBytes(trimmed, "type"); t.Type != gjson.String || t.Str != "stream_event" {
			return false
		}
	}
	ev := gjson.GetBytes(trimmed, "event")
	if !ev.IsObject() {
		return false
	}
	var (
		eventKind     uint8
		blockIndex    int
		msgID         string
		blockKind     string
		toolID        string
		toolName      string
		deltaText     string
		deltaThinking string
		deltaInput    string
	)
	ev.ForEach(func(ek, eVal gjson.Result) bool {
		switch ek.Str {
		case "type":
			switch eVal.Str {
			case "content_block_delta":
				eventKind = claudeEvBlockDelta
			case "content_block_start":
				eventKind = claudeEvBlockStart
			case "message_start":
				eventKind = claudeEvMessageStart
			case "content_block_stop", "message_delta", "message_stop", "ping":
				eventKind = claudeEvIgnored
				return false
			default:
				return false
			}
		case "index":
			if eVal.Type == gjson.Number {
				blockIndex = int(eVal.Int())
			}
		case "delta":
			if eVal.IsObject() {
				eVal.ForEach(func(dk, dv gjson.Result) bool {
					if dv.Type != gjson.String {
						return true
					}
					switch dk.Str {
					case "text":
						deltaText = dv.Str
					case "thinking":
						deltaThinking = dv.Str
					case "partial_json":
						deltaInput = dv.Str
					}
					return true
				})
			}
		case "content_block":
			if eVal.IsObject() {
				eVal.ForEach(func(bk, bv gjson.Result) bool {
					if bv.Type != gjson.String {
						return true
					}
					switch bk.Str {
					case "type":
						blockKind = bv.Str
					case "id":
						toolID = bv.Str
					case "name":
						toolName = bv.Str
					}
					return true
				})
			}
		case "message":
			if eVal.IsObject() {
				if id := eVal.Get("id"); id.Type == gjson.String {
					msgID = id.Str
				}
			}
		}
		return true
	})
	if eventKind == claudeEvNone {
		return false
	}

	s.spoke = true
	if len(s.lastSessionIDPattern) == 0 || !bytes.Contains(trimmed, s.lastSessionIDPattern) {
		if bytes.Contains(trimmed, claudeSessionIDKey) {
			if sidRes := gjson.GetBytes(trimmed, "session_id"); sidRes.Type == gjson.String && sidRes.Str != "" && sidRes.Str != s.lastSessionID {
				owned := sidRes.Str
				s.lastSessionID = owned
				if !strings.ContainsAny(owned, "\"\\\n\r") {
					s.lastSessionIDPattern = []byte(`"session_id":"` + owned + `"`)
				} else {
					s.lastSessionIDPattern = nil
				}
				s.mu.Lock()
				s.providerSessionID = owned
				s.mu.Unlock()
			}
		}
	}
	if eventKind == claudeEvIgnored {
		return true
	}
	if !bytes.Contains(trimmed, claudeParentToolUseNull) && bytes.Contains(trimmed, claudeParentToolUseKey) {
		if pt := gjson.GetBytes(trimmed, "parent_tool_use_id"); pt.Type == gjson.String && pt.Str != "" {
			return true
		}
	}
	switch eventKind {
	case claudeEvMessageStart:
		s.live.dropTools(s.currentTurn())
		s.live.start(detachSmallString(msgID, len(ev.Raw)))
	case claudeEvBlockStart:
		if blockKind != "text" && blockKind != "thinking" && blockKind != "tool_use" {
			return true
		}
		if turn := s.activeTurn(); turn == nil || turn.compacting {
			return true
		}
		if blockKind == "tool_use" {
			s.live.startTool(blockIndex, detachSmallString(toolID, len(ev.Raw)), detachSmallString(toolName, len(ev.Raw)))
			return true
		}
		blk := &claudeLiveBlock{index: blockIndex, kind: strings.Clone(blockKind)}
		blk.text.Grow(256)
		s.live.blocks = append(s.live.blocks, blk)
	case claudeEvBlockDelta:
		turn := s.currentTurn()
		if deltaInput != "" {
			s.live.addInput(turn, blockIndex, detachSmallString(deltaInput, len(ev.Raw)))
			return true
		}
		b := s.live.block(blockIndex)
		if b == nil || turn == nil {
			return true
		}
		var text string
		if b.kind == "text" {
			text = deltaText
		} else if b.kind == "thinking" {
			text = deltaThinking
		}
		if text == "" {
			return true
		}
		owned := detachSmallString(text, len(ev.Raw))
		writeBuilderString2x(&b.text, owned)
		if b.kind == "thinking" {
			turn.sink.OnReasoningDelta(owned)
			return true
		}
		turn.sink.OnAssistantDelta(s.live.separate(owned))
	}
	return true
}
