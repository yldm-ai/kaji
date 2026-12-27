package client

import (
	"bytes"
	"reflect"
	"time"
	"unicode/utf8"
	"unsafe"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type packedTimelineRow struct {
	row protocol.TimelineRow
	buf [512]byte
}

type packedToolCallRow struct {
	row      protocol.TimelineRow
	detail   protocol.ToolCallDetail
	exitCode int
	buf      [512]byte
}

type packedToolCallRowLarge struct {
	row      protocol.TimelineRow
	detail   protocol.ToolCallDetail
	exitCode int
}

type strArena struct {
	buf []byte
	off int
}

type rawJSONStr struct {
	raw     []byte
	escaped bool
}

func (a *strArena) copy(src []byte) string {
	if len(src) == 0 {
		return ""
	}
	if a.off+len(src) <= len(a.buf) {
		dst := a.buf[a.off : a.off+len(src)]
		copy(dst, src)
		a.off += len(src)
		return unsafe.String(&dst[0], len(src))
	}
	return string(src)
}

func (a *strArena) copyJSON(s rawJSONStr) string {
	if len(s.raw) == 0 {
		return ""
	}
	if !s.escaped {
		return a.copy(s.raw)
	}
	var dst []byte
	inArena := a.off+len(s.raw) <= len(a.buf)
	if inArena {
		dst = a.buf[a.off : a.off+len(s.raw)]
	} else {
		dst = make([]byte, len(s.raw))
	}
	w := 0
	src := s.raw
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c != '\\' {
			dst[w] = c
			w++
			continue
		}
		i++
		switch src[i] {
		case '"', '\\', '/':
			dst[w] = src[i]
		case 'b':
			dst[w] = '\b'
		case 'f':
			dst[w] = '\f'
		case 'n':
			dst[w] = '\n'
		case 'r':
			dst[w] = '\r'
		case 't':
			dst[w] = '\t'
		}
		w++
	}
	if inArena {
		a.off += w
	}
	if w == 0 {
		return ""
	}
	return unsafe.String(&dst[0], w)
}

// scanFastJSONString scans a JSON string starting at b[i] == '"', handling both plain strings
// and strings containing basic single-character escapes (\", \\, \/, \b, \f, \n, \r, \t).
// Falls back (ok=false) on \uXXXX escapes, control bytes, or syntax errors.
func scanFastJSONString(b []byte, i int) (rawJSONStr, int, bool) {
	if i >= len(b) || b[i] != '"' {
		return rawJSONStr{}, i, false
	}
	i++
	start := i
	escaped := false
	for i < len(b) {
		c := b[i]
		if c == '"' {
			return rawJSONStr{raw: b[start:i], escaped: escaped}, i + 1, true
		}
		if c == '\\' {
			if i+1 >= len(b) {
				return rawJSONStr{}, i, false
			}
			switch b[i+1] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				escaped = true
				i += 2
				continue
			default:
				return rawJSONStr{}, i, false
			}
		}
		if c < 0x20 {
			return rawJSONStr{}, i, false
		}
		i++
	}
	return rawJSONStr{}, i, false
}

func scanFastBool(b []byte, i int) (bool, int, bool) {
	if i+4 <= len(b) && string(b[i:i+4]) == "true" {
		return true, i + 4, true
	}
	if i+5 <= len(b) && string(b[i:i+5]) == "false" {
		return false, i + 5, true
	}
	return false, i, false
}

func parseFastInt64(b []byte, i int) (int64, int, bool) {
	if i >= len(b) {
		return 0, i, false
	}
	neg := false
	if b[i] == '-' {
		neg = true
		i++
		if i >= len(b) {
			return 0, i, false
		}
	}
	start := i
	var u uint64
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		d := uint64(b[i] - '0')
		if u > (1<<63-1)/10 {
			return 0, i, false
		}
		u = u*10 + d
		i++
	}
	// JSON has no leading zeros, and the last digit can still make a number too large.
	if i == start || b[start] == '0' && i > start+1 || u > 1<<63-1 {
		return 0, i, false
	}
	if i < len(b) && (b[i] == '.' || b[i] == 'e' || b[i] == 'E') {
		return 0, i, false
	}
	if neg {
		return -int64(u), i, true
	}
	return int64(u), i, true
}

func parse2Digits(b []byte) (int, bool) {
	d0, d1 := b[0]-'0', b[1]-'0'
	if d0 > 9 || d1 > 9 {
		return 0, false
	}
	return int(d0)*10 + int(d1), true
}

func parse4Digits(b []byte) (int, bool) {
	hi, ok1 := parse2Digits(b[0:2])
	lo, ok2 := parse2Digits(b[2:4])
	if !ok1 || !ok2 {
		return 0, false
	}
	return hi*100 + lo, true
}

// parseFastRFC3339UTC parses "YYYY-MM-DDTHH:MM:SS[.frac]Z" with zero allocations.
func parseFastRFC3339UTC(b []byte) (time.Time, bool) {
	n := len(b)
	if n < 20 || b[4] != '-' || b[7] != '-' || b[10] != 'T' || b[13] != ':' || b[16] != ':' || b[n-1] != 'Z' {
		return time.Time{}, false
	}
	year, ok1 := parse4Digits(b[0:4])
	month, ok2 := parse2Digits(b[5:7])
	day, ok3 := parse2Digits(b[8:10])
	hour, ok4 := parse2Digits(b[11:13])
	min, ok5 := parse2Digits(b[14:16])
	sec, ok6 := parse2Digits(b[17:19])
	if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 ||
		month < 1 || month > 12 || day < 1 || day > 31 ||
		hour > 23 || min > 59 || sec > 59 {
		return time.Time{}, false
	}
	nsec := 0
	if n > 20 {
		if b[19] != '.' || n == 21 {
			return time.Time{}, false
		}
		frac := b[20 : n-1]
		if len(frac) > 9 {
			return time.Time{}, false
		}
		mult := 100000000
		for _, c := range frac {
			if c < '0' || c > '9' {
				return time.Time{}, false
			}
			nsec += int(c-'0') * mult
			mult /= 10
		}
	}
	t := time.Date(year, time.Month(month), day, hour, min, sec, nsec, time.UTC)
	if t.Day() != day || int(t.Month()) != month {
		return time.Time{}, false
	}
	return t, true
}

