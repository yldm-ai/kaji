//go:build !js

package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/stdiorpc"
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
	claudeMessageKeyBytes = []byte(`"message"`)
	claudeCompactBytes    = []byte(`"compact_boundary"`)
	unicodeEscapeBytes    = []byte(`\u`)
)

type claudeHistoryBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     map[string]any  `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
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

func trimASCIIBytes(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\r' || b[start] == '\n') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\r' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

func scanFastJSONBool(b []byte, i int) (bool, int, bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "true" {
		return true, i + 4, true
	}
	if i+5 <= len(b) && string(b[i:i+5]) == "false" {
		return false, i + 5, true
	}
	return false, 0, false
}

func fastExtractTextBlocks(b []byte, codexMode bool) (string, bool) {
	if len(b) == 0 {
		return "", true
	}
	switch b[0] {
	case '"':
		s, next, ok := readFastJSONString(b, 0)
		if !ok || skipJSONWS(b, next) != len(b) {
			return "", false
		}
		if codexMode {
			return strings.TrimSpace(s), true
		}
		return s, true
	case '[':
		i := skipJSONWS(b, 1)
		if i < len(b) && b[i] == ']' {
			return "", skipJSONWS(b, i+1) == len(b)
		}
		var sb strings.Builder
		var first string
		count := 0
		for i < len(b) {
			if b[i] != '{' {
				return "", false
			}
			i = skipJSONWS(b, i+1)
			var text, inputText, outputText string
			for i < len(b) && b[i] != '}' {
				ks, ke, next, kok := scanSimpleJSONString(b, i)
				if !kok {
					return "", false
				}
				i = skipJSONWS(b, next)
				if i >= len(b) || b[i] != ':' {
					return "", false
				}
				i = skipJSONWS(b, i+1)
				key := b[ks:ke]
				switch string(key) {
				case "text":
					if i+4 <= len(b) && string(b[i:i+4]) == "null" {
						i += 4
					} else {
						v, vnext, vok := readFastJSONString(b, i)
						if !vok {
							return "", false
						}
						text, i = v, vnext
					}
				case "input_text":
					if codexMode {
						if i+4 <= len(b) && string(b[i:i+4]) == "null" {
							i += 4
						} else {
							v, vnext, vok := readFastJSONString(b, i)
							if !vok {
								return "", false
							}
							inputText, i = v, vnext
						}
					} else {
						var sok bool
						i, sok = skipJSONValue(b, i, 0)
						if !sok {
							return "", false
						}
					}
				case "output_text":
					if codexMode {
						if i+4 <= len(b) && string(b[i:i+4]) == "null" {
							i += 4
						} else {
							v, vnext, vok := readFastJSONString(b, i)
							if !vok {
								return "", false
							}
							outputText, i = v, vnext
						}
					} else {
						var sok bool
						i, sok = skipJSONValue(b, i, 0)
						if !sok {
							return "", false
						}
					}
				default:
					var sok bool
					i, sok = skipJSONValue(b, i, 0)
					if !sok {
						return "", false
					}
				}
				i = skipJSONWS(b, i)
				if i < len(b) && b[i] == ',' {
					i = skipJSONWS(b, i+1)
					if i >= len(b) || b[i] == '}' {
						return "", false
					}
				} else if i >= len(b) || b[i] != '}' {
					return "", false
				}
			}
			if i >= len(b) || b[i] != '}' {
				return "", false
			}
			i = skipJSONWS(b, i+1)
			t := text
			if codexMode {
				if t == "" {
					t = inputText
				}
				if t == "" {
					t = outputText
				}
				t = strings.TrimSpace(t)
			}
			if t != "" {
				if count == 0 {
					first = t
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
			if i < len(b) && b[i] == ',' {
				i = skipJSONWS(b, i+1)
				continue
			}
			if i < len(b) && b[i] == ']' {
				if skipJSONWS(b, i+1) != len(b) {
					return "", false
				}
				if count == 0 {
					return "", true
				}
				if count == 1 {
					return first, true
				}
				if codexMode {
					return strings.TrimSpace(sb.String()), true
				}
				return sb.String(), true
			}
			return "", false
		}
		return "", false
	default:
		return "", true
	}
}

func extractBlockTextRaw(raw json.RawMessage) string {
	b := trimASCIIBytes(raw)
	if len(b) == 0 {
		return ""
	}
	if s, ok := fastExtractTextBlocks(b, false); ok {
		return s
	}
	switch b[0] {
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			return s
		}
	case '[':
		var blocks []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(b, &blocks) == nil {
			var sb strings.Builder
			for i := range blocks {
				if blocks[i].Text != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(blocks[i].Text)
				}
			}
			return sb.String()
		}
	}
	return ""
}

func extractCodexMessageContentRaw(raw json.RawMessage) string {
	b := trimASCIIBytes(raw)
	if len(b) == 0 {
		return ""
	}
	if s, ok := fastExtractTextBlocks(b, true); ok {
		return s
	}
	switch b[0] {
	case '"':
		var s string
		if json.Unmarshal(b, &s) == nil {
			return strings.TrimSpace(s)
		}
	case '[':
		var blocks []struct {
			Text       string `json:"text"`
			InputText  string `json:"input_text"`
			OutputText string `json:"output_text"`
		}
		if json.Unmarshal(b, &blocks) == nil {
			var sb strings.Builder
			for i := range blocks {
				t := blocks[i].Text
				if t == "" {
					t = blocks[i].InputText
				}
				if t == "" {
					t = blocks[i].OutputText
				}
				if t = strings.TrimSpace(t); t != "" {
					if sb.Len() > 0 {
						sb.WriteByte('\n')
					}
					sb.WriteString(t)
				}
			}
			return strings.TrimSpace(sb.String())
		}
	}
	return ""
}

func fastScanMessageObject(b []byte, i int, msg *claudeHistoryMessage) (int, bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "null" {
		return i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return 0, false
	}
	*msg = claudeHistoryMessage{}
	i = skipJSONWS(b, i+1)
	for i < len(b) && b[i] != '}' {
		ks, ke, next, kok := scanSimpleJSONString(b, i)
		if !kok {
			return 0, false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return 0, false
		}
		i = skipJSONWS(b, i+1)
		switch string(b[ks:ke]) {
		case "role":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				msg.Role, i = v, vnext
			}
		case "content":
			start := i
			end, sok := skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
			msg.Content, i = b[start:end], end
		default:
			var sok bool
			i, sok = skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
		}
		i = skipJSONWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
			if i >= len(b) || b[i] == '}' {
				return 0, false
			}
		} else if i >= len(b) || b[i] != '}' {
			return 0, false
		}
	}
	if i >= len(b) || b[i] != '}' {
		return 0, false
	}
	return i + 1, true
}

func fastScanClaudeHistoryRow(b []byte, row *claudeHistoryRow, msg *claudeHistoryMessage) bool {
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	*row = claudeHistoryRow{}
	i = skipJSONWS(b, i+1)
	for i < len(b) && b[i] != '}' {
		ks, ke, next, kok := scanSimpleJSONString(b, i)
		if !kok {
			return false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return false
		}
		i = skipJSONWS(b, i+1)
		switch string(b[ks:ke]) {
		case "type":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return false
				}
				row.Type, i = v, vnext
			}
		case "subtype":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return false
				}
				row.Subtype, i = v, vnext
			}
		case "isMeta":
			v, vnext, vok := scanFastJSONBool(b, i)
			if !vok {
				return false
			}
			row.IsMeta, i = v, vnext
		case "isSidechain":
			v, vnext, vok := scanFastJSONBool(b, i)
			if !vok {
				return false
			}
			row.IsSidechain, i = v, vnext
		case "isCompactSummary":
			v, vnext, vok := scanFastJSONBool(b, i)
			if !vok {
				return false
			}
			row.IsCompactSummary, i = v, vnext
		case "message":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vnext, vok := fastScanMessageObject(b, i, msg)
				if !vok {
					return false
				}
				row.Message = msg
				i = vnext
			}
		default:
			var sok bool
			i, sok = skipJSONValue(b, i, 0)
			if !sok {
				return false
			}
		}
		i = skipJSONWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
			if i >= len(b) || b[i] == '}' {
				return false
			}
		} else if i >= len(b) || b[i] != '}' {
			return false
		}
	}
	if i >= len(b) || b[i] != '}' {
		return false
	}
	return skipJSONWS(b, i+1) == len(b)
}

func fastScanClaudeBlocks(b []byte, dst []claudeHistoryBlock) ([]claudeHistoryBlock, bool) {
	dst = dst[:0]
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '[' {
		return nil, false
	}
	i = skipJSONWS(b, i+1)
	if i < len(b) && b[i] == ']' {
		return dst, skipJSONWS(b, i+1) == len(b)
	}
	for i < len(b) {
		if b[i] != '{' {
			return nil, false
		}
		i = skipJSONWS(b, i+1)
		var blk claudeHistoryBlock
		for i < len(b) && b[i] != '}' {
			ks, ke, next, kok := scanSimpleJSONString(b, i)
			if !kok {
				return nil, false
			}
			i = skipJSONWS(b, next)
			if i >= len(b) || b[i] != ':' {
				return nil, false
			}
			i = skipJSONWS(b, i+1)
			switch string(b[ks:ke]) {
			case "type":
				if i+4 <= len(b) && string(b[i:i+4]) == "null" {
					i += 4
				} else {
					v, vnext, vok := readFastJSONString(b, i)
					if !vok {
						return nil, false
					}
					blk.Type, i = v, vnext
				}
			case "text":
				if i+4 <= len(b) && string(b[i:i+4]) == "null" {
					i += 4
				} else {
					v, vnext, vok := readFastJSONString(b, i)
					if !vok {
						return nil, false
					}
					blk.Text, i = v, vnext
				}
			case "thinking":
				if i+4 <= len(b) && string(b[i:i+4]) == "null" {
					i += 4
				} else {
					v, vnext, vok := readFastJSONString(b, i)
					if !vok {
						return nil, false
					}
					blk.Thinking, i = v, vnext
				}
			case "id":
				if i+4 <= len(b) && string(b[i:i+4]) == "null" {
					i += 4
				} else {
					v, vnext, vok := readFastJSONString(b, i)
					if !vok {
						return nil, false
					}
					blk.ID, i = v, vnext
				}
			case "name":
				if i+4 <= len(b) && string(b[i:i+4]) == "null" {
					i += 4
				} else {
					v, vnext, vok := readFastJSONString(b, i)
					if !vok {
						return nil, false
					}
					blk.Name, i = v, vnext
				}
			case "tool_use_id":
				if i+4 <= len(b) && string(b[i:i+4]) == "null" {
					i += 4
				} else {
					v, vnext, vok := readFastJSONString(b, i)
					if !vok {
						return nil, false
					}
					blk.ToolUseID, i = v, vnext
				}
			case "is_error":
				v, vnext, vok := scanFastJSONBool(b, i)
				if !vok {
					return nil, false
				}
				blk.IsError, i = v, vnext
			case "content":
				start := i
				end, sok := skipJSONValue(b, i, 0)
				if !sok {
					return nil, false
				}
				blk.Content, i = b[start:end], end
			case "input":
				start := i
				end, sok := skipJSONValue(b, i, 0)
				if !sok {
					return nil, false
				}
				if string(b[start:end]) != "null" {
					var m map[string]any
					if json.Unmarshal(b[start:end], &m) != nil {
						return nil, false
					}
					blk.Input = m
				}
				i = end
			default:
				var sok bool
				i, sok = skipJSONValue(b, i, 0)
				if !sok {
					return nil, false
				}
			}
			i = skipJSONWS(b, i)
			if i < len(b) && b[i] == ',' {
				i = skipJSONWS(b, i+1)
				if i >= len(b) || b[i] == '}' {
					return nil, false
				}
			} else if i >= len(b) || b[i] != '}' {
				return nil, false
			}
		}
		if i >= len(b) || b[i] != '}' {
			return nil, false
		}
		dst = append(dst, blk)
		i = skipJSONWS(b, i+1)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if i < len(b) && b[i] == ']' {
			return dst, skipJSONWS(b, i+1) == len(b)
		}
		return nil, false
	}
	return nil, false
}

func fastScanCodexPayload(b []byte, i int, p *codexHistoryPayload) (int, bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "null" {
		return i + 4, true
	}
	if i >= len(b) || b[i] != '{' {
		return 0, false
	}
	*p = codexHistoryPayload{}
	i = skipJSONWS(b, i+1)
	for i < len(b) && b[i] != '}' {
		ks, ke, next, kok := scanSimpleJSONString(b, i)
		if !kok {
			return 0, false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return 0, false
		}
		i = skipJSONWS(b, i+1)
		switch string(b[ks:ke]) {
		case "type":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.Type, i = v, vnext
			}
		case "role":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.Role, i = v, vnext
			}
		case "call_id":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.CallID, i = v, vnext
			}
		case "id":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.ID, i = v, vnext
			}
		case "name":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.Name, i = v, vnext
			}
		case "arguments":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.Arguments, i = v, vnext
			}
		case "message":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.Message, i = v, vnext
			}
		case "text":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return 0, false
				}
				p.Text, i = v, vnext
			}
		case "content":
			start := i
			end, sok := skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
			p.Content, i = b[start:end], end
		case "summary":
			start := i
			end, sok := skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
			p.Summary, i = b[start:end], end
		case "output":
			start := i
			end, sok := skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
			p.Output, i = b[start:end], end
		case "item":
			start := i
			end, sok := skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
			p.Item, i = b[start:end], end
		default:
			var sok bool
			i, sok = skipJSONValue(b, i, 0)
			if !sok {
				return 0, false
			}
		}
		i = skipJSONWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
			if i >= len(b) || b[i] == '}' {
				return 0, false
			}
		} else if i >= len(b) || b[i] != '}' {
			return 0, false
		}
	}
	if i >= len(b) || b[i] != '}' {
		return 0, false
	}
	return i + 1, true
}

func fastScanCodexHistoryRow(b []byte, row *codexHistoryRow, payload *codexHistoryPayload) bool {
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	*row = codexHistoryRow{}
	i = skipJSONWS(b, i+1)
	for i < len(b) && b[i] != '}' {
		ks, ke, next, kok := scanSimpleJSONString(b, i)
		if !kok {
			return false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return false
		}
		i = skipJSONWS(b, i+1)
		switch string(b[ks:ke]) {
		case "type":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return false
				}
				row.Type, i = v, vnext
			}
		case "payload":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vnext, vok := fastScanCodexPayload(b, i, payload)
				if !vok {
					return false
				}
				row.Payload = payload
				i = vnext
			}
		case "item":
			start := i
			end, sok := skipJSONValue(b, i, 0)
			if !sok {
				return false
			}
			row.Item, i = b[start:end], end
		default:
			var sok bool
			i, sok = skipJSONValue(b, i, 0)
			if !sok {
				return false
			}
		}
		i = skipJSONWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
			if i >= len(b) || b[i] == '}' {
				return false
			}
		} else if i >= len(b) || b[i] != '}' {
			return false
		}
	}
	if i >= len(b) || b[i] != '}' {
		return false
	}
	return skipJSONWS(b, i+1) == len(b)
}

func fastScanPiHistoryRow(b []byte, row *piHistoryRow, msg *claudeHistoryMessage) bool {
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	*row = piHistoryRow{}
	i = skipJSONWS(b, i+1)
	for i < len(b) && b[i] != '}' {
		ks, ke, next, kok := scanSimpleJSONString(b, i)
		if !kok {
			return false
		}
		i = skipJSONWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return false
		}
		i = skipJSONWS(b, i+1)
		switch string(b[ks:ke]) {
		case "type":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				v, vnext, vok := readFastJSONString(b, i)
				if !vok {
					return false
				}
				row.Type, i = v, vnext
			}
		case "message":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vnext, vok := fastScanMessageObject(b, i, msg)
				if !vok {
					return false
				}
				row.Message = msg
				i = vnext
			}
		default:
			var sok bool
			i, sok = skipJSONValue(b, i, 0)
			if !sok {
				return false
			}
		}
		i = skipJSONWS(b, i)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
			if i >= len(b) || b[i] == '}' {
				return false
			}
		} else if i >= len(b) || b[i] != '}' {
			return false
		}
	}
	if i >= len(b) || b[i] != '}' {
		return false
	}
	return skipJSONWS(b, i+1) == len(b)
}

// claudeCompaction is the line a compaction leaves in the conversation, read from the compact_boundary row that Claude Code wrote about it.
func claudeCompaction(row []byte) protocol.TimelineItem {
	var ev map[string]any
	_ = json.Unmarshal(row, &ev)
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

func parseClaudeJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var (
		items     []protocol.TimelineItem
		row       claudeHistoryRow
		msgBuf    claudeHistoryMessage
		blocksBuf []claudeHistoryBlock
		textParts []string
	)
	toolIndex := make(map[string]int)

	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := trimASCIIBytes(raw)
		if len(line) == 0 {
			continue
		}
		if !bytes.Contains(line, claudeMessageKeyBytes) && !bytes.Contains(line, claudeCompactBytes) && !bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		if !fastScanClaudeHistoryRow(line, &row, &msgBuf) {
			row = claudeHistoryRow{}
			if json.Unmarshal(line, &row) != nil {
				continue
			}
		}
		if row.Type == "system" && row.Subtype == "compact_boundary" && !row.IsSidechain {
			items = append(items, claudeCompaction(line))
			continue
		}
		// Newer versions also keep the messages they sent to the model, in rows of the type api-request-blob.
		if row.Type != "" && row.Type != "user" && row.Type != "assistant" {
			continue
		}
		if row.Message == nil || row.IsMeta || row.IsSidechain {
			continue
		}
		if row.IsCompactSummary {
			// Older versions wrote the summary without the boundary before it.
			if n := len(items); n == 0 || items[n-1].Type != protocol.TimelineCompaction || items[n-1].Compaction.Kept != "" {
				items = append(items, claudeCompaction(nil))
			}
			items[len(items)-1].Compaction.Kept = strings.TrimSpace(extractBlockTextRaw(row.Message.Content))
			continue
		}
		role := row.Message.Role
		if role == "" {
			role = row.Type
		}
		contentRaw := trimASCIIBytes(row.Message.Content)
		if len(contentRaw) == 0 {
			continue
		}

		switch role {
		case "user":
			switch contentRaw[0] {
			case '"':
				content, next, ok := readFastJSONString(contentRaw, 0)
				if !ok || skipJSONWS(contentRaw, next) != len(contentRaw) {
					ok = json.Unmarshal(contentRaw, &content) == nil
				}
				if ok {
					if txt := strings.TrimSpace(content); txt != "" {
						items = append(items, protocol.TimelineItem{
							Type: protocol.TimelineUserMessage,
							Text: txt,
						})
					}
				}
			case '[':
				var blocks []claudeHistoryBlock
				var ok bool
				if blocks, ok = fastScanClaudeBlocks(contentRaw, blocksBuf); ok {
					blocksBuf = blocks
				} else {
					blocks = nil
					if json.Unmarshal(contentRaw, &blocks) != nil {
						continue
					}
				}
				textParts = textParts[:0]
				for i := range blocks {
					bm := &blocks[i]
					switch bm.Type {
					case "text":
						if t := strings.TrimSpace(bm.Text); t != "" {
							textParts = append(textParts, t)
						}
					case "tool_result":
						outText := extractBlockTextRaw(bm.Content)
						if idx, ok := toolIndex[bm.ToolUseID]; ok {
							if items[idx].Detail == nil {
								items[idx].Detail = &protocol.ToolCallDetail{Type: protocol.ToolDetailUnknown}
							}
							items[idx].Detail.Output = outText
							if bm.IsError {
								items[idx].ToolStatus = protocol.ToolCallFailed
							} else {
								items[idx].ToolStatus = protocol.ToolCallCompleted
							}
						}
					}
				}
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
			switch contentRaw[0] {
			case '"':
				content, next, ok := readFastJSONString(contentRaw, 0)
				if !ok || skipJSONWS(contentRaw, next) != len(contentRaw) {
					ok = json.Unmarshal(contentRaw, &content) == nil
				}
				if ok {
					if txt := strings.TrimSpace(content); txt != "" {
						items = append(items, protocol.TimelineItem{
							Type: protocol.TimelineAssistantMessage,
							Text: txt,
						})
					}
				}
			case '[':
				var blocks []claudeHistoryBlock
				var ok bool
				if blocks, ok = fastScanClaudeBlocks(contentRaw, blocksBuf); ok {
					blocksBuf = blocks
				} else {
					blocks = nil
					if json.Unmarshal(contentRaw, &blocks) != nil {
						continue
					}
				}
				textParts = textParts[:0]
				for i := range blocks {
					bm := &blocks[i]
					switch bm.Type {
					case "thinking":
						th := bm.Thinking
						if th == "" {
							th = bm.Text
						}
						if th = strings.TrimSpace(th); th != "" {
							items = append(items, protocol.TimelineItem{
								Type: protocol.TimelineReasoning,
								Text: th,
							})
						}
					case "tool_use":
						detail := normalizeToolDetail(bm.Name, bm.Input)
						toolIndex[bm.ID] = len(items)
						items = append(items, protocol.TimelineItem{
							Type:       protocol.TimelineToolCall,
							CallID:     bm.ID,
							ToolName:   bm.Name,
							ToolStatus: protocol.ToolCallCompleted,
							Detail:     detail,
						})
					case "text":
						if t := strings.TrimSpace(bm.Text); t != "" {
							textParts = append(textParts, t)
						}
					}
				}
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

type codexHistoryRow struct {
	Type    string               `json:"type"`
	Payload *codexHistoryPayload `json:"payload"`
	Item    json.RawMessage      `json:"item"`
}

type codexHistoryPayload struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Summary   json.RawMessage `json:"summary"`
	CallID    string          `json:"call_id"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Output    json.RawMessage `json:"output"`
	Message   string          `json:"message"`
	Text      string          `json:"text"`
	Item      json.RawMessage `json:"item"`
}

