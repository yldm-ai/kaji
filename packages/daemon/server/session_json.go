//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireJSONOpts preserves exact encoding/json v1 wire compatibility (HTML/JS escaping,
// nil slices/maps as null, deterministic map key ordering, case-insensitive unmarshaling,
// and native omitzero support) while running on the go-json-experiment/json v2 engine.
var wireJSONOpts = jsonv1.DefaultOptionsV1()

// wireJSONUnmarshalOpts decodes as encoding/json v1 does (case-insensitive field match, duplicate names, invalid UTF-8 replacement, legacy merge/null rules) without its syntax pre-scan. It differs in one way: it ends at the first value of the wrong type, which v1 passes over. unmarshalWireJSON makes up for that.
var wireJSONUnmarshalOpts = jsonv2.JoinOptions(
	jsonv1.DefaultOptionsV1(),
	jsonv1.ReportErrorsWithLegacySemantics(false),
)

// wireJSONBuf pools a reusable bytes.Buffer, a jsontext.Encoder bound directly to it,
// and scratch slots for hot value-passed protocol structs so MarshalEncode receives an
// addressable pointer without reflect.New heap copies.
type wireJSONBuf struct {
	buf bytes.Buffer
	enc *jsontext.Encoder

	// Single-use addressable scratch slots for hot value-passed structs.
	// Always cleared immediately after MarshalEncode to avoid retaining pointers.
	sessionSnap      protocol.SessionSnapshot
	streamEv         protocol.SessionStreamEvent
	workspace        protocol.Workspace
	project          protocol.Project
	checkoutStatus   protocol.CheckoutStatus
	checkoutStatusEv protocol.CheckoutStatusEvent
	terminalInfo     protocol.TerminalInfo
	fileUpdate       protocol.FileUpdatePayload
	fetchTimeline    protocol.FetchTimelineResponse
	usageHistory     protocol.UsageHistory
	sessionAttn      protocol.SessionAttentionEvent
	terminalAttn     protocol.TerminalAttentionEvent
}

const wireJSONBufMaxPoolCap = 512 * 1024

var wireJSONEncPool = sync.Pool{
	New: func() any {
		p := &wireJSONBuf{}
		p.buf.Grow(2048)
		p.enc = jsontext.NewEncoder(&p.buf, wireJSONOpts)
		return p
	},
}

const hexDigits = "0123456789abcdef"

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

// appendUsageHistoryFast writes h as marshalWireJSON does. It names every field of the rows itself, so a new one has to be added here; TestUsageHistoryReplyKeepsEveryField fails until it is.
func appendUsageHistoryFast(dst []byte, h *protocol.UsageHistory) []byte {
	dst = append(dst, `{"rows":`...)
	if h.Rows == nil {
		dst = append(dst, "null"...)
	} else {
		dst = append(dst, '[')
		for i := range h.Rows {
			if i > 0 {
				dst = append(dst, ',')
			}
			r := &h.Rows[i]
			dst = append(dst, `{"start":`...)
			dst = append(dst, '"')
			dst = r.Start.AppendFormat(dst, time.RFC3339Nano)
			dst = append(dst, `","provider":`...)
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
			if r.Workdir != "" {
				dst = append(dst, `,"workdir":`...)
				dst = appendJSONString(dst, r.Workdir)
			}
			if r.ServerID != "" {
				dst = append(dst, `,"serverId":`...)
				dst = appendJSONString(dst, r.ServerID)
			}
			if r.ServerName != "" {
				dst = append(dst, `,"serverName":`...)
				dst = appendJSONString(dst, r.ServerName)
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
				dst = strconv.AppendFloat(dst, r.CostUSD, 'f', -1, 64)
			}
			if r.CostUnknown {
				dst = append(dst, `,"costUnknown":true`...)
			}
			dst = append(dst, '}')
		}
		dst = append(dst, ']')
	}
	if h.Since != nil {
		dst = append(dst, `,"since":"`...)
		dst = h.Since.AppendFormat(dst, time.RFC3339Nano)
		dst = append(dst, '"')
	}
	return append(dst, '}')
}

