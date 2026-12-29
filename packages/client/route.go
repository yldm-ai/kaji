package client

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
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
	var f protocol.HostRouteFrame
	if jsonUnmarshal(sm.Data, &f) != nil {
		return
	}
	c.mu.RLock()
	rt := c.routes[f.RouteID]
	c.mu.RUnlock()
	if rt == nil {
		return
	}
	fr := routeFrame{typ: websocket.MessageText, data: []byte(f.Text)}
	if f.IsBin {
		fr = routeFrame{typ: websocket.MessageBinary, data: f.Binary}
	}
	select {
	case rt.in <- fr:
	case <-rt.done:
	}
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

type outgoingRoutePayload struct {
	Type string                  `json:"type"`
	Data protocol.HostRouteFrame `json:"data"`
}

type outgoingRouteEnvelope struct {
	Type    protocol.EnvelopeType `json:"type"`
	Payload outgoingRoutePayload  `json:"payload"`
}

func encodeRouteFrame(routeID string, typ websocket.MessageType, data []byte) ([]byte, error) {
	env := outgoingRouteEnvelope{
		Type: protocol.EnvelopeSession,
		Payload: outgoingRoutePayload{
			Type: protocol.MsgHubRouteFrame,
			Data: protocol.HostRouteFrame{RouteID: routeID},
		},
	}
	if typ == websocket.MessageBinary {
		env.Payload.Data.IsBin = true
		env.Payload.Data.Binary = data
	} else {
		env.Payload.Data.Text = string(data)
	}
	return jsonMarshal(&env)
}

func (rt *RouteTransport) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	rt.mu.Lock()
	closed, err := rt.closed, rt.err
	rt.mu.Unlock()
	if closed {
		return err
	}
	// Frames are fire-and-forget session messages (no request id); a failed write comes back as hub.route.closed.
	envBytes, err := encodeRouteFrame(rt.routeID, typ, data)
	if err != nil {
		return err
	}
	return rt.parent.writeRaw(ctx, websocket.MessageText, envBytes)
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
