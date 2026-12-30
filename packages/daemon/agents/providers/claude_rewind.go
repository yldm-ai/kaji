//go:build !js

package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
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
		var e map[string]any
		if decodeJSONPreservingNumbers(line, &e) != nil {
			return true, nil
		}
		if id, _ := e["uuid"].(string); id != "" {
			if _, ok := lineOf[id]; !ok {
				lineOf[id] = n
			}
		}
		if text, ok := claudePromptText(e); ok {
			prompts++
			if len(last) == dropTurns {
				last = append(last[:0], last[1:]...)
			}
			last = append(last, prompt{n, text})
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
	// Encoder.Encode ends each entry with the newline JSONL needs.
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	err = eachTranscriptLine(transcriptPath, func(n int, line []byte) (bool, error) {
		if n >= cut.line {
			return false, nil
		}
		var e map[string]any
		// A line that is not JSON is copied as is, as Claude Code's own reader skips it.
		if decodeJSONPreservingNumbers(line, &e) != nil || e == nil {
			_, _ = out.Write(line)
			return true, out.WriteByte('\n')
		}
		// A summary names the leaf it summarizes; one whose leaf was cut away would title the fork after removed turns.
		if firstString(e, "type") == "summary" {
			if leaf := firstString(e, "leafUuid"); leaf != "" {
				if at, ok := lineOf[leaf]; !ok || at >= cut.line {
					return true, nil
				}
			}
		}
		if _, ok := e["sessionId"]; ok {
			e["sessionId"] = newID
		}
		return true, enc.Encode(e)
	})
	if err = errors.Join(err, out.Flush(), f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(dst))
	}
	return newID, nil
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

// claudeAside reports a transcript entry that is not part of the conversation: a note to the model, a compaction summary or what a subagent said.
func claudeAside(e map[string]any) bool {
	for _, flag := range []string{"isMeta", "isSidechain", "isCompactSummary"} {
		if v, _ := e[flag].(bool); v {
			return true
		}
	}
	return false
}

// claudePromptText returns the text of a transcript entry that is a prompt the user (or Kaji on their behalf) sent, as opposed to tool results, meta entries, compaction summaries and subagent sidechains.
func claudePromptText(e map[string]any) (string, bool) {
	if e == nil || firstString(e, "type") != "user" {
		return "", false
	}
	if claudeAside(e) {
		return "", false
	}
	msg, _ := e["message"].(map[string]any)
	if msg == nil {
		return "", false
	}
	switch content := msg["content"].(type) {
	case string:
		text := strings.TrimSpace(content)
		return text, text != ""
	case []any:
		var parts []string
		for _, rawBlock := range content {
			block, ok := rawBlock.(map[string]any)
			if !ok {
				continue
			}
			switch firstString(block, "type") {
			case "tool_result":
				return "", false
			case "text":
				if t := strings.TrimSpace(firstString(block, "text")); t != "" {
					parts = append(parts, t)
				}
			}
		}
		text := strings.Join(parts, "\n")
		return text, text != ""
	}
	return "", false
}

// decodeJSONPreservingNumbers decodes like json.Unmarshal but keeps numbers as json.Number, so re-encoding a transcript entry does not change how its numbers are written.
func decodeJSONPreservingNumbers(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}