func internStreamEventType(b []byte) protocol.SessionStreamEventType {
	switch string(b) {
	case string(protocol.StreamTimeline):
		return protocol.StreamTimeline
	case string(protocol.StreamThreadStarted):
		return protocol.StreamThreadStarted
	case string(protocol.StreamTurnStarted):
		return protocol.StreamTurnStarted
	case string(protocol.StreamTurnCompleted):
		return protocol.StreamTurnCompleted
	case string(protocol.StreamTurnFailed):
		return protocol.StreamTurnFailed
	case string(protocol.StreamTurnCanceled):
		return protocol.StreamTurnCanceled
	default:
		return protocol.SessionStreamEventType(b)
	}
}

func internTimelineItemType(b []byte) protocol.TimelineItemType {
	switch string(b) {
	case string(protocol.TimelineAssistantMessage):
		return protocol.TimelineAssistantMessage
	case string(protocol.TimelineUserMessage):
		return protocol.TimelineUserMessage
	case string(protocol.TimelineReasoning):
		return protocol.TimelineReasoning
	case string(protocol.TimelineToolCall):
		return protocol.TimelineToolCall
	default:
		return protocol.TimelineItemType(b)
	}
}

func internToolCallStatus(b []byte) (protocol.ToolCallStatus, bool) {
	switch string(b) {
	case string(protocol.ToolCallRunning):
		return protocol.ToolCallRunning, true
	case string(protocol.ToolCallWaiting):
		return protocol.ToolCallWaiting, true
	case string(protocol.ToolCallCompleted):
		return protocol.ToolCallCompleted, true
	case string(protocol.ToolCallFailed):
		return protocol.ToolCallFailed, true
	case string(protocol.ToolCallCanceled):
		return protocol.ToolCallCanceled, true
	default:
		return "", false
	}
}

func internSeverity(b []byte) (string, bool) {
	switch string(b) {
	case "info":
		return "info", true
	case "warning":
		return "warning", true
	case "error":
		return "error", true
	default:
		return "", false
	}
}

func internInterrupted(b []byte) (string, bool) {
	switch string(b) {
	case protocol.TurnInterruptedStopped:
		return protocol.TurnInterruptedStopped, true
	case protocol.TurnInterruptedDaemonExit:
		return protocol.TurnInterruptedDaemonExit, true
	default:
		return "", false
	}
}

func internToolCallDetailType(b []byte) (protocol.ToolCallDetailType, bool) {
	switch string(b) {
	case string(protocol.ToolDetailShell):
		return protocol.ToolDetailShell, true
	case string(protocol.ToolDetailRead):
		return protocol.ToolDetailRead, true
	case string(protocol.ToolDetailEdit):
		return protocol.ToolDetailEdit, true
	case string(protocol.ToolDetailWrite):
		return protocol.ToolDetailWrite, true
	case string(protocol.ToolDetailSearch):
		return protocol.ToolDetailSearch, true
	case string(protocol.ToolDetailFetch):
		return protocol.ToolDetailFetch, true
	case string(protocol.ToolDetailSubAgent):
		return protocol.ToolDetailSubAgent, true
	case string(protocol.ToolDetailPlainText):
		return protocol.ToolDetailPlainText, true
	case string(protocol.ToolDetailPlan):
		return protocol.ToolDetailPlan, true
	case string(protocol.ToolDetailUnknown):
		return protocol.ToolDetailUnknown, true
	default:
		return "", false
	}
}

type rawToolCallDetail struct {
	present     bool
	typ         rawJSONStr
	command     rawJSONStr
	cwd         rawJSONStr
	hasExitCode bool
	exitCode    int
	output      rawJSONStr
	filePath    rawJSONStr
	oldString   rawJSONStr
	newString   rawJSONStr
	content     rawJSONStr
	query       rawJSONStr
	url         rawJSONStr
	subAgentID  rawJSONStr
	description rawJSONStr
}

func scanFastToolCallDetail(data []byte, i int, d *rawToolCallDetail) (int, bool) {
	if i+4 <= len(data) && string(data[i:i+4]) == "null" {
		*d = rawToolCallDetail{}
		return i + 4, true
	}
	if i >= len(data) || data[i] != '{' {
		return i, false
	}
	*d = rawToolCallDetail{present: true}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return i, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return i, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "type":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.typ = val
			i = vnext
		case "command":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.command = val
			i = vnext
		case "cwd":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.cwd = val
			i = vnext
		case "exitCode":
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				d.hasExitCode = false
				i += 4
			} else {
				v, vnext, vok := parseFastInt64(data, i)
				if !vok {
					return i, false
				}
				d.hasExitCode = true
				d.exitCode = int(v)
				i = vnext
			}
		case "output":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.output = val
			i = vnext
		case "filePath":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.filePath = val
			i = vnext
		case "oldString":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.oldString = val
			i = vnext
		case "newString":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.newString = val
			i = vnext
		case "content":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.content = val
			i = vnext
		case "query":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.query = val
			i = vnext
		case "url":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.url = val
			i = vnext
		case "subAgentId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.subAgentID = val
			i = vnext
		case "description":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			d.description = val
			i = vnext
		case "rawInput":
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				i += 4
			} else {
				return i, false
			}
		default:
			return i, false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return i, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

// rawTimelineItem holds a timeline item before its strings are copied. An object or a list that comes twice is left to encoding/json, which merges the two.
type rawTimelineItem struct {
	typ               []byte
	id                rawJSONStr
	turnID            rawJSONStr
	providerMessageID rawJSONStr
	text              rawJSONStr
	callID            rawJSONStr
	toolName          rawJSONStr
	toolStatus        rawJSONStr
	detail            rawToolCallDetail
	detailSeen        bool
	errorCode         rawJSONStr
	severity          rawJSONStr
	fromProvider      rawJSONStr
	toProvider        rawJSONStr
	checkpointRef     rawJSONStr
	endCheckpointRef  rawJSONStr
	turnDurationMs    int64
	turnModel         rawJSONStr
	streaming         bool
	pluginID          rawJSONStr
	title             rawJSONStr
	visualID          rawJSONStr
	visualHeight      int
	interrupted       rawJSONStr
}

type rawTimelineRow struct {
	present   bool
	sessionID rawJSONStr
	epoch     int
	sequence  int64
	retired   bool
	timestamp time.Time
	item      rawTimelineItem
}

