package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

type routeFrame struct {
	typ  websocket.MessageType
	data []byte
}

// RouteTransport is a relay.Transport whose frames travel through another daemon's routed session to one of its connected hosts (Paseo's "via" transport). Pass it to a new Client through Options.Dialer to talk to the destination as if connected directly.
type RouteTransport struct {
	parent  *Client
	routeID string
	in      chan routeFrame

	mu     sync.Mutex
	closed bool
	err    error
	done   chan struct{}
}

// OpenRoute opens a routed session to hostID (a connected host id, serverId or name) on this client's daemon.
func (c *Client) OpenRoute(ctx context.Context, hostID string) (*RouteTransport, error) {
	return c.OpenRouteWith(ctx, protocol.HostRouteOpenRequest{HostID: hostID})
}

// OpenRouteWith is OpenRoute with all that the request can say.
func (c *Client) OpenRouteWith(ctx context.Context, req protocol.HostRouteOpenRequest) (*RouteTransport, error) {
	rt := &RouteTransport{parent: c, in: make(chan routeFrame, 1024), done: make(chan struct{})}
	// The route is known before the next frame is read: the host may hang up right behind the reply, and nothing else would end the route.
	reply, err := c.startOnDaemon(ctx, protocol.MsgHubRouteOpenReq, req, rt.opened, c.closeUnusedRoute)
	if err == nil {
		var res protocol.HostRouteOpenResponse
		err = jsonUnmarshal(reply.Data, &res)
	}
	if err != nil {
		c.mu.Lock()
		delete(c.routes, rt.routeID)
		c.mu.Unlock()
		rt.fail(err)
		return nil, err
	}
	return rt, nil
}

// closeUnusedRoute closes a route that the daemon opened after its caller stopped waiting. The daemon would keep its connection to the host for as long as this client stays connected.
func (c *Client) closeUnusedRoute(sm protocol.SessionMessage) {
	var res protocol.HostRouteOpenResponse
	if jsonUnmarshal(sm.Data, &res) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = c.Call(ctx, protocol.MsgHubRouteCloseReq, protocol.HostRouteCloseRequest{RouteID: res.RouteID, Reason: "nobody waits for the route"}, nil)
}

// opened takes the reply to the request that opens the route.
func (rt *RouteTransport) opened(sm protocol.SessionMessage) {
	var res protocol.HostRouteOpenResponse
	if sm.Type == protocol.MsgRPCError || jsonUnmarshal(sm.Data, &res) != nil {
		return
	}
	c := rt.parent
	c.mu.Lock()
	defer c.mu.Unlock()
	rt.routeID = res.RouteID
	if c.routes == nil {
		c.routes = make(map[string]*RouteTransport)
	}
	c.routes[res.RouteID] = rt
}

// RouteDialer returns an Options.Dialer that opens a fresh route to hostID through parent for every connection attempt.
func RouteDialer(parent *Client, hostID string) func(ctx context.Context) (relay.Transport, error) {
	return func(ctx context.Context) (relay.Transport, error) {
		rt, err := parent.OpenRoute(ctx, hostID)
		if err != nil {
			return nil, err
		}
		return rt, nil
	}
}

func (c *Client) takeRoutesLocked() []*RouteTransport {
	out := make([]*RouteTransport, 0, len(c.routes))
	for id, rt := range c.routes {
		out = append(out, rt)
		delete(c.routes, id)
	}
	return out
}

func failRoutes(routes []*RouteTransport, err error) {
	for _, rt := range routes {
		rt.fail(err)
	}
}

// routeTextBytes marshals/unmarshals a JSON string directly to/from []byte
// via encoding.TextAppender and jsontext.AppendUnquote, avoiding intermediate string
// copies and double-allocations on escaped text frames.
type routeTextBytes []byte

func (b routeTextBytes) AppendText(dst []byte) ([]byte, error) {
	return append(dst, b...), nil
}

func (b *routeTextBytes) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	val, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if val.Kind() == 'n' {
		*b = nil
		return nil
	}
	if val.Kind() != '"' {
		return errors.New("expected JSON string")
	}
	if len(val) <= 2 {
		*b = []byte{}
		return nil
	}
	// Allocate len(val) capacity (not len(val)-2) so jsontext.AppendUnquote's
	// internal slices.Grow never triggers a second allocation on escaped strings.
	out := make([]byte, 0, len(val))
	out, err = jsontext.AppendUnquote(out, val)
	if err != nil {
		if allow, _ := jsonv2.GetOption(dec.Options(), jsontext.AllowInvalidUTF8); allow {
			// AppendUnquote still returns the decoded bytes with U+FFFD replacement on invalid UTF-8,
			// but returns a SyntacticError for other syntax issues which ReadValue already rejected.
			*b = out
			return nil
		}
		return err
	}
	*b = out
	return nil
}

type incomingRouteFrame struct {
	routeIDBytes []byte
	routeIDBuf   [64]byte
	Text         routeTextBytes
	Binary       []byte
	IsBin        bool
}

