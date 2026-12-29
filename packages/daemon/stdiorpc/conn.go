package stdiorpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/sourcegraph/jsonrpc2"
)

// Options configure a Conn.
type Options struct {
	// Name prefixes request errors, as in "acp session/prompt: ..."; empty leaves just the method.
	Name string
	// StringIDs sends request ids as decimal strings ("1", "2", ...) instead of numbers, as Codex app-server clients do.
	StringIDs bool
	// Handle receives every request and notification from the peer, in arrival order, on the read goroutine: a handler that blocks holds back every later message, so one that waits (a permission prompt) must reply from its own goroutine. Nil refuses requests with method-not-found and drops notifications.
	Handle func(r *Request)
	// OnInvalidLine sees an output line that is not a JSON-RPC message; the line is skipped either way, since agent CLIs print banners and logs on stdout.
	OnInvalidLine func(line []byte, err error)
	// OnUnmatchedResponse sees a response that answers no pending request, such as an error with a null id.
	OnUnmatchedResponse func(resp *jsonrpc2.Response)
}

type rpcResult struct {
	raw json.RawMessage
	err error
}

// Conn is a JSON-RPC 2.0 connection over a child process's newline-delimited stdin and stdout.
type Conn struct {
	w      io.WriteCloser
	opts   Options
	nextID atomic.Uint64
	closed atomic.Bool

	// sending is held by the message that is being written. A peer that stops reading may keep it for as long as it lives.
	sending    chan struct{}
	mu         sync.Mutex
	readErr    error
	pending    map[uint64]chan rpcResult
	drained    chan struct{}
	closeWOnce sync.Once
}

var (
	bufioReaderPool = sync.Pool{
		New: func() any {
			return bufio.NewReaderSize(nil, 64*1024)
		},
	}
	rpcResultChanPool = sync.Pool{
		New: func() any {
			return make(chan rpcResult, 1)
		},
	}
)

// New starts reading r (the peer's stdout) and writes requests to w (its stdin). Request ids start at 1, since some peers treat a falsy id 0 as a notification.
func New(w io.WriteCloser, r io.Reader, opts Options) *Conn {
	c := &Conn{
		w:       w,
		opts:    opts,
		sending: make(chan struct{}, 1),
		pending: make(map[uint64]chan rpcResult, 8),
		drained: make(chan struct{}),
	}
	br := bufioReaderPool.Get().(*bufio.Reader)
	br.Reset(r)
	go c.readLoop(br)
	return c
}

// Call sends a request and waits for its result, but no longer than ctx even while the peer does not read what is sent. A nil params omits the member. When the peer's output ends first the error wraps the read failure, or is io.EOF when the output simply ended.
func (c *Conn) Call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, c.closedCallErr(method)
	}
	n := c.nextID.Add(1)
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	if err := encodeRequest(pe, n, true, c.opts.StringIDs, method, params); err != nil {
		releaseLineEncoder(pe)
		return nil, err
	}
	done := rpcResultChanPool.Get().(chan rpcResult)

	select {
	case c.sending <- struct{}{}:
	default:
		select {
		case c.sending <- struct{}{}:
		case <-ctx.Done():
			releaseLineEncoder(pe)
			rpcResultChanPool.Put(done)
			return nil, ctx.Err()
		}
	}
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		<-c.sending
		releaseLineEncoder(pe)
		rpcResultChanPool.Put(done)
		return nil, c.closedCallErr(method)
	}
	c.pending[n] = done
	c.mu.Unlock()

	// A message is never cut short, so one the peer does not take is left to be written when the caller gives up.
	// When ctx can never cancel (ctx.Done() == nil), write directly inline without spawning a goroutine.
	if ctx.Done() == nil {
		_, werr := c.w.Write(pe.buf.Bytes())
		<-c.sending
		releaseLineEncoder(pe)
		if werr != nil {
			c.mu.Lock()
			removed := c.pending[n] == done
			if removed {
				delete(c.pending, n)
			}
			closed := c.closed.Load()
			c.mu.Unlock()
			if removed {
				rpcResultChanPool.Put(done)
			}
			if closed {
				return nil, c.closedCallErr(method)
			}
			return nil, &peerGoneError{werr}
		}
		res := <-done
		rpcResultChanPool.Put(done)
		return c.answer(method, res)
	}

	written := make(chan error, 1)
	go func() {
		_, err := c.w.Write(pe.buf.Bytes())
		<-c.sending
		releaseLineEncoder(pe)
		written <- err
	}()
	select {
	case <-ctx.Done():
	case werr := <-written:
		if werr != nil {
			c.mu.Lock()
			removed := c.pending[n] == done
			if removed {
				delete(c.pending, n)
			}
			closed := c.closed.Load()
			c.mu.Unlock()
			if removed {
				rpcResultChanPool.Put(done)
			}
			if closed {
				return nil, c.closedCallErr(method)
			}
			return nil, &peerGoneError{werr}
		}
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		removed := c.pending[n] == done
		if removed {
			delete(c.pending, n)
		}
		c.mu.Unlock()
		if removed {
			rpcResultChanPool.Put(done)
			return nil, ctx.Err()
		}
		// An answer that came first counts: the peer has done what was asked, such as start a turn that now has to be stopped.
		res := <-done
		rpcResultChanPool.Put(done)
		return c.answer(method, res)
	case res := <-done:
		rpcResultChanPool.Put(done)
		return c.answer(method, res)
	}
}