func getWireJSONBuf() *wireJSONBuf {
	pb := wireJSONEncPool.Get().(*wireJSONBuf)
	pb.buf.Reset()
	return pb
}

func putWireJSONBuf(pb *wireJSONBuf) {
	if pb == nil {
		return
	}
	if pb.buf.Cap() > wireJSONBufMaxPoolCap {
		return
	}
	pb.buf.Reset()
	wireJSONEncPool.Put(pb)
}

// resetFor resets pb.buf and ensures capacity of at least minCap bytes.
func (pb *wireJSONBuf) resetFor(minCap int) {
	pb.buf.Reset()
	if pb.buf.Cap() < minCap {
		pb.buf.Grow(minCap)
	}
}

// encodeValue appends the JSON encoding of v (without trailing newline) to pb.buf
// and returns the [off, end) byte range within pb.buf.Bytes().
func (pb *wireJSONBuf) encodeValue(v any) (int, int, error) {
	off := pb.buf.Len()
	pb.enc.Reset(&pb.buf, wireJSONOpts)
	if err := jsonv2.MarshalEncode(pb.enc, v); err != nil {
		return 0, 0, err
	}
	if raw := pb.buf.Bytes(); len(raw) > off && raw[len(raw)-1] == '\n' {
		pb.buf.Truncate(len(raw) - 1)
	}
	return off, pb.buf.Len(), nil
}

// bytesNoNewline returns pb.buf.Bytes() without a trailing newline emitted by jsontext.Encoder.
func (pb *wireJSONBuf) bytesNoNewline() []byte {
	raw := pb.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw
}

// cloneBytes returns an exact-sized owned copy of pb.bytesNoNewline().
func (pb *wireJSONBuf) cloneBytes() []byte {
	raw := pb.bytesNoNewline()
	out := make([]byte, len(raw))
	copy(out, raw)
	return out
}

func marshalWireJSON(v any) ([]byte, error) {
	return jsonv2.Marshal(v, wireJSONOpts)
}

// unmarshalWireJSON decodes data into dst as encoding/json v1 does. After a value of the wrong type it reads data once more with the rules of v1, which goes on behind that value and still returns the error: many handlers use what a request holds beside it, and checkReadPaths, which does not know that value, must see the same folder as they do.
func unmarshalWireJSON(data []byte, dst any) error {
	if jsonv2.Unmarshal(data, dst, wireJSONUnmarshalOpts) == nil {
		return nil
	}
	return jsonv2.Unmarshal(data, dst, wireJSONOpts)
}

// encodeWireData encodes an arbitrary payload value directly into pb.enc without
// interface-wrapper struct allocations or reflect.New copies on hot protocol value types.
func encodeWireData(pb *wireJSONBuf, data any) error {
	switch v := data.(type) {
	case nil:
		return pb.enc.WriteToken(jsontext.Null)
	case json.RawMessage:
		if len(v) == 0 {
			return pb.enc.WriteToken(jsontext.Null)
		}
		return pb.enc.WriteValue(jsontext.Value(v))
	case protocol.SessionSnapshot:
		pb.sessionSnap = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.sessionSnap)
		pb.sessionSnap = protocol.SessionSnapshot{}
		return err
	case protocol.SessionStreamEvent:
		pb.streamEv = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.streamEv)
		pb.streamEv = protocol.SessionStreamEvent{}
		return err
	case protocol.Workspace:
		pb.workspace = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.workspace)
		pb.workspace = protocol.Workspace{}
		return err
	case protocol.Project:
		pb.project = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.project)
		pb.project = protocol.Project{}
		return err
	case protocol.CheckoutStatus:
		pb.checkoutStatus = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.checkoutStatus)
		pb.checkoutStatus = protocol.CheckoutStatus{}
		return err
	case protocol.CheckoutStatusEvent:
		pb.checkoutStatusEv = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.checkoutStatusEv)
		pb.checkoutStatusEv = protocol.CheckoutStatusEvent{}
		return err
	case protocol.TerminalInfo:
		pb.terminalInfo = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.terminalInfo)
		pb.terminalInfo = protocol.TerminalInfo{}
		return err
	case protocol.FileUpdatePayload:
		pb.fileUpdate = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.fileUpdate)
		pb.fileUpdate = protocol.FileUpdatePayload{}
		return err
	case protocol.FetchTimelineResponse:
		pb.fetchTimeline = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.fetchTimeline)
		pb.fetchTimeline = protocol.FetchTimelineResponse{}
		return err
	case protocol.UsageHistory:
		pb.usageHistory = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.usageHistory)
		pb.usageHistory = protocol.UsageHistory{}
		return err
	case protocol.SessionAttentionEvent:
		pb.sessionAttn = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.sessionAttn)
		pb.sessionAttn = protocol.SessionAttentionEvent{}
		return err
	case protocol.TerminalAttentionEvent:
		pb.terminalAttn = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.terminalAttn)
		pb.terminalAttn = protocol.TerminalAttentionEvent{}
		return err
	default:
		return jsonv2.MarshalEncode(pb.enc, data)
	}
}