func scanFastTimelineItem(data []byte, i int, item *rawTimelineItem) (int, bool) {
	if i >= len(data) || data[i] != '{' {
		return i, false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return i, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return i, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "type":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			item.typ = val
			i = vnext
		case "id":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.id = val
			i = vnext
		case "turnId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.turnID = val
			i = vnext
		case "providerMessageId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.providerMessageID = val
			i = vnext
		case "text":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.text = val
			i = vnext
		case "callId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.callID = val
			i = vnext
		case "toolName":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toolName = val
			i = vnext
		case "toolStatus":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toolStatus = val
			i = vnext
		case "detail":
			vnext, vok := scanFastToolCallDetail(data, i, &item.detail)
			if !vok || item.detailSeen {
				return i, false
			}
			item.detailSeen = true
			i = vnext
		case "errorCode":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.errorCode = val
			i = vnext
		case "severity":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.severity = val
			i = vnext
		case "fromProvider":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.fromProvider = val
			i = vnext
		case "toProvider":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.toProvider = val
			i = vnext
		case "checkpointRef":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.checkpointRef = val
			i = vnext
		case "endCheckpointRef":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.endCheckpointRef = val
			i = vnext
		case "turnDurationMs":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			item.turnDurationMs = v
			i = vnext
		case "turnModel":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.turnModel = val
			i = vnext
		case "streaming":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return i, false
			}
			item.streaming = v
			i = vnext
		case "pluginId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.pluginID = val
			i = vnext
		case "title":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.title = val
			i = vnext
		case "visualId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.visualID = val
			i = vnext
		case "visualHeight":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			item.visualHeight = int(v)
			i = vnext
		case "interrupted":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			item.interrupted = val
			i = vnext
		default:
			// Complex nested fields (detail, attachments, todos, stall, limit, etc.) fall back to encoding/json.
			return i, false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return i, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

func scanFastTimelineRow(data []byte, i int, row *rawTimelineRow) (int, bool) {
	if i+4 <= len(data) && string(data[i:i+4]) == "null" {
		*row = rawTimelineRow{}
		return i + 4, true
	}
	if i >= len(data) || data[i] != '{' {
		return i, false
	}
	*row = rawTimelineRow{present: true}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return i + 1, true
	}
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return i, false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return i, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "sessionId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return i, false
			}
			row.sessionID = val
			i = vnext
		case "epoch":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			row.epoch = int(v)
			i = vnext
		case "sequence":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return i, false
			}
			row.sequence = v
			i = vnext
		case "retired":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return i, false
			}
			row.retired = v
			i = vnext
		case "timestamp":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return i, false
			}
			t, tok := parseFastRFC3339UTC(val)
			if !tok {
				return i, false
			}
			row.timestamp = t
			i = vnext
		case "item":
			vnext, vok := scanFastTimelineItem(data, i, &row.item)
			if !vok {
				return i, false
			}
			i = vnext
		default:
			return i, false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return i, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return i + 1, true
		}
		return i, false
	}
}

