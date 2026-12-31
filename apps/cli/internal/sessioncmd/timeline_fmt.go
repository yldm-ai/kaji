//go:build !js

package sessioncmd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/maphash"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// matchesTimelineFilter mirrors Paseo's `logs --filter`: tools, text, errors, permissions, or a substring of the item type.
func matchesTimelineFilter(item protocol.TimelineItem, filter string) bool {
	if filter == "" {
		return true
	}
	if len(filter) > 0 && filter[0] > ' ' && filter[len(filter)-1] > ' ' {
		switch filter {
		case "tools":
			return item.Type == protocol.TimelineToolCall
		case "text":
			return item.Type == protocol.TimelineUserMessage || item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
		case "errors":
			return item.Type == protocol.TimelineError || (item.Type == protocol.TimelineNotification && item.Severity == "error")
		case "permissions":
			return isPermissionItem(&item)
		}
		lowerASCII := true
		for i := 0; i < len(filter); i++ {
			c := filter[i]
			if (c >= 'A' && c <= 'Z') || c >= 0x80 {
				lowerASCII = false
				break
			}
		}
		if lowerASCII {
			return matchesNormalizedTimelineFilter(&item, filter)
		}
	}
	return matchesNormalizedTimelineFilter(&item, strings.ToLower(strings.TrimSpace(filter)))
}

// isPermissionItem reports whether item is about an action that needed a permission: one that waits for it, or one that auto mode or a plugin decided. The answers of people are in the access log.
func isPermissionItem(item *protocol.TimelineItem) bool {
	return item.Type == protocol.TimelineAutoReview || item.ToolStatus == protocol.ToolCallWaiting
}

// containsLowerSubstr reports whether strings.ToLower(s) contains lowerNeedle (which must already be lowercase ASCII) without allocating when s is ASCII.
func containsLowerSubstr(s, lowerNeedle string) bool {
	if lowerNeedle == "" {
		return true
	}
	ascii := true
	hasUpper := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			ascii = false
			break
		}
		if c >= 'A' && c <= 'Z' {
			hasUpper = true
		}
	}
	if !ascii {
		return strings.Contains(strings.ToLower(s), lowerNeedle)
	}
	if !hasUpper {
		return strings.Contains(s, lowerNeedle)
	}
	if len(s) <= 64 {
		var buf [64]byte
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[i] = c
		}
		return bytes.Contains(buf[:len(s)], []byte(lowerNeedle))
	}
	return strings.Contains(strings.ToLower(s), lowerNeedle)
}

func matchesNormalizedTimelineFilter(item *protocol.TimelineItem, f string) bool {
	if f == "" {
		return true
	}
	switch f {
	case "tools":
		return item.Type == protocol.TimelineToolCall
	case "text":
		return item.Type == protocol.TimelineUserMessage || item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
	case "errors":
		return item.Type == protocol.TimelineError || (item.Type == protocol.TimelineNotification && item.Severity == "error")
	case "permissions":
		return isPermissionItem(item)
	default:
		return containsLowerSubstr(string(item.Type), f)
	}
}

// formatTimelineItem renders one timeline item as transcript text (without a trailing newline). It returns "" for items that have nothing to show.
func formatTimelineItem(item protocol.TimelineItem) string {
	var buf [256]byte
	out := appendTimelineItem(buf[:0], &item)
	if len(out) == 0 {
		return ""
	}
	return string(out)
}

// appendTimelineItem adds item as a person reads it, without what could drive the terminal: agents, tools and pages wrote it.
func appendTimelineItem(dst []byte, item *protocol.TimelineItem) []byte {
	start := len(dst)
	dst = appendTimelineText(dst, item)
	if cmdutil.NeedsPlainTextBytes(dst[start:]) {
		plain := cmdutil.PlainText(string(dst[start:]))
		dst = append(dst[:start], plain...)
	}
	return dst
}

