//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HistoryReader is an optional interface implemented by providers that persist
// full conversation transcripts on disk and can hydrate them into Kaji's timeline
// when importing or resuming a historical session.
type HistoryReader interface {
	ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error)
}

// ReadSessionHistory parses Claude Code's ~/.claude/projects/*/<sessionID>.jsonl transcript
// into normalized Kaji timeline items (user, reasoning, tool calls paired with results, assistant).
func (c *ClaudeProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(providerSessionID) == "" {
		return nil, nil
	}
	dir, err := configDir("claude", ".claude", c.conf.Env)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(dir, "projects")
	targetPath := findFileByName(root, providerSessionID+".jsonl")
	if targetPath == "" {
		return nil, nil
	}
	return parseClaudeJSONLFile(targetPath)
}

var (
	claudeMessageKeyBytes   = []byte(`"message"`)
	claudeCompactBytes      = []byte(`"compact_boundary"`)
	claudeSidechainKeyBytes = []byte(`"isSidechain"`)
	claudeIsMetaKeyBytes    = []byte(`"isMeta"`)
	unicodeEscapeBytes      = []byte(`\u`)
)

// estimateJSONLItems estimates initial slice capacity from an underlying file's byte size
// to avoid repeated TimelineItem slice doublings while keeping small files cheap.
func estimateJSONLItems(r any, bytesPerItem int64) int {
	st, ok := r.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return 16
	}
	info, err := st.Stat()
	if err != nil || info.Size() <= 0 {
		return 16
	}
	est := int(info.Size() / bytesPerItem)
	if est < 16 {
		return 16
	}
	if est > 16384 {
		return 16384
	}
	return est
}

// gjsonObjectToMap converts a flat JSON object parsed by gjson into a map[string]any
// without allocating a []byte copy or running reflection. Nested objects/arrays fall back
// to jsonv2.Unmarshal so complex values match encoding/json semantics identically.
func gjsonObjectToMap(obj gjson.Result) map[string]any {
	if !obj.IsObject() {
		return nil
	}
	rawLen := len(obj.Raw)
	var m map[string]any
	nested := false
	obj.ForEach(func(k, v gjson.Result) bool {
		if v.Type == gjson.JSON {
			nested = true
			return false
		}
		if m == nil {
			m = make(map[string]any, 4)
		}
		key := detachSmallString(k.Str, rawLen)
		switch v.Type {
		case gjson.String:
			m[key] = detachSmallString(v.Str, rawLen)
		case gjson.Number:
			m[key] = v.Num
		case gjson.True:
			m[key] = true
		case gjson.False:
			m[key] = false
		default:
			m[key] = nil
		}
		return true
	})
	if nested {
		var fallback map[string]any
		_ = jsonv2.Unmarshal([]byte(obj.Raw), &fallback, jsonv2Compat)
		return fallback
	}
	return m
}

type claudeHistoryMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type claudeHistoryRow struct {
	Type             string                `json:"type"`
	Subtype          string                `json:"subtype"`
	IsMeta           bool                  `json:"isMeta"`
	IsSidechain      bool                  `json:"isSidechain"`
	IsCompactSummary bool                  `json:"isCompactSummary"`
	Message          *claudeHistoryMessage `json:"message"`
}

func extractTextBlocksResult(p gjson.Result, codexMode bool) string {
	switch p.Type {
	case gjson.String:
		s := p.Str
		if codexMode {
			s = strings.TrimSpace(s)
		}
		return detachSmallString(s, len(p.Raw))
	case gjson.JSON:
		if !p.IsArray() {
			return ""
		}
		rawLen := len(p.Raw)
		var sb strings.Builder
		var first string
		count := 0
		p.ForEach(func(_, elem gjson.Result) bool {
			if !elem.IsObject() {
				return true
			}
			var t, inText, outText string
			elem.ForEach(func(k, v gjson.Result) bool {
				if v.Type != gjson.String {
					return true
				}
				switch k.Str {
				case "text":
					if t == "" {
						t = v.Str
					}
					if !codexMode {
						return false
					}
				case "input_text":
					if codexMode && inText == "" {
						inText = v.Str
					}
				case "output_text":
					if codexMode && outText == "" {
						outText = v.Str
					}
				}
				return true
			})
			if codexMode {
				if t == "" {
					t = inText
				}
				if t == "" {
					t = outText
				}
				t = strings.TrimSpace(t)
			}
			if t != "" {
				if count == 0 {
					first = detachSmallString(t, rawLen)
				} else {
					if count == 1 {
						sb.Grow(len(first) + len(t) + 1)
						sb.WriteString(first)
					}
					sb.WriteByte('\n')
					sb.WriteString(t)
				}
				count++
			}
			return true
		})
		if count == 0 {
			return ""
		}
		if count == 1 {
			return first
		}
		if codexMode {
			return strings.TrimSpace(sb.String())
		}
		return sb.String()
	}
	return ""
}

func extractBlockTextRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return extractTextBlocksResult(gjson.ParseBytes(raw), false)
}

func extractCodexMessageContentRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return extractTextBlocksResult(gjson.ParseBytes(raw), true)
}

// claudeCompaction is the line a compaction leaves in the conversation, read from the compact_boundary row that Claude Code wrote about it.
func claudeCompaction(row []byte) protocol.TimelineItem {
	var ev map[string]any
	_ = jsonv2.Unmarshal(row, &ev, jsonv2Compat)
	d := readClaudeCompactBoundary(ev)
	meta, _ := ev["compactMetadata"].(map[string]any)
	if firstString(meta, "trigger") == "auto" {
		d.Trigger = protocol.CompactionAuto
	}
	if ms, ok := finiteNumber(meta["durationMs"]); ok && ms > 0 {
		d.DurationMs = int64(ms)
	}
	return protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: d}
}

var (
	claudeCompactSummaryKeyBytes = []byte(`"isCompactSummary"`)
)

func parseClaudeJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	est := estimateJSONLItems(f, 145)
	items := make([]protocol.TimelineItem, 0, est)
	textParts := make([]string, 0, 4)
	toolIndex := make(map[string]int, max(est/4, 8))

	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
			continue
		}
		hasCompact := bytes.Contains(line, claudeCompactBytes)
		hasUnicode := bytes.Contains(line, unicodeEscapeBytes)
		if !bytes.Contains(line, claudeMessageKeyBytes) && !hasCompact && !hasUnicode {
			continue
		}
		if (bytes.Contains(line, claudeSidechainKeyBytes) || hasUnicode) && gjson.GetBytes(line, "isSidechain").Type == gjson.True {
			continue
		}
		rowType := gjson.GetBytes(line, "type").Str
		if rowType == "system" {
			if (hasCompact || hasUnicode) && gjson.GetBytes(line, "subtype").Str == "compact_boundary" {
				items = append(items, claudeCompaction(line))
			}
			continue
		}
		// Newer versions also keep the messages they sent to the model, in rows of the type api-request-blob.
		if rowType != "" && rowType != "user" && rowType != "assistant" {
			continue
		}
		if (bytes.Contains(line, claudeIsMetaKeyBytes) || hasUnicode) && gjson.GetBytes(line, "isMeta").Type == gjson.True {
			continue
		}
		msg := gjson.GetBytes(line, "message")
		if !msg.IsObject() {
			continue
		}
		var (
			role    string
			content gjson.Result
		)
		msg.ForEach(func(k, v gjson.Result) bool {
			switch k.Str {
			case "role":
				if v.Type == gjson.String {
					role = v.Str
				}
			case "content":
				content = v
			}
			return true
		})
		if (bytes.Contains(line, claudeCompactSummaryKeyBytes) || hasUnicode) && gjson.GetBytes(line, "isCompactSummary").Type == gjson.True {
			// Older versions wrote the summary without the boundary before it.
			if n := len(items); n == 0 || items[n-1].Type != protocol.TimelineCompaction || items[n-1].Compaction.Kept != "" {
				items = append(items, claudeCompaction(nil))
			}
			items[len(items)-1].Compaction.Kept = strings.TrimSpace(extractTextBlocksResult(content, false))
			continue
		}
		if role == "" {
			role = rowType
		}
		if !content.Exists() {
			continue
		}
		msgRawLen := len(msg.Raw)

		switch role {
		case "user":
			switch {
			case content.Type == gjson.String:
				if txt := strings.TrimSpace(content.Str); txt != "" {
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineUserMessage,
						Text: detachSmallString(txt, msgRawLen),
					})
				}
			case content.IsArray():
				textParts = textParts[:0]
				content.ForEach(func(_, blk gjson.Result) bool {
					if !blk.IsObject() {
						return true
					}
					var (
						bType      string
						bText      string
						bToolUseID string
						bIsError   bool
						bContent   gjson.Result
					)
					blk.ForEach(func(k, v gjson.Result) bool {
						switch k.Str {
						case "type":
							if v.Type == gjson.String {
								bType = v.Str
							}
						case "text":
							if v.Type == gjson.String {
								bText = v.Str
							}
						case "tool_use_id":
							if v.Type == gjson.String {
								bToolUseID = v.Str
							}
						case "is_error":
							bIsError = v.Type == gjson.True
						case "content":
							bContent = v
						}
						return true
					})
					switch bType {
					case "text":
						if t := strings.TrimSpace(bText); t != "" {
							textParts = append(textParts, detachSmallString(t, msgRawLen))
						}
					case "tool_result":
						outText := extractTextBlocksResult(bContent, false)
						if idx, ok := toolIndex[bToolUseID]; ok {
							if items[idx].Detail == nil {
								items[idx].Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
							}
							items[idx].Detail.Output = outText
							if bIsError {
								items[idx].ToolStatus = protocol.ToolCallFailed
							} else {
								items[idx].ToolStatus = protocol.ToolCallCompleted
							}
						}
					}
					return true
				})
				if len(textParts) > 0 {
					text := textParts[0]
					if len(textParts) > 1 {
						text = strings.Join(textParts, "\n")
					}
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineUserMessage,
						Text: text,
					})
				}
			}

		case "assistant":
			switch {
			case content.Type == gjson.String:
				if txt := strings.TrimSpace(content.Str); txt != "" {
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineAssistantMessage,
						Text: detachSmallString(txt, msgRawLen),
					})
				}
			case content.IsArray():
				textParts = textParts[:0]
				content.ForEach(func(_, blk gjson.Result) bool {
					if !blk.IsObject() {
						return true
					}
					var (
						bType     string
						bText     string
						bThinking string
						bID       string
						bName     string
						bInput    gjson.Result
					)
					blk.ForEach(func(k, v gjson.Result) bool {
						switch k.Str {
						case "type":
							if v.Type == gjson.String {
								bType = v.Str
							}
						case "text":
							if v.Type == gjson.String {
								bText = v.Str
							}
						case "thinking":
							if v.Type == gjson.String {
								bThinking = v.Str
							}
						case "id":
							if v.Type == gjson.String {
								bID = v.Str
							}
						case "name":
							if v.Type == gjson.String {
								bName = v.Str
							}
						case "input":
							bInput = v
						}
						return true
					})
					switch bType {
					case "thinking":
						th := bThinking
						if th == "" {
							th = bText
						}
						if th = strings.TrimSpace(th); th != "" {
							items = append(items, protocol.TimelineItem{
								Type: protocol.TimelineReasoning,
								Text: detachSmallString(th, msgRawLen),
							})
						}
					case "tool_use":
						inputMap := gjsonObjectToMap(bInput)
						id := detachSmallString(bID, msgRawLen)
						name := detachSmallString(bName, msgRawLen)
						detail := normalizeToolDetail(name, inputMap)
						toolIndex[id] = len(items)
						items = append(items, protocol.TimelineItem{
							Type:       protocol.TimelineToolCall,
							CallID:     id,
							ToolName:   name,
							ToolStatus: protocol.ToolCallCompleted,
							Detail:     detail,
						})
					case "text":
						if t := strings.TrimSpace(bText); t != "" {
							textParts = append(textParts, detachSmallString(t, msgRawLen))
						}
					}
					return true
				})
				if len(textParts) > 0 {
					text := textParts[0]
					if len(textParts) > 1 {
						text = strings.Join(textParts, "\n")
					}
					items = append(items, protocol.TimelineItem{
						Type: protocol.TimelineAssistantMessage,
						Text: text,
					})
				}
			}
		}
	}
	return items, lines.Err()
}

