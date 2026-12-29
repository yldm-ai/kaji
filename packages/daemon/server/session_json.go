//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"sync"
	"time"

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