// answer is what Call returns for the peer's answer.
func (c *Conn) answer(method string, res rpcResult) (json.RawMessage, error) {
	if res.err == nil {
		return res.raw, nil
	}
	var rpcErr *jsonrpc2.Error
	switch {
	case errors.As(res.err, &rpcErr):
		e := &Error{name: c.opts.Name, Method: method, Code: rpcErr.Code, Message: rpcErr.Message}
		if rpcErr.Data != nil {
			e.Data = *rpcErr.Data
		}
		return nil, e
	case errors.Is(res.err, jsonrpc2.ErrClosed):
		return nil, c.closedCallErr(method)
	}
	return nil, res.err
}

func (c *Conn) closedCallErr(method string) error {
	if readErr := c.Err(); readErr != nil {
		return fmt.Errorf("%s: %w", c.label(method), readErr)
	}
	return io.EOF
}

// Notify sends a notification. A nil params omits the member.
func (c *Conn) Notify(method string, params any) error {
	if c.closed.Load() {
		return jsonrpc2.ErrClosed
	}
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	if err := encodeRequest(pe, 0, false, false, method, params); err != nil {
		releaseLineEncoder(pe)
		return err
	}
	c.sending <- struct{}{}
	if c.closed.Load() {
		<-c.sending
		releaseLineEncoder(pe)
		return jsonrpc2.ErrClosed
	}
	_, werr := c.w.Write(pe.buf.Bytes())
	<-c.sending
	releaseLineEncoder(pe)
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
}

func (c *Conn) closeW() error {
	var err error
	c.closeWOnce.Do(func() {
		err = c.w.Close()
	})
	return err
}

func (c *Conn) failPendingLocked() {
	for id, done := range c.pending {
		delete(c.pending, id)
		done <- rpcResult{err: jsonrpc2.ErrClosed}
	}
}

// Close closes the peer's stdin and fails pending calls; reading goes on until the peer's output ends, so Drained still reports when every message was handled.
func (c *Conn) Close() error {
	c.mu.Lock()
	already := c.closed.Swap(true)
	c.failPendingLocked()
	c.mu.Unlock()
	if already {
		return nil
	}
	if err := c.closeW(); err != nil && !errors.Is(err, jsonrpc2.ErrClosed) {
		return err
	}
	return nil
}

// Drained is closed once the peer's output has ended and every message read from it was handled.
func (c *Conn) Drained() <-chan struct{} { return c.drained }

// Err is the failure that stopped reading the peer's output, nil while it is read or when it simply ended.
func (c *Conn) Err() error {
	c.mu.Lock()
	err := c.readErr
	c.mu.Unlock()
	if err == nil {
		return nil
	}
	return fmt.Errorf("reading %s output: %w", nonEmpty(c.opts.Name, "peer"), err)
}

func (c *Conn) label(method string) string {
	if c.opts.Name == "" {
		return method
	}
	return c.opts.Name + " " + method
}

// Request is a request or notification the peer sent.
type Request struct {
	Method string
	// Params is the raw params member; nil when it was absent.
	Params json.RawMessage
	// ID identifies a request; Notif marks a notification, which takes no reply.
	ID    jsonrpc2.ID
	Notif bool

	conn *Conn
}

