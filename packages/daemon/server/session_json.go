//go:build !js

package server

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const hexDigits = "0123456789abcdef"

// safeJSONByte reports whether an ASCII byte can be emitted verbatim inside a JSON string
// with Go's default escapeHTML=true rules.
var safeJSONByte = [128]bool{
	' ': true, '!': true, '#': true, '$': true, '%': true, '\'': true,
	'(': true, ')': true, '*': true, '+': true, ',': true, '-': true, '.': true, '/': true,
	'0': true, '1': true, '2': true, '3': true, '4': true, '5': true, '6': true, '7': true, '8': true, '9': true,
	':': true, ';': true, '=': true, '?': true, '@': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true,
	'I': true, 'J': true, 'K': true, 'L': true, 'M': true, 'N': true, 'O': true, 'P': true,
	'Q': true, 'R': true, 'S': true, 'T': true, 'U': true, 'V': true, 'W': true, 'X': true,
	'Y': true, 'Z': true, '[': true, ']': true, '^': true, '_': true, '`': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true,
	'i': true, 'j': true, 'k': true, 'l': true, 'm': true, 'n': true, 'o': true, 'p': true,
	'q': true, 'r': true, 's': true, 't': true, 'u': true, 'v': true, 'w': true, 'x': true,
	'y': true, 'z': true, '{': true, '|': true, '}': true, '~': true, 0x7f: true,
}

// appendJSONString appends s encoded as a JSON string matching Go's encoding/json default
// escapeHTML=true rules without reflection or interface boxing.
func appendJSONString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if safeJSONByte[b] {
				i++
				continue
			}
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			switch b {
			case '\\', '"':
				dst = append(dst, '\\', b)
			case '\b':
				dst = append(dst, '\\', 'b')
			case '\f':
				dst = append(dst, '\\', 'f')
			case '\n':
				dst = append(dst, '\\', 'n')
			case '\r':
				dst = append(dst, '\\', 'r')
			case '\t':
				dst = append(dst, '\\', 't')
			default:
				dst = append(dst, '\\', 'u', '0', '0', hexDigits[b>>4], hexDigits[b&0xf])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			dst = append(dst, "\ufffd"...)
			i += size
			start = i
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			if start < i {
				dst = append(dst, s[start:i]...)
			}
			if r == '\u2028' {
				dst = append(dst, `\u2028`...)
			} else {
				dst = append(dst, `\u2029`...)
			}
			i += size
			start = i
			continue
		}
		i += size
	}
	if start < len(s) {
		dst = append(dst, s[start:]...)
	}
	return append(dst, '"')
}

func appendJSONTime(dst []byte, t time.Time) ([]byte, bool) {
	year, month, day := t.Date()
	if year < 0 || year >= 10000 {
		return dst, false
	}
	hour, min, sec := t.Clock()
	nsec := t.Nanosecond()
	_, off := t.Zone()
	var buf [38]byte
	buf[0] = '"'
	buf[1] = byte('0' + year/1000)
	buf[2] = byte('0' + (year/100)%10)
	buf[3] = byte('0' + (year/10)%10)
	buf[4] = byte('0' + year%10)
	buf[5] = '-'
	m := int(month)
	buf[6] = byte('0' + m/10)
	buf[7] = byte('0' + m%10)
	buf[8] = '-'
	buf[9] = byte('0' + day/10)
	buf[10] = byte('0' + day%10)
	buf[11] = 'T'
	buf[12] = byte('0' + hour/10)
	buf[13] = byte('0' + hour%10)
	buf[14] = ':'
	buf[15] = byte('0' + min/10)
	buf[16] = byte('0' + min%10)
	buf[17] = ':'
	buf[18] = byte('0' + sec/10)
	buf[19] = byte('0' + sec%10)
	pos := 20
	if nsec != 0 {
		buf[pos] = '.'
		pos++
		v := nsec
		for i := pos + 8; i >= pos; i-- {
			buf[i] = byte('0' + v%10)
			v /= 10
		}
		end := pos + 9
		for end > pos && buf[end-1] == '0' {
			end--
		}
		pos = end
	}
	if off == 0 {
		buf[pos] = 'Z'
		pos++
	} else {
		sign := byte('+')
		if off < 0 {
			sign = '-'
			off = -off
		}
		offMin := off / 60
		offH := offMin / 60
		offM := offMin % 60
		if offH >= 100 {
			dst = append(dst, '"')
			dst = t.AppendFormat(dst, time.RFC3339Nano)
			return append(dst, '"'), true
		}
		buf[pos] = sign
		buf[pos+1] = byte('0' + offH/10)
		buf[pos+2] = byte('0' + offH%10)
		buf[pos+3] = ':'
		buf[pos+4] = byte('0' + offM/10)
		buf[pos+5] = byte('0' + offM%10)
		pos += 6
	}
	buf[pos] = '"'
	return append(dst, buf[:pos+1]...), true
}

// appendJSONFloat64 formats f matching Go's encoding/json floatEncoder rules.
func appendJSONFloat64(dst []byte, f float64) ([]byte, bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return dst, false
	}
	abs := math.Abs(f)
	fmtByte := byte('f')
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		fmtByte = 'e'
	}
	start := len(dst)
	dst = strconv.AppendFloat(dst, f, fmtByte, -1, 64)
	if fmtByte == 'e' {
		n := len(dst)
		if n >= start+4 && dst[n-4] == 'e' && dst[n-3] == '-' && dst[n-2] == '0' {
			dst[n-2] = dst[n-1]
			dst = dst[:n-1]
		}
	}
	return dst, true
}

func appendJSONStringSlice(dst []byte, ss []string) []byte {
	dst = append(dst, '[')
	for i, s := range ss {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONString(dst, s)
	}
	return append(dst, ']')
}

func appendJSONStringMap(dst []byte, m map[string]string) []byte {
	dst = append(dst, '{')
	n := len(m)
	if n == 1 {
		for k, v := range m {
			dst = appendJSONString(dst, k)
			dst = append(dst, ':')
			dst = appendJSONString(dst, v)
		}
		return append(dst, '}')
	}
	var stackKeys [8]string
	var keys []string
	if n <= len(stackKeys) {
		keys = stackKeys[:0]
	} else {
		keys = make([]string, 0, n)
	}
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, k := range keys {
		if i > 0 {
			dst = append(dst, ',')
		}
		dst = appendJSONString(dst, k)
		dst = append(dst, ':')
		dst = appendJSONString(dst, m[k])
	}
	return append(dst, '}')
}