func appendTimelineText(dst []byte, item *protocol.TimelineItem) []byte {
	text := strings.TrimSpace(item.Text)
	switch item.Type {
	case protocol.TimelineUserMessage:
		if item.GoOn {
			return append(dst, "[Went on]"...)
		}
		dst = append(dst, "[User]"...)
		if text != "" {
			dst = append(append(dst, ' '), text...)
		}
		for i := range item.Attachments {
			dst = append(dst, " ["...)
			dst = append(dst, cmdutil.FirstNonEmpty(item.Attachments[i].Name, item.Attachments[i].Path, item.Attachments[i].Type)...)
			dst = append(dst, ']')
		}
		return dst
	case protocol.TimelineAutoReview:
		if item.AutoReview == nil {
			return dst
		}
		dst = append(dst, "[Permission] "...)
		return append(dst, autoReviewText(item.AutoReview)...)
	case protocol.TimelineAssistantMessage:
		return append(dst, text...)
	case protocol.TimelineReasoning:
		if text == "" {
			return dst
		}
		dst = append(dst, "[Thought] "...)
		return append(dst, text...)
	case protocol.TimelineToolCall:
		return appendToolCall(dst, item)
	case protocol.TimelineTodo:
		done := 0
		for i := range item.Todos {
			if item.Todos[i].Status == "completed" {
				done++
			}
		}
		dst = append(dst, "[Todo] "...)
		dst = strconv.AppendInt(dst, int64(done), 10)
		dst = append(dst, '/')
		dst = strconv.AppendInt(dst, int64(len(item.Todos)), 10)
		return append(dst, " completed"...)
	case protocol.TimelineError:
		dst = append(dst, "[Error] "...)
		return append(dst, text...)
	case protocol.TimelineNotification:
		sev := item.Severity
		if sev == "" {
			sev = "info"
		}
		dst = append(dst, '[')
		if sev[0] >= 'a' && sev[0] <= 'z' {
			dst = append(dst, sev[0]-('a'-'A'))
			dst = append(dst, sev[1:]...)
		} else {
			dst = append(dst, strings.ToUpper(sev[:1])...)
			dst = append(dst, sev[1:]...)
		}
		dst = append(dst, "] "...)
		return append(dst, text...)
	case protocol.TimelineProviderSwitch:
		dst = append(dst, "[Provider] "...)
		return append(dst, text...)
	case protocol.TimelineModelBackup:
		dst = append(dst, "[Backup model] "...)
		return append(dst, text...)
	case protocol.TimelineUsageResumed:
		if item.ByUser {
			dst = append(dst, "[Resumed] "...)
		} else {
			dst = append(dst, "[Usage restored] "...)
		}
		return append(dst, text...)
	case protocol.TimelineQuestion:
		dst = append(dst, "[Question] "...)
		return append(dst, text...)
	case protocol.TimelineCompaction:
		dst = append(dst, "[Compaction] "...)
		if c := item.Compaction; c != nil {
			return append(dst, c.Summary(item.Streaming)...)
		}
		return append(dst, text...)
	case protocol.TimelineGoalTurn:
		if g := item.Goal; g != nil {
			dst = append(dst, "[Goal turn "...)
			dst = strconv.AppendInt(dst, int64(g.Turn), 10)
			dst = append(dst, "] "...)
			return append(dst, g.Objective...)
		}
		return dst
	case protocol.TimelineGoalAchieved:
		if g := item.Goal; g != nil {
			dst = append(dst, "[Goal achieved · "...)
			dst = strconv.AppendInt(dst, int64(g.Turns), 10)
			dst = append(dst, " turns · "...)
			dst = append(dst, (time.Duration(g.DurationMs) * time.Millisecond).Round(time.Second).String()...)
			dst = append(dst, "] "...)
			return append(dst, g.Objective...)
		}
		return dst
	default:
		if text == "" {
			return dst
		}
		dst = append(dst, '[')
		dst = append(dst, item.Type...)
		dst = append(dst, "] "...)
		return append(dst, text...)
	}
}

// autoReviewText says what auto mode or a plugin decided without the user.
func autoReviewText(r *protocol.AutoReview) string {
	if r.Notice {
		return "Auto review is unavailable, so the actions it checks need your confirmation"
	}
	who, did := "Auto review", "approved "
	if r.PluginID != "" {
		who = "Plugin " + r.PluginID
	}
	switch r.Decision {
	case protocol.AutoReviewBlock:
		did = "blocked "
	case protocol.AutoReviewAsk:
		did = "asked you about "
	}
	text := who + " " + did + cmdutil.FirstNonEmpty(r.ToolName, "an action")
	if r.Target != "" {
		text += ": " + cmdutil.OneLine(r.Target, 120)
	}
	if r.Reason != "" {
		text += " (" + cmdutil.OneLine(r.Reason, 200) + ")"
	}
	return text
}

func appendToolCall(dst []byte, item *protocol.TimelineItem) []byte {
	name := item.ToolName
	if name == "" {
		name = "tool"
	}
	status := string(item.ToolStatus)
	if status == "" {
		status = string(protocol.ToolCallRunning)
	}
	dst = append(dst, "[Tool: "...)
	dst = append(dst, name...)
	dst = append(dst, "] "...)
	dst = append(dst, status...)
	if d := item.Detail; d != nil {
		target := firstNonEmptyDetail(d)
		if target != "" {
			dst = append(dst, ' ')
			dst = cmdutil.AppendOneLine(dst, target, 120)
		}
	}
	return dst
}

func firstNonEmptyDetail(d *protocol.ToolCallDetail) string {
	if strings.TrimSpace(d.Command) != "" {
		return d.Command
	}
	if strings.TrimSpace(d.FilePath) != "" {
		return d.FilePath
	}
	if strings.TrimSpace(d.Query) != "" {
		return d.Query
	}
	if strings.TrimSpace(d.URL) != "" {
		return d.URL
	}
	if strings.TrimSpace(d.Description) != "" {
		return d.Description
	}
	return ""
}

type pooledTimelineJSON struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

var (
	timelineJSONOpts = jsonv1.DefaultOptionsV1()
	digestSeed1      = maphash.MakeSeed()
	digestSeed2      = maphash.MakeSeed()
	timelineJSONPool = sync.Pool{
		New: func() any {
			return &pooledTimelineJSON{}
		},
	}
	timelineScratchPool = sync.Pool{
		New: func() any {
			b := make([]byte, 0, 4096)
			return &b
		},
	}
)