// Reply answers a request: with result when err is nil, otherwise with err, whose code is kept when it is a *jsonrpc2.Error and is -32000 (server error) otherwise. Replying to a notification does nothing.
func (r *Request) Reply(result any, err error) error {
	if r.Notif {
		return nil
	}
	if r.conn == nil || r.conn.closed.Load() {
		return jsonrpc2.ErrClosed
	}
	var rpcErr *jsonrpc2.Error
	if err != nil {
		if !errors.As(err, &rpcErr) {
			rpcErr = &jsonrpc2.Error{Code: -32000, Message: err.Error()}
		}
	}
	pe := lineEncoderPool.Get().(*pooledLineEncoder)
	if encErr := encodeResponse(pe, r.ID, result, rpcErr); encErr != nil {
		releaseLineEncoder(pe)
		return encErr
	}
	r.conn.sending <- struct{}{}
	if r.conn.closed.Load() {
		<-r.conn.sending
		releaseLineEncoder(pe)
		return jsonrpc2.ErrClosed
	}
	_, werr := r.conn.w.Write(pe.buf.Bytes())
	<-r.conn.sending
	releaseLineEncoder(pe)
	if werr != nil {
		return &peerGoneError{werr}
	}
	return nil
}

// MethodNotFound is the error that refuses a request this client does not serve.
func MethodNotFound(message string) error {
	return &jsonrpc2.Error{Code: jsonrpc2.CodeMethodNotFound, Message: message}
}

// InvalidParams is the error that rejects a request's params.
func InvalidParams(message string) error {
	return &jsonrpc2.Error{Code: jsonrpc2.CodeInvalidParams, Message: message}
}

// Error is an error response to a request, keeping the error's data member.
type Error struct {
	Method  string
	Code    int64
	Message string
	// Data is the raw data member, nil when the peer sent none.
	Data json.RawMessage

	name string
}

// maxErrorData bounds how much of an error's data the message carries; Data keeps all of it.
const maxErrorData = 2048

func (e *Error) Error() string {
	s := e.Method + ": " + e.Message
	if e.name != "" {
		s = e.name + " " + s
	}
	if detail := e.dataText(); detail != "" {
		s += " (" + detail + ")"
	}
	return s
}

// dataText renders the data member for the message: a JSON string as its text, anything else as compact JSON.
func (e *Error) dataText() string {
	raw := bytes.TrimSpace(e.Data)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if jsonv2.Unmarshal(raw, &text, lineMarshalOpts) != nil {
		var buf bytes.Buffer
		if json.Compact(&buf, raw) != nil {
			return ""
		}
		text = buf.String()
	}
	if len(text) > maxErrorData {
		// Cut on a rune boundary so the message stays valid UTF-8.
		cut := maxErrorData
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	return text
}

type pooledLineEncoder struct {
	buf bytes.Buffer
	enc jsontext.Encoder
}

var lineEncoderPool = sync.Pool{
	New: func() any {
		pe := &pooledLineEncoder{}
		pe.buf.Grow(1024)
		return pe
	},
}

const maxPooledLineBufCap = 256 << 10

func releaseLineEncoder(pe *pooledLineEncoder) {
	if pe.buf.Cap() <= maxPooledLineBufCap {
		pe.buf.Reset()
		lineEncoderPool.Put(pe)
	}
}

var (
	lineEncodeOpts = jsonv2.JoinOptions(
		jsontext.AllowDuplicateNames(true),
		jsontext.EscapeForHTML(true),
		jsontext.EscapeForJS(true),
		jsontext.AllowInvalidUTF8(true),
	)
	wireDecodeOpts = jsonv2.JoinOptions(
		jsontext.AllowDuplicateNames(true),
		jsontext.AllowInvalidUTF8(true),
	)
	lineMarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsontext.AllowDuplicateNames(true),
	)
)

func encodeValue(enc *jsontext.Encoder, v any) error {
	if raw, ok := v.(json.RawMessage); ok {
		if len(raw) == 0 {
			return enc.WriteToken(jsontext.Null)
		}
		return enc.WriteValue(jsontext.Value(raw))
	}
	return jsonv2.MarshalEncode(enc, v, lineMarshalOpts)
}

