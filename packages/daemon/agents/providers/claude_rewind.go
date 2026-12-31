//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-json-experiment/json/jsontext"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RewindConversation forks the Claude Code session at the first removed prompt, mirroring the Agent SDK's forkSession(upToMessageId): the transcript entries before that prompt are copied into a new session file beside the original, under a new session id. The original transcript is left untouched, so `claude --resume <old id>` still recovers it.
func (c *ClaudeProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	if req.ProviderSession == nil || strings.TrimSpace(req.ProviderSession.ProviderSessionID) == "" {
		return nil, ErrRewindUnsupported
	}
	if req.DropTurns <= 0 {
		return req.ProviderSession, nil
	}
	transcript := findFileByName(filepath.Join(claudeConfigDir(req.Launch), "projects"), req.ProviderSession.ProviderSessionID+".jsonl")
	if transcript == "" {
		return nil, fmt.Errorf("claude transcript for session %s not found", req.ProviderSession.ProviderSessionID)
	}
	newID, err := forkClaudeTranscript(transcript, req.DropTurns, req.TargetText)
	if err != nil {
		return nil, err
	}
	return &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: newID}, nil
}

var (
	claudeRewindIsMetaKey           = []byte(`"isMeta"`)
	claudeRewindIsSidechainKey      = []byte(`"isSidechain"`)
	claudeRewindIsCompactSummaryKey = []byte(`"isCompactSummary"`)
	claudeRewindSessionIDKey        = []byte(`"sessionId"`)
)