// parseFastStreamEvent decodes common SessionStreamEvent JSON payloads without reflection,
// packing all string copies together with TimelineRow into a single heap allocation on the common path.
// Returns false (resetting *ev) on \uXXXX escapes or nested optional objects so the caller falls back to json.Unmarshal.
func parseFastStreamEvent(data []byte, ev *protocol.SessionStreamEvent) bool {
	*ev = protocol.SessionStreamEvent{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	var (
		typRaw        []byte
		sessionIDRaw  rawJSONStr
		turnIDRaw     rawJSONStr
		deltaRaw      rawJSONStr
		errRaw        rawJSONStr
		reasonRaw     rawJSONStr
		subagentIDRaw rawJSONStr
		ts            time.Time
		row           rawTimelineRow
		rowSeen       bool
	)
	for {
		key, next, ok := scanPlainJSONString(data, i)
		if !ok {
			return false
		}
		i = skipJSONSpaces(data, next)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "type":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			typRaw = val
			i = vnext
		case "sessionId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			sessionIDRaw = val
			i = vnext
		case "turnId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			turnIDRaw = val
			i = vnext
		case "delta":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			deltaRaw = val
			i = vnext
		case "error":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			errRaw = val
			i = vnext
		case "reason":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			reasonRaw = val
			i = vnext
		case "subagentId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			subagentIDRaw = val
			i = vnext
		case "timestamp":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			t, tok := parseFastRFC3339UTC(val)
			if !tok {
				return false
			}
			ts = t
			i = vnext
		case "row":
			vnext, vok := scanFastTimelineRow(data, i, &row)
			if !vok || rowSeen {
				return false
			}
			rowSeen = true
			i = vnext
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			break
		}
		return false
	}

	var (
		toolStatusInterned  protocol.ToolCallStatus
		hasToolStatusIntern bool
		detailTypeInterned  protocol.ToolCallDetailType
		hasDetailTypeIntern bool
		severityInterned    string
		hasSeverityIntern   bool
		interruptInterned   string
		hasInterruptIntern  bool
		sameRowSessionID    bool
		sameRowTurnID       bool
	)
	totalStr := len(sessionIDRaw.raw) + len(turnIDRaw.raw) + len(deltaRaw.raw) + len(errRaw.raw) + len(reasonRaw.raw) + len(subagentIDRaw.raw)
	if row.present {
		sameRowSessionID = !sessionIDRaw.escaped && !row.sessionID.escaped && len(row.sessionID.raw) > 0 && bytes.Equal(row.sessionID.raw, sessionIDRaw.raw)
		sameRowTurnID = !turnIDRaw.escaped && !row.item.turnID.escaped && len(row.item.turnID.raw) > 0 && bytes.Equal(row.item.turnID.raw, turnIDRaw.raw)
		if !sameRowSessionID {
			totalStr += len(row.sessionID.raw)
		}
		if !sameRowTurnID {
			totalStr += len(row.item.turnID.raw)
		}
		totalStr += len(row.item.id.raw) +
			len(row.item.providerMessageID.raw) + len(row.item.text.raw) + len(row.item.callID.raw) +
			len(row.item.toolName.raw) + len(row.item.errorCode.raw) +
			len(row.item.fromProvider.raw) + len(row.item.toProvider.raw) +
			len(row.item.checkpointRef.raw) + len(row.item.endCheckpointRef.raw) +
			len(row.item.turnModel.raw) + len(row.item.pluginID.raw) +
			len(row.item.title.raw) + len(row.item.visualID.raw)
		if len(row.item.toolStatus.raw) > 0 {
			if !row.item.toolStatus.escaped {
				toolStatusInterned, hasToolStatusIntern = internToolCallStatus(row.item.toolStatus.raw)
			}
			if !hasToolStatusIntern {
				totalStr += len(row.item.toolStatus.raw)
			}
		}
		if row.item.detail.present {
			d := &row.item.detail
			if len(d.typ.raw) > 0 {
				if !d.typ.escaped {
					detailTypeInterned, hasDetailTypeIntern = internToolCallDetailType(d.typ.raw)
				}
				if !hasDetailTypeIntern {
					totalStr += len(d.typ.raw)
				}
			}
			totalStr += len(d.command.raw) + len(d.cwd.raw) + len(d.output.raw) +
				len(d.filePath.raw) + len(d.oldString.raw) + len(d.newString.raw) +
				len(d.content.raw) + len(d.query.raw) + len(d.url.raw) +
				len(d.subAgentID.raw) + len(d.description.raw)
		}
		if len(row.item.severity.raw) > 0 {
			if !row.item.severity.escaped {
				severityInterned, hasSeverityIntern = internSeverity(row.item.severity.raw)
			}
			if !hasSeverityIntern {
				totalStr += len(row.item.severity.raw)
			}
		}
		if len(row.item.interrupted.raw) > 0 {
			if !row.item.interrupted.escaped {
				interruptInterned, hasInterruptIntern = internInterrupted(row.item.interrupted.raw)
			}
			if !hasInterruptIntern {
				totalStr += len(row.item.interrupted.raw)
			}
		}
	}

	var arena strArena
	var exitCodePtr *int
	if row.present {
		if row.item.detail.present {
			if totalStr <= len(packedToolCallRow{}.buf) {
				p := new(packedToolCallRow)
				arena.buf = p.buf[:]
				ev.Row = &p.row
				ev.Row.Item.Detail = &p.detail
				exitCodePtr = &p.exitCode
			} else {
				p := new(packedToolCallRowLarge)
				ev.Row = &p.row
				ev.Row.Item.Detail = &p.detail
				exitCodePtr = &p.exitCode
				arena.buf = make([]byte, totalStr)
			}
		} else if totalStr <= len(packedTimelineRow{}.buf) {
			p := new(packedTimelineRow)
			arena.buf = p.buf[:]
			ev.Row = &p.row
		} else {
			ev.Row = new(protocol.TimelineRow)
			arena.buf = make([]byte, totalStr)
		}
	} else if totalStr > 0 {
		arena.buf = make([]byte, totalStr)
	}

	ev.Type = internStreamEventType(typRaw)
	ev.SessionID = arena.copyJSON(sessionIDRaw)
	ev.TurnID = arena.copyJSON(turnIDRaw)
	ev.Delta = arena.copyJSON(deltaRaw)
	ev.Error = arena.copyJSON(errRaw)
	ev.Reason = arena.copyJSON(reasonRaw)
	ev.SubagentID = arena.copyJSON(subagentIDRaw)
	ev.Timestamp = ts
	if row.present {
		if sameRowSessionID {
			ev.Row.SessionID = ev.SessionID
		} else {
			ev.Row.SessionID = arena.copyJSON(row.sessionID)
		}
		ev.Row.Epoch = row.epoch
		ev.Row.Sequence = row.sequence
		ev.Row.Retired = row.retired
		ev.Row.Timestamp = row.timestamp
		ev.Row.Item.Type = internTimelineItemType(row.item.typ)
		ev.Row.Item.ID = arena.copyJSON(row.item.id)
		if sameRowTurnID {
			ev.Row.Item.TurnID = ev.TurnID
		} else {
			ev.Row.Item.TurnID = arena.copyJSON(row.item.turnID)
		}
		ev.Row.Item.ProviderMessageID = arena.copyJSON(row.item.providerMessageID)
		ev.Row.Item.Text = arena.copyJSON(row.item.text)
		ev.Row.Item.CallID = arena.copyJSON(row.item.callID)
		ev.Row.Item.ToolName = arena.copyJSON(row.item.toolName)
		if hasToolStatusIntern {
			ev.Row.Item.ToolStatus = toolStatusInterned
		} else {
			ev.Row.Item.ToolStatus = protocol.ToolCallStatus(arena.copyJSON(row.item.toolStatus))
		}
		if row.item.detail.present {
			d := &row.item.detail
			dst := ev.Row.Item.Detail
			if hasDetailTypeIntern {
				dst.Type = detailTypeInterned
			} else {
				dst.Type = protocol.ToolCallDetailType(arena.copyJSON(d.typ))
			}
			dst.Command = arena.copyJSON(d.command)
			dst.Cwd = arena.copyJSON(d.cwd)
			if d.hasExitCode {
				*exitCodePtr = d.exitCode
				dst.ExitCode = exitCodePtr
			}
			dst.Output = arena.copyJSON(d.output)
			dst.FilePath = arena.copyJSON(d.filePath)
			dst.OldString = arena.copyJSON(d.oldString)
			dst.NewString = arena.copyJSON(d.newString)
			dst.Content = arena.copyJSON(d.content)
			dst.Query = arena.copyJSON(d.query)
			dst.URL = arena.copyJSON(d.url)
			dst.SubAgentID = arena.copyJSON(d.subAgentID)
			dst.Description = arena.copyJSON(d.description)
		}
		ev.Row.Item.ErrorCode = arena.copyJSON(row.item.errorCode)
		if hasSeverityIntern {
			ev.Row.Item.Severity = severityInterned
		} else {
			ev.Row.Item.Severity = arena.copyJSON(row.item.severity)
		}
		ev.Row.Item.FromProvider = arena.copyJSON(row.item.fromProvider)
		ev.Row.Item.ToProvider = arena.copyJSON(row.item.toProvider)
		ev.Row.Item.CheckpointRef = arena.copyJSON(row.item.checkpointRef)
		ev.Row.Item.EndCheckpointRef = arena.copyJSON(row.item.endCheckpointRef)
		ev.Row.Item.TurnDurationMs = row.item.turnDurationMs
		ev.Row.Item.TurnModel = arena.copyJSON(row.item.turnModel)
		ev.Row.Item.Streaming = row.item.streaming
		ev.Row.Item.PluginID = arena.copyJSON(row.item.pluginID)
		ev.Row.Item.Title = arena.copyJSON(row.item.title)
		ev.Row.Item.VisualID = arena.copyJSON(row.item.visualID)
		ev.Row.Item.VisualHeight = row.item.visualHeight
		if hasInterruptIntern {
			ev.Row.Item.Interrupted = interruptInterned
		} else {
			ev.Row.Item.Interrupted = arena.copyJSON(row.item.interrupted)
		}
	}
	return true
}

var (
	fetchTimelineRespFastDecode = reflect.TypeOf(protocol.FetchTimelineResponse{}).NumField() == 14 &&
		reflect.TypeOf(protocol.TimelineCursor{}).NumField() == 2
	terminalInfoFastDecode = reflect.TypeOf(protocol.TerminalInfo{}).NumField() == 16 &&
		reflect.TypeOf(protocol.TerminalActivity{}).NumField() == 3
	fileUpdateFastDecode = reflect.TypeOf(protocol.FileUpdatePayload{}).NumField() == 2 &&
		reflect.TypeOf(protocol.FileVersion{}).NumField() == 9
)