func encodeRequest(pe *pooledLineEncoder, idNum uint64, hasID, stringID bool, method string, params any) error {
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, lineEncodeOpts)
	if err := pe.enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	if err := pe.enc.WriteToken(jsontext.String("jsonrpc")); err != nil {
		return err
	}
	if err := pe.enc.WriteToken(jsontext.String("2.0")); err != nil {
		return err
	}
	if hasID {
		if err := pe.enc.WriteToken(jsontext.String("id")); err != nil {
			return err
		}
		if stringID {
			var idBuf [24]byte
			idBuf[0] = '"'
			b := strconv.AppendUint(idBuf[:1], idNum, 10)
			b = append(b, '"')
			if err := pe.enc.WriteValue(b); err != nil {
				return err
			}
		} else {
			if err := pe.enc.WriteToken(jsontext.Uint(idNum)); err != nil {
				return err
			}
		}
	}
	if err := pe.enc.WriteToken(jsontext.String("method")); err != nil {
		return err
	}
	if err := pe.enc.WriteToken(jsontext.String(method)); err != nil {
		return err
	}
	if params != nil {
		if err := pe.enc.WriteToken(jsontext.String("params")); err != nil {
			return err
		}
		if err := encodeValue(&pe.enc, params); err != nil {
			return err
		}
	}
	return pe.enc.WriteToken(jsontext.EndObject)
}

func encodeResponse(pe *pooledLineEncoder, id jsonrpc2.ID, result any, rpcErr *jsonrpc2.Error) error {
	pe.buf.Reset()
	pe.enc.Reset(&pe.buf, lineEncodeOpts)
	if err := pe.enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	if err := pe.enc.WriteToken(jsontext.String("jsonrpc")); err != nil {
		return err
	}
	if err := pe.enc.WriteToken(jsontext.String("2.0")); err != nil {
		return err
	}
	if err := pe.enc.WriteToken(jsontext.String("id")); err != nil {
		return err
	}
	if id.IsString {
		if err := pe.enc.WriteToken(jsontext.String(id.Str)); err != nil {
			return err
		}
	} else {
		if err := pe.enc.WriteToken(jsontext.Uint(id.Num)); err != nil {
			return err
		}
	}
	if rpcErr != nil {
		if err := pe.enc.WriteToken(jsontext.String("error")); err != nil {
			return err
		}
		if err := encodeValue(&pe.enc, rpcErr); err != nil {
			return err
		}
	} else {
		if err := pe.enc.WriteToken(jsontext.String("result")); err != nil {
			return err
		}
		if result == nil {
			if err := pe.enc.WriteToken(jsontext.Null); err != nil {
				return err
			}
		} else if err := encodeValue(&pe.enc, result); err != nil {
			return err
		}
	}
	return pe.enc.WriteToken(jsontext.EndObject)
}

var (
	errUnknownRPCMessage = errors.New("jsonrpc2: unable to determine message type (request or response)")
	jsonNullBytes        = json.RawMessage("null")
)