type renderedDigest struct {
	h1 uint64
	h2 uint64
	n  int
}

func digestBytes(b []byte) renderedDigest {
	return renderedDigest{
		h1: maphash.Bytes(digestSeed1, b),
		h2: maphash.Bytes(digestSeed2, b),
		n:  len(b),
	}
}

func appendTaggedStr(dst []byte, tag byte, s string) []byte {
	if s == "" {
		return dst
	}
	dst = append(dst, tag)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func appendTaggedInt64(dst []byte, tag byte, v int64) []byte {
	if v == 0 {
		return dst
	}
	dst = append(dst, tag)
	return binary.LittleEndian.AppendUint64(dst, uint64(v))
}

func hashTaggedStr(h1, h2 *maphash.Hash, tag byte, s string) {
	if s == "" {
		return
	}
	var hdr [5]byte
	hdr[0] = tag
	binary.LittleEndian.PutUint32(hdr[1:], uint32(len(s)))
	_, _ = h1.Write(hdr[:])
	_, _ = h2.Write(hdr[:])
	_, _ = h1.WriteString(s)
	_, _ = h2.WriteString(s)
}

func hashTaggedInt64(h1, h2 *maphash.Hash, tag byte, v int64) {
	if v == 0 {
		return
	}
	var hdr [9]byte
	hdr[0] = tag
	binary.LittleEndian.PutUint64(hdr[1:], uint64(v))
	_, _ = h1.Write(hdr[:])
	_, _ = h2.Write(hdr[:])
}

func digestTimelineItemFastStream(item *protocol.TimelineItem) renderedDigest {
	var h1, h2 maphash.Hash
	h1.SetSeed(digestSeed1)
	h2.SetSeed(digestSeed2)
	_ = h1.WriteByte(0x01)
	_ = h2.WriteByte(0x01)
	hashTaggedStr(&h1, &h2, 1, string(item.Type))
	hashTaggedStr(&h1, &h2, 2, item.ID)
	hashTaggedStr(&h1, &h2, 3, item.TurnID)
	hashTaggedStr(&h1, &h2, 4, item.ProviderMessageID)
	hashTaggedStr(&h1, &h2, 5, item.Text)
	hashTaggedStr(&h1, &h2, 6, item.CallID)
	hashTaggedStr(&h1, &h2, 7, item.ToolName)
	hashTaggedStr(&h1, &h2, 8, string(item.ToolStatus))
	hashTaggedStr(&h1, &h2, 9, item.ErrorCode)
	if item.Repeat != nil {
		_ = h1.WriteByte(10)
		_ = h2.WriteByte(10)
		hashTaggedStr(&h1, &h2, 11, item.Repeat.Tool)
		hashTaggedInt64(&h1, &h2, 12, int64(item.Repeat.Calls))
	}
	hashTaggedStr(&h1, &h2, 13, item.Severity)
	if item.Handover != nil {
		_ = h1.WriteByte(14)
		_ = h2.WriteByte(14)
		hashTaggedStr(&h1, &h2, 15, item.Handover.FromModel)
		hashTaggedStr(&h1, &h2, 16, item.Handover.ToModel)
		hashTaggedStr(&h1, &h2, 17, item.Handover.Error)
	}
	hashTaggedStr(&h1, &h2, 18, item.FromProvider)
	hashTaggedStr(&h1, &h2, 19, item.ToProvider)
	hashTaggedInt64(&h1, &h2, 20, item.TurnDurationMs)
	hashTaggedInt64(&h1, &h2, 21, int64(item.TurnToolCalls))
	hashTaggedStr(&h1, &h2, 22, item.TurnModel)
	if item.Streaming {
		_ = h1.WriteByte(23)
		_ = h2.WriteByte(23)
	}
	hashTaggedStr(&h1, &h2, 24, item.PluginID)
	hashTaggedStr(&h1, &h2, 25, item.Title)
	hashTaggedStr(&h1, &h2, 26, item.VisualID)
	hashTaggedInt64(&h1, &h2, 27, int64(item.VisualHeight))
	hashTaggedStr(&h1, &h2, 28, item.Interrupted)
	hashTaggedStr(&h1, &h2, 30, item.SentFor)
	if item.ByUser {
		_ = h1.WriteByte(31)
		_ = h2.WriteByte(31)
	}
	return renderedDigest{
		h1: h1.Sum64(),
		h2: h2.Sum64(),
		n:  -1,
	}
}

// digestTimelineItemFast hashes item's fields directly (ignoring CheckpointRef, EndCheckpointRef, and TurnDiff) when none of the rare/complex nested fields are populated, avoiding JSON serialization purely for deduplication.
func digestTimelineItemFast(item *protocol.TimelineItem) (renderedDigest, bool) {
	if len(item.Attachments) != 0 ||
		item.Detail != nil ||
		len(item.Todos) != 0 ||
		item.Stall != nil ||
		item.Limit != nil ||
		item.Retry != nil ||
		item.RemoteStop != nil ||
		item.RemoteRuns != nil ||
		item.ChatAnswer != nil ||
		item.TurnUsage != nil ||
		len(item.PluginData) != 0 ||
		item.Goal != nil ||
		item.AutoReview != nil ||
		item.Compaction != nil ||
		item.Cancel != nil ||
		item.Restack != nil ||
		item.Asked != nil {
		return renderedDigest{}, false
	}
	// Stream directly into maphash.Hash when fields could overflow the stack buffer, avoiding heap allocation on large texts.
	if len(item.Text)+len(item.Title)+len(item.ID)+len(item.TurnID)+len(item.ProviderMessageID)+len(item.ErrorCode) > 360 {
		return digestTimelineItemFastStream(item), true
	}
	var stack [512]byte
	buf := stack[:0]
	buf = append(buf, 0x01)
	buf = appendTaggedStr(buf, 1, string(item.Type))
	buf = appendTaggedStr(buf, 2, item.ID)
	buf = appendTaggedStr(buf, 3, item.TurnID)
	buf = appendTaggedStr(buf, 4, item.ProviderMessageID)
	buf = appendTaggedStr(buf, 5, item.Text)
	buf = appendTaggedStr(buf, 6, item.CallID)
	buf = appendTaggedStr(buf, 7, item.ToolName)
	buf = appendTaggedStr(buf, 8, string(item.ToolStatus))
	buf = appendTaggedStr(buf, 9, item.ErrorCode)
	if item.Repeat != nil {
		buf = append(buf, 10)
		buf = appendTaggedStr(buf, 11, item.Repeat.Tool)
		buf = appendTaggedInt64(buf, 12, int64(item.Repeat.Calls))
	}
	buf = appendTaggedStr(buf, 13, item.Severity)
	if item.Handover != nil {
		buf = append(buf, 14)
		buf = appendTaggedStr(buf, 15, item.Handover.FromModel)
		buf = appendTaggedStr(buf, 16, item.Handover.ToModel)
		buf = appendTaggedStr(buf, 17, item.Handover.Error)
	}
	buf = appendTaggedStr(buf, 18, item.FromProvider)
	buf = appendTaggedStr(buf, 19, item.ToProvider)
	buf = appendTaggedInt64(buf, 20, item.TurnDurationMs)
	buf = appendTaggedInt64(buf, 21, int64(item.TurnToolCalls))
	buf = appendTaggedStr(buf, 22, item.TurnModel)
	if item.Streaming {
		buf = append(buf, 23)
	}
	if item.GoOn {
		buf = append(buf, 29)
	}
	buf = appendTaggedStr(buf, 24, item.PluginID)
	buf = appendTaggedStr(buf, 25, item.Title)
	buf = appendTaggedStr(buf, 26, item.VisualID)
	buf = appendTaggedInt64(buf, 27, int64(item.VisualHeight))
	buf = appendTaggedStr(buf, 28, item.Interrupted)
	buf = appendTaggedStr(buf, 30, item.SentFor)
	if item.ByUser {
		buf = append(buf, 31)
	}
	// Use negative n (-1) so fast digests never collide with byte-length JSON digests (n >= 0).
	return renderedDigest{
		h1: maphash.Bytes(digestSeed1, buf),
		h2: maphash.Bytes(digestSeed2, buf),
		n:  -1,
	}, true
}

const (
	denseRowUnseen uint8 = iota
	denseRowStreamed
	denseRowToolRunning
	denseRowToolWaiting
	denseRowToolCompleted
	denseRowToolFailed
	denseRowToolCanceled
	denseRowToolOther

	denseRowStatusMask uint8 = 0x7f
	denseRowPrintedBit uint8 = 0x80
)

func encodeToolStatusByte(s protocol.ToolCallStatus) uint8 {
	switch s {
	case protocol.ToolCallRunning:
		return denseRowToolRunning
	case protocol.ToolCallWaiting:
		return denseRowToolWaiting
	case protocol.ToolCallCompleted:
		return denseRowToolCompleted
	case protocol.ToolCallFailed:
		return denseRowToolFailed
	case protocol.ToolCallCanceled:
		return denseRowToolCanceled
	default:
		return denseRowToolOther
	}
}

// timelineWriter streams live session events as a transcript (or NDJSON) without duplicating streamed text. Assistant and reasoning deltas are written as they arrive; the final update of an already streamed row is skipped, tool calls print once per status change, and another row that arrives again, as a prompt does with its checkpoint when its turn ends, prints only when its text changed.
type timelineWriter struct {
	w             io.Writer
	filter        string
	jsonLines     bool
	includeEvents bool

	openSeq      int64 // sequence of the text row currently streaming, 0 when none
	openStreamed bool  // true while openSeq is actively streaming and marked streamed
	denseBase    int64 // base sequence for denseState/denseStored/densePrinted (valid when len(denseState) > 0)
	denseState   []uint8
	denseStored  []int
	densePrinted []renderedDigest
	streamed     map[int64]bool
	stored       map[int64]int // bytes of text the history held for a row
	toolStatus   map[int64]protocol.ToolCallStatus
	printed      map[int64]renderedDigest

	buf       []byte
	jsonBuf   bytes.Buffer
	jsonEnc   *jsontext.Encoder
	batchJSON *pooledTimelineJSON // non-nil only during writeHistory/rememberRows batch calls
	batchOut  []byte              // non-nil only during writeHistory to coalesce writes
	scratch   protocol.TimelineItem
}

func newTimelineWriter(w io.Writer, filter string, jsonLines, includeEvents bool) *timelineWriter {
	return &timelineWriter{
		w:             w,
		filter:        strings.ToLower(strings.TrimSpace(filter)),
		jsonLines:     jsonLines,
		includeEvents: includeEvents,
	}
}

func (t *timelineWriter) initForBatch(rows []protocol.TimelineRow, allocBuf bool) {
	if allocBuf && t.buf == nil {
		t.buf = make([]byte, 0, 1024)
	}
	if len(t.denseState) == 0 && len(rows) > 0 {
		minSeq, maxSeq := rows[0].Sequence, rows[0].Sequence
		for i := 1; i < len(rows); i++ {
			s := rows[i].Sequence
			if s < minSeq {
				minSeq = s
			}
			if s > maxSeq {
				maxSeq = s
			}
		}
		span := maxSeq - minSeq + 1
		if span > 0 && span <= int64(len(rows))*2+64 && span <= 1<<20 {
			t.denseBase = minSeq
			// Leave small spare capacity for subsequent live-streamed sequences right after history.
			t.denseState = make([]uint8, int(span), int(span)+32)
		}
	}
}

func (t *timelineWriter) growDenseState(idx int64) bool {
	if len(t.denseState) == 0 || idx < 0 {
		return false
	}
	if idx < int64(len(t.denseState)) {
		return true
	}
	if idx < int64(cap(t.denseState)) {
		oldLen := len(t.denseState)
		t.denseState = t.denseState[:int(idx)+1]
		clear(t.denseState[oldLen:])
		return true
	}
	return false
}

func (t *timelineWriter) isStreamed(seq int64) bool {
	if len(t.denseState) > 0 {
		if idx := seq - t.denseBase; idx >= 0 && idx < int64(len(t.denseState)) {
			return t.denseState[idx]&denseRowStatusMask == denseRowStreamed
		}
	}
	return t.streamed[seq]
}

func (t *timelineWriter) markStreamed(seq int64) {
	if len(t.denseState) > 0 {
		if idx := seq - t.denseBase; t.growDenseState(idx) {
			t.denseState[idx] = (t.denseState[idx] & denseRowPrintedBit) | denseRowStreamed
			return
		}
	}
	if t.streamed == nil {
		t.streamed = make(map[int64]bool, 8)
	}
	t.streamed[seq] = true
}

func (t *timelineWriter) getStored(seq int64) int {
	if len(t.denseStored) > 0 {
		if idx := seq - t.denseBase; idx >= 0 && idx < int64(len(t.denseStored)) {
			return t.denseStored[idx]
		}
	}
	if t.stored != nil {
		return t.stored[seq]
	}
	return 0
}

func (t *timelineWriter) setStored(seq int64, n int) {
	if n == 0 {
		return
	}
	if len(t.denseState) > 0 {
		if idx := seq - t.denseBase; idx >= 0 && idx < int64(len(t.denseState)) {
			if t.denseStored == nil {
				t.denseStored = make([]int, len(t.denseState))
			}
			if idx < int64(len(t.denseStored)) {
				t.denseStored[idx] = n
				return
			}
		}
	}
	if t.stored == nil {
		t.stored = make(map[int64]int, 8)
	}
	t.stored[seq] = n
}

func (t *timelineWriter) checkAndSetToolStatus(seq int64, st protocol.ToolCallStatus) bool {
	code := encodeToolStatusByte(st)
	if code != denseRowToolOther && len(t.denseState) > 0 {
		if idx := seq - t.denseBase; t.growDenseState(idx) {
			if t.denseState[idx]&denseRowStatusMask == code {
				return true
			}
			t.denseState[idx] = (t.denseState[idx] & denseRowPrintedBit) | code
			return false
		}
	}
	if t.toolStatus != nil {
		if prev, seen := t.toolStatus[seq]; seen && prev == st {
			return true
		}
	} else {
		t.toolStatus = make(map[int64]protocol.ToolCallStatus, 8)
	}
	t.toolStatus[seq] = st
	return false
}

func (t *timelineWriter) setToolStatus(seq int64, st protocol.ToolCallStatus) {
	code := encodeToolStatusByte(st)
	if code != denseRowToolOther && len(t.denseState) > 0 {
		if idx := seq - t.denseBase; t.growDenseState(idx) {
			t.denseState[idx] = (t.denseState[idx] & denseRowPrintedBit) | code
			return
		}
	}
	if t.toolStatus == nil {
		t.toolStatus = make(map[int64]protocol.ToolCallStatus, 8)
	}
	t.toolStatus[seq] = st
}

func (t *timelineWriter) hasPrintedSame(seq int64, dig renderedDigest) bool {
	if len(t.denseState) > 0 {
		// A row without the bit can still be in the map: it was printed before denseState grew over it.
		if idx := seq - t.denseBase; idx >= 0 && idx < int64(len(t.densePrinted)) && t.denseState[idx]&denseRowPrintedBit != 0 {
			return t.densePrinted[idx] == dig
		}
	}
	if t.printed != nil {
		if prev, seen := t.printed[seq]; seen && prev == dig {
			return true
		}
	}
	return false
}

func (t *timelineWriter) setPrinted(seq int64, dig renderedDigest, hint int) {
	if len(t.denseState) > 0 {
		if idx := seq - t.denseBase; idx >= 0 && idx < int64(len(t.denseState)) {
			if t.densePrinted == nil {
				t.densePrinted = make([]renderedDigest, len(t.denseState))
			}
			if idx < int64(len(t.densePrinted)) {
				t.densePrinted[idx] = dig
				t.denseState[idx] |= denseRowPrintedBit
				return
			}
		}
	}
	if t.printed == nil {
		t.printed = make(map[int64]renderedDigest, max(8, hint))
	}
	t.printed[seq] = dig
}

func (t *timelineWriter) ensureBuf() {
	if t.buf == nil {
		t.buf = make([]byte, 0, 1024)
	}
}

// closeChain ends an open streaming text line.
func (t *timelineWriter) closeChain() {
	if t.openStreamed || t.openSeq != 0 {
		if !t.jsonLines && t.openSeq != 0 {
			_, _ = io.WriteString(t.w, "\n")
		}
		t.openSeq = 0
		t.openStreamed = false
	}
}

func (t *timelineWriter) marshalJSONLineWithText(item *protocol.TimelineItem, stripCheckpoints bool, textVal string, overrideText bool) []byte {
	target := item
	if stripCheckpoints || overrideText {
		t.scratch = *item
		if overrideText {
			t.scratch.Text = textVal
		}
		if stripCheckpoints {
			t.scratch.CheckpointRef, t.scratch.EndCheckpointRef, t.scratch.TurnDiff = "", "", nil
		}
		target = &t.scratch
	}
	if pj := t.batchJSON; pj != nil {
		pj.buf.Reset()
		if pj.enc == nil {
			pj.enc = jsontext.NewEncoder(&pj.buf, timelineJSONOpts)
		} else {
			pj.enc.Reset(&pj.buf, timelineJSONOpts)
		}
		_ = jsonv2.MarshalEncode(pj.enc, target, timelineJSONOpts)
		return pj.buf.Bytes()
	}
	t.jsonBuf.Reset()
	if t.jsonEnc == nil {
		t.jsonEnc = jsontext.NewEncoder(&t.jsonBuf, timelineJSONOpts)
	} else {
		t.jsonEnc.Reset(&t.jsonBuf, timelineJSONOpts)
	}
	_ = jsonv2.MarshalEncode(t.jsonEnc, target, timelineJSONOpts)
	return t.jsonBuf.Bytes()
}

func (t *timelineWriter) marshalJSONIntoBufWithText(item *protocol.TimelineItem, stripCheckpoints bool, textVal string, overrideText bool) []byte {
	b := t.marshalJSONLineWithText(item, stripCheckpoints, textVal, overrideText)
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b
}

func (t *timelineWriter) marshalJSONIntoBuf(item *protocol.TimelineItem, stripCheckpoints bool) []byte {
	return t.marshalJSONIntoBufWithText(item, stripCheckpoints, item.Text, false)
}

// renderIntoBuf formats item into t.buf (without trailing newline) for deduplication (checkpoints stripped in JSON mode).
func (t *timelineWriter) renderIntoBuf(item *protocol.TimelineItem) []byte {
	if !t.jsonLines {
		t.buf = appendTimelineItem(t.buf[:0], item)
		return t.buf
	}
	return t.marshalJSONIntoBuf(item, true)
}

func (t *timelineWriter) writeLineBytes(b []byte) {
	if len(b) == 0 {
		return
	}
	if t.batchOut != nil {
		t.batchOut = append(t.batchOut, b...)
		t.batchOut = append(t.batchOut, '\n')
		if len(t.batchOut) >= 32*1024 {
			_, _ = t.w.Write(t.batchOut)
			t.batchOut = t.batchOut[:0]
		}
		return
	}
	// If b is t.buf, append '\n' in-place and write once.
	if len(t.buf) == len(b) && cap(t.buf) > 0 && &t.buf[0] == &b[0] {
		t.buf = append(t.buf, '\n')
		_, _ = t.w.Write(t.buf)
		t.buf = t.buf[:len(b)]
		return
	}
	t.buf = append(t.buf[:0], b...)
	t.buf = append(t.buf, '\n')
	_, _ = t.w.Write(t.buf)
}

func (t *timelineWriter) emitItem(item *protocol.TimelineItem) {
	if t.jsonLines {
		if b := t.marshalJSONLineWithText(item, false, item.Text, false); len(b) > 0 {
			_, _ = t.w.Write(b)
		}
		return
	}
	t.buf = appendTimelineItem(t.buf[:0], item)
	t.writeLineBytes(t.buf)
}

func (t *timelineWriter) emitItemJSONText(item *protocol.TimelineItem, textVal string) {
	if b := t.marshalJSONLineWithText(item, false, textVal, true); len(b) > 0 {
		_, _ = t.w.Write(b)
	}
}

func (t *timelineWriter) emitRendered(item *protocol.TimelineItem, rendered []byte) {
	if !t.jsonLines {
		t.writeLineBytes(rendered)
		return
	}
	if item.CheckpointRef == "" && item.EndCheckpointRef == "" && item.TurnDiff == nil {
		// rendered is backed by the JSON buffer whose byte at len(rendered) is already '\n'.
		if len(rendered) > 0 {
			if cap(rendered) > len(rendered) && rendered[:len(rendered)+1][len(rendered)] == '\n' {
				_, _ = t.w.Write(rendered[:len(rendered)+1])
				return
			}
			t.writeLineBytes(rendered)
		}
		return
	}
	t.emitItem(item)
}

func (t *timelineWriter) digestJSONItem(item *protocol.TimelineItem) (renderedDigest, []byte) {
	if dig, ok := digestTimelineItemFast(item); ok {
		return dig, nil
	}
	rendered := t.marshalJSONIntoBuf(item, true)
	return digestBytes(rendered), rendered
}

// rememberRows records persisted rows as already seen without printing them, so later stream updates of older rows are not reprinted.
func (t *timelineWriter) rememberRows(rows []protocol.TimelineRow) {
	t.initForBatch(rows, false)
	var pooledScratch *[]byte
	if !t.jsonLines && t.buf == nil {
		pooledScratch = timelineScratchPool.Get().(*[]byte)
		t.buf = (*pooledScratch)[:0]
		defer func() {
			if cap(t.buf) <= 64*1024 {
				*pooledScratch = t.buf[:0]
				timelineScratchPool.Put(pooledScratch)
			}
			t.buf = nil
		}()
	}
	if t.jsonLines && t.jsonEnc == nil {
		pj := timelineJSONPool.Get().(*pooledTimelineJSON)
		t.batchJSON = pj
		defer func() {
			t.batchJSON = nil
			if pj.buf.Cap() <= 1<<20 {
				timelineJSONPool.Put(pj)
			}
		}()
	}
	printedHint := max(8, len(rows)/4)
	for i := range rows {
		r := &rows[i]
		if r.Item.Type == protocol.TimelineAssistantMessage || r.Item.Type == protocol.TimelineReasoning {
			t.markStreamed(r.Sequence)
			t.setStored(r.Sequence, len(r.Item.Text))
			continue
		}
		if r.Item.Type == protocol.TimelineToolCall {
			t.setToolStatus(r.Sequence, r.Item.ToolStatus)
			continue
		}
		if t.jsonLines {
			dig, _ := t.digestJSONItem(&r.Item)
			t.setPrinted(r.Sequence, dig, printedHint)
			continue
		}
		t.setPrinted(r.Sequence, digestBytes(t.renderIntoBuf(&r.Item)), printedHint)
	}
}

// writeHistory prints already persisted rows, remembering which ones were complete so later stream updates do not repeat them.
func (t *timelineWriter) writeHistory(rows []protocol.TimelineRow) {
	t.initForBatch(rows, false)
	var pooledScratch *[]byte
	if !t.jsonLines && t.buf == nil {
		pooledScratch = timelineScratchPool.Get().(*[]byte)
		t.buf = (*pooledScratch)[:0]
		defer func() {
			if cap(t.buf) <= 64*1024 {
				*pooledScratch = t.buf[:0]
				timelineScratchPool.Put(pooledScratch)
			}
			t.buf = nil
		}()
	}
	if t.jsonLines && t.jsonEnc == nil {
		pj := timelineJSONPool.Get().(*pooledTimelineJSON)
		t.batchJSON = pj
		defer func() {
			t.batchJSON = nil
			if pj.buf.Cap() <= 1<<20 {
				timelineJSONPool.Put(pj)
			}
		}()
	}
	if !t.jsonLines {
		outBP := timelineScratchPool.Get().(*[]byte)
		t.batchOut = (*outBP)[:0]
		defer func() {
			if len(t.batchOut) > 0 {
				_, _ = t.w.Write(t.batchOut)
			}
			if cap(t.batchOut) <= 256*1024 {
				*outBP = t.batchOut[:0]
				timelineScratchPool.Put(outBP)
			}
			t.batchOut = nil
		}()
	}

	printedHint := max(8, len(rows)/4)
	for i := range rows {
		r := &rows[i]
		isText := r.Item.Type == protocol.TimelineAssistantMessage || r.Item.Type == protocol.TimelineReasoning
		if isText {
			t.markStreamed(r.Sequence)
			t.setStored(r.Sequence, len(r.Item.Text))
			if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
				t.emitItem(&r.Item)
			}
			continue
		}
		if r.Item.Type == protocol.TimelineToolCall {
			t.setToolStatus(r.Sequence, r.Item.ToolStatus)
			if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
				t.emitItem(&r.Item)
			}
			continue
		}
		if t.jsonLines {
			dig, rendered := t.digestJSONItem(&r.Item)
			t.setPrinted(r.Sequence, dig, printedHint)
			if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
				if rendered != nil {
					t.emitRendered(&r.Item, rendered)
				} else {
					t.emitItem(&r.Item)
				}
			}
			continue
		}
		rendered := t.renderIntoBuf(&r.Item)
		t.setPrinted(r.Sequence, digestBytes(rendered), printedHint)
		if matchesNormalizedTimelineFilter(&r.Item, t.filter) {
			t.emitRendered(&r.Item, rendered)
		}
	}
}