func internTimelineDirection(b []byte) (protocol.TimelineDirection, bool) {
	switch string(b) {
	case string(protocol.TimelineDirectionTail):
		return protocol.TimelineDirectionTail, true
	case string(protocol.TimelineDirectionBefore):
		return protocol.TimelineDirectionBefore, true
	case string(protocol.TimelineDirectionAfter):
		return protocol.TimelineDirectionAfter, true
	default:
		return "", false
	}
}

func scanFastTimelineCursor(data []byte, i int, cur *protocol.TimelineCursor) (present bool, next int, ok bool) {
	if i+4 <= len(data) && string(data[i:i+4]) == "null" {
		return false, i + 4, true
	}
	if i >= len(data) || data[i] != '{' {
		return false, i, false
	}
	*cur = protocol.TimelineCursor{}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return true, i + 1, true
	}
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false, i, false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false, i, false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "epoch":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false, i, false
			}
			cur.Epoch = int(v)
			i = vnext
		case "seq":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false, i, false
			}
			cur.Seq = v
			i = vnext
		default:
			return false, i, false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false, i, false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			return true, i + 1, true
		}
		return false, i, false
	}
}

// parseFastFetchTimelineResponse decodes common FetchTimelineResponse pages without reflection,
// sharing a single string arena and packed ToolCallDetail/exitCode slabs across all rows.
// Returns false (resetting *out) when any row contains complex nested fields or \uXXXX escapes
// so callers fall back cleanly to encoding/json.
func parseFastFetchTimelineResponse(data []byte, out *protocol.FetchTimelineResponse) bool {
	if !fetchTimelineRespFastDecode {
		return false
	}
	*out = protocol.FetchTimelineResponse{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}

	var (
		sessionIDRaw   rawJSONStr
		directionRaw   rawJSONStr
		epoch          int
		hasMore        bool
		lastSeq        int64
		reset          bool
		staleCursor    bool
		hasOlder       bool
		hasNewer       bool
		foundSeq       int64
		hasStartCursor bool
		startCursor    protocol.TimelineCursor
		startSeen      bool
		hasEndCursor   bool
		endCursor      protocol.TimelineCursor
		endSeen        bool
		rowsSeen       bool
		rowsNonNil     bool
		stackRows      [64]rawTimelineRow
		rawRows        = stackRows[:0]
		retiredSeqs    []int64
		retiredSeen    bool
		retiredNonNil  bool
	)

	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "sessionId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			sessionIDRaw = val
			i = vnext
		case "epoch":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false
			}
			epoch = int(v)
			i = vnext
		case "rows":
			if rowsSeen {
				return false
			}
			rowsSeen = true
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				rowsNonNil = false
				rawRows = rawRows[:0]
				i += 4
			} else if i < len(data) && data[i] == '[' {
				rowsNonNil = true
				rawRows = rawRows[:0]
				i = skipJSONSpaces(data, i+1)
				if i < len(data) && data[i] == ']' {
					i++
				} else {
					for {
						var r rawTimelineRow
						vnext, vok := scanFastTimelineRow(data, i, &r)
						if !vok {
							return false
						}
						rawRows = append(rawRows, r)
						i = skipJSONSpaces(data, vnext)
						if i >= len(data) {
							return false
						}
						if data[i] == ',' {
							i = skipJSONSpaces(data, i+1)
							continue
						}
						if data[i] == ']' {
							i++
							break
						}
						return false
					}
				}
			} else {
				return false
			}
		case "hasMore":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			hasMore = v
			i = vnext
		case "lastSequence":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false
			}
			lastSeq = v
			i = vnext
		case "direction":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			directionRaw = val
			i = vnext
		case "reset":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			reset = v
			i = vnext
		case "staleCursor":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			staleCursor = v
			i = vnext
		case "startCursor":
			present, vnext, vok := scanFastTimelineCursor(data, i, &startCursor)
			if !vok || startSeen {
				return false
			}
			startSeen = true
			hasStartCursor = present
			i = vnext
		case "endCursor":
			present, vnext, vok := scanFastTimelineCursor(data, i, &endCursor)
			if !vok || endSeen {
				return false
			}
			endSeen = true
			hasEndCursor = present
			i = vnext
		case "hasOlder":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			hasOlder = v
			i = vnext
		case "hasNewer":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			hasNewer = v
			i = vnext
		case "retiredSequences":
			if retiredSeen {
				return false
			}
			retiredSeen = true
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				retiredNonNil = false
				retiredSeqs = nil
				i += 4
			} else if i < len(data) && data[i] == '[' {
				retiredNonNil = true
				retiredSeqs = retiredSeqs[:0]
				i = skipJSONSpaces(data, i+1)
				if i < len(data) && data[i] == ']' {
					i++
				} else {
					for {
						v, vnext, vok := parseFastInt64(data, i)
						if !vok {
							return false
						}
						retiredSeqs = append(retiredSeqs, v)
						i = skipJSONSpaces(data, vnext)
						if i >= len(data) {
							return false
						}
						if data[i] == ',' {
							i = skipJSONSpaces(data, i+1)
							continue
						}
						if data[i] == ']' {
							i++
							break
						}
						return false
					}
				}
			} else {
				return false
			}
		case "foundSequence":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false
			}
			foundSeq = v
			i = vnext
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			break
		}
		return false
	}

	var (
		dirInterned    protocol.TimelineDirection
		hasDirInterned bool
	)
	totalStr := len(sessionIDRaw.raw)
	if len(directionRaw.raw) > 0 {
		if !directionRaw.escaped {
			dirInterned, hasDirInterned = internTimelineDirection(directionRaw.raw)
		}
		if !hasDirInterned {
			totalStr += len(directionRaw.raw)
		}
	}

	detailCount := 0
	exitCodeCount := 0
	for idx := range rawRows {
		r := &rawRows[idx]
		if !r.present {
			continue
		}
		if sessionIDRaw.escaped || r.sessionID.escaped || len(r.sessionID.raw) == 0 || !bytes.Equal(r.sessionID.raw, sessionIDRaw.raw) {
			totalStr += len(r.sessionID.raw)
		}
		it := &r.item
		totalStr += len(it.id.raw) + len(it.turnID.raw) + len(it.providerMessageID.raw) +
			len(it.text.raw) + len(it.callID.raw) + len(it.toolName.raw) +
			len(it.errorCode.raw) + len(it.fromProvider.raw) + len(it.toProvider.raw) +
			len(it.checkpointRef.raw) + len(it.endCheckpointRef.raw) + len(it.turnModel.raw) +
			len(it.pluginID.raw) + len(it.title.raw) + len(it.visualID.raw)
		if len(it.toolStatus.raw) > 0 {
			if it.toolStatus.escaped {
				totalStr += len(it.toolStatus.raw)
			} else if _, ok := internToolCallStatus(it.toolStatus.raw); !ok {
				totalStr += len(it.toolStatus.raw)
			}
		}
		if len(it.severity.raw) > 0 {
			if it.severity.escaped {
				totalStr += len(it.severity.raw)
			} else if _, ok := internSeverity(it.severity.raw); !ok {
				totalStr += len(it.severity.raw)
			}
		}
		if len(it.interrupted.raw) > 0 {
			if it.interrupted.escaped {
				totalStr += len(it.interrupted.raw)
			} else if _, ok := internInterrupted(it.interrupted.raw); !ok {
				totalStr += len(it.interrupted.raw)
			}
		}
		if it.detail.present {
			detailCount++
			d := &it.detail
			if d.hasExitCode {
				exitCodeCount++
			}
			if len(d.typ.raw) > 0 {
				if d.typ.escaped {
					totalStr += len(d.typ.raw)
				} else if _, ok := internToolCallDetailType(d.typ.raw); !ok {
					totalStr += len(d.typ.raw)
				}
			}
			totalStr += len(d.command.raw) + len(d.cwd.raw) + len(d.output.raw) +
				len(d.filePath.raw) + len(d.oldString.raw) + len(d.newString.raw) +
				len(d.content.raw) + len(d.query.raw) + len(d.url.raw) +
				len(d.subAgentID.raw) + len(d.description.raw)
		}
	}

	var arena strArena
	if totalStr > 0 {
		arena.buf = make([]byte, totalStr)
	}
	out.SessionID = arena.copyJSON(sessionIDRaw)
	out.Epoch = epoch
	out.HasMore = hasMore
	out.LastSequence = lastSeq
	if hasDirInterned {
		out.Direction = dirInterned
	} else {
		out.Direction = protocol.TimelineDirection(arena.copyJSON(directionRaw))
	}
	out.Reset = reset
	out.StaleCursor = staleCursor
	out.HasOlder = hasOlder
	out.HasNewer = hasNewer
	out.FoundSequence = foundSeq
	if hasStartCursor && hasEndCursor {
		cursors := [2]protocol.TimelineCursor{startCursor, endCursor}
		out.StartCursor = &cursors[0]
		out.EndCursor = &cursors[1]
	} else {
		if hasStartCursor {
			c := startCursor
			out.StartCursor = &c
		}
		if hasEndCursor {
			c := endCursor
			out.EndCursor = &c
		}
	}
	if retiredSeen {
		if retiredNonNil && retiredSeqs == nil {
			out.RetiredSequences = []int64{}
		} else {
			out.RetiredSequences = retiredSeqs
		}
	}
	if rowsSeen && rowsNonNil {
		if len(rawRows) == 0 {
			out.Rows = []protocol.TimelineRow{}
		} else {
			rows := make([]protocol.TimelineRow, len(rawRows))
			var details []protocol.ToolCallDetail
			if detailCount > 0 {
				details = make([]protocol.ToolCallDetail, detailCount)
			}
			var exitCodes []int
			if exitCodeCount > 0 {
				exitCodes = make([]int, exitCodeCount)
			}
			dIdx := 0
			eIdx := 0
			for idx := range rawRows {
				r := &rawRows[idx]
				if !r.present {
					continue
				}
				dst := &rows[idx]
				if !sessionIDRaw.escaped && !r.sessionID.escaped && len(r.sessionID.raw) > 0 && bytes.Equal(r.sessionID.raw, sessionIDRaw.raw) {
					dst.SessionID = out.SessionID
				} else {
					dst.SessionID = arena.copyJSON(r.sessionID)
				}
				dst.Epoch = r.epoch
				dst.Sequence = r.sequence
				dst.Retired = r.retired
				dst.Timestamp = r.timestamp
				it := &r.item
				dit := &dst.Item
				dit.Type = internTimelineItemType(it.typ)
				dit.ID = arena.copyJSON(it.id)
				dit.TurnID = arena.copyJSON(it.turnID)
				dit.ProviderMessageID = arena.copyJSON(it.providerMessageID)
				dit.Text = arena.copyJSON(it.text)
				dit.CallID = arena.copyJSON(it.callID)
				dit.ToolName = arena.copyJSON(it.toolName)
				if len(it.toolStatus.raw) > 0 {
					if !it.toolStatus.escaped {
						if st, ok := internToolCallStatus(it.toolStatus.raw); ok {
							dit.ToolStatus = st
						} else {
							dit.ToolStatus = protocol.ToolCallStatus(arena.copyJSON(it.toolStatus))
						}
					} else {
						dit.ToolStatus = protocol.ToolCallStatus(arena.copyJSON(it.toolStatus))
					}
				}
				if it.detail.present {
					d := &it.detail
					dd := &details[dIdx]
					dIdx++
					dit.Detail = dd
					if len(d.typ.raw) > 0 {
						if !d.typ.escaped {
							if dt, ok := internToolCallDetailType(d.typ.raw); ok {
								dd.Type = dt
							} else {
								dd.Type = protocol.ToolCallDetailType(arena.copyJSON(d.typ))
							}
						} else {
							dd.Type = protocol.ToolCallDetailType(arena.copyJSON(d.typ))
						}
					}
					dd.Command = arena.copyJSON(d.command)
					dd.Cwd = arena.copyJSON(d.cwd)
					if d.hasExitCode {
						exitCodes[eIdx] = d.exitCode
						dd.ExitCode = &exitCodes[eIdx]
						eIdx++
					}
					dd.Output = arena.copyJSON(d.output)
					dd.FilePath = arena.copyJSON(d.filePath)
					dd.OldString = arena.copyJSON(d.oldString)
					dd.NewString = arena.copyJSON(d.newString)
					dd.Content = arena.copyJSON(d.content)
					dd.Query = arena.copyJSON(d.query)
					dd.URL = arena.copyJSON(d.url)
					dd.SubAgentID = arena.copyJSON(d.subAgentID)
					dd.Description = arena.copyJSON(d.description)
				}
				dit.ErrorCode = arena.copyJSON(it.errorCode)
				if len(it.severity.raw) > 0 {
					if !it.severity.escaped {
						if sv, ok := internSeverity(it.severity.raw); ok {
							dit.Severity = sv
						} else {
							dit.Severity = arena.copyJSON(it.severity)
						}
					} else {
						dit.Severity = arena.copyJSON(it.severity)
					}
				}
				dit.FromProvider = arena.copyJSON(it.fromProvider)
				dit.ToProvider = arena.copyJSON(it.toProvider)
				dit.CheckpointRef = arena.copyJSON(it.checkpointRef)
				dit.EndCheckpointRef = arena.copyJSON(it.endCheckpointRef)
				dit.TurnDurationMs = it.turnDurationMs
				dit.TurnModel = arena.copyJSON(it.turnModel)
				dit.Streaming = it.streaming
				dit.PluginID = arena.copyJSON(it.pluginID)
				dit.Title = arena.copyJSON(it.title)
				dit.VisualID = arena.copyJSON(it.visualID)
				dit.VisualHeight = it.visualHeight
				if len(it.interrupted.raw) > 0 {
					if !it.interrupted.escaped {
						if iv, ok := internInterrupted(it.interrupted.raw); ok {
							dit.Interrupted = iv
						} else {
							dit.Interrupted = arena.copyJSON(it.interrupted)
						}
					} else {
						dit.Interrupted = arena.copyJSON(it.interrupted)
					}
				}
			}
			out.Rows = rows
		}
	}
	return true
}