// ReadSessionHistory parses the rollout file Codex keeps for a thread, ~/.codex/sessions/**/rollout-<time>-<thread>.jsonl or its packed form, into Kaji's timeline items.
func (c *CodexProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	id := codexThreadID(strings.TrimSpace(providerSessionID))
	if id == "" {
		return nil, nil
	}
	root, err := codexSessionsDir(c.conf.Env)
	if err != nil {
		return nil, err
	}
	targetPath := findFile(root, func(file string) bool {
		name, ok := codexRolloutName(file)
		return ok && (name == id || strings.HasSuffix(name, "-"+id))
	})
	if targetPath == "" {
		return nil, nil
	}
	return parseCodexJSONLFile(targetPath)
}

var (
	codexResponseItemBytes  = []byte(`"response_item"`)
	codexEventMsgBytes      = []byte(`"event_msg"`)
	codexItemCompletedBytes = []byte(`"item.completed"`)
	codexCompactedBytes     = []byte(`"compacted"`)
)

// codexKept is the summary in the message of a compacted row, without the sentence that Codex puts over it for the next model. It is empty when the service compacted, which hands back no text.
func codexKept(message string) string {
	if head, rest, ok := strings.Cut(message, "\n"); ok && strings.HasPrefix(head, "Another language model ") {
		message = rest
	}
	return strings.TrimSpace(message)
}