func decodeRouteBinaryValue(dec *jsontext.Decoder, raw jsontext.Value) ([]byte, error) {
	if raw.Kind() == 'n' {
		return nil, nil
	}
	if raw.Kind() != '"' {
		return nil, errors.New("expected JSON string for binary")
	}
	if len(raw) <= 2 {
		return []byte{}, nil
	}
	var src []byte
	if bytes.IndexByte(raw, '\\') < 0 {
		src = raw[1 : len(raw)-1]
	} else {
		var err error
		src, err = jsontext.AppendUnquote(make([]byte, 0, len(raw)), raw)
		if err != nil {
			if allow, _ := jsonv2.GetOption(dec.Options(), jsontext.AllowInvalidUTF8); !allow {
				return nil, err
			}
		}
	}
	decLen := base64.StdEncoding.DecodedLen(len(src))
	if len(src) >= 4 && len(src)%4 == 0 {
		if src[len(src)-1] == '=' {
			decLen--
			if src[len(src)-2] == '=' {
				decLen--
			}
		}
	}
	out := make([]byte, decLen)
	n, err := base64.StdEncoding.Decode(out, src)
	if err != nil {
		return nil, err
	}
	return out[:n], nil
}

func (f *incomingRouteFrame) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		_, err := dec.ReadToken()
		return err
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '{' {
		return errors.New("expected JSON object")
	}
	var keyBuf [32]byte
	for dec.PeekKind() != '}' {
		rawKey, err := dec.ReadValue()
		if err != nil {
			return err
		}
		var field uint8
		switch string(rawKey) {
		case `"routeId"`:
			field = 1
		case `"text"`:
			field = 2
		case `"binary"`:
			field = 3
		case `"isBinary"`:
			field = 4
		default:
			kb, err := unquoteKeyBytes(dec, keyBuf[:0], rawKey)
			if err != nil {
				return err
			}
			switch {
			case strings.EqualFold(string(kb), "routeId"):
				field = 1
			case strings.EqualFold(string(kb), "text"):
				field = 2
			case strings.EqualFold(string(kb), "binary"):
				field = 3
			case strings.EqualFold(string(kb), "isBinary"):
				field = 4
			}
		}
		switch field {
		case 1:
			rawVal, err := dec.ReadValue()
			if err != nil {
				return err
			}
			if rawVal.Kind() == 'n' {
				continue
			}
			if rawVal.Kind() != '"' {
				return errors.New("expected JSON string for routeId")
			}
			if len(rawVal) <= 2 {
				f.routeIDBytes = nil
			} else if bytes.IndexByte(rawVal, '\\') < 0 {
				f.routeIDBytes = rawVal[1 : len(rawVal)-1]
			} else {
				out, err := jsontext.AppendUnquote(f.routeIDBuf[:0], rawVal)
				if err != nil {
					if allow, _ := jsonv2.GetOption(dec.Options(), jsontext.AllowInvalidUTF8); !allow {
						return err
					}
				}
				f.routeIDBytes = out
			}
		case 2:
			if err := f.Text.UnmarshalJSONFrom(dec); err != nil {
				return err
			}
		case 3:
			rawVal, err := dec.ReadValue()
			if err != nil {
				return err
			}
			b, err := decodeRouteBinaryValue(dec, rawVal)
			if err != nil {
				return err
			}
			f.Binary = b
		case 4:
			if dec.PeekKind() == 'n' {
				if _, err := dec.ReadToken(); err != nil {
					return err
				}
				continue
			}
			vTok, err := dec.ReadToken()
			if err != nil {
				return err
			}
			k := vTok.Kind()
			if k != 't' && k != 'f' {
				return errors.New("expected bool for isBinary")
			}
			f.IsBin = vTok.Bool()
		default:
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
	}
	_, err = dec.ReadToken()
	return err
}

var incomingRouteFramePool = sync.Pool{
	New: func() any {
		return &incomingRouteFrame{}
	},
}

func (c *Client) deliverRouteFrame(f *incomingRouteFrame) {
	var fr routeFrame
	if f.IsBin {
		fr = routeFrame{typ: websocket.MessageBinary, data: f.Binary}
	} else {
		fr = routeFrame{typ: websocket.MessageText, data: []byte(f.Text)}
	}
	c.mu.RLock()
	rt := c.routes[string(f.routeIDBytes)]
	c.mu.RUnlock()
	if rt == nil {
		return
	}
	select {
	case rt.in <- fr:
	case <-rt.done:
	}
}