func trimASCIISpaceBytes(b []byte) []byte {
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

func parseUintBytes(b []byte) (uint64, bool) {
	if len(b) == 0 || len(b) > 20 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (1<<64-1-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

func readLine(br *bufio.Reader, lineBuf *[]byte) ([]byte, error) {
	frag, err := br.ReadSlice('\n')
	if err != bufio.ErrBufferFull {
		return frag, err
	}
	*lineBuf = append((*lineBuf)[:0], frag...)
	for err == bufio.ErrBufferFull {
		frag, err = br.ReadSlice('\n')
		*lineBuf = append(*lineBuf, frag...)
	}
	return *lineBuf, err
}

const (
	notifReqSlabSize   = 32
	notifBytesSlabSize = 8 * 1024
	notifMaxSlabParam  = 2 * 1024
)

// readArena allocates immutable *Request structs and 3-index-capped Params byte slices
// for incoming notifications in chunked append-only slabs, eliminating 2 heap allocations per streamed notification.
type readArena struct {
	reqs []Request
	buf  []byte
}

func (a *readArena) allocNotif(method string, paramsRaw []byte, c *Conn) *Request {
	if len(a.reqs) == 0 {
		a.reqs = make([]Request, notifReqSlabSize)
	}
	r := &a.reqs[0]
	a.reqs = a.reqs[1:]

	var params json.RawMessage
	if n := len(paramsRaw); n > 0 {
		if n <= notifMaxSlabParam {
			if len(a.buf) < n {
				a.buf = make([]byte, notifBytesSlabSize)
			}
			dst := a.buf[:n:n]
			copy(dst, paramsRaw)
			a.buf = a.buf[n:]
			params = dst
		} else {
			params = bytes.Clone(paramsRaw)
		}
	}
	*r = Request{
		Method: method,
		Params: params,
		Notif:  true,
		conn:   c,
	}
	return r
}

func (c *Conn) readLoop(br *bufio.Reader) {
	var (
		lineBuf []byte
		wireBuf bytes.Buffer
		dec     jsontext.Decoder
		arena   readArena
	)
	defer func() {
		br.Reset(nil)
		bufioReaderPool.Put(br)
		close(c.drained)
	}()
	for {
		line, err := readLine(br, &lineBuf)
		if trimmed := trimASCIISpaceBytes(line); len(trimmed) > 0 {
			c.dispatchLine(trimmed, &wireBuf, &dec, &arena)
			if wireBuf.Cap() > maxPooledLineBufCap {
				wireBuf = bytes.Buffer{}
			}
		}
		if err != nil {
			c.mu.Lock()
			c.readErr = readFailure(err)
			c.closed.Store(true)
			c.failPendingLocked()
			c.mu.Unlock()
			_ = c.closeW()
			return
		}
	}
}

type parsedWire struct {
	idPresent  bool
	idNull     bool
	idIsString bool
	idHasNum   bool
	idNum      uint64
	idStr      string

	methodPresent bool
	method        string

	paramsRaw []byte
	resultRaw []byte
	errorRaw  []byte
}

func parseWireMessage(dec *jsontext.Decoder, data []byte, pw *parsedWire) error {
	return parseWireMessageWithBuf(bytes.NewBuffer(data), dec, pw)
}

func parseWireMessageWithBuf(buf *bytes.Buffer, dec *jsontext.Decoder, pw *parsedWire) error {
	*pw = parsedWire{}
	dec.Reset(buf, wireDecodeOpts)
	if dec.PeekKind() != '{' {
		return errUnknownRPCMessage
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	for dec.PeekKind() != '}' {
		ktok, err := dec.ReadToken()
		if err != nil {
			return err
		}
		switch ktok.String() {
		case "id":
			pw.idPresent = true
			pw.idNull = false
			pw.idIsString = false
			pw.idHasNum = false
			pw.idNum = 0
			pw.idStr = ""
			switch dec.PeekKind() {
			case 'n':
				if _, err := dec.ReadToken(); err != nil {
					return err
				}
				pw.idNull = true
			case '"':
				tok, err := dec.ReadToken()
				if err != nil {
					return err
				}
				s := tok.String()
				pw.idIsString = true
				pw.idStr = s
				if n, err := strconv.ParseUint(s, 10, 64); err == nil {
					pw.idHasNum = true
					pw.idNum = n
				}
			case '0':
				rawID, err := dec.ReadValue()
				if err != nil {
					return err
				}
				if n, ok := parseUintBytes(rawID); ok {
					pw.idHasNum = true
					pw.idNum = n
				} else if len(rawID) > 0 && rawID[0] == '-' {
					n, perr := strconv.ParseInt(string(rawID), 10, 64)
					if perr != nil {
						return fmt.Errorf("jsonrpc2: unexpected ID %s", string(rawID))
					}
					pw.idHasNum = true
					pw.idNum = uint64(n)
				} else {
					return fmt.Errorf("jsonrpc2: unexpected ID %s", string(rawID))
				}
			default:
				rawID, err := dec.ReadValue()
				if err != nil {
					return err
				}
				return fmt.Errorf("jsonrpc2: unexpected ID %s", string(rawID))
			}
		case "method":
			if dec.PeekKind() != '"' {
				return errors.New("jsonrpc2: method must be a string")
			}
			tok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			pw.methodPresent = true
			pw.method = tok.String()
		case "params":
			raw, err := dec.ReadValue()
			if err != nil {
				return err
			}
			pw.paramsRaw = raw
		case "result":
			raw, err := dec.ReadValue()
			if err != nil {
				return err
			}
			pw.resultRaw = raw
		case "error":
			raw, err := dec.ReadValue()
			if err != nil {
				return err
			}
			pw.errorRaw = raw
		default:
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return err
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		if err == nil {
			return errUnknownRPCMessage
		}
		return err
	}
	return nil
}

func (c *Conn) dispatchLine(trimmed []byte, wireBuf *bytes.Buffer, dec *jsontext.Decoder, arena *readArena) {
	if trimmed[0] != '{' {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), errUnknownRPCMessage)
		}
		return
	}

	wireBuf.Reset()
	wireBuf.Write(trimmed)
	var pw parsedWire
	if err := parseWireMessageWithBuf(wireBuf, dec, &pw); err != nil {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), err)
		}
		return
	}

	var rpcErr *jsonrpc2.Error
	if len(pw.errorRaw) > 0 && string(pw.errorRaw) != "null" {
		var e jsonrpc2.Error
		if err := jsonv2.Unmarshal(pw.errorRaw, &e, lineMarshalOpts); err != nil {
			if c.opts.OnInvalidLine != nil {
				c.opts.OnInvalidLine(bytes.Clone(trimmed), err)
			}
			return
		}
		rpcErr = &e
	}

	isRequest := pw.methodPresent
	isResponse := len(pw.resultRaw) > 0 || rpcErr != nil
	if isRequest == isResponse {
		if c.opts.OnInvalidLine != nil {
			c.opts.OnInvalidLine(bytes.Clone(trimmed), errUnknownRPCMessage)
		}
		return
	}

	if isRequest {
		isNotif := !pw.idPresent || pw.idNull
		if isNotif {
			if c.opts.Handle == nil {
				return
			}
			c.opts.Handle(arena.allocNotif(pw.method, pw.paramsRaw, c))
			return
		}
		var id jsonrpc2.ID
		if pw.idIsString {
			id = jsonrpc2.ID{Str: pw.idStr, IsString: true}
		} else {
			id = jsonrpc2.ID{Num: pw.idNum}
		}
		var params json.RawMessage
		if len(pw.paramsRaw) > 0 {
			params = bytes.Clone(pw.paramsRaw)
		}
		r := &Request{
			Method: pw.method,
			Params: params,
			ID:     id,
			Notif:  false,
			conn:   c,
		}
		if c.opts.Handle == nil {
			_ = r.Reply(nil, MethodNotFound("method not supported: "+r.Method))
			return
		}
		c.opts.Handle(r)
		return
	}

	var done chan rpcResult
	if pw.idPresent && !pw.idNull && pw.idHasNum && pw.idIsString == c.opts.StringIDs {
		c.mu.Lock()
		done = c.pending[pw.idNum]
		if done != nil {
			delete(c.pending, pw.idNum)
		}
		c.mu.Unlock()
	}

	if done == nil {
		if c.opts.OnUnmatchedResponse != nil {
			var id jsonrpc2.ID
			if pw.idPresent && !pw.idNull {
				if pw.idIsString {
					id = jsonrpc2.ID{Str: pw.idStr, IsString: true}
				} else {
					id = jsonrpc2.ID{Num: pw.idNum}
				}
			}
			resp := &jsonrpc2.Response{ID: id, Error: rpcErr}
			if len(pw.resultRaw) > 0 {
				res := json.RawMessage(bytes.Clone(pw.resultRaw))
				resp.Result = &res
			} else if rpcErr == nil {
				res := jsonNullBytes
				resp.Result = &res
			}
			c.opts.OnUnmatchedResponse(resp)
		}
		return
	}

	if rpcErr != nil {
		done <- rpcResult{err: rpcErr}
		return
	}
	var raw json.RawMessage
	if len(pw.resultRaw) == 0 || (len(pw.resultRaw) == 4 && string(pw.resultRaw) == "null") {
		raw = jsonNullBytes
	} else {
		raw = bytes.Clone(pw.resultRaw)
	}
	done <- rpcResult{raw: raw}
}

// peerGoneError is a write the peer no longer reads. It is an io.EOF like the end of the peer's output, since which of the two a call meets first is chance.
type peerGoneError struct{ err error }

func (e *peerGoneError) Error() string   { return e.err.Error() }
func (e *peerGoneError) Unwrap() []error { return []error{io.EOF, e.err} }

func nonEmpty(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