// catchUp writes what rows have that was not written yet. The command had no connection for a while and heard of nothing in that time.
func (t *timelineWriter) catchUp(rows []protocol.TimelineRow) {
	for i := range rows {
		row := &rows[i]
		delta := ""
		// The session may still be writing the last text, so it is left open for what follows.
		if isText := row.Item.Type == protocol.TimelineAssistantMessage || row.Item.Type == protocol.TimelineReasoning; isText && t.getStored(row.Sequence) < len(row.Item.Text) {
			delta = row.Item.Text[t.getStored(row.Sequence):]
		}
		t.handleRow(row, delta)
	}
}

func (t *timelineWriter) handle(ev protocol.SessionStreamEvent) {
	switch ev.Type {
	case protocol.StreamTimeline:
		// A retired row takes back a message that did not reach its turn; it is printed again when it is sent.
		if ev.Row != nil && !ev.Row.Retired {
			t.handleRow(ev.Row, ev.Delta)
		}
	case protocol.StreamTurnCompleted, protocol.StreamTurnCanceled:
		t.closeChain()
	case protocol.StreamTurnFailed:
		t.closeChain()
		if t.includeEvents && !t.jsonLines {
			fmt.Fprintf(t.w, "[Turn Failed] %s\n", cmdutil.PlainText(ev.Error))
		}
	case protocol.StreamPermissionRequested:
		if t.includeEvents && ev.Permission != nil && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Permission Required] %s (%s)\n", cmdutil.PlainText(ev.Permission.ToolName), ev.Permission.ID)
			if d := cmdutil.FirstNonEmpty(ev.Permission.Description, ev.Permission.Command, ev.Permission.FilePath); d != "" {
				// Only the control characters go: what a sequence would hide is part of what is asked for.
				fmt.Fprintf(t.w, "  %s\n", cmdutil.PlainChunk(cmdutil.OneLine(d, 200)))
			}
		}
	case protocol.StreamPermissionResolved:
		if t.includeEvents && ev.Permission != nil && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Permission %s]\n", cmdutil.OrDash(ev.Permission.Decision))
		}
	case protocol.StreamAttentionRequired:
		if t.includeEvents && !t.jsonLines {
			t.closeChain()
			fmt.Fprintf(t.w, "[Attention Required: %s]\n", ev.Reason)
		}
	}
}