// Field-count guards ensure that adding fields to protocol structs safely falls back to encoding/json.
var (
	timelineItemFastEncode = reflect.TypeOf(protocol.TimelineItem{}).NumField() == 43 &&
		reflect.TypeOf(protocol.ToolCallDetail{}).NumField() == 16 &&
		reflect.TypeOf(protocol.TurnRepeat{}).NumField() == 2 &&
		reflect.TypeOf(protocol.TurnRetry{}).NumField() == 4 &&
		reflect.TypeOf(protocol.ModelHandover{}).NumField() == 3 &&
		reflect.TypeOf(protocol.TurnDiffStat{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionUsage{}).NumField() == 7
	timelineRowFastEncode     = reflect.TypeOf(protocol.TimelineRow{}).NumField() == 6
	streamEventFastEncode     = reflect.TypeOf(protocol.SessionStreamEvent{}).NumField() == 12 && reflect.TypeOf(protocol.SessionUsage{}).NumField() == 7
	fetchTimelineFastEncode   = reflect.TypeOf(protocol.FetchTimelineResponse{}).NumField() == 14
	sessionSnapshotFastEncode = reflect.TypeOf(protocol.SessionSnapshot{}).NumField() == 62 &&
		reflect.TypeOf(protocol.SessionFinish{}).NumField() == 5 &&
		reflect.TypeOf(protocol.SessionKept{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionProgress{}).NumField() == 11 &&
		reflect.TypeOf(protocol.SessionRecheck{}).NumField() == 3 &&
		reflect.TypeOf(protocol.SessionNeed{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionTestResults{}).NumField() == 5 &&
		reflect.TypeOf(protocol.SessionTodoProgress{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionLimits{}).NumField() == 7 &&
		reflect.TypeOf(protocol.ChildBudget{}).NumField() == 6 &&
		reflect.TypeOf(protocol.TurnLimit{}).NumField() == 7 &&
		reflect.TypeOf(protocol.SessionPersistenceHandle{}).NumField() == 4 &&
		reflect.TypeOf(protocol.SessionUsage{}).NumField() == 7 &&
		reflect.TypeOf(protocol.SessionWaitingOn{}).NumField() == 3 &&
		reflect.TypeOf(protocol.SessionRecap{}).NumField() == 5 &&
		reflect.TypeOf(protocol.RuleProposal{}).NumField() == 4 &&
		reflect.TypeOf(protocol.AutoCompactSetting{}).NumField() == 2 &&
		reflect.TypeOf(protocol.PermissionRule{}).NumField() == 4 &&
		reflect.TypeOf(protocol.LaterMessage{}).NumField() == 6
	connectedClientFastEncode    = reflect.TypeOf(protocol.ConnectedClient{}).NumField() == 14
	usageHistoryFastEncode       = reflect.TypeOf(protocol.UsageHistory{}).NumField() == 2 && reflect.TypeOf(protocol.UsageHistoryRow{}).NumField() == 11
	remoteDesktopInputFastDecode = reflect.TypeOf(protocol.RemoteDesktopInput{}).NumField() == 13
	terminalInfoFastEncode       = reflect.TypeOf(protocol.TerminalInfo{}).NumField() == 16 &&
		reflect.TypeOf(protocol.TerminalActivity{}).NumField() == 3
	fileUpdatePayloadFastEncode = reflect.TypeOf(protocol.FileUpdatePayload{}).NumField() == 2 &&
		reflect.TypeOf(protocol.FileVersion{}).NumField() == 9
	checkoutStatusFastEncode = reflect.TypeOf(protocol.CheckoutStatus{}).NumField() == 24 &&
		reflect.TypeOf(protocol.PullRequestInfo{}).NumField() == 22 &&
		reflect.TypeOf(protocol.CICheck{}).NumField() == 5 &&
		reflect.TypeOf(protocol.ForgeInfo{}).NumField() == 6
	checkoutStatusEventFastEncode = reflect.TypeOf(protocol.CheckoutStatusEvent{}).NumField() == 2 && checkoutStatusFastEncode
	workspaceFastEncode           = reflect.TypeOf(protocol.Workspace{}).NumField() == 45 &&
		reflect.TypeOf(protocol.ArenaCheck{}).NumField() == 7 &&
		reflect.TypeOf(protocol.WorktreeRemovalError{}).NumField() == 4 &&
		reflect.TypeOf(protocol.UntrustedWorkspaceSource{}).NumField() == 4 &&
		checkoutStatusFastEncode
	projectFastEncode = reflect.TypeOf(protocol.Project{}).NumField() == 19 &&
		reflect.TypeOf(protocol.ScriptConfig{}).NumField() == 9
)

func appendSessionUsageJSONFast(dst []byte, u *protocol.SessionUsage) ([]byte, bool) {
	dst = append(dst, '{')
	wrote := false
	if u.InputTokens != 0 {
		dst = append(dst, `"inputTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.InputTokens), 10)
		wrote = true
	}
	if u.CachedInputTokens != 0 {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"cachedInputTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.CachedInputTokens), 10)
		wrote = true
	}
	if u.OutputTokens != 0 {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"outputTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.OutputTokens), 10)
		wrote = true
	}
	if u.TotalCostUSD != 0 {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"totalCostUsd":`...)
		var ok bool
		if dst, ok = appendJSONFloat64(dst, u.TotalCostUSD); !ok {
			return dst, false
		}
		wrote = true
	}
	if u.CostUnknown {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"costUnknown":true`...)
		wrote = true
	}
	if u.ContextWindowMaxTokens != 0 {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"contextWindowMaxTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.ContextWindowMaxTokens), 10)
		wrote = true
	}
	if u.ContextWindowUsed != 0 {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"contextWindowUsedTokens":`...)
		dst = strconv.AppendInt(dst, int64(u.ContextWindowUsed), 10)
	}
	return append(dst, '}'), true
}

func appendTurnRepeatJSONFast(dst []byte, r *protocol.TurnRepeat) []byte {
	dst = append(dst, `{"tool":`...)
	dst = appendJSONString(dst, r.Tool)
	dst = append(dst, `,"calls":`...)
	dst = strconv.AppendInt(dst, int64(r.Calls), 10)
	return append(dst, '}')
}

func appendTurnRetryJSONFast(dst []byte, r *protocol.TurnRetry) []byte {
	dst = append(dst, `{"attempt":`...)
	dst = strconv.AppendInt(dst, int64(r.Attempt), 10)
	dst = append(dst, `,"max":`...)
	dst = strconv.AppendInt(dst, int64(r.Max), 10)
	dst = append(dst, `,"waitSeconds":`...)
	dst = strconv.AppendInt(dst, int64(r.WaitSeconds), 10)
	if r.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendJSONString(dst, r.Error)
	}
	return append(dst, '}')
}

func appendModelHandoverJSONFast(dst []byte, h *protocol.ModelHandover) []byte {
	dst = append(dst, '{')
	wrote := false
	if h.FromModel != "" {
		dst = append(dst, `"fromModel":`...)
		dst = appendJSONString(dst, h.FromModel)
		wrote = true
	}
	if h.ToModel != "" {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"toModel":`...)
		dst = appendJSONString(dst, h.ToModel)
		wrote = true
	}
	if h.Error != "" {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"error":`...)
		dst = appendJSONString(dst, h.Error)
	}
	return append(dst, '}')
}

func appendTurnDiffStatJSONFast(dst []byte, d *protocol.TurnDiffStat) []byte {
	dst = append(dst, `{"additions":`...)
	dst = strconv.AppendInt(dst, int64(d.Additions), 10)
	dst = append(dst, `,"deletions":`...)
	dst = strconv.AppendInt(dst, int64(d.Deletions), 10)
	dst = append(dst, `,"files":`...)
	dst = strconv.AppendInt(dst, int64(d.Files), 10)
	if d.SharedWorktree {
		dst = append(dst, `,"sharedWorktree":true`...)
	}
	return append(dst, '}')
}

func appendTimelineItemJSONFast(dst []byte, it *protocol.TimelineItem) ([]byte, bool) {
	if !timelineItemFastEncode ||
		len(it.Attachments) > 0 ||
		(it.Detail != nil && (len(it.Detail.RawInput) > 0 || len(it.Detail.Pictures) > 0 || it.Detail.Writing != nil)) ||
		len(it.Todos) > 0 ||
		it.Stall != nil ||
		it.Limit != nil ||
		it.RemoteStop != nil || it.RemoteRuns != nil || it.ChatAnswer != nil ||
		len(it.PluginData) > 0 ||
		it.Goal != nil ||
		it.AutoReview != nil ||
		it.Compaction != nil ||
		it.Cancel != nil ||
		it.Restack != nil ||
		it.Asked != nil {
		return dst, false
	}
	dst = append(dst, `{"type":`...)
	dst = appendJSONString(dst, string(it.Type))
	if it.ID != "" {
		dst = append(dst, `,"id":`...)
		dst = appendJSONString(dst, it.ID)
	}
	if it.TurnID != "" {
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONString(dst, it.TurnID)
	}
	if it.ProviderMessageID != "" {
		dst = append(dst, `,"providerMessageId":`...)
		dst = appendJSONString(dst, it.ProviderMessageID)
	}
	if it.Text != "" {
		dst = append(dst, `,"text":`...)
		dst = appendJSONString(dst, it.Text)
	}
	if it.CallID != "" {
		dst = append(dst, `,"callId":`...)
		dst = appendJSONString(dst, it.CallID)
	}
	if it.ToolName != "" {
		dst = append(dst, `,"toolName":`...)
		dst = appendJSONString(dst, it.ToolName)
	}
	if it.ToolStatus != "" {
		dst = append(dst, `,"toolStatus":`...)
		dst = appendJSONString(dst, string(it.ToolStatus))
	}
	if d := it.Detail; d != nil {
		dst = append(dst, `,"detail":{"type":`...)
		dst = appendJSONString(dst, string(d.Type))
		if d.Command != "" {
			dst = append(dst, `,"command":`...)
			dst = appendJSONString(dst, d.Command)
		}
		if d.Cwd != "" {
			dst = append(dst, `,"cwd":`...)
			dst = appendJSONString(dst, d.Cwd)
		}
		if d.ExitCode != nil {
			dst = append(dst, `,"exitCode":`...)
			dst = strconv.AppendInt(dst, int64(*d.ExitCode), 10)
		}
		if d.Output != "" {
			dst = append(dst, `,"output":`...)
			dst = appendJSONString(dst, d.Output)
		}
		if d.FilePath != "" {
			dst = append(dst, `,"filePath":`...)
			dst = appendJSONString(dst, d.FilePath)
		}
		if d.OldString != "" {
			dst = append(dst, `,"oldString":`...)
			dst = appendJSONString(dst, d.OldString)
		}
		if d.NewString != "" {
			dst = append(dst, `,"newString":`...)
			dst = appendJSONString(dst, d.NewString)
		}
		if d.Content != "" {
			dst = append(dst, `,"content":`...)
			dst = appendJSONString(dst, d.Content)
		}
		if d.Query != "" {
			dst = append(dst, `,"query":`...)
			dst = appendJSONString(dst, d.Query)
		}
		if d.URL != "" {
			dst = append(dst, `,"url":`...)
			dst = appendJSONString(dst, d.URL)
		}
		if d.SubAgentID != "" {
			dst = append(dst, `,"subAgentId":`...)
			dst = appendJSONString(dst, d.SubAgentID)
		}
		if d.Description != "" {
			dst = append(dst, `,"description":`...)
			dst = appendJSONString(dst, d.Description)
		}
		dst = append(dst, '}')
	}
	if it.ErrorCode != "" {
		dst = append(dst, `,"errorCode":`...)
		dst = appendJSONString(dst, it.ErrorCode)
	}
	if it.Repeat != nil {
		dst = append(dst, `,"repeat":`...)
		dst = appendTurnRepeatJSONFast(dst, it.Repeat)
	}
	if it.Retry != nil {
		dst = append(dst, `,"retry":`...)
		dst = appendTurnRetryJSONFast(dst, it.Retry)
	}
	if it.Severity != "" {
		dst = append(dst, `,"severity":`...)
		dst = appendJSONString(dst, it.Severity)
	}
	if it.Handover != nil {
		dst = append(dst, `,"handover":`...)
		dst = appendModelHandoverJSONFast(dst, it.Handover)
	}
	if it.FromProvider != "" {
		dst = append(dst, `,"fromProvider":`...)
		dst = appendJSONString(dst, it.FromProvider)
	}
	if it.ToProvider != "" {
		dst = append(dst, `,"toProvider":`...)
		dst = appendJSONString(dst, it.ToProvider)
	}
	if it.CheckpointRef != "" {
		dst = append(dst, `,"checkpointRef":`...)
		dst = appendJSONString(dst, it.CheckpointRef)
	}
	if it.EndCheckpointRef != "" {
		dst = append(dst, `,"endCheckpointRef":`...)
		dst = appendJSONString(dst, it.EndCheckpointRef)
	}
	if it.TurnDiff != nil {
		dst = append(dst, `,"turnDiff":`...)
		dst = appendTurnDiffStatJSONFast(dst, it.TurnDiff)
	}
	if it.TurnDurationMs != 0 {
		dst = append(dst, `,"turnDurationMs":`...)
		dst = strconv.AppendInt(dst, it.TurnDurationMs, 10)
	}
	if it.TurnToolCalls != 0 {
		dst = append(dst, `,"turnToolCalls":`...)
		dst = strconv.AppendInt(dst, int64(it.TurnToolCalls), 10)
	}
	if it.TurnModel != "" {
		dst = append(dst, `,"turnModel":`...)
		dst = appendJSONString(dst, it.TurnModel)
	}
	if it.TurnUsage != nil {
		dst = append(dst, `,"turnUsage":`...)
		var ok bool
		if dst, ok = appendSessionUsageJSONFast(dst, it.TurnUsage); !ok {
			return dst, false
		}
	}
	if it.Streaming {
		dst = append(dst, `,"streaming":true`...)
	}
	if it.PluginID != "" {
		dst = append(dst, `,"pluginId":`...)
		dst = appendJSONString(dst, it.PluginID)
	}
	if it.Title != "" {
		dst = append(dst, `,"title":`...)
		dst = appendJSONString(dst, it.Title)
	}
	if it.VisualID != "" {
		dst = append(dst, `,"visualId":`...)
		dst = appendJSONString(dst, it.VisualID)
	}
	if it.VisualHeight != 0 {
		dst = append(dst, `,"visualHeight":`...)
		dst = strconv.AppendInt(dst, int64(it.VisualHeight), 10)
	}
	if it.Interrupted != "" {
		dst = append(dst, `,"interrupted":`...)
		dst = appendJSONString(dst, it.Interrupted)
	}
	return append(dst, '}'), true
}

func appendTimelineRowJSONFast(dst []byte, r *protocol.TimelineRow) ([]byte, bool) {
	if !timelineRowFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, r.SessionID)
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(r.Epoch), 10)
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, r.Sequence, 10)
	if r.Retired {
		dst = append(dst, `,"retired":true`...)
	}
	dst = append(dst, `,"timestamp":`...)
	if dst, ok = appendJSONTime(dst, r.Timestamp); !ok {
		return dst, false
	}
	dst = append(dst, `,"item":`...)
	if dst, ok = appendTimelineItemJSONFast(dst, &r.Item); !ok {
		return dst, false
	}
	return append(dst, '}'), true
}