// parseCodexJSONLFile reads a rollout file. Codex writes what the model was sent and answered (response_item) and, next to it, what the user sees (event_msg), so most messages are there twice, and the model's copy also has the project's instructions and the environment as user messages. Which kinds of events a file has depends on the version that wrote it: it shows the events, and from the model's copy only the kinds of messages without any event and the tool calls without one of their own.
func parseCodexJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := openCodexRollout(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	est := estimateJSONLItems(f, 140)
	items := make([]protocol.TimelineItem, 0, est)
	fromModel := make([]bool, 0, est)
	var (
		hasUserEvent          bool
		hasAssistantEvent     bool
		hasReasoningEvent     bool
		lastWasModelAssistant bool
		callEvents            map[string]bool
	)
	toolIndex := make(map[string]int, max(est/4, 8))
	add := func(model bool, it protocol.TimelineItem) {
		if it.Type != protocol.TimelineToolCall && it.Text == "" {
			return
		}
		if !model {
			switch it.Type {
			case protocol.TimelineUserMessage:
				hasUserEvent = true
			case protocol.TimelineAssistantMessage:
				hasAssistantEvent = true
			case protocol.TimelineReasoning:
				hasReasoningEvent = true
			case protocol.TimelineToolCall:
				if it.CallID != "" {
					if callEvents == nil {
						callEvents = make(map[string]bool, 8)
					}
					callEvents[it.CallID] = true
				}
			}
		}
		items = append(items, it)
		fromModel = append(fromModel, model)
		lastWasModelAssistant = model && it.Type == protocol.TimelineAssistantMessage
	}
	addToolRaw := func(rawItem string) {
		var item map[string]any
		if jsonv2.Unmarshal([]byte(rawItem), &item, jsonv2Compat) != nil || item == nil {
			return
		}
		if name, status, detail, ok := codexToolItem(item); ok {
			add(false, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: firstString(item, "id"), ToolName: name, ToolStatus: status, Detail: detail})
		}
	}

	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
			continue
		}
		if !bytes.Contains(line, codexResponseItemBytes) &&
			!bytes.Contains(line, codexEventMsgBytes) &&
			!bytes.Contains(line, codexItemCompletedBytes) &&
			!bytes.Contains(line, codexCompactedBytes) &&
			!bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		rowType := gjson.GetBytes(line, "type").Str

		switch rowType {
		case "compacted":
			payload := gjson.GetBytes(line, "payload")
			if !payload.IsObject() {
				continue
			}
			kept := detachSmallString(codexKept(payload.Get("message").Str), len(payload.Raw))
			// The model wrote the summary as a reply, which the file has right before this row.
			if n := len(items); kept != "" && n > 0 && lastWasModelAssistant && items[n-1].Text == kept {
				items, fromModel = items[:n-1], fromModel[:n-1]
			}
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Kept: kept}})
			fromModel = append(fromModel, false)
			lastWasModelAssistant = false
		case "response_item":
			if len(line) > 512 && ((hasUserEvent && !lastWasModelAssistant) || hasAssistantEvent || hasReasoningEvent) {
				pt := gjson.GetBytes(line, "payload.type").Str
				if pt == "reasoning" && hasReasoningEvent && !lastWasModelAssistant {
					continue
				}
				if pt == "message" {
					pr := gjson.GetBytes(line, "payload.role").Str
					if (pr == "user" && hasUserEvent && !lastWasModelAssistant) || (pr == "assistant" && hasAssistantEvent) {
						continue
					}
				}
			}
			payload := gjson.GetBytes(line, "payload")
			if !payload.IsObject() {
				continue
			}
			payloadRawLen := len(payload.Raw)
			var (
				pType, pRole, pCallID, pID, pName, pArgs string
				pContent, pSummary, pOutput              gjson.Result
			)
			payload.ForEach(func(k, v gjson.Result) bool {
				switch k.Str {
				case "type":
					if v.Type == gjson.String {
						pType = v.Str
					}
				case "role":
					if v.Type == gjson.String {
						pRole = v.Str
					}
				case "call_id":
					if v.Type == gjson.String {
						pCallID = v.Str
					}
				case "id":
					if v.Type == gjson.String {
						pID = v.Str
					}
				case "name":
					if v.Type == gjson.String {
						pName = v.Str
					}
				case "arguments":
					if v.Type == gjson.String {
						pArgs = v.Str
					}
				case "content":
					pContent = v
				case "summary":
					pSummary = v
				case "output":
					pOutput = v
				}
				return true
			})
			switch pType {
			case "message":
				switch pRole {
				case "user":
					if hasUserEvent && !lastWasModelAssistant {
						continue
					}
					add(true, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: extractTextBlocksResult(pContent, true)})
				case "assistant":
					if hasAssistantEvent {
						continue
					}
					add(true, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: extractTextBlocksResult(pContent, true)})
				}
			case "reasoning":
				if hasReasoningEvent && !lastWasModelAssistant {
					continue
				}
				add(true, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: extractTextBlocksResult(pSummary, true)})
			case "function_call":
				callID := pCallID
				if callID == "" {
					callID = pID
				}
				callID = detachSmallString(callID, payloadRawLen)
				name := detachSmallString(pName, payloadRawLen)
				var argsMap map[string]any
				if pArgs != "" {
					argsMap = gjsonObjectToMap(gjson.Parse(pArgs))
				}
				detail := normalizeToolDetail(name, argsMap)
				if detail.Type == protocol.ToolDetailShell && detail.Command == "" {
					// exec_command calls it cmd, and the older shell tool lists its arguments.
					command := argsMap["command"]
					if command == nil {
						command = argsMap["cmd"]
					}
					detail.Command = codexCommand(command)
				}
				toolIndex[callID] = len(items)
				add(true, protocol.TimelineItem{
					Type:       protocol.TimelineToolCall,
					CallID:     callID,
					ToolName:   name,
					ToolStatus: protocol.ToolCallCompleted,
					Detail:     detail,
				})
			case "function_call_output":
				if idx, ok := toolIndex[pCallID]; ok {
					items[idx].Detail.Output = extractTextBlocksResult(pOutput, false)
				}
			}

		case "event_msg":
			payload := gjson.GetBytes(line, "payload")
			if !payload.IsObject() {
				continue
			}
			payloadRawLen := len(payload.Raw)
			var (
				pType, pMessage, pText string
				pItem                  gjson.Result
			)
			payload.ForEach(func(k, v gjson.Result) bool {
				switch k.Str {
				case "type":
					if v.Type == gjson.String {
						pType = v.Str
					}
				case "message":
					if v.Type == gjson.String {
						pMessage = v.Str
					}
				case "text":
					if v.Type == gjson.String {
						pText = v.Str
					}
				case "item":
					pItem = v
				}
				return true
			})
			switch pType {
			case "user_message":
				msg := pMessage
				if msg == "" {
					msg = pText
				}
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: detachSmallString(strings.TrimSpace(msg), payloadRawLen)})
			case "agent_message":
				msg := pMessage
				if msg == "" {
					msg = pText
				}
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: detachSmallString(strings.TrimSpace(msg), payloadRawLen)})
			case "agent_reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: detachSmallString(strings.TrimSpace(pText), payloadRawLen)})
			case "item_completed":
				if !pItem.IsObject() {
					continue
				}
				switch pItem.Get("type").Str {
				case "UserMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: extractTextBlocksResult(pItem.Get("content"), true)})
				case "AgentMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: extractTextBlocksResult(pItem.Get("content"), true)})
				case "Reasoning":
					var sb strings.Builder
					if st := pItem.Get("summary_text"); st.IsArray() {
						st.ForEach(func(_, v gjson.Result) bool {
							if v.Type == gjson.String && v.Str != "" {
								if sb.Len() > 0 {
									sb.WriteByte('\n')
								}
								sb.WriteString(v.Str)
							}
							return true
						})
					}
					add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(sb.String())})
				default:
					addToolRaw(pItem.Raw)
				}
			}

		case "item.completed":
			rowItem := gjson.GetBytes(line, "item")
			if !rowItem.IsObject() {
				continue
			}
			itType := rowItem.Get("type").Str
			txt := detachSmallString(strings.TrimSpace(rowItem.Get("text").Str), len(rowItem.Raw))
			switch itType {
			case "user_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
			case "agent_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
			case "reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
			default:
				addToolRaw(rowItem.Raw)
			}
		}
	}
	shown := items[:0]
	for i, it := range items {
		if !fromModel[i] {
			shown = append(shown, it)
			continue
		}
		var suppressed bool
		switch it.Type {
		case protocol.TimelineUserMessage:
			suppressed = hasUserEvent
		case protocol.TimelineAssistantMessage:
			suppressed = hasAssistantEvent
		case protocol.TimelineReasoning:
			suppressed = hasReasoningEvent
		}
		if !suppressed && (callEvents == nil || !callEvents[it.CallID]) {
			shown = append(shown, it)
		}
	}
	return shown, lines.Err()
}