// parseFastSessionDeleted parses {"sessionId":"..."} with zero reflection.
func parseFastSessionDeleted(data []byte) (string, bool) {
	if !utf8.Valid(data) {
		return "", false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return "", false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return "", skipJSONSpaces(data, i+1) == len(data)
	}
	var sessionID rawJSONStr
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return "", false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return "", false
		}
		i = skipJSONSpaces(data, i+1)
		if string(key) == "sessionId" {
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return "", false
			}
			sessionID = val
			i = vnext
		} else {
			return "", false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return "", false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return "", false
			}
			if !sessionID.escaped {
				return string(sessionID.raw), true
			}
			var arena strArena
			arena.buf = make([]byte, len(sessionID.raw))
			return arena.copyJSON(sessionID), true
		}
		return "", false
	}
}

func internTerminalActivityState(b []byte) (string, bool) {
	switch string(b) {
	case protocol.TerminalActivityWorking:
		return protocol.TerminalActivityWorking, true
	case protocol.TerminalActivityIdle:
		return protocol.TerminalActivityIdle, true
	default:
		return "", false
	}
}

func internFileVersionStatus(b []byte) (string, bool) {
	switch string(b) {
	case protocol.FileVersionReady:
		return protocol.FileVersionReady, true
	case protocol.FileVersionMissing:
		return protocol.FileVersionMissing, true
	case protocol.FileVersionError:
		return protocol.FileVersionError, true
	default:
		return "", false
	}
}