func (c *Client) dispatchRoute(sm protocol.SessionMessage) {
	if sm.Type == protocol.MsgHubRouteClosed {
		var req protocol.HostRouteCloseRequest
		if jsonUnmarshal(sm.Data, &req) != nil {
			return
		}
		c.mu.Lock()
		rt := c.routes[req.RouteID]
		delete(c.routes, req.RouteID)
		c.mu.Unlock()
		if rt != nil {
			msg := req.Reason
			if msg == "" {
				msg = "route closed"
			}
			rt.fail(errors.New(msg))
		}
		return
	}
	f := incomingRouteFramePool.Get().(*incomingRouteFrame)
	f.routeIDBytes = nil
	f.Text = nil
	f.Binary = nil
	f.IsBin = false
	err := jsonUnmarshal(sm.Data, f)
	if err == nil {
		c.deliverRouteFrame(f)
	}
	f.routeIDBytes = nil
	f.Text = nil
	f.Binary = nil
	f.IsBin = false
	incomingRouteFramePool.Put(f)
}

func (rt *RouteTransport) fail(err error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.closed {
		return
	}
	rt.closed = true
	rt.err = err
	close(rt.done)
}

// ID returns the daemon-assigned route id.
func (rt *RouteTransport) ID() string { return rt.routeID }

func (rt *RouteTransport) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case f := <-rt.in:
		return f.typ, f.data, nil
	default:
	}
	select {
	case f := <-rt.in:
		return f.typ, f.data, nil
	case <-rt.done:
		// A frame and the end can both have arrived since the look above, and select takes either.
		select {
		case f := <-rt.in:
			return f.typ, f.data, nil
		default:
		}
		rt.mu.Lock()
		err := rt.err
		rt.mu.Unlock()
		return 0, nil, err
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func encodeRouteFramePooled(routeID string, typ websocket.MessageType, data []byte) (*pooledJSONBuf, []byte, error) {
	pb := getPooledJSONBuf()
	pb.buf.Reset()
	pb.enc.Reset(&pb.buf, jsonMarshalOpts)
	enc := pb.enc
	_ = enc.WriteToken(jsontext.BeginObject)
	_ = enc.WriteToken(jsontext.String("type"))
	_ = enc.WriteToken(jsontext.String(string(protocol.EnvelopeSession)))
	_ = enc.WriteToken(jsontext.String("payload"))
	_ = enc.WriteToken(jsontext.BeginObject)
	_ = enc.WriteToken(jsontext.String("type"))
	_ = enc.WriteToken(jsontext.String(protocol.MsgHubRouteFrame))
	_ = enc.WriteToken(jsontext.String("data"))
	_ = enc.WriteToken(jsontext.BeginObject)
	_ = enc.WriteToken(jsontext.String("routeId"))
	_ = enc.WriteToken(jsontext.String(routeID))
	var err error
	if typ == websocket.MessageBinary {
		if len(data) > 0 {
			_ = enc.WriteToken(jsontext.String("binary"))
			pb.routeBin = data
			err = jsonv2.MarshalEncode(enc, &pb.routeBin)
			pb.routeBin = nil
		}
		if err == nil {
			_ = enc.WriteToken(jsontext.String("isBinary"))
			_ = enc.WriteToken(jsontext.Bool(true))
		}
	} else if len(data) > 0 {
		_ = enc.WriteToken(jsontext.String("text"))
		pb.routeText = routeTextBytes(data)
		err = jsonv2.MarshalEncode(enc, &pb.routeText)
		pb.routeText = nil
	}
	if err != nil {
		putPooledJSONBuf(pb)
		return nil, nil, err
	}
	_ = enc.WriteToken(jsontext.EndObject)
	_ = enc.WriteToken(jsontext.EndObject)
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		putPooledJSONBuf(pb)
		return nil, nil, err
	}
	raw := pb.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return pb, raw, nil
}

func encodeRouteFrame(routeID string, typ websocket.MessageType, data []byte) ([]byte, error) {
	pb, raw, err := encodeRouteFramePooled(routeID, typ, data)
	if err != nil {
		return nil, err
	}
	out := bytes.Clone(raw)
	putPooledJSONBuf(pb)
	return out, nil
}

func (rt *RouteTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	rt.mu.Lock()
	closed, err := rt.closed, rt.err
	rt.mu.Unlock()
	if closed {
		return err
	}
	// Frames are fire-and-forget session messages (no request id); a failed write comes back as hub.route.closed.
	pb, envBytes, err := encodeRouteFramePooled(rt.routeID, typ, data)
	if err != nil {
		return err
	}
	err = rt.parent.writeRaw(ctx, websocket.MessageText, envBytes)
	putPooledJSONBuf(pb)
	return err
}

func (rt *RouteTransport) Close(code websocket.StatusCode, reason string) error {
	rt.mu.Lock()
	wasClosed := rt.closed
	rt.mu.Unlock()
	rt.fail(errors.New("route closed"))
	rt.parent.mu.Lock()
	delete(rt.parent.routes, rt.routeID)
	rt.parent.mu.Unlock()
	if wasClosed {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return rt.parent.Call(ctx, protocol.MsgHubRouteCloseReq, protocol.HostRouteCloseRequest{RouteID: rt.routeID, Reason: reason}, nil)
}