func (t *timelineWriter) handleRow(row *protocol.TimelineRow, delta string) {
	t.ensureBuf()
	item := &row.Item
	if !matchesNormalizedTimelineFilter(item, t.filter) {
		t.closeChain()
		return
	}
	isText := item.Type == protocol.TimelineAssistantMessage || item.Type == protocol.TimelineReasoning
	if isText && delta != "" {
		// Text that arrived while the history was read is in the history too. A row whose text was cut for its length does not end with the delta and has no offset to compare.
		if known := t.getStored(row.Sequence); known > len(item.Text)-len(delta) && strings.HasSuffix(item.Text, delta) {
			if known >= len(item.Text) {
				return
			}
			delta = item.Text[known:]
		}
		if !t.openStreamed || t.openSeq != row.Sequence {
			t.closeChain()
			t.openSeq = row.Sequence
			if !t.jsonLines && item.Type == protocol.TimelineReasoning && !t.isStreamed(row.Sequence) {
				_, _ = io.WriteString(t.w, "[Thought] ")
			}
			t.markStreamed(row.Sequence)
			t.openStreamed = true
		}
		t.setStored(row.Sequence, len(item.Text))
		if t.jsonLines {
			t.emitItemJSONText(item, delta)
			return
		}
		_, _ = io.WriteString(t.w, cmdutil.PlainChunk(delta))
		return
	}
	if isText && t.isStreamed(row.Sequence) {
		// Final snapshot of a row whose text was already streamed.
		if t.openSeq == row.Sequence {
			t.closeChain()
		}
		return
	}
	t.closeChain()
	if item.Type == protocol.TimelineToolCall {
		if t.checkAndSetToolStatus(row.Sequence, item.ToolStatus) {
			return
		}
		t.emitItem(item)
		return
	}
	if t.jsonLines {
		dig, rendered := t.digestJSONItem(item)
		if t.hasPrintedSame(row.Sequence, dig) {
			return
		}
		t.setPrinted(row.Sequence, dig, 8)
		if isText {
			t.markStreamed(row.Sequence)
			t.setStored(row.Sequence, len(item.Text))
		}
		if rendered != nil {
			t.emitRendered(item, rendered)
		} else {
			t.emitItem(item)
		}
		return
	}
	rendered := t.renderIntoBuf(item)
	dig := digestBytes(rendered)
	if t.hasPrintedSame(row.Sequence, dig) {
		return
	}
	t.setPrinted(row.Sequence, dig, 8)
	if isText {
		t.markStreamed(row.Sequence)
		t.setStored(row.Sequence, len(item.Text))
	}
	t.emitRendered(item, rendered)
}