func appendSessionStreamEventJSONFast(dst []byte, ev *protocol.SessionStreamEvent) ([]byte, bool) {
	if !streamEventFastEncode || ev.Permission != nil || ev.Question != nil {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"type":`...)
	dst = appendJSONString(dst, string(ev.Type))
	dst = append(dst, `,"sessionId":`...)
	dst = appendJSONString(dst, ev.SessionID)
	if ev.TurnID != "" {
		dst = append(dst, `,"turnId":`...)
		dst = appendJSONString(dst, ev.TurnID)
	}
	if ev.Row != nil {
		dst = append(dst, `,"row":`...)
		if dst, ok = appendTimelineRowJSONFast(dst, ev.Row); !ok {
			return dst, false
		}
	}
	if ev.Delta != "" {
		dst = append(dst, `,"delta":`...)
		dst = appendJSONString(dst, ev.Delta)
	}
	if ev.Usage != nil {
		dst = append(dst, `,"usage":`...)
		if dst, ok = appendSessionUsageJSONFast(dst, ev.Usage); !ok {
			return dst, false
		}
	}
	if ev.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendJSONString(dst, ev.Error)
	}
	if ev.Reason != "" {
		dst = append(dst, `,"reason":`...)
		dst = appendJSONString(dst, ev.Reason)
	}
	dst = append(dst, `,"timestamp":`...)
	if dst, ok = appendJSONTime(dst, ev.Timestamp); !ok {
		return dst, false
	}
	if ev.SubagentID != "" {
		dst = append(dst, `,"subagentId":`...)
		dst = appendJSONString(dst, ev.SubagentID)
	}
	return append(dst, '}'), true
}

func appendTimelineCursorJSON(dst []byte, cur *protocol.TimelineCursor) []byte {
	dst = append(dst, `{"epoch":`...)
	dst = strconv.AppendInt(dst, int64(cur.Epoch), 10)
	dst = append(dst, `,"seq":`...)
	dst = strconv.AppendInt(dst, cur.Seq, 10)
	return append(dst, '}')
}

func appendFetchTimelineResponseJSONFast(dst []byte, resp *protocol.FetchTimelineResponse) ([]byte, bool) {
	if !fetchTimelineFastEncode {
		return dst, false
	}
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, resp.SessionID)
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(resp.Epoch), 10)
	dst = append(dst, `,"rows":`...)
	if resp.Rows == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		var prevTS time.Time
		var prevTSBuf [38]byte
		prevTSLen := 0
		for i := range resp.Rows {
			if i > 0 {
				dst = append(dst, ',')
			}
			r := &resp.Rows[i]
			if !timelineRowFastEncode {
				return dst, false
			}
			dst = append(dst, `{"sessionId":`...)
			dst = appendJSONString(dst, r.SessionID)
			dst = append(dst, `,"epoch":`...)
			dst = strconv.AppendInt(dst, int64(r.Epoch), 10)
			dst = append(dst, `,"sequence":`...)
			dst = strconv.AppendInt(dst, r.Sequence, 10)
			if r.Retired {
				dst = append(dst, `,"retired":true`...)
			}
			dst = append(dst, `,"timestamp":`...)
			if prevTSLen > 0 && r.Timestamp == prevTS {
				dst = append(dst, prevTSBuf[:prevTSLen]...)
			} else {
				tsStart := len(dst)
				var ok bool
				if dst, ok = appendJSONTime(dst, r.Timestamp); !ok {
					return dst, false
				}
				if tsLen := len(dst) - tsStart; tsLen <= len(prevTSBuf) {
					prevTS = r.Timestamp
					prevTSLen = copy(prevTSBuf[:], dst[tsStart:])
				}
			}
			dst = append(dst, `,"item":`...)
			var ok bool
			if dst, ok = appendTimelineItemJSONFast(dst, &r.Item); !ok {
				return dst, false
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	if resp.HasMore {
		dst = append(dst, `,"hasMore":true`...)
	} else {
		dst = append(dst, `,"hasMore":false`...)
	}
	dst = append(dst, `,"lastSequence":`...)
	dst = strconv.AppendInt(dst, resp.LastSequence, 10)
	if resp.Direction != "" {
		dst = append(dst, `,"direction":`...)
		dst = appendJSONString(dst, string(resp.Direction))
	}
	if resp.Reset {
		dst = append(dst, `,"reset":true`...)
	}
	if resp.StaleCursor {
		dst = append(dst, `,"staleCursor":true`...)
	}
	if resp.StartCursor != nil {
		dst = append(dst, `,"startCursor":`...)
		dst = appendTimelineCursorJSON(dst, resp.StartCursor)
	}
	if resp.EndCursor != nil {
		dst = append(dst, `,"endCursor":`...)
		dst = appendTimelineCursorJSON(dst, resp.EndCursor)
	}
	if resp.HasOlder {
		dst = append(dst, `,"hasOlder":true`...)
	}
	if resp.HasNewer {
		dst = append(dst, `,"hasNewer":true`...)
	}
	if len(resp.RetiredSequences) > 0 {
		dst = append(dst, `,"retiredSequences":[`...)
		for i, seq := range resp.RetiredSequences {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = strconv.AppendInt(dst, seq, 10)
		}
		dst = append(dst, ']')
	}
	if resp.FoundSequence != 0 {
		dst = append(dst, `,"foundSequence":`...)
		dst = strconv.AppendInt(dst, resp.FoundSequence, 10)
	}
	return append(dst, '}'), true
}

func appendPersistenceHandleJSONFast(dst []byte, p *protocol.SessionPersistenceHandle) []byte {
	dst = append(dst, `{"provider":`...)
	dst = appendJSONString(dst, p.Provider)
	dst = append(dst, `,"providerSessionId":`...)
	dst = appendJSONString(dst, p.ProviderSessionID)
	if p.NativeHandle != "" {
		dst = append(dst, `,"nativeHandle":`...)
		dst = appendJSONString(dst, p.NativeHandle)
	}
	return append(dst, '}')
}

func appendWaitingOnJSONFast(dst []byte, w *protocol.SessionWaitingOn) []byte {
	dst = append(dst, '{')
	wrote := false
	if len(w.SessionIDs) > 0 {
		dst = append(dst, `"sessionIds":`...)
		dst = appendJSONStringSlice(dst, w.SessionIDs)
		wrote = true
	}
	if w.Subagents != 0 {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"subagents":`...)
		dst = strconv.AppendInt(dst, int64(w.Subagents), 10)
		wrote = true
	}
	if w.Lock != "" {
		if wrote {
			dst = append(dst, ',')
		}
		dst = append(dst, `"lock":`...)
		dst = appendJSONString(dst, w.Lock)
	}
	return append(dst, '}')
}

func appendSessionRecapJSONFast(dst []byte, r *protocol.SessionRecap) ([]byte, bool) {
	var ok bool
	dst = append(dst, `{"text":`...)
	dst = appendJSONString(dst, r.Text)
	if r.Ask != "" {
		dst = append(dst, `,"ask":`...)
		dst = appendJSONString(dst, r.Ask)
	}
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(r.Epoch), 10)
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, r.Sequence, 10)
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, r.CreatedAt); !ok {
		return dst, false
	}
	return append(dst, '}'), true
}

func appendRuleProposalsJSONFast(dst []byte, ps []protocol.RuleProposal) ([]byte, bool) {
	var ok bool
	dst = append(dst, '[')
	for i := range ps {
		if i > 0 {
			dst = append(dst, ',')
		}
		p := &ps[i]
		dst = append(dst, `{"id":`...)
		dst = appendJSONString(dst, p.ID)
		dst = append(dst, `,"text":`...)
		dst = appendJSONString(dst, p.Text)
		dst = append(dst, `,"reason":`...)
		dst = appendJSONString(dst, p.Reason)
		dst = append(dst, `,"createdAt":`...)
		if dst, ok = appendJSONTime(dst, p.CreatedAt); !ok {
			return dst, false
		}
		dst = append(dst, '}')
	}
	return append(dst, ']'), true
}

func appendAutoCompactJSONFast(dst []byte, ac *protocol.AutoCompactSetting) []byte {
	if ac.Enabled {
		dst = append(dst, `{"enabled":true`...)
	} else {
		dst = append(dst, `{"enabled":false`...)
	}
	if ac.ThresholdPercent != 0 {
		dst = append(dst, `,"thresholdPercent":`...)
		dst = strconv.AppendInt(dst, int64(ac.ThresholdPercent), 10)
	}
	return append(dst, '}')
}

func appendPermissionRulesJSONFast(dst []byte, rules []protocol.PermissionRule) []byte {
	dst = append(dst, '[')
	for i := range rules {
		if i > 0 {
			dst = append(dst, ',')
		}
		r := &rules[i]
		dst = append(dst, '{')
		wrote := false
		if r.ID != "" {
			dst = append(dst, `"id":`...)
			dst = appendJSONString(dst, r.ID)
			wrote = true
		}
		if r.Tool != "" {
			if wrote {
				dst = append(dst, ',')
			}
			dst = append(dst, `"tool":`...)
			dst = appendJSONString(dst, r.Tool)
			wrote = true
		}
		if r.Command != "" {
			if wrote {
				dst = append(dst, ',')
			}
			dst = append(dst, `"command":`...)
			dst = appendJSONString(dst, r.Command)
			wrote = true
		}
		if r.Exact {
			if wrote {
				dst = append(dst, ',')
			}
			dst = append(dst, `"exact":true`...)
		}
		dst = append(dst, '}')
	}
	return append(dst, ']')
}

func appendLaterMessagesJSONFast(dst []byte, msgs []protocol.LaterMessage) ([]byte, bool) {
	var ok bool
	dst = append(dst, '[')
	for i := range msgs {
		if i > 0 {
			dst = append(dst, ',')
		}
		m := &msgs[i]
		dst = append(dst, `{"id":`...)
		dst = appendJSONString(dst, m.ID)
		dst = append(dst, `,"text":`...)
		dst = appendJSONString(dst, m.Text)
		dst = append(dst, `,"sendAt":`...)
		if dst, ok = appendJSONTime(dst, m.SendAt); !ok {
			return dst, false
		}
		dst = append(dst, `,"createdAt":`...)
		if dst, ok = appendJSONTime(dst, m.CreatedAt); !ok {
			return dst, false
		}
		if m.Error != "" {
			dst = append(dst, `,"error":`...)
			dst = appendJSONString(dst, m.Error)
		}
		dst = append(dst, '}')
	}
	return append(dst, ']'), true
}

func laterMessagesHaveAttachments(msgs []protocol.LaterMessage) bool {
	for i := range msgs {
		if len(msgs[i].Attachments) > 0 {
			return true
		}
	}
	return false
}

func appendSessionSnapshotJSONFast(dst []byte, a *protocol.SessionSnapshot) ([]byte, bool) {
	if !sessionSnapshotFastEncode ||
		len(a.Rules) > 0 ||
		(a.Persistence != nil && len(a.Persistence.Metadata) > 0) ||
		len(a.Metrics) > 0 ||
		len(a.PendingPermissions) > 0 ||
		len(a.PendingQuestions) > 0 ||
		len(a.QueuedMessages) > 0 ||
		len(a.ProviderOptions) > 0 ||
		len(a.BackgroundWork) > 0 ||
		len(a.ProviderSubagents) > 0 ||
		a.UsageLimit != nil ||
		a.Goal != nil ||
		a.MoveProposal != nil ||
		a.SkillProposal != nil ||
		laterMessagesHaveAttachments(a.LaterMessages) {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, a.ID)
	dst = append(dst, `,"workspaceId":`...)
	dst = appendJSONString(dst, a.WorkspaceID)
	if a.ProjectID != "" {
		dst = append(dst, `,"projectId":`...)
		dst = appendJSONString(dst, a.ProjectID)
	}
	dst = append(dst, `,"cwd":`...)
	dst = appendJSONString(dst, a.Cwd)
	dst = append(dst, `,"title":`...)
	dst = appendJSONString(dst, a.Title)
	if a.TitleSource != "" {
		dst = append(dst, `,"titleSource":`...)
		dst = appendJSONString(dst, string(a.TitleSource))
	}
	dst = append(dst, `,"provider":`...)
	dst = appendJSONString(dst, a.Provider)
	if a.Model != "" {
		dst = append(dst, `,"model":`...)
		dst = appendJSONString(dst, a.Model)
	}
	if a.Mode != "" {
		dst = append(dst, `,"mode":`...)
		dst = appendJSONString(dst, a.Mode)
	}
	if a.ThinkingOption != "" {
		dst = append(dst, `,"thinkingOption":`...)
		dst = appendJSONString(dst, a.ThinkingOption)
	}
	dst = append(dst, `,"status":`...)
	dst = appendJSONString(dst, string(a.Status))
	if a.ActiveTurnID != "" {
		dst = append(dst, `,"activeTurnId":`...)
		dst = appendJSONString(dst, a.ActiveTurnID)
	}
	if a.ParentSessionID != "" {
		dst = append(dst, `,"parentSessionId":`...)
		dst = appendJSONString(dst, a.ParentSessionID)
	}
	if a.Archived {
		dst = append(dst, `,"archived":true`...)
	}
	if a.AttentionRequired {
		dst = append(dst, `,"attentionRequired":true`...)
	}
	if a.AttentionReason != "" {
		dst = append(dst, `,"attentionReason":`...)
		dst = appendJSONString(dst, a.AttentionReason)
	}
	if a.AttentionTimestamp != nil {
		dst = append(dst, `,"attentionTimestamp":`...)
		if dst, ok = appendJSONTime(dst, *a.AttentionTimestamp); !ok {
			return dst, false
		}
	}
	if a.LastError != "" {
		dst = append(dst, `,"lastError":`...)
		dst = appendJSONString(dst, a.LastError)
	}
	if a.Persistence != nil {
		dst = append(dst, `,"persistence":`...)
		dst = appendPersistenceHandleJSONFast(dst, a.Persistence)
	}
	if a.Usage != nil {
		dst = append(dst, `,"usage":`...)
		if dst, ok = appendSessionUsageJSONFast(dst, a.Usage); !ok {
			return dst, false
		}
	}
	if len(a.Labels) > 0 {
		dst = append(dst, `,"labels":`...)
		dst = appendJSONStringMap(dst, a.Labels)
	}
	dst = append(dst, `,"epoch":`...)
	dst = strconv.AppendInt(dst, int64(a.Epoch), 10)
	dst = append(dst, `,"lastSequence":`...)
	dst = strconv.AppendInt(dst, a.LastSequence, 10)
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, a.Sequence, 10)
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, a.CreatedAt); !ok {
		return dst, false
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, a.UpdatedAt); !ok {
		return dst, false
	}
	if a.TurnStartedAt != nil {
		dst = append(dst, `,"turnStartedAt":`...)
		if dst, ok = appendJSONTime(dst, *a.TurnStartedAt); !ok {
			return dst, false
		}
	}
	if a.Activity != "" {
		dst = append(dst, `,"activity":`...)
		dst = appendJSONString(dst, string(a.Activity))
	}
	if a.WaitingOn != nil {
		dst = append(dst, `,"waitingOn":`...)
		dst = appendWaitingOnJSONFast(dst, a.WaitingOn)
	}
	if a.Progress != nil {
		dst = append(dst, `,"progress":`...)
		if dst, ok = appendSessionProgressJSONFast(dst, a.Progress); !ok {
			return dst, false
		}
	}
	if a.Limits != nil {
		dst = append(dst, `,"limits":`...)
		if dst, ok = appendSessionLimitsJSONFast(dst, a.Limits); !ok {
			return dst, false
		}
	}
	if a.LastUserText != "" {
		dst = append(dst, `,"lastUserText":`...)
		dst = appendJSONString(dst, a.LastUserText)
	}
	if a.LastAssistantText != "" {
		dst = append(dst, `,"lastAssistantText":`...)
		dst = appendJSONString(dst, a.LastAssistantText)
	}
	if a.Recap != nil {
		dst = append(dst, `,"recap":`...)
		if dst, ok = appendSessionRecapJSONFast(dst, a.Recap); !ok {
			return dst, false
		}
	}
	if a.SideChatOf != "" {
		dst = append(dst, `,"sideChatOf":`...)
		dst = appendJSONString(dst, a.SideChatOf)
	}
	if a.ReadOnly {
		dst = append(dst, `,"readOnly":true`...)
	}
	if len(a.RuleProposals) > 0 {
		dst = append(dst, `,"ruleProposals":`...)
		if dst, ok = appendRuleProposalsJSONFast(dst, a.RuleProposals); !ok {
			return dst, false
		}
	}
	if a.AutoCompact != nil {
		dst = append(dst, `,"autoCompact":`...)
		dst = appendAutoCompactJSONFast(dst, a.AutoCompact)
	}
	if len(a.PermissionRules) > 0 {
		dst = append(dst, `,"permissionRules":`...)
		dst = appendPermissionRulesJSONFast(dst, a.PermissionRules)
	}
	if len(a.LaterMessages) > 0 {
		dst = append(dst, `,"laterMessages":`...)
		if dst, ok = appendLaterMessagesJSONFast(dst, a.LaterMessages); !ok {
			return dst, false
		}
	}
	if a.CompactionCount != 0 {
		dst = append(dst, `,"compactionCount":`...)
		dst = strconv.AppendInt(dst, int64(a.CompactionCount), 10)
	}
	if a.Muted {
		dst = append(dst, `,"muted":true`...)
	}
	if a.MutedUntil != nil {
		dst = append(dst, `,"mutedUntil":`...)
		if dst, ok = appendJSONTime(dst, *a.MutedUntil); !ok {
			return dst, false
		}
	}
	if a.ProfileID != "" {
		dst = append(dst, `,"profileId":`...)
		dst = appendJSONString(dst, a.ProfileID)
	}
	if a.ProfileName != "" {
		dst = append(dst, `,"profileName":`...)
		dst = appendJSONString(dst, a.ProfileName)
	}
	if len(a.FilesBeforeRewind) > 0 {
		dst = append(dst, `,"filesBeforeRewind":`...)
		dst = appendJSONStringSlice(dst, a.FilesBeforeRewind)
	}
	if a.WorkFolder != "" {
		dst = append(dst, `,"workFolder":`...)
		dst = appendJSONString(dst, a.WorkFolder)
	}
	if a.Finish != nil {
		dst = append(dst, `,"finish":{"at":`...)
		if dst, ok = appendJSONTime(dst, a.Finish.At); !ok {
			return dst, false
		}
		if a.Finish.Kept != nil {
			dst = append(dst, `,"kept":`...)
			dst = appendSessionKeptJSONFast(dst, a.Finish.Kept)
		}
		if a.Finish.AutoArchived {
			dst = append(dst, `,"autoArchived":true`...)
		}
		if a.Finish.MergedPR != 0 {
			dst = append(dst, `,"mergedPr":`...)
			dst = strconv.AppendInt(dst, int64(a.Finish.MergedPR), 10)
		}
		if a.Finish.Restored {
			dst = append(dst, `,"restored":true`...)
		}
		dst = append(dst, '}')
	}
	if a.TurnStallMinutes != nil {
		dst = append(dst, `,"turnStallMinutes":`...)
		dst = strconv.AppendInt(dst, int64(*a.TurnStallMinutes), 10)
	}
	if a.Work != nil {
		dst = append(dst, `,"work":`...)
		b, err := json.Marshal(a.Work)
		if err != nil {
			return dst, false
		}
		dst = append(dst, b...)
	}
	return append(dst, '}'), true
}