// ReadSessionHistory reads a Pi / OMP JSONL session file into Kaji timeline items.
func (p *PiRPCProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	if strings.TrimSpace(providerSessionID) == "" {
		return nil, nil
	}
	path := providerSessionID
	if _, err := os.Stat(path); err != nil {
		home, herr := os.UserHomeDir()
		if herr != nil {
			return nil, nil
		}
		dirName := p.spec.SessionDirName
		if dirName == "" {
			dirName = ".pi"
		}
		path = findFileByName(filepath.Join(home, dirName), providerSessionID+".jsonl")
		if path == "" {
			return nil, nil
		}
	}
	return parsePiJSONLFile(path)
}

var piCompactionBytes = []byte(`"compaction"`)

func parsePiJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	items := make([]protocol.TimelineItem, 0, estimateJSONLItems(f, 140))
	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := bytes.TrimSpace(raw)
		if len(line) < 2 || line[0] != '{' || line[len(line)-1] != '}' {
			continue
		}
		if bytes.Contains(line, piCompactionBytes) {
			var rawRow map[string]any
			if jsonv2.Unmarshal(line, &rawRow, jsonv2Compat) == nil && firstString(rawRow, "type") == "compaction" {
				items = append(items, protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: piCompaction(rawRow)})
				continue
			}
		}
		if !bytes.Contains(line, claudeMessageKeyBytes) && !bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		if gjson.GetBytes(line, "type").Str != "message" {
			continue
		}
		msg := gjson.GetBytes(line, "message")
		if !msg.IsObject() {
			continue
		}
		var (
			role    string
			content gjson.Result
		)
		msg.ForEach(func(k, v gjson.Result) bool {
			switch k.Str {
			case "role":
				if v.Type == gjson.String {
					role = v.Str
				}
			case "content":
				content = v
			}
			return true
		})
		txt := extractTextBlocksResult(content, true)
		if txt == "" {
			continue
		}
		switch role {
		case "user":
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
		case "assistant":
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
		}
	}
	return items, lines.Err()
}

func findFileByName(root, target string) string {
	return findFile(root, func(name string) bool { return name == target })
}

func findFile(root string, match func(name string) bool) string {
	var found string
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || found != "" {
			return nil
		}
		if match(d.Name()) {
			found = p
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func extractBlockText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, elem := range c {
			if m, ok := elem.(map[string]any); ok {
				if t := firstString(m, "text"); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func extractCodexMessageContent(v any) string {
	switch c := v.(type) {
	case string:
		return strings.TrimSpace(c)
	case []any:
		var parts []string
		for _, elem := range c {
			if m, ok := elem.(map[string]any); ok {
				if t := strings.TrimSpace(firstString(m, "text", "input_text", "output_text")); t != "" {
					parts = append(parts, t)
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}
	return ""
}