func internFileKind(b []byte) (string, bool) {
	switch string(b) {
	case protocol.FileKindText:
		return protocol.FileKindText, true
	case protocol.FileKindImage:
		return protocol.FileKindImage, true
	case protocol.FileKindBinary:
		return protocol.FileKindBinary, true
	default:
		return "", false
	}
}

// parseFastTerminalInfo decodes TerminalInfo push events without reflection into a single packed arena.
func parseFastTerminalInfo(data []byte, out *protocol.TerminalInfo) bool {
	if !terminalInfoFastDecode {
		return false
	}
	*out = protocol.TerminalInfo{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	var (
		idRaw, wsRaw, titleRaw, cwdRaw, shellRaw, profileRaw rawJSONStr
		rows, cols                                           int
		slot                                                 uint8
		active, busy, cmdRunning, named                      bool
		hasExitCode                                          bool
		exitCode                                             int
		createdAt                                            time.Time
		hasActivity, activitySeen                            bool
		actStateRaw, actReasonRaw                            rawJSONStr
		actChangedAt                                         int64
	)
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "id":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			idRaw, i = val, vnext
		case "workspaceId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			wsRaw, i = val, vnext
		case "title":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			titleRaw, i = val, vnext
		case "cwd":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			cwdRaw, i = val, vnext
		case "shell":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			shellRaw, i = val, vnext
		case "rows":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false
			}
			rows, i = int(v), vnext
		case "cols":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok {
				return false
			}
			cols, i = int(v), vnext
		case "slot":
			v, vnext, vok := parseFastInt64(data, i)
			if !vok || data[i] == '-' || v > 255 {
				return false
			}
			slot, i = uint8(v), vnext
		case "active":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			active, i = v, vnext
		case "busy":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			busy, i = v, vnext
		case "exitCode":
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				hasExitCode = false
				i += 4
			} else {
				v, vnext, vok := parseFastInt64(data, i)
				if !vok {
					return false
				}
				hasExitCode, exitCode, i = true, int(v), vnext
			}
		case "createdAt":
			val, vnext, vok := scanPlainJSONString(data, i)
			if !vok {
				return false
			}
			t, tok := parseFastRFC3339UTC(val)
			if !tok {
				return false
			}
			createdAt, i = t, vnext
		case "activity":
			if activitySeen {
				return false
			}
			activitySeen = true
			if i+4 <= len(data) && string(data[i:i+4]) == "null" {
				hasActivity = false
				i += 4
			} else if i < len(data) && data[i] == '{' {
				hasActivity = true
				actStateRaw, actReasonRaw, actChangedAt = rawJSONStr{}, rawJSONStr{}, 0
				i = skipJSONSpaces(data, i+1)
				if i < len(data) && data[i] == '}' {
					i++
				} else {
					for {
						ak, anext, aok := scanPlainJSONString(data, i)
						if !aok {
							return false
						}
						i = skipJSONSpaces(data, anext)
						if i >= len(data) || data[i] != ':' {
							return false
						}
						i = skipJSONSpaces(data, i+1)
						switch string(ak) {
						case "state":
							val, vnext, vok := scanFastJSONString(data, i)
							if !vok {
								return false
							}
							actStateRaw, i = val, vnext
						case "attentionReason":
							val, vnext, vok := scanFastJSONString(data, i)
							if !vok {
								return false
							}
							actReasonRaw, i = val, vnext
						case "changedAt":
							v, vnext, vok := parseFastInt64(data, i)
							if !vok {
								return false
							}
							actChangedAt, i = v, vnext
						default:
							return false
						}
						i = skipJSONSpaces(data, i)
						if i >= len(data) {
							return false
						}
						if data[i] == ',' {
							i = skipJSONSpaces(data, i+1)
							continue
						}
						if data[i] == '}' {
							i++
							break
						}
						return false
					}
				}
			} else {
				return false
			}
		case "commandRunning":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			cmdRunning, i = v, vnext
		case "profileId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			profileRaw, i = val, vnext
		case "named":
			v, vnext, vok := scanFastBool(data, i)
			if !vok {
				return false
			}
			named, i = v, vnext
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			break
		}
		return false
	}

	var (
		actStateInterned    string
		hasActStateInterned bool
	)
	totalStr := len(idRaw.raw) + len(wsRaw.raw) + len(titleRaw.raw) + len(cwdRaw.raw) + len(shellRaw.raw) + len(profileRaw.raw)
	if hasActivity {
		if len(actStateRaw.raw) > 0 && !actStateRaw.escaped {
			actStateInterned, hasActStateInterned = internTerminalActivityState(actStateRaw.raw)
		}
		if !hasActStateInterned {
			totalStr += len(actStateRaw.raw)
		}
		totalStr += len(actReasonRaw.raw)
	}
	var arena strArena
	if totalStr > 0 {
		arena.buf = make([]byte, totalStr)
	}
	out.ID = arena.copyJSON(idRaw)
	out.WorkspaceID = arena.copyJSON(wsRaw)
	out.Title = arena.copyJSON(titleRaw)
	out.Cwd = arena.copyJSON(cwdRaw)
	out.Shell = arena.copyJSON(shellRaw)
	out.Rows = rows
	out.Cols = cols
	out.Slot = slot
	out.Active = active
	out.Busy = busy
	if hasExitCode {
		ec := exitCode
		out.ExitCode = &ec
	}
	out.CreatedAt = createdAt
	if hasActivity {
		act := &protocol.TerminalActivity{ChangedAt: actChangedAt}
		if hasActStateInterned {
			act.State = actStateInterned
		} else {
			act.State = arena.copyJSON(actStateRaw)
		}
		act.AttentionReason = arena.copyJSON(actReasonRaw)
		out.Activity = act
	}
	out.CommandRunning = cmdRunning
	out.ProfileID = arena.copyJSON(profileRaw)
	out.Named = named
	return true
}