func appendSessionKeptJSONFast(dst []byte, k *protocol.SessionKept) []byte {
	dst = append(dst, `{"cause":`...)
	dst = appendJSONString(dst, string(k.Cause))
	if k.Commits != 0 {
		dst = append(dst, `,"commits":`...)
		dst = strconv.AppendInt(dst, int64(k.Commits), 10)
	}
	if k.PullRequest != 0 {
		dst = append(dst, `,"pullRequest":`...)
		dst = strconv.AppendInt(dst, int64(k.PullRequest), 10)
	}
	if k.Branch != "" {
		dst = append(dst, `,"branch":`...)
		dst = appendJSONString(dst, k.Branch)
	}
	return append(dst, '}')
}

func appendSessionProgressJSONFast(dst []byte, p *protocol.SessionProgress) ([]byte, bool) {
	dst = append(dst, '{')
	wrote := false
	comma := func() {
		if wrote {
			dst = append(dst, ',')
		}
		wrote = true
	}
	var ok bool
	if p.Phase != "" {
		comma()
		dst = append(dst, `"phase":`...)
		dst = appendJSONString(dst, p.Phase)
	}
	if p.Activity != "" {
		comma()
		dst = append(dst, `"activity":`...)
		dst = appendJSONString(dst, p.Activity)
	}
	if p.Percent != nil {
		comma()
		dst = append(dst, `"percent":`...)
		dst = strconv.AppendInt(dst, int64(*p.Percent), 10)
	}
	if p.Step != 0 {
		comma()
		dst = append(dst, `"step":`...)
		dst = strconv.AppendInt(dst, int64(p.Step), 10)
	}
	if p.Steps != 0 {
		comma()
		dst = append(dst, `"steps":`...)
		dst = strconv.AppendInt(dst, int64(p.Steps), 10)
	}
	if len(p.Needs) > 0 {
		comma()
		dst = append(dst, `"needs":[`...)
		for i := range p.Needs {
			if i > 0 {
				dst = append(dst, ',')
			}
			n := &p.Needs[i]
			dst = append(dst, `{"kind":`...)
			dst = appendJSONString(dst, n.Kind)
			dst = append(dst, `,"text":`...)
			dst = appendJSONString(dst, n.Text)
			dst = append(dst, `,"since":`...)
			if dst, ok = appendJSONTime(dst, n.Since); !ok {
				return dst, false
			}
			if n.Routine {
				dst = append(dst, `,"routine":true`...)
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	if p.PullRequest != "" {
		comma()
		dst = append(dst, `"pullRequest":`...)
		dst = appendJSONString(dst, p.PullRequest)
	}
	if p.Tests != nil {
		comma()
		t := p.Tests
		dst = append(dst, `"tests":{`...)
		tw := false
		if t.Passed != 0 {
			dst = append(dst, `"passed":`...)
			dst = strconv.AppendInt(dst, int64(t.Passed), 10)
			tw = true
		}
		if t.Failed != 0 {
			if tw {
				dst = append(dst, ',')
			}
			dst = append(dst, `"failed":`...)
			dst = strconv.AppendInt(dst, int64(t.Failed), 10)
			tw = true
		}
		if t.Skipped != 0 {
			if tw {
				dst = append(dst, ',')
			}
			dst = append(dst, `"skipped":`...)
			dst = strconv.AppendInt(dst, int64(t.Skipped), 10)
			tw = true
		}
		if t.Summary != "" {
			if tw {
				dst = append(dst, ',')
			}
			dst = append(dst, `"summary":`...)
			dst = appendJSONString(dst, t.Summary)
			tw = true
		}
		if tw {
			dst = append(dst, ',')
		}
		dst = append(dst, `"at":`...)
		if dst, ok = appendJSONTime(dst, t.At); !ok {
			return dst, false
		}
		dst = append(dst, '}')
	}
	if p.ReportedAt != nil {
		comma()
		dst = append(dst, `"reportedAt":`...)
		if dst, ok = appendJSONTime(dst, *p.ReportedAt); !ok {
			return dst, false
		}
	}
	if p.Todo != nil {
		comma()
		td := p.Todo
		dst = append(dst, `"todo":{"done":`...)
		dst = strconv.AppendInt(dst, int64(td.Done), 10)
		dst = append(dst, `,"total":`...)
		dst = strconv.AppendInt(dst, int64(td.Total), 10)
		if td.Current != "" {
			dst = append(dst, `,"current":`...)
			dst = appendJSONString(dst, td.Current)
		}
		dst = append(dst, `,"at":`...)
		if dst, ok = appendJSONTime(dst, td.At); !ok {
			return dst, false
		}
		dst = append(dst, '}')
	}
	if r := p.Recheck; r != nil {
		comma()
		dst = append(dst, `"recheck":{"times":`...)
		dst = strconv.AppendInt(dst, int64(r.Times), 10)
		dst = append(dst, `,"at":`...)
		if dst, ok = appendJSONTime(dst, r.At); !ok {
			return dst, false
		}
		if r.Restarted {
			dst = append(dst, `,"restarted":true`...)
		}
		dst = append(dst, '}')
	}
	return append(dst, '}'), true
}

func appendSessionLimitsJSONFast(dst []byte, l *protocol.SessionLimits) ([]byte, bool) {
	dst = append(dst, '{')
	wrote := false
	comma := func() {
		if wrote {
			dst = append(dst, ',')
		}
		wrote = true
	}
	var ok bool
	if l.TurnMaxMinutes != nil {
		comma()
		dst = append(dst, `"turnMaxMinutes":`...)
		dst = strconv.AppendInt(dst, int64(*l.TurnMaxMinutes), 10)
	}
	if l.TurnMaxCostUSD != nil {
		comma()
		dst = append(dst, `"turnMaxCostUsd":`...)
		if dst, ok = appendJSONFloat64(dst, *l.TurnMaxCostUSD); !ok {
			return dst, false
		}
	}
	if l.MaxCostUSD != nil {
		comma()
		dst = append(dst, `"maxCostUsd":`...)
		if dst, ok = appendJSONFloat64(dst, *l.MaxCostUSD); !ok {
			return dst, false
		}
	}
	if l.Budget != nil {
		comma()
		b := l.Budget
		dst = append(dst, `"budget":{`...)
		bw := false
		bComma := func() {
			if bw {
				dst = append(dst, ',')
			}
			bw = true
		}
		if b.Turns != 0 {
			bComma()
			dst = append(dst, `"turns":`...)
			dst = strconv.AppendInt(dst, int64(b.Turns), 10)
		}
		if b.Tokens != 0 {
			bComma()
			dst = append(dst, `"tokens":`...)
			dst = strconv.AppendInt(dst, int64(b.Tokens), 10)
		}
		if b.CostUSD != 0 {
			bComma()
			dst = append(dst, `"costUsd":`...)
			if dst, ok = appendJSONFloat64(dst, b.CostUSD); !ok {
				return dst, false
			}
		}
		if b.TurnsUsed != 0 {
			bComma()
			dst = append(dst, `"turnsUsed":`...)
			dst = strconv.AppendInt(dst, int64(b.TurnsUsed), 10)
		}
		if b.TokensUsed != 0 {
			bComma()
			dst = append(dst, `"tokensUsed":`...)
			dst = strconv.AppendInt(dst, int64(b.TokensUsed), 10)
		}
		if b.CostUsedUSD != 0 {
			bComma()
			dst = append(dst, `"costUsedUsd":`...)
			if dst, ok = appendJSONFloat64(dst, b.CostUsedUSD); !ok {
				return dst, false
			}
		}
		dst = append(dst, '}')
	}
	if l.CostUsedUSD != 0 {
		comma()
		dst = append(dst, `"costUsedUsd":`...)
		if dst, ok = appendJSONFloat64(dst, l.CostUsedUSD); !ok {
			return dst, false
		}
	}
	if l.CostUnknown {
		comma()
		dst = append(dst, `"costUnknown":true`...)
	}
	if l.Stop != nil {
		comma()
		st := l.Stop
		dst = append(dst, `"stop":{`...)
		if st.StopID != "" {
			dst = append(dst, `"stopId":`...)
			dst = appendJSONString(dst, st.StopID)
			dst = append(dst, ',')
		}
		dst = append(dst, `"kind":`...)
		dst = appendJSONString(dst, st.Kind)
		dst = append(dst, `,"measure":`...)
		dst = appendJSONString(dst, st.Measure)
		dst = append(dst, `,"limit":`...)
		if dst, ok = appendJSONFloat64(dst, st.Limit); !ok {
			return dst, false
		}
		dst = append(dst, `,"used":`...)
		if dst, ok = appendJSONFloat64(dst, st.Used); !ok {
			return dst, false
		}
		if st.TurnID != "" {
			dst = append(dst, `,"turnId":`...)
			dst = appendJSONString(dst, st.TurnID)
		}
		if !st.Until.IsZero() {
			dst = append(dst, `,"until":`...)
			if dst, ok = appendJSONTime(dst, st.Until); !ok {
				return dst, false
			}
		}
		dst = append(dst, '}')
	}
	return append(dst, '}'), true
}

func appendUsageHistoryJSONFast(dst []byte, h *protocol.UsageHistory) ([]byte, bool) {
	if !usageHistoryFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"rows":`...)
	if h.Rows == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		var prevStart time.Time
		var prevStartBuf [38]byte
		prevStartLen := 0
		for i := range h.Rows {
			if i > 0 {
				dst = append(dst, ',')
			}
			r := &h.Rows[i]
			dst = append(dst, `{"start":`...)
			if prevStartLen > 0 && r.Start == prevStart {
				dst = append(dst, prevStartBuf[:prevStartLen]...)
			} else {
				tsStart := len(dst)
				if dst, ok = appendJSONTime(dst, r.Start); !ok {
					return dst, false
				}
				if tsLen := len(dst) - tsStart; tsLen <= len(prevStartBuf) {
					prevStart = r.Start
					prevStartLen = copy(prevStartBuf[:], dst[tsStart:])
				}
			}
			dst = append(dst, `,"provider":`...)
			dst = appendJSONString(dst, r.Provider)
			if r.Model != "" {
				dst = append(dst, `,"model":`...)
				dst = appendJSONString(dst, r.Model)
			}
			if r.ProjectID != "" {
				dst = append(dst, `,"projectId":`...)
				dst = appendJSONString(dst, r.ProjectID)
			}
			if r.Project != "" {
				dst = append(dst, `,"project":`...)
				dst = appendJSONString(dst, r.Project)
			}
			dst = append(dst, `,"turns":`...)
			dst = strconv.AppendInt(dst, int64(r.Turns), 10)
			if r.InputTokens != 0 {
				dst = append(dst, `,"inputTokens":`...)
				dst = strconv.AppendInt(dst, r.InputTokens, 10)
			}
			if r.CachedInputTokens != 0 {
				dst = append(dst, `,"cachedInputTokens":`...)
				dst = strconv.AppendInt(dst, r.CachedInputTokens, 10)
			}
			if r.OutputTokens != 0 {
				dst = append(dst, `,"outputTokens":`...)
				dst = strconv.AppendInt(dst, r.OutputTokens, 10)
			}
			if r.CostUSD != 0 {
				dst = append(dst, `,"costUsd":`...)
				if dst, ok = appendJSONFloat64(dst, r.CostUSD); !ok {
					return dst, false
				}
			}
			if r.CostUnknown {
				dst = append(dst, `,"costUnknown":true`...)
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	if h.Since != nil {
		dst = append(dst, `,"since":`...)
		if dst, ok = appendJSONTime(dst, *h.Since); !ok {
			return dst, false
		}
	}
	return append(dst, '}'), true
}

// appendConnectedClientSplitJSONWithPerms appends a ConnectedClient JSON object into dst
// using a sessionPermissions bitmask directly (avoiding a []DaemonPermission slice allocation),
// returning the byte offset of the `"isCurrentSession":` boolean value.
func appendConnectedClientSplitJSONWithPerms(dst []byte, cc *protocol.ConnectedClient, perms sessionPermissions) (out []byte, boolOff int, ok bool) {
	if !connectedClientFastEncode {
		return dst, 0, false
	}
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, cc.SessionID)
	if cc.ClientID != "" {
		dst = append(dst, `,"clientId":`...)
		dst = appendJSONString(dst, cc.ClientID)
	}
	if cc.Name != "" {
		dst = append(dst, `,"name":`...)
		dst = appendJSONString(dst, cc.Name)
	}
	if cc.Platform != "" {
		dst = append(dst, `,"platform":`...)
		dst = appendJSONString(dst, cc.Platform)
	}
	if cc.ClientType != "" {
		dst = append(dst, `,"clientType":`...)
		dst = appendJSONString(dst, string(cc.ClientType))
	}
	if cc.AppVersion != "" {
		dst = append(dst, `,"appVersion":`...)
		dst = appendJSONString(dst, cc.AppVersion)
	}
	dst = append(dst, `,"principalId":`...)
	dst = appendJSONString(dst, cc.PrincipalID)
	if cc.PrincipalName != "" {
		dst = append(dst, `,"principalName":`...)
		dst = appendJSONString(dst, cc.PrincipalName)
	}
	dst = append(dst, `,"transport":`...)
	dst = appendJSONString(dst, cc.Transport)
	if cc.RemoteAddr != "" {
		dst = append(dst, `,"remoteAddr":`...)
		dst = appendJSONString(dst, cc.RemoteAddr)
	}
	dst = append(dst, `,"permissions":`...)
	dst = perms.appendJSON(dst)
	dst = append(dst, `,"connectedAt":`...)
	if dst, ok = appendJSONTime(dst, cc.ConnectedAt); !ok {
		return dst, 0, false
	}
	dst = append(dst, `,"isCurrentSession":`...)
	boolOff = len(dst)
	dst = append(dst, "false"...)
	if cc.ViaHostLink {
		dst = append(dst, `,"viaHostLink":true`...)
	}
	dst = append(dst, '}')
	return dst, boolOff, true
}

// appendConnectedClientSplitJSON appends a ConnectedClient JSON object into dst and returns
// the byte offset of the `"isCurrentSession":` boolean value so callers can emit both
// `false` (normal) and `true` (current observer) without re-marshaling.
func appendConnectedClientSplitJSON(dst []byte, cc *protocol.ConnectedClient) (out []byte, boolOff int, ok bool) {
	if !connectedClientFastEncode {
		return dst, 0, false
	}
	dst = append(dst, `{"sessionId":`...)
	dst = appendJSONString(dst, cc.SessionID)
	if cc.ClientID != "" {
		dst = append(dst, `,"clientId":`...)
		dst = appendJSONString(dst, cc.ClientID)
	}
	if cc.Name != "" {
		dst = append(dst, `,"name":`...)
		dst = appendJSONString(dst, cc.Name)
	}
	if cc.Platform != "" {
		dst = append(dst, `,"platform":`...)
		dst = appendJSONString(dst, cc.Platform)
	}
	if cc.ClientType != "" {
		dst = append(dst, `,"clientType":`...)
		dst = appendJSONString(dst, string(cc.ClientType))
	}
	if cc.AppVersion != "" {
		dst = append(dst, `,"appVersion":`...)
		dst = appendJSONString(dst, cc.AppVersion)
	}
	dst = append(dst, `,"principalId":`...)
	dst = appendJSONString(dst, cc.PrincipalID)
	if cc.PrincipalName != "" {
		dst = append(dst, `,"principalName":`...)
		dst = appendJSONString(dst, cc.PrincipalName)
	}
	dst = append(dst, `,"transport":`...)
	dst = appendJSONString(dst, cc.Transport)
	if cc.RemoteAddr != "" {
		dst = append(dst, `,"remoteAddr":`...)
		dst = appendJSONString(dst, cc.RemoteAddr)
	}
	dst = append(dst, `,"permissions":`...)
	if cc.Permissions == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		for i, p := range cc.Permissions {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendJSONString(dst, string(p))
		}
		dst = append(dst, ']')
	}
	dst = append(dst, `,"connectedAt":`...)
	if dst, ok = appendJSONTime(dst, cc.ConnectedAt); !ok {
		return dst, 0, false
	}
	dst = append(dst, `,"isCurrentSession":`...)
	boolOff = len(dst)
	dst = append(dst, "false"...)
	if cc.ViaHostLink {
		dst = append(dst, `,"viaHostLink":true`...)
	}
	dst = append(dst, '}')
	return dst, boolOff, true
}

func appendTerminalInfoJSONFast(dst []byte, ti *protocol.TerminalInfo) ([]byte, bool) {
	if !terminalInfoFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, ti.ID)
	dst = append(dst, `,"workspaceId":`...)
	dst = appendJSONString(dst, ti.WorkspaceID)
	dst = append(dst, `,"title":`...)
	dst = appendJSONString(dst, ti.Title)
	dst = append(dst, `,"cwd":`...)
	dst = appendJSONString(dst, ti.Cwd)
	dst = append(dst, `,"shell":`...)
	dst = appendJSONString(dst, ti.Shell)
	dst = append(dst, `,"rows":`...)
	dst = strconv.AppendInt(dst, int64(ti.Rows), 10)
	dst = append(dst, `,"cols":`...)
	dst = strconv.AppendInt(dst, int64(ti.Cols), 10)
	dst = append(dst, `,"slot":`...)
	dst = strconv.AppendUint(dst, uint64(ti.Slot), 10)
	if ti.Active {
		dst = append(dst, `,"active":true`...)
	} else {
		dst = append(dst, `,"active":false`...)
	}
	if ti.Busy {
		dst = append(dst, `,"busy":true`...)
	}
	if ti.ExitCode != nil {
		dst = append(dst, `,"exitCode":`...)
		dst = strconv.AppendInt(dst, int64(*ti.ExitCode), 10)
	}
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, ti.CreatedAt); !ok {
		return dst, false
	}
	if a := ti.Activity; a != nil {
		dst = append(dst, `,"activity":{"state":`...)
		dst = appendJSONString(dst, a.State)
		if a.AttentionReason != "" {
			dst = append(dst, `,"attentionReason":`...)
			dst = appendJSONString(dst, a.AttentionReason)
		}
		dst = append(dst, `,"changedAt":`...)
		dst = strconv.AppendInt(dst, a.ChangedAt, 10)
		dst = append(dst, '}')
	}
	if ti.CommandRunning {
		dst = append(dst, `,"commandRunning":true`...)
	}
	if ti.ProfileID != "" {
		dst = append(dst, `,"profileId":`...)
		dst = appendJSONString(dst, ti.ProfileID)
	}
	if ti.Named {
		dst = append(dst, `,"named":true`...)
	}
	return append(dst, '}'), true
}

func appendFileUpdatePayloadJSONFast(dst []byte, fu *protocol.FileUpdatePayload) ([]byte, bool) {
	if !fileUpdatePayloadFastEncode {
		return dst, false
	}
	v := &fu.Version
	dst = append(dst, `{"subscriptionId":`...)
	dst = appendJSONString(dst, fu.SubscriptionID)
	dst = append(dst, `,"version":{"status":`...)
	dst = appendJSONString(dst, v.Status)
	dst = append(dst, `,"cwd":`...)
	dst = appendJSONString(dst, v.Cwd)
	dst = append(dst, `,"path":`...)
	dst = appendJSONString(dst, v.Path)
	if v.Size != 0 {
		dst = append(dst, `,"size":`...)
		dst = strconv.AppendInt(dst, v.Size, 10)
	}
	if v.ModifiedAt != "" {
		dst = append(dst, `,"modifiedAt":`...)
		dst = appendJSONString(dst, v.ModifiedAt)
	}
	if v.Revision != "" {
		dst = append(dst, `,"revision":`...)
		dst = appendJSONString(dst, v.Revision)
	}
	if v.Kind != "" {
		dst = append(dst, `,"kind":`...)
		dst = appendJSONString(dst, v.Kind)
	}
	if v.MimeType != "" {
		dst = append(dst, `,"mimeType":`...)
		dst = appendJSONString(dst, v.MimeType)
	}
	if v.Error != "" {
		dst = append(dst, `,"error":`...)
		dst = appendJSONString(dst, v.Error)
	}
	return append(dst, "}}"...), true
}

// --- Zero-reflection ClientHeartbeat JSON decoder ---

func parse2DigitsBytes(b []byte, i int) (int, bool) {
	c0, c1 := b[i]-'0', b[i+1]-'0'
	if c0 > 9 || c1 > 9 {
		return 0, false
	}
	return int(c0)*10 + int(c1), true
}

func parse4DigitsBytes(b []byte, i int) (int, bool) {
	hi, ok1 := parse2DigitsBytes(b, i)
	lo, ok2 := parse2DigitsBytes(b, i+2)
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

func parseRFC3339UTCBytes(b []byte) (time.Time, bool) {
	n := len(b)
	if n < 20 || b[n-1] != 'Z' || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' {
		return time.Time{}, false
	}
	year, ok := parse4DigitsBytes(b, 0)
	if !ok {
		return time.Time{}, false
	}
	month, ok := parse2DigitsBytes(b, 5)
	if !ok || month < 1 || month > 12 {
		return time.Time{}, false
	}
	day, ok := parse2DigitsBytes(b, 8)
	if !ok || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, ok := parse2DigitsBytes(b, 11)
	if !ok || hour > 23 {
		return time.Time{}, false
	}
	minute, ok := parse2DigitsBytes(b, 14)
	if !ok || minute > 59 {
		return time.Time{}, false
	}
	sec, ok := parse2DigitsBytes(b, 17)
	if !ok || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if n > 20 {
		if b[19] != '.' || n == 21 || n > 30 {
			return time.Time{}, false
		}
		mult := 100_000_000
		for i := 20; i < n-1; i++ {
			d := b[i] - '0'
			if d > 9 {
				return time.Time{}, false
			}
			nsec += int(d) * mult
			mult /= 10
		}
	}
	t := time.Date(year, time.Month(month), day, hour, minute, sec, nsec, time.UTC)
	if t.Month() != time.Month(month) || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

func skipScalarJSONValue(b []byte, i int) (int, bool) {
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		_, _, next, ok := scanPlainJSONString(b, i)
		return next, ok
	case 't':
		if i+4 <= len(b) && string(b[i:i+4]) == "true" {
			return i + 4, true
		}
		return i, false
	case 'f':
		if i+5 <= len(b) && string(b[i:i+5]) == "false" {
			return i + 5, true
		}
		return i, false
	case 'n':
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return i + 4, true
		}
		return i, false
	case '{', '[':
		return i, false
	default:
		start := i
		for i < len(b) {
			c := b[i]
			if (c >= '0' && c <= '9') || c == '-' || c == '+' || c == '.' || c == 'e' || c == 'E' {
				i++
				continue
			}
			break
		}
		return i, i > start
	}
}

func asciiEqualFold(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c1 := b[i]
		c2 := s[i]
		if c1 == c2 {
			continue
		}
		if c1 >= 'A' && c1 <= 'Z' {
			c1 += 'a' - 'A'
		}
		if c2 >= 'A' && c2 <= 'Z' {
			c2 += 'a' - 'A'
		}
		if c1 != c2 {
			return false
		}
	}
	return true
}
func parseJSONBoolBytes(b []byte, i int) (val bool, isNull bool, next int, ok bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "true" {
		return true, false, i + 4, true
	}
	if i+5 <= len(b) && string(b[i:i+5]) == "false" {
		return false, false, i + 5, true
	}
	if i+4 <= len(b) && string(b[i:i+4]) == "null" {
		return false, true, i + 4, true
	}
	return false, false, i, false
}

// decodeClientHeartbeatFast parses common flat ClientHeartbeat payloads without reflection.
// Unknown scalar fields (such as clientId / activeWorkspaceId / focused) are skipped cleanly.
// Returns ok=false for escapes, nested structures, or non-UTC timestamps so callers fall back to json.Unmarshal.
func decodeClientHeartbeatFast(b []byte, dst *protocol.ClientHeartbeat) bool {
	*dst = protocol.ClientHeartbeat{}
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	i = skipJSONWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		return skipJSONWS(b, i+1) == len(b)
	}
	for {
		ks, ke, knext, sok := scanPlainJSONString(b, i)
		if !sok {
			return false
		}
		key := b[ks:ke]
		i = skipJSONWS(b, knext)
		if i >= len(b) || b[i] != ':' {
			return false
		}
		i = skipJSONWS(b, i+1)

		switch string(key) {
		case "deviceType":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				switch string(b[vs:ve]) {
				case "desktop":
					dst.DeviceType = "desktop"
				case "web":
					dst.DeviceType = "web"
				case "mobile":
					dst.DeviceType = "mobile"
				default:
					dst.DeviceType = string(b[vs:ve])
				}
				i = vnext
			}
		case "focusedSessionId":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				if ve > vs {
					dst.FocusedSessionID = strings.TrimSpace(string(b[vs:ve]))
				}
				i = vnext
			}
		case "splitSessionId":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				if ve > vs {
					dst.SplitSessionID = strings.TrimSpace(string(b[vs:ve]))
				}
				i = vnext
			}
		case "focusedTerminalId":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				if ve > vs {
					dst.FocusedTerminalID = strings.TrimSpace(string(b[vs:ve]))
				}
				i = vnext
			}
		case "lastActivityAt":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				t, tok := parseRFC3339UTCBytes(b[vs:ve])
				if !tok {
					return false
				}
				dst.LastActivityAt = t
				i = vnext
			}
		case "appVisible":
			v, isNull, vnext, vok := parseJSONBoolBytes(b, i)
			if !vok {
				return false
			}
			if !isNull {
				dst.AppVisible = v
			}
			i = vnext
		case "appVisibilityChangedAt":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				dst.AppVisibilityChangedAt = nil
				i += 4
			} else {
				vs, ve, vnext, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				t, tok := parseRFC3339UTCBytes(b[vs:ve])
				if !tok {
					return false
				}
				dst.AppVisibilityChangedAt = &t
				i = vnext
			}
		default:
			// Check case-insensitive collision with known keys so fallback matches encoding/json.
			switch len(key) {
			case 10:
				if asciiEqualFold(key, "deviceType") || asciiEqualFold(key, "appVisible") {
					return false
				}
			case 14:
				if asciiEqualFold(key, "splitSessionId") || asciiEqualFold(key, "lastActivityAt") {
					return false
				}
			case 16:
				if asciiEqualFold(key, "focusedSessionId") {
					return false
				}
			case 17:
				if asciiEqualFold(key, "focusedTerminalId") {
					return false
				}
			case 22:
				if asciiEqualFold(key, "appVisibilityChangedAt") {
					return false
				}
			}
			vnext, vok := skipScalarJSONValue(b, i)
			if !vok {
				return false
			}
			i = vnext
		}

		i = skipJSONWS(b, i)
		if i >= len(b) {
			return false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return skipJSONWS(b, i+1) == len(b)
		}
		return false
	}
}

func appendForgeInfoJSONFast(dst []byte, f *protocol.ForgeInfo) []byte {
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, f.ID)
	dst = append(dst, `,"host":`...)
	dst = appendJSONString(dst, f.Host)
	dst = append(dst, `,"repoPath":`...)
	dst = appendJSONString(dst, f.RepoPath)
	if f.WebURL != "" {
		dst = append(dst, `,"webUrl":`...)
		dst = appendJSONString(dst, f.WebURL)
	}
	if f.CLIInstalled {
		dst = append(dst, `,"cliInstalled":true`...)
	} else {
		dst = append(dst, `,"cliInstalled":false`...)
	}
	if f.SignedIn != nil {
		if *f.SignedIn {
			dst = append(dst, `,"signedIn":true`...)
		} else {
			dst = append(dst, `,"signedIn":false`...)
		}
	}
	return append(dst, '}')
}

func appendPullRequestInfoJSONFast(dst []byte, pr *protocol.PullRequestInfo) ([]byte, bool) {
	var ok bool
	dst = append(dst, `{"number":`...)
	dst = strconv.AppendInt(dst, int64(pr.Number), 10)
	dst = append(dst, `,"title":`...)
	dst = appendJSONString(dst, pr.Title)
	if pr.Body != "" {
		dst = append(dst, `,"body":`...)
		dst = appendJSONString(dst, pr.Body)
	}
	dst = append(dst, `,"state":`...)
	dst = appendJSONString(dst, pr.State)
	dst = append(dst, `,"url":`...)
	dst = appendJSONString(dst, pr.URL)
	if pr.Author != "" {
		dst = append(dst, `,"author":`...)
		dst = appendJSONString(dst, pr.Author)
	}
	if pr.HeadBranch != "" {
		dst = append(dst, `,"headBranch":`...)
		dst = appendJSONString(dst, pr.HeadBranch)
	}
	if pr.BaseBranch != "" {
		dst = append(dst, `,"baseBranch":`...)
		dst = appendJSONString(dst, pr.BaseBranch)
	}
	if pr.Draft {
		dst = append(dst, `,"draft":true`...)
	}
	if pr.Mergeable != nil {
		if *pr.Mergeable {
			dst = append(dst, `,"mergeable":true`...)
		} else {
			dst = append(dst, `,"mergeable":false`...)
		}
	}
	if pr.MergeStateStatus != "" {
		dst = append(dst, `,"mergeStateStatus":`...)
		dst = appendJSONString(dst, pr.MergeStateStatus)
	}
	if pr.AutoMerge {
		dst = append(dst, `,"autoMerge":true`...)
	}
	if len(pr.Checks) > 0 {
		dst = append(dst, `,"checks":[`...)
		for i := range pr.Checks {
			if i > 0 {
				dst = append(dst, ',')
			}
			c := &pr.Checks[i]
			dst = append(dst, `{"name":`...)
			dst = appendJSONString(dst, c.Name)
			dst = append(dst, `,"status":`...)
			dst = appendJSONString(dst, c.Status)
			dst = append(dst, `,"conclusion":`...)
			dst = appendJSONString(dst, c.Conclusion)
			if c.URL != "" {
				dst = append(dst, `,"url":`...)
				dst = appendJSONString(dst, c.URL)
			}
			if len(c.Traits) > 0 {
				dst = append(dst, `,"traits":`...)
				dst = appendJSONStringSlice(dst, c.Traits)
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, pr.UpdatedAt); !ok {
		return dst, false
	}
	if pr.MergedAt != nil {
		dst = append(dst, `,"mergedAt":`...)
		if dst, ok = appendJSONTime(dst, *pr.MergedAt); !ok {
			return dst, false
		}
	}
	if pr.HeadSHA != "" {
		dst = append(dst, `,"headSha":`...)
		dst = appendJSONString(dst, pr.HeadSHA)
	}
	if pr.Forge != "" {
		dst = append(dst, `,"forge":`...)
		dst = appendJSONString(dst, pr.Forge)
	}
	if pr.ProjectPath != "" {
		dst = append(dst, `,"projectPath":`...)
		dst = appendJSONString(dst, pr.ProjectPath)
	}
	if pr.ReviewDecision != "" {
		dst = append(dst, `,"reviewDecision":`...)
		dst = appendJSONString(dst, pr.ReviewDecision)
	}
	if pr.Additions != 0 {
		dst = append(dst, `,"additions":`...)
		dst = strconv.AppendInt(dst, int64(pr.Additions), 10)
	}
	if pr.Deletions != 0 {
		dst = append(dst, `,"deletions":`...)
		dst = strconv.AppendInt(dst, int64(pr.Deletions), 10)
	}
	if pr.ChangedFiles != 0 {
		dst = append(dst, `,"changedFiles":`...)
		dst = strconv.AppendInt(dst, int64(pr.ChangedFiles), 10)
	}
	return append(dst, '}'), true
}

func appendCheckoutStatusJSONFast(dst []byte, st *protocol.CheckoutStatus) ([]byte, bool) {
	if !checkoutStatusFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"cwd":`...)
	dst = appendJSONString(dst, st.Cwd)
	if st.IsGitRepo {
		dst = append(dst, `,"isGitRepo":true`...)
	} else {
		dst = append(dst, `,"isGitRepo":false`...)
	}
	if st.GitMissing {
		dst = append(dst, `,"gitMissing":true`...)
	}
	if st.Dir != "" {
		dst = append(dst, `,"dir":`...)
		dst = appendJSONString(dst, st.Dir)
	}
	if st.Branch != "" {
		dst = append(dst, `,"branch":`...)
		dst = appendJSONString(dst, st.Branch)
	}
	if st.BaseBranch != "" {
		dst = append(dst, `,"baseBranch":`...)
		dst = appendJSONString(dst, st.BaseBranch)
	}
	if st.Upstream != "" {
		dst = append(dst, `,"upstream":`...)
		dst = appendJSONString(dst, st.Upstream)
	}
	if st.Ahead != 0 {
		dst = append(dst, `,"ahead":`...)
		dst = strconv.AppendInt(dst, int64(st.Ahead), 10)
	}
	if st.Behind != 0 {
		dst = append(dst, `,"behind":`...)
		dst = strconv.AppendInt(dst, int64(st.Behind), 10)
	}
	if st.Dirty {
		dst = append(dst, `,"dirty":true`...)
	} else {
		dst = append(dst, `,"dirty":false`...)
	}
	if st.StagedCount != 0 {
		dst = append(dst, `,"stagedCount":`...)
		dst = strconv.AppendInt(dst, int64(st.StagedCount), 10)
	}
	if st.ModifiedCount != 0 {
		dst = append(dst, `,"modifiedCount":`...)
		dst = strconv.AppendInt(dst, int64(st.ModifiedCount), 10)
	}
	if st.Untracked != 0 {
		dst = append(dst, `,"untrackedCount":`...)
		dst = strconv.AppendInt(dst, int64(st.Untracked), 10)
	}
	if st.ChangedFiles != 0 {
		dst = append(dst, `,"changedFiles":`...)
		dst = strconv.AppendInt(dst, int64(st.ChangedFiles), 10)
	}
	if st.Additions != 0 {
		dst = append(dst, `,"additions":`...)
		dst = strconv.AppendInt(dst, int64(st.Additions), 10)
	}
	if st.Deletions != 0 {
		dst = append(dst, `,"deletions":`...)
		dst = strconv.AppendInt(dst, int64(st.Deletions), 10)
	}
	if st.PullRequest != nil {
		dst = append(dst, `,"pullRequest":`...)
		if dst, ok = appendPullRequestInfoJSONFast(dst, st.PullRequest); !ok {
			return dst, false
		}
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, st.UpdatedAt); !ok {
		return dst, false
	}
	if st.HeadSHA != "" {
		dst = append(dst, `,"headSha":`...)
		dst = appendJSONString(dst, st.HeadSHA)
	}
	if st.HasOrigin {
		dst = append(dst, `,"hasOrigin":true`...)
	}
	if st.Unmerged != 0 {
		dst = append(dst, `,"unmerged":`...)
		dst = strconv.AppendInt(dst, int64(st.Unmerged), 10)
	}
	if st.Forge != nil {
		dst = append(dst, `,"forge":`...)
		dst = appendForgeInfoJSONFast(dst, st.Forge)
	}
	if len(st.ConflictFiles) > 0 {
		dst = append(dst, `,"conflictFiles":`...)
		dst = appendJSONStringSlice(dst, st.ConflictFiles)
	}
	if st.Operation != "" {
		dst = append(dst, `,"operation":`...)
		dst = appendJSONString(dst, string(st.Operation))
	}
	return append(dst, '}'), true
}

func appendCheckoutStatusEventJSONFast(dst []byte, ev *protocol.CheckoutStatusEvent) ([]byte, bool) {
	if !checkoutStatusEventFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"cwd":`...)
	dst = appendJSONString(dst, ev.Cwd)
	dst = append(dst, `,"status":`...)
	if dst, ok = appendCheckoutStatusJSONFast(dst, &ev.Status); !ok {
		return dst, false
	}
	return append(dst, '}'), true
}

func appendArenaCheckJSONFast(dst []byte, c *protocol.ArenaCheck) ([]byte, bool) {
	var ok bool
	dst = append(dst, `{"command":`...)
	dst = appendJSONString(dst, c.Command)
	if c.Status != "" {
		dst = append(dst, `,"status":`...)
		dst = appendJSONString(dst, c.Status)
	}
	if c.ExitCode != 0 {
		dst = append(dst, `,"exitCode":`...)
		dst = strconv.AppendInt(dst, int64(c.ExitCode), 10)
	}
	if c.Unfinished != "" {
		dst = append(dst, `,"unfinished":`...)
		dst = appendJSONString(dst, c.Unfinished)
	}
	if c.Output != "" {
		dst = append(dst, `,"output":`...)
		dst = appendJSONString(dst, c.Output)
	}
	if c.DurationMs != 0 {
		dst = append(dst, `,"durationMs":`...)
		dst = strconv.AppendInt(dst, c.DurationMs, 10)
	}
	if c.FinishedAt != nil {
		dst = append(dst, `,"finishedAt":`...)
		if dst, ok = appendJSONTime(dst, *c.FinishedAt); !ok {
			return dst, false
		}
	}
	return append(dst, '}'), true
}

func appendWorktreeRemovalErrorJSONFast(dst []byte, e *protocol.WorktreeRemovalError) ([]byte, bool) {
	var ok bool
	dst = append(dst, `{"message":`...)
	dst = appendJSONString(dst, e.Message)
	if e.Partial {
		dst = append(dst, `,"partial":true`...)
	}
	if e.Force {
		dst = append(dst, `,"force":true`...)
	}
	dst = append(dst, `,"at":`...)
	if dst, ok = appendJSONTime(dst, e.At); !ok {
		return dst, false
	}
	return append(dst, '}'), true
}

func appendUntrustedSourceJSONFast(dst []byte, u *protocol.UntrustedWorkspaceSource) []byte {
	dst = append(dst, `{"kind":`...)
	dst = appendJSONString(dst, u.Kind)
	dst = append(dst, `,"forge":`...)
	dst = appendJSONString(dst, u.Forge)
	dst = append(dst, `,"number":`...)
	dst = strconv.AppendInt(dst, int64(u.Number), 10)
	dst = append(dst, `,"headRepository":`...)
	dst = appendJSONString(dst, u.HeadRepository)
	return append(dst, '}')
}

func appendWorkspaceJSONFast(dst []byte, w *protocol.Workspace) ([]byte, bool) {
	if !workspaceFastEncode {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, w.ID)
	if w.ProjectID != "" {
		dst = append(dst, `,"projectId":`...)
		dst = appendJSONString(dst, w.ProjectID)
	}
	dst = append(dst, `,"title":`...)
	dst = appendJSONString(dst, w.Title)
	if w.TitleSource != "" {
		dst = append(dst, `,"titleSource":`...)
		dst = appendJSONString(dst, string(w.TitleSource))
	}
	dst = append(dst, `,"cwd":`...)
	dst = appendJSONString(dst, w.Cwd)
	dst = append(dst, `,"kind":`...)
	dst = appendJSONString(dst, string(w.Kind))
	if w.Branch != "" {
		dst = append(dst, `,"branch":`...)
		dst = appendJSONString(dst, w.Branch)
	}
	if w.BaseBranch != "" {
		dst = append(dst, `,"baseBranch":`...)
		dst = appendJSONString(dst, w.BaseBranch)
	}
	if w.Pinned {
		dst = append(dst, `,"pinned":true`...)
	}
	if w.Archived {
		dst = append(dst, `,"archived":true`...)
	}
	if len(w.LabelIDs) > 0 {
		dst = append(dst, `,"labelIds":`...)
		dst = appendJSONStringSlice(dst, w.LabelIDs)
	}
	if w.BoardStatus != "" {
		dst = append(dst, `,"boardStatus":`...)
		dst = appendJSONString(dst, string(w.BoardStatus))
	}
	if len(w.Env) > 0 {
		dst = append(dst, `,"env":`...)
		dst = appendJSONStringMap(dst, w.Env)
	}
	if w.ArenaGroupID != "" {
		dst = append(dst, `,"arenaGroupId":`...)
		dst = appendJSONString(dst, w.ArenaGroupID)
	}
	if w.ArenaPrompt != "" {
		dst = append(dst, `,"arenaPrompt":`...)
		dst = appendJSONString(dst, w.ArenaPrompt)
	}
	if w.CheckoutStatus != nil {
		dst = append(dst, `,"checkoutStatus":`...)
		if dst, ok = appendCheckoutStatusJSONFast(dst, w.CheckoutStatus); !ok {
			return dst, false
		}
	}
	if len(w.ActiveSessionIDs) > 0 {
		dst = append(dst, `,"activeSessionIds":`...)
		dst = appendJSONStringSlice(dst, w.ActiveSessionIDs)
	}
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, w.Sequence, 10)
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, w.CreatedAt); !ok {
		return dst, false
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, w.UpdatedAt); !ok {
		return dst, false
	}
	if w.ArchivedAt != nil {
		dst = append(dst, `,"archivedAt":`...)
		if dst, ok = appendJSONTime(dst, *w.ArchivedAt); !ok {
			return dst, false
		}
	}
	if w.OriginalWorkDir != "" {
		dst = append(dst, `,"originalWorkDir":`...)
		dst = appendJSONString(dst, w.OriginalWorkDir)
	}
	if len(w.RepositoryWorktrees) > 0 {
		dst = append(dst, `,"repositoryWorktrees":`...)
		dst = appendJSONStringSlice(dst, w.RepositoryWorktrees)
	}
	if len(w.ExtraDirs) > 0 {
		dst = append(dst, `,"extraDirs":`...)
		dst = appendJSONStringSlice(dst, w.ExtraDirs)
	}
	if w.ArenaStart != "" {
		dst = append(dst, `,"arenaStart":`...)
		dst = appendJSONString(dst, w.ArenaStart)
	}
	if w.ArenaCheck != nil {
		dst = append(dst, `,"arenaCheck":`...)
		if dst, ok = appendArenaCheckJSONFast(dst, w.ArenaCheck); !ok {
			return dst, false
		}
	}
	if len(w.ArchivedSessionIDs) > 0 {
		dst = append(dst, `,"archivedSessionIds":`...)
		dst = appendJSONStringSlice(dst, w.ArchivedSessionIDs)
	}
	if w.WorktreeRemovalError != nil {
		dst = append(dst, `,"worktreeRemovalError":`...)
		if dst, ok = appendWorktreeRemovalErrorJSONFast(dst, w.WorktreeRemovalError); !ok {
			return dst, false
		}
	}
	if w.WorktreePort != 0 {
		dst = append(dst, `,"worktreePort":`...)
		dst = strconv.AppendInt(dst, int64(w.WorktreePort), 10)
	}
	if w.SetupBlocked {
		dst = append(dst, `,"setupBlocked":true`...)
	}
	if w.AutoArchivedPRURL != "" {
		dst = append(dst, `,"autoArchivedPrUrl":`...)
		dst = appendJSONString(dst, w.AutoArchivedPRURL)
	}
	if w.UntrustedSource != nil {
		dst = append(dst, `,"untrustedSource":`...)
		dst = appendUntrustedSourceJSONFast(dst, w.UntrustedSource)
	}
	if w.SnoozedUntil != nil {
		dst = append(dst, `,"snoozedUntil":`...)
		if dst, ok = appendJSONTime(dst, *w.SnoozedUntil); !ok {
			return dst, false
		}
	}
	if w.DoneMark != "" {
		dst = append(dst, `,"doneMark":`...)
		dst = appendJSONString(dst, w.DoneMark)
	}
	if w.Comment != "" {
		dst = append(dst, `,"comment":`...)
		dst = appendJSONString(dst, w.Comment)
	}
	if w.CommentUpdatedAt != nil {
		dst = append(dst, `,"commentUpdatedAt":`...)
		if dst, ok = appendJSONTime(dst, *w.CommentUpdatedAt); !ok {
			return dst, false
		}
	}
	if w.ParentWorkspaceID != "" {
		dst = append(dst, `,"parentWorkspaceId":`...)
		dst = appendJSONString(dst, w.ParentWorkspaceID)
	}
	if w.CreatedBy != "" {
		dst = append(dst, `,"createdBy":`...)
		dst = appendJSONString(dst, string(w.CreatedBy))
	}
	if w.CreatorSessionID != "" {
		dst = append(dst, `,"creatorSessionId":`...)
		dst = appendJSONString(dst, w.CreatorSessionID)
	}
	if w.BoardCardID != "" {
		dst = append(dst, `,"boardCardId":`...)
		dst = appendJSONString(dst, w.BoardCardID)
	}
	if w.Muted {
		dst = append(dst, `,"muted":true`...)
	}
	if w.MutedUntil != nil {
		dst = append(dst, `,"mutedUntil":`...)
		if dst, ok = appendJSONTime(dst, *w.MutedUntil); !ok {
			return dst, false
		}
	}
	if w.Color != "" {
		dst = append(dst, `,"color":`...)
		dst = appendJSONString(dst, w.Color)
	}
	if w.Topic != "" {
		dst = append(dst, `,"topic":`...)
		dst = appendJSONString(dst, w.Topic)
	}
	if w.TopicSource != "" {
		dst = append(dst, `,"topicSource":`...)
		dst = appendJSONString(dst, string(w.TopicSource))
	}
	return append(dst, '}'), true
}

func appendProjectJSONFast(dst []byte, p *protocol.Project) ([]byte, bool) {
	if !projectFastEncode || p.Cleanup != nil || p.Agent != (protocol.ProjectAgent{}) {
		return dst, false
	}
	var ok bool
	dst = append(dst, `{"id":`...)
	dst = appendJSONString(dst, p.ID)
	dst = append(dst, `,"name":`...)
	dst = appendJSONString(dst, p.Name)
	dst = append(dst, `,"path":`...)
	dst = appendJSONString(dst, p.Path)
	if p.IsGitRepo {
		dst = append(dst, `,"isGitRepo":true`...)
	} else {
		dst = append(dst, `,"isGitRepo":false`...)
	}
	if p.DefaultBranch != "" {
		dst = append(dst, `,"defaultBranch":`...)
		dst = appendJSONString(dst, p.DefaultBranch)
	}
	if p.RemoteURL != "" {
		dst = append(dst, `,"remoteUrl":`...)
		dst = appendJSONString(dst, p.RemoteURL)
	}
	if p.IconColor != "" {
		dst = append(dst, `,"iconColor":`...)
		dst = appendJSONString(dst, p.IconColor)
	}
	if p.CustomIcon != "" {
		dst = append(dst, `,"customIcon":`...)
		dst = appendJSONString(dst, p.CustomIcon)
	}
	if p.WorktreeSetup != "" {
		dst = append(dst, `,"worktreeSetup":`...)
		dst = appendJSONString(dst, p.WorktreeSetup)
	}
	if len(p.Scripts) > 0 {
		dst = append(dst, `,"scripts":[`...)
		for i := range p.Scripts {
			if i > 0 {
				dst = append(dst, ',')
			}
			sc := &p.Scripts[i]
			dst = append(dst, `{"id":`...)
			dst = appendJSONString(dst, sc.ID)
			dst = append(dst, `,"name":`...)
			dst = appendJSONString(dst, sc.Name)
			dst = append(dst, `,"command":`...)
			dst = appendJSONString(dst, sc.Command)
			if sc.Cwd != "" {
				dst = append(dst, `,"cwd":`...)
				dst = appendJSONString(dst, sc.Cwd)
			}
			if len(sc.Env) > 0 {
				dst = append(dst, `,"env":`...)
				dst = appendJSONStringMap(dst, sc.Env)
			}
			if sc.AutoStart {
				dst = append(dst, `,"autoStart":true`...)
			}
			if sc.HealthURL != "" {
				dst = append(dst, `,"healthUrl":`...)
				dst = appendJSONString(dst, sc.HealthURL)
			}
			if sc.ServicePort != 0 {
				dst = append(dst, `,"servicePort":`...)
				dst = strconv.AppendInt(dst, int64(sc.ServicePort), 10)
			}
			if sc.Type != "" {
				dst = append(dst, `,"type":`...)
				dst = appendJSONString(dst, sc.Type)
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	dst = append(dst, `,"sequence":`...)
	dst = strconv.AppendInt(dst, p.Sequence, 10)
	dst = append(dst, `,"createdAt":`...)
	if dst, ok = appendJSONTime(dst, p.CreatedAt); !ok {
		return dst, false
	}
	dst = append(dst, `,"updatedAt":`...)
	if dst, ok = appendJSONTime(dst, p.UpdatedAt); !ok {
		return dst, false
	}
	if len(p.AllowedSetupHashes) > 0 {
		dst = append(dst, `,"allowedSetupHashes":`...)
		dst = appendJSONStringSlice(dst, p.AllowedSetupHashes)
	}
	if len(p.SharedPaths) > 0 {
		dst = append(dst, `,"sharedPaths":`...)
		dst = appendJSONStringSlice(dst, p.SharedPaths)
	}
	if p.ShipMode != "" {
		dst = append(dst, `,"shipMode":`...)
		dst = appendJSONString(dst, string(p.ShipMode))
	}
	if p.ShipPrompt != "" {
		dst = append(dst, `,"shipPrompt":`...)
		dst = appendJSONString(dst, p.ShipPrompt)
	}
	return append(dst, '}'), true
}

// --- Reusable per-connection write watchdog for the WebSocket write pump ---
// Owned exclusively by one connection's single writer goroutine (never pooled).
// Avoids allocating a context.WithTimeout + time.Timer on every outbound frame,
// while keeping the connection's stdlib *context.cancelCtx on coder/websocket's
// zero-goroutine context.AfterFunc fast path.

type writeWatchdog struct {
	cancel func()
	mu     sync.Mutex
	timer  *time.Timer
	gen    uint64
	armed  bool
}

func newWriteWatchdog(cancel func()) *writeWatchdog {
	return &writeWatchdog{cancel: cancel}
}

func (w *writeWatchdog) arm(d time.Duration) {
	w.mu.Lock()
	w.armed = true
	if w.timer == nil {
		w.gen++
		myGen := w.gen
		w.timer = time.AfterFunc(d, func() {
			w.mu.Lock()
			if !w.armed || w.gen != myGen {
				w.mu.Unlock()
				return
			}
			w.armed = false
			w.mu.Unlock()
			w.cancel()
		})
	} else {
		w.timer.Reset(d)
	}
	w.mu.Unlock()
}

func (w *writeWatchdog) disarm() {
	w.mu.Lock()
	w.armed = false
	if w.timer != nil && !w.timer.Stop() {
		// Timer already fired; invalidate its generation so a racing callback cannot cancel a subsequent frame.
		w.gen++
		w.timer = nil
	}
	w.mu.Unlock()
}

// --- Zero-reflection RemoteDesktopInput JSON decoder ---

func parseJSONInt64Bytes(b []byte, i int) (val int64, isNull bool, next int, ok bool) {
	if i >= len(b) {
		return 0, false, i, false
	}
	if b[i] == 'n' {
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return 0, true, i + 4, true
		}
		return 0, false, i, false
	}
	start := i
	if b[i] == '-' {
		i++
		if i >= len(b) {
			return 0, false, start, false
		}
	}
	if b[i] == '0' {
		i++
		if i < len(b) && b[i] >= '0' && b[i] <= '9' {
			return 0, false, start, false
		}
	} else if b[i] >= '1' && b[i] <= '9' {
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	} else {
		return 0, false, start, false
	}
	if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
		return 0, false, start, false
	}
	v, err := strconv.ParseInt(string(b[start:i]), 10, 64)
	if err != nil {
		return 0, false, start, false
	}
	return v, false, i, true
}

func parseJSONFloat64Bytes(b []byte, i int) (val float64, isNull bool, next int, ok bool) {
	if i >= len(b) {
		return 0, false, i, false
	}
	if b[i] == 'n' {
		if i+4 <= len(b) && string(b[i:i+4]) == "null" {
			return 0, true, i + 4, true
		}
		return 0, false, i, false
	}
	start := i
	if b[i] == '-' {
		i++
		if i >= len(b) {
			return 0, false, start, false
		}
	}
	if b[i] == '0' {
		i++
		if i < len(b) && b[i] >= '0' && b[i] <= '9' {
			return 0, false, start, false
		}
	} else if b[i] >= '1' && b[i] <= '9' {
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
	} else {
		return 0, false, start, false
	}
	if i < len(b) && b[i] == '.' {
		i++
		fracStart := i
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		if i == fracStart {
			return 0, false, start, false
		}
	}
	if i < len(b) && (b[i] == 'e' || b[i] == 'E') {
		i++
		if i < len(b) && (b[i] == '+' || b[i] == '-') {
			i++
		}
		expStart := i
		for i < len(b) && b[i] >= '0' && b[i] <= '9' {
			i++
		}
		if i == expStart {
			return 0, false, start, false
		}
	}
	v, err := strconv.ParseFloat(string(b[start:i]), 64)
	if err != nil {
		return 0, false, start, false
	}
	return v, false, i, true
}

func internRemoteInputKind(b []byte) string {
	switch string(b) {
	case protocol.RemoteInputMove:
		return protocol.RemoteInputMove
	case protocol.RemoteInputDown:
		return protocol.RemoteInputDown
	case protocol.RemoteInputUp:
		return protocol.RemoteInputUp
	case protocol.RemoteInputClick:
		return protocol.RemoteInputClick
	case protocol.RemoteInputScroll:
		return protocol.RemoteInputScroll
	case protocol.RemoteInputKey:
		return protocol.RemoteInputKey
	case protocol.RemoteInputText:
		return protocol.RemoteInputText
	default:
		return string(b)
	}
}

func internRemoteButton(b []byte) string {
	switch string(b) {
	case protocol.RemoteButtonLeft:
		return protocol.RemoteButtonLeft
	case protocol.RemoteButtonRight:
		return protocol.RemoteButtonRight
	case protocol.RemoteButtonMiddle:
		return protocol.RemoteButtonMiddle
	default:
		return string(b)
	}
}

func decodeRemoteDesktopInputFast(b []byte, dst *protocol.RemoteDesktopInput) bool {
	if !remoteDesktopInputFastDecode {
		return false
	}
	*dst = protocol.RemoteDesktopInput{}
	i := skipJSONWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return false
	}
	i = skipJSONWS(b, i+1)
	if i < len(b) && b[i] == '}' {
		return skipJSONWS(b, i+1) == len(b)
	}
	for {
		ks, ke, knext, sok := scanPlainJSONString(b, i)
		if !sok {
			return false
		}
		key := b[ks:ke]
		i = skipJSONWS(b, knext)
		if i >= len(b) || b[i] != ':' {
			return false
		}
		i = skipJSONWS(b, i+1)

		switch string(key) {
		case "streamId":
			v, isNull, n, vok := parseJSONInt64Bytes(b, i)
			if !vok || v < 0 || v > math.MaxUint32 {
				return false
			}
			if !isNull {
				dst.StreamID = uint32(v)
			}
			i = n
		case "kind":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, n, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				dst.Kind = internRemoteInputKind(b[vs:ve])
				i = n
			}
		case "x":
			v, isNull, n, vok := parseJSONFloat64Bytes(b, i)
			if !vok {
				return false
			}
			if !isNull {
				dst.X = v
			}
			i = n
		case "y":
			v, isNull, n, vok := parseJSONFloat64Bytes(b, i)
			if !vok {
				return false
			}
			if !isNull {
				dst.Y = v
			}
			i = n
		case "button":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, n, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				dst.Button = internRemoteButton(b[vs:ve])
				i = n
			}
		case "clicks":
			v, isNull, n, vok := parseJSONInt64Bytes(b, i)
			if !vok || int64(int(v)) != v {
				return false
			}
			if !isNull {
				dst.Clicks = int(v)
			}
			i = n
		case "dx":
			v, isNull, n, vok := parseJSONInt64Bytes(b, i)
			if !vok || int64(int(v)) != v {
				return false
			}
			if !isNull {
				dst.DX = int(v)
			}
			i = n
		case "dy":
			v, isNull, n, vok := parseJSONInt64Bytes(b, i)
			if !vok || int64(int(v)) != v {
				return false
			}
			if !isNull {
				dst.DY = int(v)
			}
			i = n
		case "key":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, n, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				dst.Key = string(b[vs:ve])
				i = n
			}
		case "down":
			v, isNull, n, vok := parseJSONBoolBytes(b, i)
			if !vok {
				return false
			}
			if !isNull {
				dst.Down = v
			}
			i = n
		case "up":
			v, isNull, n, vok := parseJSONBoolBytes(b, i)
			if !vok {
				return false
			}
			if !isNull {
				dst.Up = v
			}
			i = n
		case "text":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				i += 4
			} else {
				vs, ve, n, vok := scanPlainJSONString(b, i)
				if !vok {
					return false
				}
				dst.Text = string(b[vs:ve])
				i = n
			}
		case "modifiers":
			if i+4 <= len(b) && string(b[i:i+4]) == "null" {
				dst.Modifiers = nil
				i += 4
			} else {
				return false
			}
		default:
			return false
		}

		i = skipJSONWS(b, i)
		if i >= len(b) {
			return false
		}
		if b[i] == ',' {
			i = skipJSONWS(b, i+1)
			continue
		}
		if b[i] == '}' {
			return skipJSONWS(b, i+1) == len(b)
		}
		return false
	}
}