func marshalSessionEvent(eventType string, data any) ([]byte, error) {
	pb := getWireJSONBuf()
	defer putWireJSONBuf(pb)
	enc := pb.enc
	enc.Reset(&pb.buf, wireJSONOpts)
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("type")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String(string(protocol.EnvelopeSession))); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("payload")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("type")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String(eventType)); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("data")); err != nil {
		return nil, err
	}
	if err := encodeWireData(pb, data); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	return pb.cloneBytes(), nil
}

func marshalSessionReply(respType, reqID, errText, code string, hasData bool, data any) ([]byte, error) {
	if h, ok := data.(protocol.UsageHistory); ok && hasData {
		out := make([]byte, 0, 64+len(respType)+len(reqID)+len(h.Rows)*160)
		out = append(out, `{"type":"session","payload":{"type":`...)
		out = appendJSONString(out, respType)
		if reqID != "" {
			out = append(out, `,"requestId":`...)
			out = appendJSONString(out, reqID)
		}
		if errText != "" {
			out = append(out, `,"error":`...)
			out = appendJSONString(out, errText)
		}
		if code != "" {
			out = append(out, `,"code":`...)
			out = appendJSONString(out, code)
		}
		out = append(out, `,"data":`...)
		out = appendUsageHistoryFast(out, &h)
		return append(out, `}}`...), nil
	}
	pb := getWireJSONBuf()
	defer putWireJSONBuf(pb)
	enc := pb.enc
	enc.Reset(&pb.buf, wireJSONOpts)
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("type")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String(string(protocol.EnvelopeSession))); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("payload")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String("type")); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.String(respType)); err != nil {
		return nil, err
	}
	if reqID != "" {
		if err := enc.WriteToken(jsontext.String("requestId")); err != nil {
			return nil, err
		}
		if err := enc.WriteToken(jsontext.String(reqID)); err != nil {
			return nil, err
		}
	}
	if errText != "" {
		if err := enc.WriteToken(jsontext.String("error")); err != nil {
			return nil, err
		}
		if err := enc.WriteToken(jsontext.String(errText)); err != nil {
			return nil, err
		}
	}
	if code != "" {
		if err := enc.WriteToken(jsontext.String("code")); err != nil {
			return nil, err
		}
		if err := enc.WriteToken(jsontext.String(code)); err != nil {
			return nil, err
		}
	}
	if hasData {
		if err := enc.WriteToken(jsontext.String("data")); err != nil {
			return nil, err
		}
		if err := encodeWireData(pb, data); err != nil {
			return nil, err
		}
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	return pb.cloneBytes(), nil
}

func marshalStreamEventBytes(ev *protocol.SessionStreamEvent) ([]byte, error) {
	return marshalSessionEvent(protocol.MsgSessionStreamEvent, ev)
}

func marshalSessionUpdateBytes(snap *protocol.SessionSnapshot) ([]byte, error) {
	return marshalSessionEvent(protocol.MsgSessionUpdateEvent, snap)
}

func unmarshalSessionMessageFallback(payload json.RawMessage) (protocol.SessionMessage, error) {
	var sm protocol.SessionMessage
	err := unmarshalWireJSON(payload, &sm)
	return sm, err
}

// writeWatchdog enforces a per-frame write deadline using a reusable timer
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