// parseFastFileUpdate decodes FileUpdatePayload push events without reflection into a single string arena.
func parseFastFileUpdate(data []byte, out *protocol.FileUpdatePayload) bool {
	if !fileUpdateFastDecode {
		return false
	}
	*out = protocol.FileUpdatePayload{}
	if !utf8.Valid(data) {
		return false
	}
	i := skipJSONSpaces(data, 0)
	if i >= len(data) || data[i] != '{' {
		return false
	}
	i = skipJSONSpaces(data, i+1)
	if i < len(data) && data[i] == '}' {
		return skipJSONSpaces(data, i+1) == len(data)
	}
	var (
		subIDRaw                                                             rawJSONStr
		statusRaw, cwdRaw, pathRaw, modRaw, revRaw, kindRaw, mimeRaw, errRaw rawJSONStr
		size                                                                 int64
	)
	for {
		key, knext, kok := scanPlainJSONString(data, i)
		if !kok {
			return false
		}
		i = skipJSONSpaces(data, knext)
		if i >= len(data) || data[i] != ':' {
			return false
		}
		i = skipJSONSpaces(data, i+1)
		switch string(key) {
		case "subscriptionId":
			val, vnext, vok := scanFastJSONString(data, i)
			if !vok {
				return false
			}
			subIDRaw, i = val, vnext
		case "version":
			if i >= len(data) || data[i] != '{' {
				return false
			}
			i = skipJSONSpaces(data, i+1)
			if i < len(data) && data[i] == '}' {
				i++
			} else {
				for {
					vk, vnext, vok := scanPlainJSONString(data, i)
					if !vok {
						return false
					}
					i = skipJSONSpaces(data, vnext)
					if i >= len(data) || data[i] != ':' {
						return false
					}
					i = skipJSONSpaces(data, i+1)
					switch string(vk) {
					case "status":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						statusRaw, i = val, n
					case "cwd":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						cwdRaw, i = val, n
					case "path":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						pathRaw, i = val, n
					case "size":
						v, n, ok := parseFastInt64(data, i)
						if !ok {
							return false
						}
						size, i = v, n
					case "modifiedAt":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						modRaw, i = val, n
					case "revision":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						revRaw, i = val, n
					case "kind":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						kindRaw, i = val, n
					case "mimeType":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						mimeRaw, i = val, n
					case "error":
						val, n, ok := scanFastJSONString(data, i)
						if !ok {
							return false
						}
						errRaw, i = val, n
					default:
						return false
					}
					i = skipJSONSpaces(data, i)
					if i >= len(data) {
						return false
					}
					if data[i] == ',' {
						i = skipJSONSpaces(data, i+1)
						continue
					}
					if data[i] == '}' {
						i++
						break
					}
					return false
				}
			}
		default:
			return false
		}
		i = skipJSONSpaces(data, i)
		if i >= len(data) {
			return false
		}
		if data[i] == ',' {
			i = skipJSONSpaces(data, i+1)
			continue
		}
		if data[i] == '}' {
			if skipJSONSpaces(data, i+1) != len(data) {
				return false
			}
			break
		}
		return false
	}

	var (
		statusInterned, kindInterned       string
		hasStatusInterned, hasKindInterned bool
	)
	totalStr := len(subIDRaw.raw) + len(cwdRaw.raw) + len(pathRaw.raw) + len(modRaw.raw) + len(revRaw.raw) + len(mimeRaw.raw) + len(errRaw.raw)
	if len(statusRaw.raw) > 0 && !statusRaw.escaped {
		statusInterned, hasStatusInterned = internFileVersionStatus(statusRaw.raw)
	}
	if !hasStatusInterned {
		totalStr += len(statusRaw.raw)
	}
	if len(kindRaw.raw) > 0 && !kindRaw.escaped {
		kindInterned, hasKindInterned = internFileKind(kindRaw.raw)
	}
	if !hasKindInterned {
		totalStr += len(kindRaw.raw)
	}
	var arena strArena
	if totalStr > 0 {
		arena.buf = make([]byte, totalStr)
	}
	out.SubscriptionID = arena.copyJSON(subIDRaw)
	if hasStatusInterned {
		out.Version.Status = statusInterned
	} else {
		out.Version.Status = arena.copyJSON(statusRaw)
	}
	out.Version.Cwd = arena.copyJSON(cwdRaw)
	out.Version.Path = arena.copyJSON(pathRaw)
	out.Version.Size = size
	out.Version.ModifiedAt = arena.copyJSON(modRaw)
	out.Version.Revision = arena.copyJSON(revRaw)
	if hasKindInterned {
		out.Version.Kind = kindInterned
	} else {
		out.Version.Kind = arena.copyJSON(kindRaw)
	}
	out.Version.MimeType = arena.copyJSON(mimeRaw)
	out.Version.Error = arena.copyJSON(errRaw)
	return true
}