type codexHistoryItem struct {
	Type        string          `json:"type"`
	Text        string          `json:"text"`
	Content     json.RawMessage `json:"content"`
	SummaryText []string        `json:"summary_text"`
}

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

	var items []protocol.TimelineItem
	var fromModel []bool
	hasEvents := make(map[protocol.TimelineItemType]bool)
	callEvents := make(map[string]bool)
	toolIndex := make(map[string]int)
	add := func(model bool, it protocol.TimelineItem) {
		if it.Type != protocol.TimelineToolCall && it.Text == "" {
			return
		}
		if !model && it.Type != protocol.TimelineToolCall {
			hasEvents[it.Type] = true
		} else if !model && it.CallID != "" { // messages have no id either
			callEvents[it.CallID] = true
		}
		items = append(items, it)
		fromModel = append(fromModel, model)
	}
	addToolRaw := func(rawItem json.RawMessage) {
		var item map[string]any
		if json.Unmarshal(rawItem, &item) != nil || item == nil {
			return
		}
		if name, status, detail, ok := codexToolItem(item); ok {
			add(false, protocol.TimelineItem{Type: protocol.TimelineToolCall, CallID: firstString(item, "id"), ToolName: name, ToolStatus: status, Detail: detail})
		}
	}

	var (
		row        codexHistoryRow
		payloadBuf codexHistoryPayload
	)
	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := trimASCIIBytes(raw)
		if len(line) == 0 {
			continue
		}
		if !bytes.Contains(line, codexResponseItemBytes) &&
			!bytes.Contains(line, codexEventMsgBytes) &&
			!bytes.Contains(line, codexItemCompletedBytes) &&
			!bytes.Contains(line, codexCompactedBytes) &&
			!bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		if !fastScanCodexHistoryRow(line, &row, &payloadBuf) {
			row = codexHistoryRow{}
			if json.Unmarshal(line, &row) != nil {
				continue
			}
		}
		switch row.Type {
		case "compacted":
			if row.Payload == nil {
				continue
			}
			kept := codexKept(row.Payload.Message)
			// The model wrote the summary as a reply, which the file has right before this row.
			if n := len(items); kept != "" && n > 0 && fromModel[n-1] && items[n-1].Type == protocol.TimelineAssistantMessage && items[n-1].Text == kept {
				items, fromModel = items[:n-1], fromModel[:n-1]
			}
			items = append(items, protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: &protocol.CompactionDetail{Trigger: protocol.CompactionAuto, Kept: kept}})
			fromModel = append(fromModel, false)
		case "response_item":
			payload := row.Payload
			if payload == nil {
				continue
			}
			switch payload.Type {
			case "message":
				txt := extractCodexMessageContentRaw(payload.Content)
				switch payload.Role {
				case "user":
					add(true, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
				case "assistant":
					add(true, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
				}
			case "reasoning":
				add(true, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: extractCodexMessageContentRaw(payload.Summary)})
			case "function_call":
				callID := payload.CallID
				if callID == "" {
					callID = payload.ID
				}
				var argsMap map[string]any
				if payload.Arguments != "" {
					_ = json.Unmarshal([]byte(payload.Arguments), &argsMap)
				}
				detail := normalizeToolDetail(payload.Name, argsMap)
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
					ToolName:   payload.Name,
					ToolStatus: protocol.ToolCallCompleted,
					Detail:     detail,
				})
			case "function_call_output":
				if idx, ok := toolIndex[payload.CallID]; ok {
					items[idx].Detail.Output = extractBlockTextRaw(payload.Output)
				}
			}

		case "event_msg":
			payload := row.Payload
			if payload == nil {
				continue
			}
			switch payload.Type {
			case "user_message":
				msg := payload.Message
				if msg == "" {
					msg = payload.Text
				}
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: strings.TrimSpace(msg)})
			case "agent_message":
				msg := payload.Message
				if msg == "" {
					msg = payload.Text
				}
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: strings.TrimSpace(msg)})
			case "agent_reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(payload.Text)})
			case "item_completed":
				if len(payload.Item) == 0 {
					continue
				}
				var it codexHistoryItem
				if json.Unmarshal(payload.Item, &it) != nil {
					continue
				}
				switch it.Type {
				case "UserMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: extractCodexMessageContentRaw(it.Content)})
				case "AgentMessage":
					add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: extractCodexMessageContentRaw(it.Content)})
				case "Reasoning":
					var sb strings.Builder
					for _, s := range it.SummaryText {
						if s != "" {
							if sb.Len() > 0 {
								sb.WriteByte('\n')
							}
							sb.WriteString(s)
						}
					}
					add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: strings.TrimSpace(sb.String())})
				default:
					addToolRaw(payload.Item)
				}
			}

		case "item.completed":
			if len(row.Item) == 0 {
				continue
			}
			var it codexHistoryItem
			if json.Unmarshal(row.Item, &it) != nil {
				continue
			}
			txt := strings.TrimSpace(it.Text)
			switch it.Type {
			case "user_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineUserMessage, Text: txt})
			case "agent_message":
				add(false, protocol.TimelineItem{Type: protocol.TimelineAssistantMessage, Text: txt})
			case "reasoning":
				add(false, protocol.TimelineItem{Type: protocol.TimelineReasoning, Text: txt})
			default:
				addToolRaw(row.Item)
			}
		}
	}
	shown := items[:0]
	for i, it := range items {
		if !fromModel[i] || !hasEvents[it.Type] && !callEvents[it.CallID] {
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

type piHistoryRow struct {
	Type    string                `json:"type"`
	Message *claudeHistoryMessage `json:"message"`
}

func parsePiJSONLFile(path string) ([]protocol.TimelineItem, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var (
		items  []protocol.TimelineItem
		row    piHistoryRow
		msgBuf claudeHistoryMessage
	)
	lines := stdiorpc.NewLineReader(f)
	for raw := range lines.Lines() {
		line := trimASCIIBytes(raw)
		if len(line) == 0 {
			continue
		}
		if bytes.Contains(line, piCompactionBytes) {
			var rawRow map[string]any
			if json.Unmarshal(line, &rawRow) == nil && firstString(rawRow, "type") == "compaction" {
				items = append(items, protocol.TimelineItem{Type: protocol.TimelineCompaction, Compaction: piCompaction(rawRow)})
				continue
			}
		}
		if !bytes.Contains(line, claudeMessageKeyBytes) && !bytes.Contains(line, unicodeEscapeBytes) {
			continue
		}
		if !fastScanPiHistoryRow(line, &row, &msgBuf) {
			row = piHistoryRow{}
			if json.Unmarshal(line, &row) != nil {
				continue
			}
		}
		if row.Type != "message" || row.Message == nil {
			continue
		}
		txt := extractCodexMessageContentRaw(row.Message.Content)
		if txt == "" {
			continue
		}
		switch row.Message.Role {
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