// forkClaudeTranscript writes a copy of transcriptPath that ends right before the dropTurns-th prompt from the end, and returns the new session id. It reads the file twice, a line at a time: a long session's transcript can have more than a gigabyte.
func forkClaudeTranscript(transcriptPath string, dropTurns int, targetText string) (string, error) {
	type prompt struct {
		line int
		text string
	}
	// The last dropTurns prompts, of prompts in all, and the line of each entry.
	var last []prompt
	prompts := 0
	lineOf := map[string]int{}
	if err := eachTranscriptLine(transcriptPath, func(n int, line []byte) (bool, error) {
		if len(line) == 0 || line[0] != '{' || !gjson.ValidBytes(line) {
			return true, nil
		}
		if r := gjson.GetBytes(line, "uuid"); r.Type == gjson.String && r.Str != "" {
			if _, ok := lineOf[r.Str]; !ok {
				lineOf[strings.Clone(r.Str)] = n
			}
		}
		typRes := gjson.GetBytes(line, "type")
		if typRes.Type != gjson.String || typRes.Str != "user" {
			return true, nil
		}
		if (bytes.Contains(line, claudeRewindIsMetaKey) && gjson.GetBytes(line, "isMeta").Type == gjson.True) ||
			(bytes.Contains(line, claudeRewindIsSidechainKey) && gjson.GetBytes(line, "isSidechain").Type == gjson.True) ||
			(bytes.Contains(line, claudeRewindIsCompactSummaryKey) && gjson.GetBytes(line, "isCompactSummary").Type == gjson.True) {
			return true, nil
		}
		if text, ok := claudePromptTextFromContent(gjson.GetBytes(line, "message.content")); ok && !ClaudeInterruptNote(text) {
			prompts++
			if len(last) == dropTurns {
				last = append(last[:0], last[1:]...)
			}
			last = append(last, prompt{n, strings.Clone(text)})
		}
		return true, nil
	}); err != nil {
		return "", err
	}
	if dropTurns > prompts {
		return "", fmt.Errorf("claude session has %d prompts, cannot drop %d", prompts, dropTurns)
	}
	cut := last[0]
	if !promptMatchesTarget(cut.text, targetText) {
		return "", errors.New("claude transcript prompt does not match the rewind target")
	}

	newID := uuid.NewString()
	dst := filepath.Join(filepath.Dir(transcriptPath), newID+".jsonl")
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	out := bufio.NewWriterSize(f, 256<<10)
	var lineReader bytes.Reader
	dec := jsontext.NewDecoder(&lineReader,
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	enc := jsontext.NewEncoder(out,
		jsontext.EscapeForHTML(false),
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	err = eachTranscriptLine(transcriptPath, func(n int, line []byte) (bool, error) {
		if n >= cut.line {
			return false, nil
		}
		// A line that is not a JSON object is copied as is, as Claude Code's own reader skips it.
		if len(line) == 0 || line[0] != '{' || !gjson.ValidBytes(line) {
			if _, werr := out.Write(line); werr != nil {
				return true, werr
			}
			return true, out.WriteByte('\n')
		}
		// A summary names the leaf it summarizes; one whose leaf was cut away would title the fork after removed turns.
		if typ := gjson.GetBytes(line, "type"); typ.Type == gjson.String && typ.Str == "summary" {
			if leaf := gjson.GetBytes(line, "leafUuid"); leaf.Type == gjson.String && leaf.Str != "" {
				if at, ok := lineOf[leaf.Str]; !ok || at >= cut.line {
					return true, nil
				}
			}
		}
		if !bytes.Contains(line, claudeRewindSessionIDKey) || !gjson.GetBytes(line, "sessionId").Exists() {
			if _, werr := out.Write(line); werr != nil {
				return true, werr
			}
			return true, out.WriteByte('\n')
		}
		return true, rewriteTranscriptSessionID(&lineReader, dec, enc, out, line, newID)
	})
	if err = errors.Join(err, out.Flush(), f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(dst))
	}
	return newID, nil
}

func rewriteTranscriptSessionID(r *bytes.Reader, dec *jsontext.Decoder, enc *jsontext.Encoder, out io.Writer, line []byte, newID string) error {
	r.Reset(line)
	dec.Reset(r,
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	enc.Reset(out,
		jsontext.EscapeForHTML(false),
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if err := enc.WriteToken(tok); err != nil {
		return err
	}
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		isSessionID := keyTok.String() == "sessionId"
		if err := enc.WriteToken(keyTok); err != nil {
			return err
		}
		val, err := dec.ReadValue()
		if err != nil {
			return err
		}
		if isSessionID {
			if err := enc.WriteToken(jsontext.String(newID)); err != nil {
				return err
			}
		} else {
			if err := enc.WriteValue(val); err != nil {
				return err
			}
		}
	}
	endTok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	return enc.WriteToken(endTok)
}

// eachTranscriptLine calls fn with the lines of the file at path that are not empty, numbered from 0, until it returns false or an error. line is valid during the call.
func eachTranscriptLine(path string, fn func(n int, line []byte) (bool, error)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	lines, n := stdiorpc.NewLineReader(f), 0
	for line := range lines.Lines() {
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		if more, err := fn(n, line); err != nil || !more {
			return err
		}
		n++
	}
	return lines.Err()
}

// ClaudeInterruptNote reports whether text is what Claude Code writes in the name of the user when a turn is stopped, which is no prompt.
func ClaudeInterruptNote(text string) bool {
	text = strings.TrimSpace(text)
	return text == "[Request interrupted by user]" || text == "[Request interrupted by user for tool use]"
}

// claudePromptTextFromContent extracts the user prompt text from a Claude transcript "message.content" value.
func claudePromptTextFromContent(content gjson.Result) (string, bool) {
	switch content.Type {
	case gjson.String:
		text := strings.TrimSpace(content.Str)
		return text, text != ""
	case gjson.JSON:
		if !content.IsArray() {
			return "", false
		}
		var sb strings.Builder
		var first string
		count := 0
		hasToolResult := false
		content.ForEach(func(_, block gjson.Result) bool {
			if !block.IsObject() {
				return true
			}
			var btype, btext string
			block.ForEach(func(k, v gjson.Result) bool {
				if v.Type != gjson.String {
					return true
				}
				switch k.Str {
				case "type":
					btype = v.Str
				case "text":
					btext = v.Str
				}
				return true
			})
			switch btype {
			case "tool_result":
				hasToolResult = true
				return false
			case "text":
				if t := strings.TrimSpace(btext); t != "" {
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
			}
			return true
		})
		if hasToolResult || count == 0 {
			return "", false
		}
		if count == 1 {
			return first, true
		}
		return sb.String(), true
	}
	return "", false
}
