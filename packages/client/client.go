// Package client speaks to a daemon: it dials directly, over SSH, AnyTLS or Tailscale, sends requests and hands on what the daemon pushes. The apps, the CLI and daemons that talk to other daemons use it. It is linked into phones and browsers, so only its tests may import the daemon.
package client

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Options configures a Kaji daemon WebSocket client connection.
type Options struct {
	URL        string
	ClientID   string
	ClientType protocol.ClientType
	AuthToken  string
	AppVersion string
	// BroadcastDelivery keeps the daemon's legacy delivery, where every session timeline and session event reaches this socket without subscriptions. One-shot CLI commands that follow a session they are about to create use it so no early delta is missed.
	BroadcastDelivery bool
	ClientName        string // optional display name reported in hello clientInfo
	Platform          string // optional platform reported in hello clientInfo
	Computer          string // optional name of the computer a link between daemons comes from, reported in hello clientInfo
	// Language, when set, is asked at each connection for the BCP 47 tag of the language the app shows.
	Language func() string
	// Dialer, when set, replaces the WebSocket dial (used for routed sessions through another daemon and for Tailscale hosts).
	Dialer func(ctx context.Context) (relay.Transport, error)
	// Permissions, when set, limits the session to these (protocol.Envelope.Permissions).
	Permissions []protocol.DaemonPermission
}

// EventHandlers receives asynchronous server push events.
type EventHandlers struct {
	OnServerInfo      func(protocol.ServerInfoPayload)
	OnAccess          func(protocol.ServerInfoPayload) // the daemon gave this connection other rights; the payload is ServerInfo with them
	OnProjectUpdate   func(protocol.Project)
	OnWorkspaceUpdate func(protocol.Workspace)
	OnLabelUpdate     func(protocol.WorkspaceLabel)
	OnSessionUpdate   func(protocol.SessionSnapshot)
	OnSessionDeleted  func(sessionID string)
	OnStreamEvent     func(protocol.SessionStreamEvent)
	OnTerminalUpdate  func(protocol.TerminalInfo)
	OnScriptUpdate    func(protocol.ScriptStatus)
	OnScheduleUpdate  func(protocol.Schedule)
	OnCheckoutStatus  func(cwd string, status protocol.CheckoutStatus)
	OnWorkflowUpdate  func(protocol.WorkflowRun)
	OnBrowserCommand  func(protocol.BrowserCommand)
	OnFileUpdate      func(protocol.FileUpdatePayload)
	OnDisconnect      func(err error)
	// OnCreationUpdate receives workspace.create.update / session.create.update milestones for keyed creations this client subscribed to.
	OnCreationUpdate func(protocol.CreationSnapshot)
	// OnPlacementUpdate says what a placed workspace creation of this client waits for.
	OnPlacementUpdate func(protocol.PlacementUpdate)
	// OnSessionAttention and OnTerminalAttention hear attention events; ShouldNotify marks the one client picked to show a notification.
	OnSessionAttention  func(protocol.SessionAttentionEvent)
	OnTerminalAttention func(protocol.TerminalAttentionEvent)
	// OnAutomationAttention receives the failures and approvals of schedules and workflows.
	OnAutomationAttention func(protocol.AutomationAttentionEvent)
	// OnWorkspaceSetupProgress receives workspace_setup_progress snapshots of worktree setup runs.
	OnWorkspaceSetupProgress func(protocol.WorkspaceSetupProgress)
	// OnEvent receives every push event that has no dedicated handler above.
	OnEvent func(protocol.SessionMessage)
	// Plugin runtime events
	OnPluginNotification func(protocol.PluginNotification)
	OnPluginRPCEvent     func(protocol.PluginRPCEventPayload)
	OnPluginRPCClosed    func(protocol.PluginRPCClosedPayload)
	OnPluginsChanged     func([]protocol.PluginManifest)

	// OnBrowserAutomation receives browser_* tool commands for a client registered as a browser host.
	OnBrowserAutomation func(protocol.BrowserAutomationRequest)
	// OnUsageUpdate receives one provider's usage snapshot after a running session observed newer account usage.
	OnUsageUpdate func(protocol.UsageSnapshot)
	// Orca Bots push events.
	OnBotChanged            func(protocol.BotChangedEvent)
	OnBotItemChanged        func(protocol.BotItem)
	OnBotGroupChanged       func(protocol.BotGroupChangedEvent)
	OnBotGroupMessage       func(protocol.BotGroupMessage)
	OnBotSuggestionChanged  func(protocol.BotSuggestion)
	OnKilnProgress          func(protocol.KilnProgressEvent)
	OnGoogleWorkConnectDone func(protocol.GoogleWorkConnectDoneEvent)
	OnProviderAuthChanged   func(protocol.ProviderAuthChangedEvent)
}

type pendingRPC struct {
	ch    chan protocol.SessionMessage
	timer *time.Timer
	// onReply, when set, takes the reply on the read loop, ahead of the frames that follow it.
	onReply func(protocol.SessionMessage)
}

func (p *pendingRPC) deliver(sm protocol.SessionMessage) {
	if p.onReply != nil {
		p.onReply(sm)
	}
	p.ch <- sm
}

var (
	jsonMarshalOpts   = jsonv1.DefaultOptionsV1()
	jsonUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

func jsonMarshal(v any) ([]byte, error) {
	return jsonv2.Marshal(v, jsonMarshalOpts)
}

func jsonUnmarshal(data []byte, v any) error {
	return jsonv2.Unmarshal(data, v, jsonUnmarshalOpts)
}

type pooledJSONBuf struct {
	buf              bytes.Buffer
	enc              *jsontext.Encoder
	fetchTimelineReq protocol.FetchTimelineRequest
	remoteInput      protocol.RemoteDesktopInput
	heartbeat        protocol.ClientHeartbeat
	routeBin         []byte
	routeText        routeTextBytes
}

var jsonEncPool = sync.Pool{
	New: func() any {
		p := &pooledJSONBuf{}
		p.buf.Grow(1024)
		p.enc = jsontext.NewEncoder(&p.buf, jsonMarshalOpts)
		return p
	},
}

func getPooledJSONBuf() *pooledJSONBuf {
	return jsonEncPool.Get().(*pooledJSONBuf)
}

func (pb *pooledJSONBuf) encodeData(data any) error {
	switch v := data.(type) {
	case protocol.FetchTimelineRequest:
		pb.fetchTimelineReq = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.fetchTimelineReq)
		pb.fetchTimelineReq = protocol.FetchTimelineRequest{}
		return err
	case protocol.RemoteDesktopInput:
		pb.remoteInput = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.remoteInput)
		pb.remoteInput = protocol.RemoteDesktopInput{}
		return err
	case protocol.ClientHeartbeat:
		pb.heartbeat = v
		err := jsonv2.MarshalEncode(pb.enc, &pb.heartbeat)
		pb.heartbeat = protocol.ClientHeartbeat{}
		return err
	default:
		return jsonv2.MarshalEncode(pb.enc, data)
	}
}

func (pb *pooledJSONBuf) encodeSessionEnvelope(msgType, reqIDStr string, reqIDNum uint64, hasNumID bool, data any) ([]byte, error) {
	pb.buf.Reset()
	pb.enc.Reset(&pb.buf, jsonMarshalOpts)
	enc := pb.enc
	_ = enc.WriteToken(jsontext.BeginObject)
	_ = enc.WriteToken(jsontext.String("type"))
	_ = enc.WriteToken(jsontext.String(string(protocol.EnvelopeSession)))
	_ = enc.WriteToken(jsontext.String("payload"))
	_ = enc.WriteToken(jsontext.BeginObject)
	_ = enc.WriteToken(jsontext.String("type"))
	_ = enc.WriteToken(jsontext.String(msgType))
	if hasNumID {
		var qBuf [26]byte
		qBuf[0] = '"'
		b := append(qBuf[:1], "rpc-"...)
		b = strconv.AppendUint(b, reqIDNum, 36)
		b = append(b, '"')
		_ = enc.WriteToken(jsontext.String("requestId"))
		_ = enc.WriteValue(jsontext.Value(b))
	} else if reqIDStr != "" {
		_ = enc.WriteToken(jsontext.String("requestId"))
		_ = enc.WriteToken(jsontext.String(reqIDStr))
	}
	if data != nil {
		if raw, ok := data.(json.RawMessage); ok {
			if len(raw) > 0 {
				_ = enc.WriteToken(jsontext.String("data"))
				if err := enc.WriteValue(jsontext.Value(raw)); err != nil {
					return nil, err
				}
			}
		} else {
			_ = enc.WriteToken(jsontext.String("data"))
			if err := pb.encodeData(data); err != nil {
				return nil, err
			}
		}
	}
	_ = enc.WriteToken(jsontext.EndObject)
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	raw := pb.buf.Bytes()
	if len(raw) > 0 && raw[len(raw)-1] == '\n' {
		raw = raw[:len(raw)-1]
	}
	return raw, nil
}

func putPooledJSONBuf(pb *pooledJSONBuf) {
	if pb == nil {
		return
	}
	pb.routeBin = nil
	pb.routeText = nil
	if pb.buf.Cap() > 256*1024 {
		return
	}
	jsonEncPool.Put(pb)
}

type eventScratch struct {
	sessionDeleted struct {
		SessionID string `json:"sessionId"`
	}
	fileUpdate     protocol.FileUpdatePayload
	terminalUpdate protocol.TerminalInfo
	checkoutStatus protocol.CheckoutStatusEvent
	workspace      protocol.Workspace
	sessionSnap    protocol.SessionSnapshot
	streamEv       protocol.SessionStreamEvent
	project        protocol.Project
	label          protocol.WorkspaceLabel
}

var eventScratchPool = sync.Pool{
	New: func() any {
		return &eventScratch{}
	},
}

type inlineEventKind uint8

const (
	inlineEventNone inlineEventKind = iota
	inlineEventStream
	inlineEventRoute
	inlineEventTerminalUpdate
	inlineEventFileUpdate
	inlineEventSessionDeleted
	inlineEventCheckoutStatus
	inlineEventWorkspaceUpdate
	inlineEventSessionUpdate
	inlineEventProjectUpdate
	inlineEventLabelUpdate
)

// readLoopDecoder decodes incoming session envelopes in a single jsontext.Decoder pass,
// decoding high-frequency push event payloads inline without double-scanning payload.data.
type readLoopDecoder struct {
	handlers     *EventHandlers
	envType      protocol.EnvelopeType
	timestamp    int64
	sm           protocol.SessionMessage
	inlineKind   inlineEventKind
	streamEv     protocol.SessionStreamEvent
	routeFrame   incomingRouteFrame
	scratch      eventScratch
	rpcID        uint64
	hasRPCID     bool
	rawRequestID []byte
}

func (d *readLoopDecoder) resetInline() {
	switch d.inlineKind {
	case inlineEventStream:
		d.streamEv = protocol.SessionStreamEvent{}
	case inlineEventRoute:
		d.routeFrame.routeIDBytes = nil
		d.routeFrame.Text = nil
		d.routeFrame.Binary = nil
		d.routeFrame.IsBin = false
	case inlineEventTerminalUpdate:
		d.scratch.terminalUpdate = protocol.TerminalInfo{}
	case inlineEventFileUpdate:
		d.scratch.fileUpdate = protocol.FileUpdatePayload{}
	case inlineEventSessionDeleted:
		d.scratch.sessionDeleted.SessionID = ""
	case inlineEventCheckoutStatus:
		d.scratch.checkoutStatus = protocol.CheckoutStatusEvent{}
	case inlineEventWorkspaceUpdate:
		d.scratch.workspace = protocol.Workspace{}
	case inlineEventSessionUpdate:
		d.scratch.sessionSnap = protocol.SessionSnapshot{}
	case inlineEventProjectUpdate:
		d.scratch.project = protocol.Project{}
	case inlineEventLabelUpdate:
		d.scratch.label = protocol.WorkspaceLabel{}
	}
	d.inlineKind = inlineEventNone
}

func unquoteJSONString(dec *jsontext.Decoder, raw jsontext.Value) (string, error) {
	if len(raw) <= 2 {
		return "", nil
	}
	var stack [128]byte
	var dst []byte
	if len(raw) <= len(stack) {
		dst = stack[:0]
	} else {
		dst = make([]byte, 0, len(raw))
	}
	out, err := jsontext.AppendUnquote(dst, raw)
	if err != nil {
		if allow, _ := jsonv2.GetOption(dec.Options(), jsontext.AllowInvalidUTF8); allow {
			return string(out), nil
		}
		return "", err
	}
	return string(out), nil
}

func unquoteKeyBytes(dec *jsontext.Decoder, dst []byte, raw jsontext.Value) ([]byte, error) {
	out, err := jsontext.AppendUnquote(dst[:0], raw)
	if err != nil {
		if allow, _ := jsonv2.GetOption(dec.Options(), jsontext.AllowInvalidUTF8); allow {
			return out, nil
		}
		return nil, err
	}
	return out, nil
}

func parseRPCRequestIDBytes(s []byte) (uint64, bool) {
	if len(s) < 5 || s[0] != 'r' || s[1] != 'p' || s[2] != 'c' || s[3] != '-' {
		return 0, false
	}
	var v uint64
	for i := 4; i < len(s); i++ {
		c := s[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'z':
			d = uint64(c-'a') + 10
		default:
			return 0, false
		}
		if v > (^uint64(0)-d)/36 {
			return 0, false
		}
		v = v*36 + d
	}
	return v, true
}

func readJSONOptionalString(dec *jsontext.Decoder) (string, error) {
	if dec.PeekKind() == 'n' {
		_, err := dec.ReadToken()
		return "", err
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return "", err
	}
	if tok.Kind() != '"' {
		return "", errors.New("expected JSON string")
	}
	return tok.String(), nil
}

func (d *readLoopDecoder) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if d.inlineKind != inlineEventNone {
		d.resetInline()
	}
	d.envType = ""
	d.timestamp = 0
	d.sm = protocol.SessionMessage{}
	d.rpcID = 0
	d.hasRPCID = false
	d.rawRequestID = nil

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
	var keyBuf [64]byte
	for dec.PeekKind() != '}' {
		rawKey, err := dec.ReadValue()
		if err != nil {
			return err
		}
		var field uint8
		switch string(rawKey) {
		case `"type"`:
			field = 1
		case `"payload"`:
			field = 2
		case `"timestamp"`:
			field = 3
		default:
			kb, err := unquoteKeyBytes(dec, keyBuf[:0], rawKey)
			if err != nil {
				return err
			}
			switch {
			case strings.EqualFold(string(kb), "type"):
				field = 1
			case strings.EqualFold(string(kb), "payload"):
				field = 2
			case strings.EqualFold(string(kb), "timestamp"):
				field = 3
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
				return errors.New("expected string for envelope type")
			}
			switch string(rawVal) {
			case `"` + string(protocol.EnvelopeSession) + `"`:
				d.envType = protocol.EnvelopeSession
			case `"` + string(protocol.EnvelopePong) + `"`:
				d.envType = protocol.EnvelopePong
			default:
				s, err := unquoteJSONString(dec, rawVal)
				if err != nil {
					return err
				}
				d.envType = protocol.EnvelopeType(s)
			}
		case 2:
			if err := d.decodePayload(dec); err != nil {
				return err
			}
		case 3:
			if err := jsonv2.UnmarshalDecode(dec, &d.timestamp); err != nil {
				return err
			}
		default:
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
	}
	_, err = dec.ReadToken()
	return err
}

func (d *readLoopDecoder) decodePayload(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		_, err := dec.ReadToken()
		return err
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '{' {
		return errors.New("expected JSON object for payload")
	}
	var keyBuf [64]byte
	for dec.PeekKind() != '}' {
		rawKey, err := dec.ReadValue()
		if err != nil {
			return err
		}
		var field uint8
		switch string(rawKey) {
		case `"type"`:
			field = 1
		case `"requestId"`:
			field = 2
		case `"subscriptionId"`:
			field = 3
		case `"subscribe"`:
			field = 4
		case `"error"`:
			field = 5
		case `"code"`:
			field = 6
		case `"data"`:
			field = 7
		default:
			kb, err := unquoteKeyBytes(dec, keyBuf[:0], rawKey)
			if err != nil {
				return err
			}
			switch {
			case strings.EqualFold(string(kb), "type"):
				field = 1
			case strings.EqualFold(string(kb), "requestId"):
				field = 2
			case strings.EqualFold(string(kb), "subscriptionId"):
				field = 3
			case strings.EqualFold(string(kb), "subscribe"):
				field = 4
			case strings.EqualFold(string(kb), "error"):
				field = 5
			case strings.EqualFold(string(kb), "code"):
				field = 6
			case strings.EqualFold(string(kb), "data"):
				field = 7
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
				return errors.New("expected string for payload type")
			}
			switch string(rawVal) {
			case `"` + protocol.MsgSessionStreamEvent + `"`:
				d.sm.Type = protocol.MsgSessionStreamEvent
			case `"` + protocol.MsgFetchTimelineResp + `"`:
				d.sm.Type = protocol.MsgFetchTimelineResp
			case `"` + protocol.MsgRPCError + `"`:
				d.sm.Type = protocol.MsgRPCError
			case `"` + protocol.MsgHubRouteFrame + `"`:
				d.sm.Type = protocol.MsgHubRouteFrame
			case `"` + protocol.MsgSessionUpdateEvent + `"`:
				d.sm.Type = protocol.MsgSessionUpdateEvent
			case `"` + protocol.MsgWorkspaceUpdateEvent + `"`:
				d.sm.Type = protocol.MsgWorkspaceUpdateEvent
			case `"` + protocol.MsgCheckoutStatusEvent + `"`:
				d.sm.Type = protocol.MsgCheckoutStatusEvent
			case `"` + protocol.MsgTerminalUpdateEvent + `"`:
				d.sm.Type = protocol.MsgTerminalUpdateEvent
			case `"` + protocol.MsgFileUpdateEvent + `"`:
				d.sm.Type = protocol.MsgFileUpdateEvent
			case `"` + protocol.MsgSessionDeletedEvent + `"`:
				d.sm.Type = protocol.MsgSessionDeletedEvent
			case `"` + protocol.MsgProjectUpdateEvent + `"`:
				d.sm.Type = protocol.MsgProjectUpdateEvent
			case `"` + protocol.MsgLabelUpdateEvent + `"`:
				d.sm.Type = protocol.MsgLabelUpdateEvent
			default:
				s, err := unquoteJSONString(dec, rawVal)
				if err != nil {
					return err
				}
				d.sm.Type = s
			}
		case 2:
			rawVal, err := dec.ReadValue()
			if err != nil {
				return err
			}
			if rawVal.Kind() == 'n' {
				continue
			}
			if rawVal.Kind() != '"' {
				return errors.New("expected JSON string")
			}
			if len(rawVal) >= 7 && bytes.IndexByte(rawVal, '\\') < 0 {
				inner := rawVal[1 : len(rawVal)-1]
				if id, parsed := parseRPCRequestIDBytes(inner); parsed {
					d.rpcID, d.hasRPCID = id, true
					d.rawRequestID = inner
					d.sm.RequestID = ""
					continue
				}
			}
			s, err := unquoteJSONString(dec, rawVal)
			if err != nil {
				return err
			}
			d.sm.RequestID = s
			d.rawRequestID = nil
			if id, parsed := parseRPCRequestID(s); parsed {
				d.rpcID, d.hasRPCID = id, true
			} else {
				d.rpcID, d.hasRPCID = 0, false
			}
		case 3:
			s, err := readJSONOptionalString(dec)
			if err != nil {
				return err
			}
			d.sm.SubscriptionID = s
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
				return errors.New("expected bool for subscribe")
			}
			d.sm.Subscribe = vTok.Bool()
		case 5:
			s, err := readJSONOptionalString(dec)
			if err != nil {
				return err
			}
			d.sm.Error = s
		case 6:
			s, err := readJSONOptionalString(dec)
			if err != nil {
				return err
			}
			d.sm.Code = s
		case 7:
			if !d.hasRPCID && d.sm.RequestID == "" && d.handlers != nil {
				switch d.sm.Type {
				case protocol.MsgSessionStreamEvent:
					if d.handlers.OnStreamEvent != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.streamEv); err != nil {
							d.streamEv = protocol.SessionStreamEvent{}
							return err
						}
						d.inlineKind = inlineEventStream
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgHubRouteFrame:
					if d.inlineKind != inlineEventNone {
						d.resetInline()
					}
					if err := d.routeFrame.UnmarshalJSONFrom(dec); err != nil {
						d.routeFrame = incomingRouteFrame{}
						return err
					}
					d.inlineKind = inlineEventRoute
					d.sm.Data = nil
					continue
				case protocol.MsgTerminalUpdateEvent:
					if d.handlers.OnTerminalUpdate != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.terminalUpdate); err != nil {
							d.scratch.terminalUpdate = protocol.TerminalInfo{}
							return err
						}
						d.inlineKind = inlineEventTerminalUpdate
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgFileUpdateEvent:
					if d.handlers.OnFileUpdate != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.fileUpdate); err != nil {
							d.scratch.fileUpdate = protocol.FileUpdatePayload{}
							return err
						}
						d.inlineKind = inlineEventFileUpdate
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgSessionDeletedEvent:
					if d.handlers.OnSessionDeleted != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.sessionDeleted); err != nil {
							d.scratch.sessionDeleted.SessionID = ""
							return err
						}
						d.inlineKind = inlineEventSessionDeleted
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgCheckoutStatusEvent:
					if d.handlers.OnCheckoutStatus != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.checkoutStatus); err != nil {
							d.scratch.checkoutStatus = protocol.CheckoutStatusEvent{}
							return err
						}
						d.inlineKind = inlineEventCheckoutStatus
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgWorkspaceUpdateEvent:
					if d.handlers.OnWorkspaceUpdate != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.workspace); err != nil {
							d.scratch.workspace = protocol.Workspace{}
							return err
						}
						d.inlineKind = inlineEventWorkspaceUpdate
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgSessionUpdateEvent:
					if d.handlers.OnSessionUpdate != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.sessionSnap); err != nil {
							d.scratch.sessionSnap = protocol.SessionSnapshot{}
							return err
						}
						d.inlineKind = inlineEventSessionUpdate
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgProjectUpdateEvent:
					if d.handlers.OnProjectUpdate != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.project); err != nil {
							d.scratch.project = protocol.Project{}
							return err
						}
						d.inlineKind = inlineEventProjectUpdate
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				case protocol.MsgLabelUpdateEvent:
					if d.handlers.OnLabelUpdate != nil {
						if d.inlineKind != inlineEventNone {
							d.resetInline()
						}
						if err := jsonv2.UnmarshalDecode(dec, &d.scratch.label); err != nil {
							d.scratch.label = protocol.WorkspaceLabel{}
							return err
						}
						d.inlineKind = inlineEventLabelUpdate
						d.sm.Data = nil
					} else if err := dec.SkipValue(); err != nil {
						return err
					}
					continue
				}
			}
			val, err := dec.ReadValue()
			if err != nil {
				return err
			}
			d.sm.Data = json.RawMessage(val)
		default:
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
	}
	_, err = dec.ReadToken()
	return err
}

// noCopyRaw captures raw JSON bytes by sub-slicing the input buffer without allocating a copy.
// Safe on readLoop frames where transport.Read returns a freshly owned slice per message.
type noCopyRaw []byte

func (r *noCopyRaw) UnmarshalJSON(b []byte) error {
	*r = b
	return nil
}

func (r *noCopyRaw) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	val, err := dec.ReadValue()
	if err != nil {
		return err
	}
	*r = noCopyRaw(val)
	return nil
}

type incomingSessionEnvelope struct {
	Type    protocol.EnvelopeType `json:"type"`
	Payload struct {
		Type           string    `json:"type"`
		RequestID      string    `json:"requestId"`
		SubscriptionID string    `json:"subscriptionId"`
		Subscribe      bool      `json:"subscribe"`
		Error          string    `json:"error"`
		Code           string    `json:"code"`
		Data           noCopyRaw `json:"data"`
	} `json:"payload"`
}

func parseRPCRequestID(s string) (uint64, bool) {
	if len(s) < 5 || s[0] != 'r' || s[1] != 'p' || s[2] != 'c' || s[3] != '-' {
		return 0, false
	}
	var v uint64
	for i := 4; i < len(s); i++ {
		c := s[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case c >= 'a' && c <= 'z':
			d = uint64(c-'a') + 10
		default:
			return 0, false
		}
		if v > (^uint64(0)-d)/36 {
			return 0, false
		}
		v = v*36 + d
	}
	return v, true
}

func decodeIncomingSessionEnvelope(data []byte) (sm protocol.SessionMessage, rpcID uint64, hasRPCID bool, isSession bool, ok bool) {
	var in incomingSessionEnvelope
	if err := jsonUnmarshal(data, &in); err != nil {
		return sm, 0, false, false, false
	}
	if in.Type != protocol.EnvelopeSession {
		return sm, 0, false, false, true
	}
	sm = protocol.SessionMessage{
		Type:           in.Payload.Type,
		RequestID:      in.Payload.RequestID,
		SubscriptionID: in.Payload.SubscriptionID,
		Subscribe:      in.Payload.Subscribe,
		Error:          in.Payload.Error,
		Code:           in.Payload.Code,
		Data:           json.RawMessage(in.Payload.Data),
	}
	if id, parsed := parseRPCRequestID(sm.RequestID); parsed {
		rpcID, hasRPCID = id, true
	}
	return sm, rpcID, hasRPCID, true, true
}

func encodeSessionFramePooled(msgType, reqID string, data any) (*pooledJSONBuf, []byte, error) {
	pb := getPooledJSONBuf()
	raw, err := pb.encodeSessionEnvelope(msgType, reqID, 0, false, data)
	if err != nil {
		putPooledJSONBuf(pb)
		return nil, nil, err
	}
	return pb, raw, nil
}

// encodeSessionFrame encodes Envelope{Type: "session", Payload: SessionMessage{Type, RequestID, Data}}
// in a single pass via go-json-experiment/json.
func encodeSessionFrame(msgType, reqID string, data any) ([]byte, error) {
	pb, raw, err := encodeSessionFramePooled(msgType, reqID, data)
	if err != nil {
		return nil, err
	}
	out := bytes.Clone(raw)
	putPooledJSONBuf(pb)
	return out, nil
}

func encodeSessionFrameIDPooled(msgType string, reqID uint64, data any) (*pooledJSONBuf, []byte, error) {
	pb := getPooledJSONBuf()
	raw, err := pb.encodeSessionEnvelope(msgType, "", reqID, true, data)
	if err != nil {
		putPooledJSONBuf(pb)
		return nil, nil, err
	}
	return pb, raw, nil
}

// encodeSessionFrameID encodes a correlated RPC request frame using a numeric rpc-<base36> ID without string allocation.
func encodeSessionFrameID(msgType string, reqID uint64, data any) ([]byte, error) {
	pb, raw, err := encodeSessionFrameIDPooled(msgType, reqID, data)
	if err != nil {
		return nil, err
	}
	out := bytes.Clone(raw)
	putPooledJSONBuf(pb)
	return out, nil
}

// Idle reports whether no call waits for an answer.
func (c *Client) Idle() bool {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	return len(c.pending) == 0
}

type pendingFileStream struct {
	ch chan protocol.FileTransferFrame
}

type transportHolder struct {
	tr   relay.Transport
	live *liveness
}

// Client is the Go SDK and UI driver for speaking the Kaji/Paseo WebSocket protocol.
type Client struct {
	opts     Options
	handlers EventHandlers

	mu              sync.RWMutex
	transport       relay.Transport
	activeTransport atomic.Pointer[transportHolder]
	info            protocol.ServerInfoPayload
	connected       bool
	connectedAtomic atomic.Bool
	closed          bool
	lost            bool // the read loop ended, so nothing would ever answer a request
	lostAtomic      atomic.Bool
	cancel          context.CancelFunc
	pendingMu       sync.Mutex
	pending         map[uint64]*pendingRPC
	nextReqID       atomic.Uint64
	termSlots       map[uint8]*TerminalConn
	termSlotFast    [256]atomic.Pointer[TerminalConn]
	fileStreams     map[uint32]*pendingFileStream
	rdStreams       map[uint32]*RemoteDesktopStream
	nextStreamID    atomic.Uint32
	writeMu         sync.Mutex
	owned           map[string]*ownedSubscription
	diffSubs        checkoutDiffSubscriptions
	routes          map[string]*RouteTransport
	dictations      map[string]*DictationStream
	spaceScans      map[string]func(protocol.WorkspaceSpaceProgress)

	pingInterval, silenceLimit time.Duration

	// idleRPCs belongs to one client, because a test in a synctest bubble must not get a channel that was made in another one.
	idleRPCs sync.Pool
}

func New(opts Options, handlers EventHandlers) *Client {
	if opts.ClientID == "" {
		opts.ClientID = "kaji-" + uuid.NewString()[:8]
	}
	if opts.ClientType == "" {
		opts.ClientType = protocol.ClientDesktop
	}
	if opts.AppVersion == "" {
		opts.AppVersion = "0.1.0"
	}
	return &Client{
		opts:         opts,
		handlers:     handlers,
		pending:      make(map[uint64]*pendingRPC),
		termSlots:    make(map[uint8]*TerminalConn),
		fileStreams:  make(map[uint32]*pendingFileStream),
		pingInterval: pingInterval,
		silenceLimit: silenceLimit,
	}
}

// OpenTransport opens another connection to the same daemon, through the same dialer or route. Nothing was said on it yet, not even the hello.
func (c *Client) OpenTransport(ctx context.Context) (relay.Transport, error) {
	if c.opts.Dialer != nil {
		return c.opts.Dialer(ctx)
	}
	return DialTransport(ctx, c.opts.URL)
}

// Connect dials the daemon WebSocket (or uses Options.Dialer), sends hello, and waits for status.server_info.
func (c *Client) Connect(ctx context.Context) error {
	transport, err := c.OpenTransport(ctx)
	if err != nil {
		return err
	}

	runCtx, drop := context.WithCancelCause(context.Background())
	cancel := func() { drop(nil) }
	live := &liveness{}
	c.mu.Lock()
	c.transport = transport
	c.activeTransport.Store(&transportHolder{tr: transport, live: live})
	c.cancel = cancel
	c.closed = false
	c.lost = false
	c.lostAtomic.Store(false)
	c.mu.Unlock()

	hello, err := jsonMarshal(&protocol.Envelope{
		Type:               protocol.EnvelopeHello,
		ClientID:           c.opts.ClientID,
		ClientType:         c.opts.ClientType,
		ProtocolVersion:    protocol.ProtocolVersion,
		MinProtocolVersion: protocol.MinProtocolVersion,
		AppVersion:         c.opts.AppVersion,
		AuthToken:          c.opts.AuthToken,
		ClientInfo:         c.helloClientInfo(),
		Permissions:        c.opts.Permissions,
		Capabilities: &protocol.ClientCapabilities{
			OwnedSubscriptions: !c.opts.BroadcastDelivery,
			BinaryTerminal:     true,
			BinaryFileTransfer: true,
			Voice:              true,
			ChosenModes:        true,
		},
	})
	if err != nil {
		_ = transport.Close(websocket.StatusInternalError, "marshal hello")
		cancel()
		return err
	}
	if err := c.writeRaw(ctx, websocket.MessageText, hello); err != nil {
		_ = transport.Close(websocket.StatusInternalError, "write hello")
		cancel()
		return err
	}

	infoCh := make(chan protocol.ServerInfoPayload, 1)
	errCh := make(chan error, 1)

	go c.readLoop(runCtx, transport, live, infoCh, errCh)
	go c.pingLoop(runCtx, live)

	select {
	case info := <-infoCh:
		version, err := protocol.NegotiateProtocol(protocol.SupportedProtocols(), info.Protocols())
		if err != nil {
			cancel()
			_ = transport.Close(websocket.StatusPolicyViolation, protocol.HelloProtocolMismatch)
			var mismatch *protocol.ProtocolMismatchError
			if errors.As(err, &mismatch) {
				mismatch.DaemonVersion = info.Version
			}
			return err
		}
		info.SessionProtocol = version
		c.mu.Lock()
		if c.lost {
			// The connection ended before it counted as connected, so the read loop reported nothing and only this error tells the caller.
			c.mu.Unlock()
			cancel()
			_ = transport.Close(websocket.StatusNormalClosure, "connect failed")
			return <-errCh
		}
		c.info = info
		c.connected = true
		c.connectedAtomic.Store(true)
		c.mu.Unlock()
		go c.watchSilence(runCtx, transport, live, drop)
		if c.handlers.OnServerInfo != nil {
			c.handlers.OnServerInfo(info)
		}
		if err := c.restoreSubscriptions(ctx); err != nil {
			c.mu.Lock()
			c.connected = false
			c.connectedAtomic.Store(false)
			c.mu.Unlock()
			cancel()
			_ = transport.Close(websocket.StatusInternalError, "restore subscriptions")
			return fmt.Errorf("restore subscriptions: %w", err)
		}
		return nil
	case err := <-errCh:
		cancel()
		// A refusal ends the read loop but not the connection, and the app tries again every few seconds.
		_ = transport.Close(websocket.StatusNormalClosure, "connect failed")
		return err
	case <-ctx.Done():
		cancel()
		_ = transport.Close(websocket.StatusGoingAway, "connect canceled")
		return ctx.Err()
	}
}

// takeStatus takes the rights that the daemon gave this connection after it began, from another server_info.
func (c *Client) takeStatus(data []byte) {
	var env protocol.Envelope
	var now protocol.ServerInfoPayload
	if jsonUnmarshal(data, &env) != nil || jsonUnmarshal(env.Payload, &now) != nil || now.Status != "server_info" {
		return
	}
	c.mu.Lock()
	c.info.Access = now.Access
	info := c.info
	c.mu.Unlock()
	if c.handlers.OnAccess != nil {
		c.handlers.OnAccess(info)
	}
}

func (c *Client) ServerInfo() protocol.ServerInfoPayload {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.info
}

func (c *Client) Connected() bool {
	return c.connectedAtomic.Load()
}

func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.connected = false
	c.connectedAtomic.Store(false)
	c.lostAtomic.Store(true)
	c.activeTransport.Store(nil)
	transport := c.transport
	cancel := c.cancel
	terms := make([]*TerminalConn, 0, len(c.termSlots))
	for slot, tc := range c.termSlots {
		terms = append(terms, tc)
		c.termSlotFast[slot].Store(nil)
	}
	c.termSlots = make(map[uint8]*TerminalConn)
	c.pendingMu.Lock()
	for id, p := range c.pending {
		close(p.ch)
		delete(c.pending, id)
	}
	c.pendingMu.Unlock()
	for id, fs := range c.fileStreams {
		close(fs.ch)
		delete(c.fileStreams, id)
	}
	c.endAllRemoteDesktopLocked("")
	routes := c.takeRoutesLocked()
	dictations := c.takeDictationsLocked()
	c.mu.Unlock()
	failRoutes(routes, errors.New("parent connection closed"))
	failDictations(dictations, errors.New("the connection was closed"))

	for _, tc := range terms {
		tc.closeLocal()
	}
	if cancel != nil {
		cancel()
	}
	if transport != nil {
		return transport.Close(websocket.StatusNormalClosure, "client closed")
	}
	return nil
}

// minWriteTime is how long a started write may take when its request is given less time than that.
const minWriteTime = 15 * time.Second

// writeRaw sends one frame. The WebSocket library closes the socket when the context of a running write ends, and every request shares that socket, so a request that is cancelled or out of time is dropped before its write starts, and a started write runs to its end.
func (c *Client) writeRaw(ctx context.Context, msgType websocket.MessageType, data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if ctx.Done() == nil {
		return c.writeLocked(ctx, msgType, data)
	}
	wctx := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		if least := time.Now().Add(minWriteTime); deadline.Before(least) {
			deadline = least
		}
		var cancel context.CancelFunc
		wctx, cancel = context.WithDeadline(wctx, deadline)
		defer cancel()
	}
	return c.writeLocked(wctx, msgType, data)
}

// tooLargeError refuses a message that the host would not read. Nothing was sent, and the connection goes on.
type tooLargeError struct{ size, most int }

func (e tooLargeError) Error() string {
	return fmt.Sprintf("the request has %s, and the host takes at most %s at once", protocol.FormatBytes(uint64(e.size)), protocol.FormatBytes(uint64(e.most)))
}

// writeLocked writes to the socket, which closes when ctx ends first. The caller holds writeMu.
func (c *Client) writeLocked(ctx context.Context, msgType websocket.MessageType, data []byte) error {
	h := c.activeTransport.Load()
	// A write to a connection the other side just dropped can still succeed locally.
	if h == nil || c.lostAtomic.Load() {
		return errors.New("not connected")
	}
	// The daemon would end the connection, and with it everything else that is under way.
	if most := relay.MaxMessage(h.tr); len(data) > most {
		return tooLargeError{size: len(data), most: most}
	}
	h.live.wrote(len(data))
	return h.tr.Write(ctx, msgType, data)
}

func (c *Client) pingLoop(ctx context.Context, live *liveness) {
	ticker := time.NewTicker(c.pingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			timestamp := live.nextTimestamp()
			b, err := jsonMarshal(&protocol.Envelope{Type: protocol.EnvelopePing, Timestamp: timestamp})
			if err != nil {
				return
			}
			// A ping that cannot be written in time closes the dead connection, so it does not go through writeRaw. It gets as long as any other write, because an upload on a slow link leaves it waiting for room.
			c.writeMu.Lock()
			live.pinged(timestamp)
			wctx, cancel := context.WithTimeout(ctx, minWriteTime)
			err = c.writeLocked(wctx, websocket.MessageText, b)
			cancel()
			if err == nil {
				live.pingSent(timestamp)
			}
			c.writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}
}

func (c *Client) readLoop(ctx context.Context, transport relay.Transport, live *liveness, infoCh chan<- protocol.ServerInfoPayload, errCh chan<- error) {
	gotInfo := false
	dec := readLoopDecoder{handlers: &c.handlers}
	readCtx := relay.WithReadProgress(ctx, live.heard)
	for {
		live.setReading(true)
		msgType, data, err := transport.Read(readCtx)
		live.setReading(false)
		if err != nil {
			if context.Cause(ctx) == ErrSilent {
				err = ErrSilent
			}
			errCh <- err
			c.mu.Lock()
			wasConnected := c.connected
			c.connected = false
			c.connectedAtomic.Store(false)
			if c.transport == transport {
				c.lost = true
				c.lostAtomic.Store(true)
				c.activeTransport.Store(nil)
			}
			terms := make([]*TerminalConn, 0, len(c.termSlots))
			for slot, tc := range c.termSlots {
				terms = append(terms, tc)
				c.termSlotFast[slot].Store(nil)
			}
			c.termSlots = make(map[uint8]*TerminalConn)
			c.pendingMu.Lock()
			for id, p := range c.pending {
				close(p.ch)
				delete(c.pending, id)
			}
			c.pendingMu.Unlock()
			for id, fs := range c.fileStreams {
				close(fs.ch)
				delete(c.fileStreams, id)
			}
			c.endAllRemoteDesktopLocked(RemoteDesktopConnectionLost)
			routes := c.takeRoutesLocked()
			dictations := c.takeDictationsLocked()
			c.mu.Unlock()
			for _, tc := range terms {
				tc.closeLocal()
			}
			failRoutes(routes, err)
			failDictations(dictations, fmt.Errorf("the connection was lost: %w", err))
			if wasConnected && c.handlers.OnDisconnect != nil {
				c.handlers.OnDisconnect(err)
			}
			return
		}
		if msgType == websocket.MessageBinary {
			c.dispatchBinary(data)
			continue
		}
		if gotInfo {
			if jsonUnmarshal(data, &dec) != nil {
				continue
			}
			if dec.envType != protocol.EnvelopeSession {
				switch dec.envType {
				case protocol.EnvelopePong:
					live.answered(dec.timestamp)
				case protocol.EnvelopeStatus:
					c.takeStatus(data)
				}
				continue
			}
			if dec.hasRPCID {
				c.pendingMu.Lock()
				p, found := c.pending[dec.rpcID]
				if found {
					delete(c.pending, dec.rpcID)
				}
				c.pendingMu.Unlock()
				if found {
					p.deliver(dec.sm)
					continue
				}
				if dec.sm.RequestID == "" && len(dec.rawRequestID) > 0 {
					dec.sm.RequestID = string(dec.rawRequestID)
				}
			}
			switch dec.inlineKind {
			case inlineEventStream:
				ev := dec.streamEv
				dec.streamEv = protocol.SessionStreamEvent{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnStreamEvent(ev)
				continue
			case inlineEventRoute:
				c.deliverRouteFrame(&dec.routeFrame)
				dec.routeFrame.routeIDBytes = nil
				dec.routeFrame.Text = nil
				dec.routeFrame.Binary = nil
				dec.routeFrame.IsBin = false
				dec.inlineKind = inlineEventNone
				continue
			case inlineEventTerminalUpdate:
				ti := dec.scratch.terminalUpdate
				dec.scratch.terminalUpdate = protocol.TerminalInfo{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnTerminalUpdate(ti)
				continue
			case inlineEventFileUpdate:
				ev := dec.scratch.fileUpdate
				dec.scratch.fileUpdate = protocol.FileUpdatePayload{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnFileUpdate(ev)
				continue
			case inlineEventSessionDeleted:
				id := dec.scratch.sessionDeleted.SessionID
				dec.scratch.sessionDeleted.SessionID = ""
				dec.inlineKind = inlineEventNone
				c.handlers.OnSessionDeleted(id)
				continue
			case inlineEventCheckoutStatus:
				cwd, st := dec.scratch.checkoutStatus.Cwd, dec.scratch.checkoutStatus.Status
				dec.scratch.checkoutStatus = protocol.CheckoutStatusEvent{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnCheckoutStatus(cwd, st)
				continue
			case inlineEventWorkspaceUpdate:
				w := dec.scratch.workspace
				dec.scratch.workspace = protocol.Workspace{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnWorkspaceUpdate(w)
				continue
			case inlineEventSessionUpdate:
				a := dec.scratch.sessionSnap
				dec.scratch.sessionSnap = protocol.SessionSnapshot{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnSessionUpdate(a)
				continue
			case inlineEventProjectUpdate:
				p := dec.scratch.project
				dec.scratch.project = protocol.Project{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnProjectUpdate(p)
				continue
			case inlineEventLabelUpdate:
				l := dec.scratch.label
				dec.scratch.label = protocol.WorkspaceLabel{}
				dec.inlineKind = inlineEventNone
				c.handlers.OnLabelUpdate(l)
				continue
			}
			c.dispatchEvent(dec.sm)
			continue
		}
		var env protocol.Envelope
		if err := jsonUnmarshal(data, &env); err != nil {
			continue
		}
		switch env.Type {
		case protocol.EnvelopePong:
			live.answered(env.Timestamp)
		case protocol.EnvelopeStatus:
			var statusProbe protocol.HelloRejectedPayload
			if jsonUnmarshal(env.Payload, &statusProbe) == nil && statusProbe.Status == "hello.rejected" && !gotInfo {
				msg := statusProbe.Error
				if msg == "" {
					msg = "authentication rejected"
				}
				err := errors.New(msg)
				if statusProbe.Code == protocol.HelloProtocolMismatch && statusProbe.Protocols != nil {
					err = &protocol.ProtocolMismatchError{Client: protocol.SupportedProtocols(), Daemon: *statusProbe.Protocols, DaemonVersion: statusProbe.Version}
				}
				select {
				case errCh <- err:
				default:
				}
				return
			}
			var info protocol.ServerInfoPayload
			if jsonUnmarshal(env.Payload, &info) == nil && info.Status == "server_info" && !gotInfo {
				gotInfo = true
				infoCh <- info
			}
		case protocol.EnvelopeSession:
			var sm protocol.SessionMessage
			if err := jsonUnmarshal(env.Payload, &sm); err != nil {
				continue
			}
			if id, parsed := parseRPCRequestID(sm.RequestID); parsed {
				c.pendingMu.Lock()
				p, ok := c.pending[id]
				if ok {
					delete(c.pending, id)
				}
				c.pendingMu.Unlock()
				if ok {
					p.deliver(sm)
					continue
				}
			}
			c.dispatchEvent(sm)
		}
	}
}

func (c *Client) dispatchBinary(raw []byte) {
	if len(raw) == 0 {
		return
	}
	if op := protocol.FileTransferOpcode(raw[0]); op >= protocol.FileOpBegin && op <= protocol.FileOpError {
		if len(raw) < 5 {
			return
		}
		frame := protocol.FileTransferFrame{
			Opcode:   op,
			StreamID: binary.BigEndian.Uint32(raw[1:5]),
			Payload:  raw[5:len(raw):len(raw)],
		}
		// Close closes the channel under this lock, so the frame is handed over under it too; that never waits.
		c.mu.RLock()
		if fs := c.fileStreams[frame.StreamID]; fs != nil {
			select {
			case fs.ch <- frame:
			default:
			}
		}
		c.mu.RUnlock()
		return
	}
	if protocol.IsRemoteDesktopOpcode(raw[0]) {
		c.dispatchRemoteDesktop(raw)
		return
	}
	if len(raw) < 2 {
		return
	}
	op := protocol.TerminalStreamOpcode(raw[0])
	if op < protocol.TerminalOpOutput || op > protocol.TerminalOpReplayEnd {
		return
	}
	slot := raw[1]
	if op == protocol.TerminalOpOutput || op == protocol.TerminalOpReplayData {
		payload := raw[2:len(raw):len(raw)]
		tc := c.termSlotFast[slot].Load()
		if tc == nil {
			c.mu.RLock()
			tc = c.termSlots[slot]
			c.mu.RUnlock()
		}
		if tc != nil {
			tc.push(payload)
		}
	}
}

func (c *Client) dispatchEvent(sm protocol.SessionMessage) {
	switch sm.Type {
	case protocol.MsgCheckoutDiffUpdateEvent:
		c.dispatchCheckoutDiffUpdate(sm.Data)
	case protocol.MsgHubRouteFrame, protocol.MsgHubRouteClosed:
		c.dispatchRoute(sm)
	case protocol.MsgProjectUpdateEvent:
		if c.handlers.OnProjectUpdate != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.project)
			p := s.project
			s.project = protocol.Project{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnProjectUpdate(p)
			}
		}
	case protocol.MsgWorkspaceUpdateEvent:
		if c.handlers.OnWorkspaceUpdate != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.workspace)
			w := s.workspace
			s.workspace = protocol.Workspace{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnWorkspaceUpdate(w)
			}
		}
	case protocol.MsgLabelUpdateEvent:
		if c.handlers.OnLabelUpdate != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.label)
			l := s.label
			s.label = protocol.WorkspaceLabel{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnLabelUpdate(l)
			}
		}
	case protocol.MsgSessionUpdateEvent:
		if c.handlers.OnSessionUpdate != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.sessionSnap)
			a := s.sessionSnap
			s.sessionSnap = protocol.SessionSnapshot{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnSessionUpdate(a)
			}
		}
	case protocol.MsgSessionDeletedEvent:
		if c.handlers.OnSessionDeleted != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.sessionDeleted)
			id := s.sessionDeleted.SessionID
			s.sessionDeleted.SessionID = ""
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnSessionDeleted(id)
			}
		}
	case protocol.MsgSessionStreamEvent:
		if c.handlers.OnStreamEvent != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.streamEv)
			ev := s.streamEv
			s.streamEv = protocol.SessionStreamEvent{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnStreamEvent(ev)
			}
		}
	case protocol.MsgTerminalUpdateEvent:
		if c.handlers.OnTerminalUpdate != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.terminalUpdate)
			ti := s.terminalUpdate
			s.terminalUpdate = protocol.TerminalInfo{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnTerminalUpdate(ti)
			}
		}
	case protocol.MsgScriptUpdateEvent:
		if c.handlers.OnScriptUpdate != nil {
			var st protocol.ScriptStatus
			if jsonUnmarshal(sm.Data, &st) == nil {
				c.handlers.OnScriptUpdate(st)
			}
		}
	case protocol.MsgScheduleUpdateEvent:
		if c.handlers.OnScheduleUpdate != nil {
			var sc protocol.Schedule
			if jsonUnmarshal(sm.Data, &sc) == nil {
				c.handlers.OnScheduleUpdate(sc)
			}
		}
	case protocol.MsgCheckoutStatusEvent:
		if c.handlers.OnCheckoutStatus != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.checkoutStatus)
			cwd, st := s.checkoutStatus.Cwd, s.checkoutStatus.Status
			s.checkoutStatus = protocol.CheckoutStatusEvent{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnCheckoutStatus(cwd, st)
			}
		}
	case protocol.MsgWorkflowUpdateEvent:
		if c.handlers.OnWorkflowUpdate != nil {
			var run protocol.WorkflowRun
			if jsonUnmarshal(sm.Data, &run) == nil {
				c.handlers.OnWorkflowUpdate(run)
			}
		}
	case protocol.MsgDictationStreamEvent:
		c.dispatchDictationEvent(sm)
	case protocol.MsgWorkspaceSpaceProgressEvent:
		c.dispatchSpaceProgress(sm)
	case protocol.MsgBrowserCommandEvent:
		if c.handlers.OnBrowserCommand != nil {
			var cmd protocol.BrowserCommand
			if jsonUnmarshal(sm.Data, &cmd) == nil {
				c.handlers.OnBrowserCommand(cmd)
			}
		}
	case protocol.MsgWorkspaceCreateUpdate, protocol.MsgSessionCreateUpdate:
		if c.handlers.OnCreationUpdate != nil {
			var snap protocol.CreationSnapshot
			if jsonUnmarshal(sm.Data, &snap) == nil {
				c.handlers.OnCreationUpdate(snap)
			}
		}
	case protocol.MsgPlacementUpdate:
		if c.handlers.OnPlacementUpdate != nil {
			var up protocol.PlacementUpdate
			if jsonUnmarshal(sm.Data, &up) == nil {
				c.handlers.OnPlacementUpdate(up)
			}
		}
	case protocol.MsgSessionAttentionEvent:
		if c.handlers.OnSessionAttention != nil {
			var ev protocol.SessionAttentionEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnSessionAttention(ev)
			}
		}
	case protocol.MsgTerminalAttentionEvent:
		if c.handlers.OnTerminalAttention != nil {
			var ev protocol.TerminalAttentionEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnTerminalAttention(ev)
			}
		}
	case protocol.MsgAutomationAttentionEvent:
		if c.handlers.OnAutomationAttention != nil {
			var ev protocol.AutomationAttentionEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnAutomationAttention(ev)
			}
		}
	case protocol.MsgWorkspaceSetupProgressEvent:
		if c.handlers.OnWorkspaceSetupProgress != nil {
			var ev protocol.WorkspaceSetupProgress
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnWorkspaceSetupProgress(ev)
			}
		}
	case protocol.MsgFileUpdateEvent:
		if c.handlers.OnFileUpdate != nil {
			s := eventScratchPool.Get().(*eventScratch)
			err := jsonUnmarshal(sm.Data, &s.fileUpdate)
			ev := s.fileUpdate
			s.fileUpdate = protocol.FileUpdatePayload{}
			eventScratchPool.Put(s)
			if err == nil {
				c.handlers.OnFileUpdate(ev)
			}
		}
	case protocol.MsgPluginNotificationEvent, protocol.MsgPluginRPCEvent, protocol.MsgPluginRPCClosedEvent, protocol.MsgPluginListChangedEvent:
		c.dispatchPluginEvent(sm)
	case protocol.MsgBrowserAutomationExecuteEvent:
		if c.handlers.OnBrowserAutomation != nil {
			var req protocol.BrowserAutomationRequest
			if jsonUnmarshal(sm.Data, &req) == nil {
				c.handlers.OnBrowserAutomation(req)
			}
		}
	case protocol.MsgUsageUpdateEvent:
		if c.handlers.OnUsageUpdate != nil {
			var snap protocol.UsageSnapshot
			if jsonUnmarshal(sm.Data, &snap) == nil {
				c.handlers.OnUsageUpdate(snap)
			}
		}
	case protocol.MsgBotChangedEvent:
		if c.handlers.OnBotChanged != nil {
			var ev protocol.BotChangedEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnBotChanged(ev)
			}
		}
	case protocol.MsgBotItemChangedEvent:
		if c.handlers.OnBotItemChanged != nil {
			var item protocol.BotItem
			if jsonUnmarshal(sm.Data, &item) == nil {
				c.handlers.OnBotItemChanged(item)
			}
		}
	case protocol.MsgBotGroupChangedEvent:
		if c.handlers.OnBotGroupChanged != nil {
			var ev protocol.BotGroupChangedEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnBotGroupChanged(ev)
			}
		}
	case protocol.MsgBotGroupMessageEvent:
		if c.handlers.OnBotGroupMessage != nil {
			var msg protocol.BotGroupMessage
			if jsonUnmarshal(sm.Data, &msg) == nil {
				c.handlers.OnBotGroupMessage(msg)
			}
		}
	case protocol.MsgBotSuggestionChangedEvent:
		if c.handlers.OnBotSuggestionChanged != nil {
			var sug protocol.BotSuggestion
			if jsonUnmarshal(sm.Data, &sug) == nil {
				c.handlers.OnBotSuggestionChanged(sug)
			}
		}
	case protocol.MsgKilnProgressEvent:
		if c.handlers.OnKilnProgress != nil {
			var ev protocol.KilnProgressEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnKilnProgress(ev)
			}
		}
	case protocol.MsgGoogleWorkConnectDoneEvent:
		if c.handlers.OnGoogleWorkConnectDone != nil {
			var ev protocol.GoogleWorkConnectDoneEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnGoogleWorkConnectDone(ev)
			}
		}
	case protocol.MsgProviderAuthChangedEvent:
		if c.handlers.OnProviderAuthChanged != nil {
			var ev protocol.ProviderAuthChangedEvent
			if jsonUnmarshal(sm.Data, &ev) == nil {
				c.handlers.OnProviderAuthChanged(ev)
			}
		}
	default:
		if c.handlers.OnEvent != nil {
			c.handlers.OnEvent(sm)
		}
	}
}

// ErrConnectionLost reports that the socket dropped before an RPC response arrived; the daemon may or may not have run the request, so only idempotent requests (idempotencyKey, clientMessageId) are safe to resend.
var ErrConnectionLost = errors.New("connection closed while awaiting RPC response")

// ErrUploadLost and ErrDownloadLost report that the socket dropped in the middle of a file. They are no ErrConnectionLost, after which a request is sent again on the next connection.
var (
	ErrUploadLost   = errors.New("connection closed during upload")
	ErrDownloadLost = errors.New("connection closed during download")
)

// Call executes a correlated session RPC and decodes its JSON response into out.
func (c *Client) Call(ctx context.Context, msgType string, req any, out any) error {
	resp, err := c.roundTrip(ctx, msgType, req)
	if err != nil {
		return err
	}
	if out != nil && len(resp.Data) > 0 {
		return jsonUnmarshal(resp.Data, out)
	}
	return nil
}

// roundTrip sends a request and returns the daemon's reply, or its refusal as an error.
func (c *Client) roundTrip(ctx context.Context, msgType string, req any) (protocol.SessionMessage, error) {
	return c.roundTripThen(ctx, msgType, req, nil)
}

// roundTripThen is roundTrip with a function that takes the reply on the read loop, for replies that belong in order with the frames around them. It must not wait.
func (c *Client) roundTripThen(ctx context.Context, msgType string, req any, onReply func(protocol.SessionMessage)) (protocol.SessionMessage, error) {
	_, hasDeadline := ctx.Deadline()
	reqID := c.nextReqID.Add(1)
	pb, envBytes, err := encodeSessionFrameIDPooled(msgType, reqID, req)
	if err != nil {
		return protocol.SessionMessage{}, err
	}
	defer putPooledJSONBuf(pb)

	p, _ := c.idleRPCs.Get().(*pendingRPC)
	if p == nil {
		p = &pendingRPC{ch: make(chan protocol.SessionMessage, 1)}
	}
	p.onReply = onReply
	c.pendingMu.Lock()
	c.pending[reqID] = p
	c.pendingMu.Unlock()

	if err := c.writeRaw(ctx, websocket.MessageText, envBytes); err != nil {
		c.pendingMu.Lock()
		_, stillPending := c.pending[reqID]
		delete(c.pending, reqID)
		c.pendingMu.Unlock()
		if stillPending {
			p.onReply = nil
			c.idleRPCs.Put(p)
		}
		// A request that is too large was refused here, and would be again over a new connection.
		if ctx.Err() != nil || errors.As(err, new(tooLargeError)) {
			return protocol.SessionMessage{}, err
		}
		return protocol.SessionMessage{}, fmt.Errorf("%w: %v", ErrConnectionLost, err)
	}

	if hasDeadline {
		select {
		case resp, ok := <-p.ch:
			if !ok {
				return protocol.SessionMessage{}, ErrConnectionLost
			}
			p.onReply = nil
			c.idleRPCs.Put(p)
			if resp.Type == protocol.MsgRPCError {
				return protocol.SessionMessage{}, rpcError(resp)
			}
			return resp, nil
		case <-ctx.Done():
			c.stopWaiting(reqID, p)
			return protocol.SessionMessage{}, ctx.Err()
		}
	}

	select {
	case resp, ok := <-p.ch:
		if !ok {
			return protocol.SessionMessage{}, ErrConnectionLost
		}
		p.onReply = nil
		c.idleRPCs.Put(p)
		if resp.Type == protocol.MsgRPCError {
			return protocol.SessionMessage{}, rpcError(resp)
		}
		return resp, nil
	default:
	}

	if p.timer == nil {
		p.timer = time.NewTimer(60 * time.Second)
	} else {
		p.timer.Reset(60 * time.Second)
	}
	select {
	case resp, ok := <-p.ch:
		p.timer.Stop()
		if !ok {
			return protocol.SessionMessage{}, ErrConnectionLost
		}
		p.onReply = nil
		c.idleRPCs.Put(p)
		if resp.Type == protocol.MsgRPCError {
			return protocol.SessionMessage{}, rpcError(resp)
		}
		return resp, nil
	case <-p.timer.C:
		c.stopWaiting(reqID, p)
		return protocol.SessionMessage{}, context.DeadlineExceeded
	case <-ctx.Done():
		p.timer.Stop()
		c.stopWaiting(reqID, p)
		return protocol.SessionMessage{}, ctx.Err()
	}
}

// stopWaiting ends the wait for a reply that did not come in time. One that onReply takes stays expected, so that onReply still learns what the daemon did.
func (c *Client) stopWaiting(reqID uint64, p *pendingRPC) {
	if p.onReply != nil {
		return
	}
	c.pendingMu.Lock()
	_, stillPending := c.pending[reqID]
	delete(c.pending, reqID)
	c.pendingMu.Unlock()
	if stillPending {
		c.idleRPCs.Put(p)
	}
}

// startOnDaemon sends a request that starts something on the daemon which goes on until it is stopped. started, if set, takes the reply on the read loop, ahead of the frames that follow it. When the caller stops waiting before that, undo takes the reply instead, however late it comes, and has to stop what nobody will use.
func (c *Client) startOnDaemon(ctx context.Context, msgType string, req any, started, undo func(protocol.SessionMessage)) (protocol.SessionMessage, error) {
	var mu sync.Mutex
	var gaveUp bool
	var running *protocol.SessionMessage
	reply, err := c.roundTripThen(ctx, msgType, req, func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgRPCError {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if gaveUp {
			// Not here: the answer to its own request arrives on this loop.
			go undo(sm)
			return
		}
		running = &sm
		if started != nil {
			started(sm)
		}
	})
	if err != nil {
		mu.Lock()
		gaveUp = true
		mu.Unlock()
		// The reply came just as the caller stopped waiting.
		if running != nil {
			go undo(*running)
		}
	}
	return reply, err
}

// --- High-level typed SDK methods ---

func (c *Client) ListProjects(ctx context.Context) ([]protocol.Project, error) {
	var out []protocol.Project
	return out, c.Call(ctx, protocol.MsgProjectListReq, nil, &out)
}

func (c *Client) CreateProject(ctx context.Context, req protocol.CreateProjectRequest) (protocol.Project, error) {
	var out protocol.Project
	return out, c.Call(ctx, protocol.MsgProjectCreateReq, &req, &out)
}

func (c *Client) RenameProject(ctx context.Context, id, name string) (protocol.Project, error) {
	var out protocol.Project
	return out, c.Call(ctx, protocol.MsgProjectRenameReq, map[string]string{"projectId": id, "name": name}, &out)
}

func (c *Client) UpdateProject(ctx context.Context, proj protocol.Project) (protocol.ProjectUpdateResponse, error) {
	var out protocol.ProjectUpdateResponse
	return out, c.Call(ctx, protocol.MsgProjectUpdateReq, &proj, &out)
}

func (c *Client) RemoveProject(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgProjectRemoveReq, map[string]string{"projectId": id}, nil)
}

func (c *Client) SuggestDirectories(ctx context.Context, cwd, query string, limit int) ([]protocol.DirectorySuggestion, error) {
	var out []protocol.DirectorySuggestion
	return out, c.Call(ctx, protocol.MsgDirSuggestReq, map[string]any{"cwd": cwd, "query": query, "limit": limit}, &out)
}

func (c *Client) ListWorkspaces(ctx context.Context, includeArchived bool) ([]protocol.Workspace, error) {
	var out []protocol.Workspace
	return out, c.Call(ctx, protocol.MsgFetchWorkspacesReq, map[string]bool{"includeArchived": includeArchived}, &out)
}

func (c *Client) CreateWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
	if req.InitialSession != nil && len(req.InitialSession.Rules) > 0 && !c.ServerInfo().Features.TaskRules {
		return protocol.CreateWorkspaceResponse{}, errRulesUnsupported
	}
	var out protocol.CreateWorkspaceResponse
	return out, c.Call(ctx, protocol.MsgCreateWorkspaceReq, &req, &out)
}

// CreateDemoWorkspace asks the daemon to create and seed a sample Git workspace with an initial demo agent.
func (c *Client) CreateDemoWorkspace(ctx context.Context) (protocol.CreateWorkspaceResponse, error) {
	var out protocol.CreateWorkspaceResponse
	return out, c.Call(ctx, protocol.MsgCreateDemoWorkspaceReq, nil, &out)
}

func (c *Client) RenameWorkspace(ctx context.Context, id, title string) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgRenameWorkspaceReq, map[string]string{"workspaceId": id, "title": title}, &out)
}

func (c *Client) PinWorkspace(ctx context.Context, id string, pinned bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgPinWorkspaceReq, map[string]any{"workspaceId": id, "pinned": pinned}, &out)
}

func (c *Client) ArchiveWorkspace(ctx context.Context, id string, removeWorktree, force bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": id, "removeWorktree": removeWorktree, "force": force}, &out)
}

// ArchiveWorkspaceWithWorktree archives a workspace and returns once its teardown has run and its worktree is gone, or with an error that says why it stays. An older daemon answers before the removal.
func (c *Client) ArchiveWorkspaceWithWorktree(ctx context.Context, id string, force bool) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgArchiveWorkspaceReq, map[string]any{"workspaceId": id, "removeWorktree": true, "force": force, "wait": true}, &out)
}

func (c *Client) UndoArchiveWorkspace(ctx context.Context, id string) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgUndoArchiveReq, map[string]string{"workspaceId": id}, &out)
}

func (c *Client) ListLabels(ctx context.Context) ([]protocol.WorkspaceLabel, error) {
	var out []protocol.WorkspaceLabel
	return out, c.Call(ctx, protocol.MsgLabelListReq, nil, &out)
}

func (c *Client) SaveLabel(ctx context.Context, lbl protocol.WorkspaceLabel) (protocol.WorkspaceLabel, error) {
	var out protocol.WorkspaceLabel
	return out, c.Call(ctx, protocol.MsgLabelUpdateReq, lbl, &out)
}

func (c *Client) AssignLabels(ctx context.Context, workspaceID string, labelIDs []string) (protocol.Workspace, error) {
	var out protocol.Workspace
	return out, c.Call(ctx, protocol.MsgLabelAssignReq, map[string]any{"workspaceId": workspaceID, "labelIds": labelIDs}, &out)
}

func (c *Client) ListSessions(ctx context.Context, workspaceID string, includeArchived bool) ([]protocol.SessionSnapshot, error) {
	var out []protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgFetchSessionsReq, map[string]any{"workspaceId": workspaceID, "includeArchived": includeArchived}, &out)
}

func (c *Client) GetSession(ctx context.Context, sessionID string) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgFetchSessionReq, map[string]string{"sessionId": sessionID}, &out)
}

func (c *Client) CreateSession(ctx context.Context, req protocol.CreateSessionRequest) (protocol.SessionSnapshot, error) {
	if len(req.Config.Rules) > 0 && !c.ServerInfo().Features.TaskRules {
		return protocol.SessionSnapshot{}, errRulesUnsupported
	}
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgCreateSessionReq, &req, &out)
}

func (c *Client) SendMessage(ctx context.Context, req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgSendSessionMsgReq, &req, &out)
}

// SubscribeCreation reads the keyed creation's snapshot (nil when the daemon never saw the key); with follow, later milestones arrive via OnCreationUpdate until it settles.
func (c *Client) SubscribeCreation(ctx context.Context, kind protocol.CreationKind, key string, follow bool) (*protocol.CreationSnapshot, error) {
	var out protocol.CreationSubscribeResponse
	err := c.Call(ctx, protocol.MsgCreationSubscribeReq, protocol.CreationSubscribeRequest{Kind: kind, IdempotencyKey: key, Subscribe: &follow}, &out)
	return out.Snapshot, err
}

// AbortSession stops a session and everything it started; a daemon from before that ends its turn only.
func (c *Client) AbortSession(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgAbortSessionReq, protocol.SessionAbortRequest{SessionID: sessionID}, nil)
}

func (c *Client) UpdateSession(ctx context.Context, req protocol.UpdateSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgUpdateSessionReq, &req, &out)
}

func (c *Client) ArchiveSession(ctx context.Context, sessionID string, archived bool) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgArchiveSessionReq, map[string]any{"sessionId": sessionID, "archived": archived}, &out)
}

func (c *Client) DeleteSession(ctx context.Context, sessionID string) error {
	return c.Call(ctx, protocol.MsgDeleteSessionReq, map[string]string{"sessionId": sessionID}, nil)
}

func (c *Client) RewindSession(ctx context.Context, req protocol.RewindSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgRewindSessionReq, &req, &out)
}

// RewindPreview says what rewinding the files of a session to toSequence would change.
func (c *Client) RewindPreview(ctx context.Context, sessionID string, toSequence int64) (protocol.RewindPreview, error) {
	var out protocol.RewindPreview
	return out, c.Call(ctx, protocol.MsgRewindPreviewReq, protocol.RewindPreviewRequest{SessionID: sessionID, ToSequence: toSequence}, &out)
}

func (c *Client) ForkSession(ctx context.Context, req protocol.ForkSessionRequest) (protocol.SessionSnapshot, error) {
	var out protocol.SessionSnapshot
	return out, c.Call(ctx, protocol.MsgForkSessionReq, &req, &out)
}

func (c *Client) WaitForFinish(ctx context.Context, sessionID string, timeoutMs int) (protocol.WaitForFinishResponse, error) {
	var out protocol.WaitForFinishResponse
	return out, c.Call(ctx, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: sessionID, TimeoutMs: timeoutMs}, &out)
}

// WaitForQueuedMessage is WaitForFinish for the sender of a message that waits in the session's queue: it also ends, with Withdrawn set, once that message is withdrawn. A daemon that does not report this waits as WaitForFinish does.
func (c *Client) WaitForQueuedMessage(ctx context.Context, sessionID, messageID string, timeoutMs int) (protocol.WaitForFinishResponse, error) {
	var out protocol.WaitForFinishResponse
	return out, c.Call(ctx, protocol.MsgWaitForFinishReq, protocol.WaitForFinishRequest{SessionID: sessionID, TimeoutMs: timeoutMs, QueuedMessageID: messageID}, &out)
}

func (c *Client) FetchTimeline(ctx context.Context, req protocol.FetchTimelineRequest) (protocol.FetchTimelineResponse, error) {
	var out protocol.FetchTimelineResponse
	if req.Limit > 0 {
		out.Rows = make([]protocol.TimelineRow, 0, min(req.Limit, 256))
	}
	return out, c.Call(ctx, protocol.MsgFetchTimelineReq, &req, &out)
}

func (c *Client) ResolvePermission(ctx context.Context, req protocol.PermissionResponseRequest) error {
	return c.Call(ctx, protocol.MsgPermissionRespReq, &req, nil)
}

func (c *Client) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	var out []protocol.ProviderSessionSummary
	return out, c.Call(ctx, protocol.MsgFetchProviderSessionsReq, map[string]string{"cwd": cwd}, &out)
}

func (c *Client) ListProviders(ctx context.Context) ([]protocol.ProviderSnapshotEntry, error) {
	var out []protocol.ProviderSnapshotEntry
	return out, c.Call(ctx, protocol.MsgProvidersListReq, nil, &out)
}

func (c *Client) ListCommands(ctx context.Context) ([]protocol.SlashCommand, error) {
	var out []protocol.SlashCommand
	return out, c.Call(ctx, protocol.MsgListCommandsReq, nil, &out)
}

// --- Git / Checkout ---

func (c *Client) CheckoutStatus(ctx context.Context, cwd, baseBranch string) (protocol.CheckoutStatus, error) {
	var out protocol.CheckoutStatus
	return out, c.Call(ctx, protocol.MsgCheckoutStatusReq, map[string]string{"cwd": cwd, "baseBranch": baseBranch}, &out)
}

func (c *Client) CheckoutDiff(ctx context.Context, req protocol.CheckoutDiffRequest) (protocol.CheckoutDiffResponse, error) {
	var out protocol.CheckoutDiffResponse
	return out, c.Call(ctx, protocol.MsgCheckoutDiffReq, &req, &out)
}

func (c *Client) CheckoutCommits(ctx context.Context, req protocol.CheckoutCommitsRequest) ([]protocol.GitCommit, error) {
	var out []protocol.GitCommit
	return out, c.Call(ctx, protocol.MsgCheckoutCommitsReq, &req, &out)
}

func (c *Client) CheckoutBranches(ctx context.Context, cwd string) ([]string, error) {
	var out []string
	return out, c.Call(ctx, protocol.MsgCheckoutBranchesReq, map[string]string{"cwd": cwd}, &out)
}

// FolderRepositories lists the git repositories below req.Cwd, and none when that is inside a repository; protocol.IsUnsupportedRPCError(err) means the daemon predates it.
func (c *Client) FolderRepositories(ctx context.Context, req protocol.FolderRepositoriesRequest) (protocol.FolderRepositories, error) {
	var out protocol.FolderRepositories
	return out, c.Call(ctx, protocol.MsgFolderRepositoriesReq, req, &out)
}

func (c *Client) SwitchBranch(ctx context.Context, cwd, branch string, create bool) error {
	return c.Call(ctx, protocol.MsgCheckoutSwitchReq, map[string]any{"cwd": cwd, "branch": branch, "create": create}, nil)
}

func (c *Client) StageFiles(ctx context.Context, cwd string, paths []string) error {
	return c.Call(ctx, protocol.MsgCheckoutStageReq, map[string]any{"cwd": cwd, "paths": paths}, nil)
}

// StageAsking stages paths, or every change of the checkout when there are none, and does with untracked files among them that look like secrets what how says. A daemon without ServerFeatures.SecretFiles stages them.
func (c *Client) StageAsking(ctx context.Context, cwd string, paths []string, how protocol.SecretFiles) error {
	return c.Call(ctx, protocol.MsgCheckoutStageReq, protocol.CheckoutStageRequest{Cwd: cwd, Paths: paths, SecretFiles: how}, nil)
}

func (c *Client) UnstageFiles(ctx context.Context, cwd string, paths []string) error {
	return c.Call(ctx, protocol.MsgCheckoutUnstageReq, map[string]any{"cwd": cwd, "paths": paths}, nil)
}

func (c *Client) DiscardFiles(ctx context.Context, cwd string, paths []string) error {
	return c.Call(ctx, protocol.MsgCheckoutDiscardReq, map[string]any{"cwd": cwd, "paths": paths}, nil)
}

func (c *Client) Commit(ctx context.Context, cwd, message string) error {
	return c.Call(ctx, protocol.MsgCheckoutCommitReq, map[string]string{"cwd": cwd, "message": message}, nil)
}

func (c *Client) Push(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPushReq, map[string]string{"cwd": cwd}, nil)
}

// ForcePush pushes the current branch with --force-with-lease.
func (c *Client) ForcePush(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPushReq, map[string]any{"cwd": cwd, "force": true}, nil)
}

func (c *Client) Pull(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPullReq, map[string]string{"cwd": cwd}, nil)
}

// PullRebase replays the local commits onto the upstream branch (git pull --rebase).
func (c *Client) PullRebase(ctx context.Context, cwd string) error {
	return c.Call(ctx, protocol.MsgCheckoutPullReq, map[string]any{"cwd": cwd, "rebase": true}, nil)
}

// CreatePR opens a change request for the checkout at cwd. sessionID names the session that follows it, as one it opened itself, or is empty.
func (c *Client) CreatePR(ctx context.Context, cwd, title, body, base string, draft bool, sessionID string) (*protocol.PullRequestInfo, error) {
	var out protocol.PullRequestInfo
	if err := c.Call(ctx, protocol.MsgCheckoutPRCreateReq, map[string]any{"cwd": cwd, "title": title, "body": body, "base": base, "draft": draft, "sessionId": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) MergePR(ctx context.Context, cwd string, number int) error {
	return c.Call(ctx, protocol.MsgCheckoutPRMergeReq, map[string]any{"cwd": cwd, "number": number}, nil)
}

// MergePRWithMethod merges a pull request with "squash", "merge" or "rebase".
func (c *Client) MergePRWithMethod(ctx context.Context, cwd string, number int, method string) error {
	return c.Call(ctx, protocol.MsgCheckoutPRMergeReq, map[string]any{"cwd": cwd, "number": number, "method": method}, nil)
}

// --- Files ---

func (c *Client) ListFiles(ctx context.Context, cwd, relPath string) ([]protocol.FileEntry, error) {
	var out []protocol.FileEntry
	return out, c.Call(ctx, protocol.MsgFileListReq, map[string]string{"cwd": cwd, "path": relPath}, &out)
}

func (c *Client) ReadFile(ctx context.Context, cwd, relPath string) (protocol.FileReadResponse, error) {
	var out protocol.FileReadResponse
	return out, c.Call(ctx, protocol.MsgFileReadReq, map[string]string{"cwd": cwd, "path": relPath}, &out)
}

func (c *Client) WriteFile(ctx context.Context, cwd, relPath, content string) error {
	return c.Call(ctx, protocol.MsgFileWriteReq, map[string]string{"cwd": cwd, "path": relPath, "content": content}, nil)
}

// DeleteFile deletes a file or a folder for good.
func (c *Client) DeleteFile(ctx context.Context, cwd, relPath string) error {
	return c.Call(ctx, protocol.MsgFileDeleteReq, protocol.FileDeleteRequest{Cwd: cwd, Path: relPath}, nil)
}

// ErrTrashUnsupported is TrashFile's error for a host that would delete the file for good instead.
var ErrTrashUnsupported = errors.New("this host cannot move files to a trash")

// TrashFile moves a file or a folder to the trash of the host.
func (c *Client) TrashFile(ctx context.Context, cwd, relPath string) (protocol.FileDeleteResult, error) {
	var out protocol.FileDeleteResult
	if !c.ServerInfo().Features.Trash {
		return out, ErrTrashUnsupported
	}
	return out, c.Call(ctx, protocol.MsgFileDeleteReq, protocol.FileDeleteRequest{Cwd: cwd, Path: relPath, Trash: true}, &out)
}

// RestoreFile puts back what TrashFile moved to the trash.
func (c *Client) RestoreFile(ctx context.Context, cwd, undoID string) error {
	return c.Call(ctx, protocol.MsgFileRestoreReq, protocol.FileRestoreRequest{Cwd: cwd, UndoID: undoID}, nil)
}

func (c *Client) RenameFile(ctx context.Context, cwd, oldPath, newPath string) error {
	return c.Call(ctx, protocol.MsgFileRenameReq, map[string]string{"cwd": cwd, "oldPath": oldPath, "newPath": newPath}, nil)
}

// --- Terminals + io.ReadWriteCloser bridge for NSGo ui/terminal ---

func (c *Client) ListTerminals(ctx context.Context, workspaceID string) ([]protocol.TerminalInfo, error) {
	var out []protocol.TerminalInfo
	return out, c.Call(ctx, protocol.MsgTerminalListReq, map[string]string{"workspaceId": workspaceID}, &out)
}

func (c *Client) CreateTerminal(ctx context.Context, req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error) {
	var out protocol.TerminalInfo
	return out, c.Call(ctx, protocol.MsgTerminalCreateReq, req, &out)
}

func (c *Client) KillTerminal(ctx context.Context, terminalID string) error {
	return c.Call(ctx, protocol.MsgTerminalKillReq, map[string]string{"terminalId": terminalID}, nil)
}

func (c *Client) CaptureTerminal(ctx context.Context, terminalID string) (string, error) {
	var out struct {
		Output string `json:"output"`
	}
	return out.Output, c.Call(ctx, protocol.MsgTerminalCaptureReq, map[string]string{"terminalId": terminalID}, &out)
}

const (
	// terminalReadBacklog is how much output may wait for a terminal that is slow to read it, more than a snapshot of a screen and its scrollback takes.
	terminalReadBacklog = 16 << 20
	// terminalReset (RIS) makes a terminal fresh again, which a snapshot starts from.
	terminalReset = "\x1bc"
)

// TerminalConn adapts a daemon binary terminal slot to io.ReadWriteCloser for NSGo's base/terminal.Options.Conn.
type TerminalConn struct {
	client *Client
	Info   protocol.TerminalInfo
	pr     *io.PipeReader
	pw     *io.PipeWriter

	mu   sync.Mutex
	cond *sync.Cond // the queue, behind or closed changed
	// queue is the output that was not read yet, of queued bytes. A reader that falls behind by more than terminalReadBacklog loses it and gets the screen again.
	queue  [][]byte
	head   int
	queued int
	behind bool
	closed bool
}

func newTerminalConn(c *Client) *TerminalConn {
	t := &TerminalConn{client: c}
	t.pr, t.pw = io.Pipe()
	t.cond = sync.NewCond(&t.mu)
	return t
}

// OpenTerminalConn attaches to terminalID and returns a streaming TerminalConn.
func (c *Client) OpenTerminalConn(ctx context.Context, terminalID string) (*TerminalConn, error) {
	t := newTerminalConn(c)
	if _, err := c.roundTripThen(ctx, protocol.MsgTerminalAttachReq, map[string]string{"terminalId": terminalID}, t.attached); err != nil {
		_ = t.Close()
		return nil, err
	}
	go t.pump()
	return t, nil
}

// attached takes the slot of the reply to the attach request. The terminal's screen follows the reply, and what came before it belongs to an earlier attachment.
func (t *TerminalConn) attached(sm protocol.SessionMessage) {
	var info protocol.TerminalInfo
	if sm.Type == protocol.MsgRPCError || jsonUnmarshal(sm.Data, &info) != nil {
		return
	}
	t.client.mu.Lock()
	defer t.client.mu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.closed {
		t.Info = info
		t.client.termSlots[info.Slot] = t
		t.client.termSlotFast[info.Slot].Store(t)
	}
}

// attachedAgain starts the terminal over with the screen that follows the reply.
func (t *TerminalConn) attachedAgain(sm protocol.SessionMessage) {
	if sm.Type == protocol.MsgRPCError {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.queue[t.head:])
	t.queue = append(t.queue[:0], []byte(terminalReset))
	t.head, t.queued, t.behind = 0, len(terminalReset), false
}

// push queues output for the reader without waiting for it, as it runs on the connection's read loop.
func (t *TerminalConn) push(data []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed || t.behind {
		return
	}
	if t.queued+len(data) > terminalReadBacklog {
		clear(t.queue[t.head:])
		t.queue, t.head, t.queued, t.behind = t.queue[:0], 0, 0, true
	} else {
		t.queue = append(t.queue, data)
		t.queued += len(data)
	}
	t.cond.Signal()
}

// next waits for output, or for the reader to have fallen behind, which it reports with nil. ok is false once the connection closed.
func (t *TerminalConn) next() (data []byte, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for t.head == len(t.queue) && !t.behind && !t.closed {
		t.cond.Wait()
	}
	if t.closed || t.behind {
		return nil, !t.closed
	}
	data = t.queue[t.head]
	t.queue[t.head] = nil
	t.head++
	if t.head == len(t.queue) {
		t.queue = t.queue[:0]
		t.head = 0
	} else if t.head > 64 && t.head*2 >= len(t.queue) {
		n := copy(t.queue, t.queue[t.head:])
		clear(t.queue[n:])
		t.queue = t.queue[:n]
		t.head = 0
	}
	t.queued -= len(data)
	return data, true
}

// pump hands the output to the reader.
func (t *TerminalConn) pump() {
	for {
		data, ok := t.next()
		if !ok {
			return
		}
		if data != nil {
			if _, err := t.pw.Write(data); err != nil {
				return
			}
			continue
		}
		t.client.mu.RLock()
		current := t.client.termSlots[t.Info.Slot] == t
		t.client.mu.RUnlock()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		var err error
		if current {
			_, err = t.client.roundTripThen(ctx, protocol.MsgTerminalAttachReq, map[string]string{"terminalId": t.Info.ID}, t.attachedAgain)
		}
		cancel()
		// Another TerminalConn shows the terminal, or it is gone: the reader is to open it again rather than show a screen that stands still.
		if !current || err != nil {
			_ = t.Close()
			return
		}
	}
}

func (t *TerminalConn) Read(p []byte) (int, error) {
	return t.pr.Read(p)
}

func (t *TerminalConn) Write(p []byte) (int, error) {
	var stackBuf [2 + 256]byte
	var frame []byte
	if len(p) <= 256 {
		stackBuf[0] = byte(protocol.TerminalOpInput)
		stackBuf[1] = t.Info.Slot
		copy(stackBuf[2:], p)
		frame = stackBuf[:2+len(p)]
	} else {
		frame = protocol.EncodeTerminalFrame(protocol.TerminalOpInput, t.Info.Slot, p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := t.client.writeRaw(ctx, websocket.MessageBinary, frame); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Resize sends a resize frame for this terminal slot (matches base/terminal Conn interface: cols, rows).
func (t *TerminalConn) Resize(cols, rows int) error {
	frame, err := protocol.EncodeTerminalResize(t.Info.Slot, rows, cols, "update")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return t.client.writeRaw(ctx, websocket.MessageBinary, frame)
}

func (t *TerminalConn) closeLocal() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.cond.Broadcast()
	t.mu.Unlock()
	_ = t.pw.Close()
	_ = t.pr.Close()
}

// UploadFile streams raw file bytes over the binary file transfer protocol into cwd/relPath.
func (c *Client) UploadFile(ctx context.Context, cwd, relPath, mimeType string, data []byte) error {
	_, err := c.upload(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, MimeType: mimeType}, data)
	return err
}

// SaveFileData is SaveFile for content that need not be text. It fails on a host that would overwrite the file without checking its version.
func (c *Client) SaveFileData(ctx context.Context, cwd, relPath string, data []byte, expectedRevision string) (protocol.FileSaveResult, error) {
	var out protocol.FileSaveResult
	if !c.ServerInfo().Features.SaveFileData {
		return out, ErrSaveFileDataUnsupported
	}
	answer, err := c.upload(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Save: true, ExpectedRevision: expectedRevision}, data)
	if err != nil {
		return out, err
	}
	return out, jsonUnmarshal(answer, &out)
}

// ErrSaveFileDataUnsupported is SaveFileData's error for a host whose Kaji is too old.
var ErrSaveFileDataUnsupported = errors.New("the host's Kaji is too old to save this kind of file")

// AddFile adds the size bytes that r gives to the workspace cwd as the new file relPath, or next to what is there already under the next free name, and returns its path. sent, when not nil, hears how much is on its way.
func (c *Client) AddFile(ctx context.Context, cwd, relPath string, r io.Reader, size int64, executable bool, sent func(int64)) (string, error) {
	return c.addEntry(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Size: size, Executable: executable}, r, sent)
}

// AddFolder adds an empty folder to the workspace cwd, as AddFile adds a file.
func (c *Client) AddFolder(ctx context.Context, cwd, relPath string) (string, error) {
	return c.addEntry(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Folder: true}, nil, nil)
}

// ErrAddFilesUnsupported is AddFile's error for a host whose Kaji is too old.
var ErrAddFilesUnsupported = errors.New("the host's Kaji is too old to add files without replacing others")

func (c *Client) addEntry(ctx context.Context, begin protocol.FileBeginMeta, r io.Reader, sent func(int64)) (string, error) {
	if !c.ServerInfo().Features.AddFiles {
		return "", ErrAddFilesUnsupported
	}
	begin.Add = true
	answer, err := c.uploadFrom(ctx, begin, r, sent)
	if err != nil {
		return "", err
	}
	var out protocol.FileAddResult
	err = jsonUnmarshal(answer, &out)
	return out.Path, err
}

// upload sends data as begin describes and returns what the daemon's end frame carries.
func (c *Client) upload(ctx context.Context, begin protocol.FileBeginMeta, data []byte) ([]byte, error) {
	begin.Size = int64(len(data))
	return c.uploadFrom(ctx, begin, bytes.NewReader(data), nil)
}

// uploadFrom sends the begin.Size bytes that r gives. The daemon may refuse them while they are on their way, which ends the upload early.
func (c *Client) uploadFrom(ctx context.Context, begin protocol.FileBeginMeta, r io.Reader, sent func(int64)) ([]byte, error) {
	sid := c.nextStreamID.Add(1)
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, 8)}
	c.mu.Lock()
	c.fileStreams[sid] = fs
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.fileStreams, sid)
		c.mu.Unlock()
	}()

	begin.Direction = "upload"
	meta, err := jsonMarshal(&begin)
	if err != nil {
		return nil, err
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, sid, meta)); err != nil {
		return nil, err
	}
	answer := func(frame protocol.FileTransferFrame, ok bool) ([]byte, error) {
		if !ok {
			return nil, ErrUploadLost
		}
		if frame.Opcode == protocol.FileOpError {
			return nil, errors.New(string(frame.Payload))
		}
		return frame.Payload, nil
	}
	end := protocol.EncodeFileTransferFrame(protocol.FileOpEnd, sid, nil)
	// A new file has its place already, so one that is given up has to be ended: too short, it is removed.
	giveUp := func(err error) ([]byte, error) {
		if begin.Add {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = c.writeRaw(ctx, websocket.MessageBinary, end)
		}
		return nil, err
	}
	chunkSize := min(begin.Size, protocol.FileTransferChunkSize)
	frame := make([]byte, 5+chunkSize)
	frame[0] = byte(protocol.FileOpChunk)
	binary.BigEndian.PutUint32(frame[1:5], sid)
	payloadBuf := frame[5:]
	for off := int64(0); off < begin.Size; {
		select {
		case frame, ok := <-fs.ch:
			return answer(frame, ok)
		default:
		}
		n, err := io.ReadFull(r, payloadBuf[:min(begin.Size-off, int64(len(payloadBuf)))])
		if err != nil {
			return giveUp(err)
		}
		if err := c.writeRaw(ctx, websocket.MessageBinary, frame[:5+n]); err != nil {
			return giveUp(err)
		}
		if off += int64(n); sent != nil {
			sent(off)
		}
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, end); err != nil {
		return giveUp(err)
	}
	select {
	case frame, ok := <-fs.ch:
		return answer(frame, ok)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// DownloadFile streams raw file bytes over the binary file transfer protocol from cwd/relPath.
func (c *Client) DownloadFile(ctx context.Context, cwd, relPath string) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath})
	return data, err
}

// DownloadPicture downloads the picture cwd/relPath to show it. One with a side longer than maxSide comes smaller, except from a host that does not do this yet.
func (c *Client) DownloadPicture(ctx context.Context, cwd, relPath string, maxSide int) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, MaxSide: maxSide})
	return data, err
}

// DownloadFileRange reads up to length bytes of cwd/relPath from offset on, at most protocol.MaxFileDownloadBytes, and returns the size of the whole file with them. The host has to advertise ServerFeatures.FileRanges.
func (c *Client) DownloadFileRange(ctx context.Context, cwd, relPath string, offset, length int64) (data []byte, size int64, err error) {
	return c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Offset: offset, Length: length})
}

// DownloadPictureFile reads the picture file cwd/relPath as it is, one over protocol.MaxFileDownloadBytes in parts, up to protocol.MaxPictureFileBytes.
func (c *Client) DownloadPictureFile(ctx context.Context, cwd, relPath string) ([]byte, error) {
	data, size, err := c.DownloadFileRange(ctx, cwd, relPath, 0, protocol.MaxFileDownloadBytes)
	if err != nil || int64(len(data)) >= size {
		return data, err
	}
	if size > protocol.MaxPictureFileBytes {
		return nil, fmt.Errorf("the picture is larger than %s", protocol.FormatBytes(protocol.MaxPictureFileBytes))
	}
	whole := append(make([]byte, 0, size), data...)
	for int64(len(whole)) < size {
		part, now, err := c.DownloadFileRange(ctx, cwd, relPath, int64(len(whole)), protocol.MaxFileDownloadBytes)
		if err != nil {
			return nil, err
		}
		if now != size || len(part) == 0 {
			return nil, errors.New("the picture changed while it was being read")
		}
		whole = append(whole, part...)
	}
	return whole, nil
}

// DownloadFileVersion downloads the version of cwd/relPath with the given blob id, as a CheckoutDiffFile names them.
func (c *Client) DownloadFileVersion(ctx context.Context, cwd, relPath, blob string) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{Cwd: cwd, Path: relPath, Blob: blob})
	return data, err
}

// DownloadToolPicture downloads the picture id that a tool returned in a session. One with a side longer than maxSide comes smaller, unless maxSide is 0.
func (c *Client) DownloadToolPicture(ctx context.Context, sessionID, id string, maxSide int) ([]byte, error) {
	data, _, err := c.download(ctx, protocol.FileBeginMeta{SessionID: sessionID, Picture: id, MaxSide: maxSide})
	return data, err
}

func (c *Client) download(ctx context.Context, begin protocol.FileBeginMeta) (out []byte, size int64, err error) {
	sid := c.nextStreamID.Add(1)
	// Frames that find no room are dropped, so there is room for the largest file with its begin and end frames.
	fs := &pendingFileStream{ch: make(chan protocol.FileTransferFrame, protocol.MaxFileDownloadBytes/protocol.FileTransferChunkSize+2)}
	c.mu.Lock()
	c.fileStreams[sid] = fs
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.fileStreams, sid)
		c.mu.Unlock()
	}()

	begin.Direction = "download"
	meta, err := jsonMarshal(&begin)
	if err != nil {
		return nil, 0, err
	}
	if err := c.writeRaw(ctx, websocket.MessageBinary, protocol.EncodeFileTransferFrame(protocol.FileOpBegin, sid, meta)); err != nil {
		return nil, 0, err
	}
	for {
		select {
		case frame, ok := <-fs.ch:
			if !ok {
				return nil, 0, ErrDownloadLost
			}
			switch frame.Opcode {
			case protocol.FileOpBegin:
				if out == nil && len(frame.Payload) > 0 {
					var bm protocol.FileBeginMeta
					if jsonUnmarshal(frame.Payload, &bm) == nil {
						size = bm.Size
						room := size
						if begin.Length > 0 {
							room = min(size, begin.Length)
						}
						if room > 0 && room <= protocol.MaxFileDownloadBytes {
							out = make([]byte, 0, int(room))
						}
					}
				}
			case protocol.FileOpError:
				return nil, 0, errors.New(string(frame.Payload))
			case protocol.FileOpChunk:
				out = append(out, frame.Payload...)
			case protocol.FileOpEnd:
				return out, size, nil
			}
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		}
	}
}

// Stash runs git stash push / pop / list in cwd.
func (c *Client) Stash(ctx context.Context, cwd, action, message string) (string, error) {
	var resp struct {
		Output string `json:"output"`
	}
	err := c.Call(ctx, protocol.MsgCheckoutStashReq, map[string]string{
		"cwd":     cwd,
		"action":  action,
		"message": message,
	}, &resp)
	return resp.Output, err
}

// ScheduleRuns fetches recent run history for a schedule.
func (c *Client) ScheduleRuns(ctx context.Context, scheduleID string, limit int) ([]protocol.ScheduleRun, error) {
	var out []protocol.ScheduleRun
	err := c.Call(ctx, protocol.MsgScheduleLogsReq, map[string]any{
		"scheduleId": scheduleID,
		"limit":      limit,
	}, &out)
	return out, err
}

func (t *TerminalConn) Close() error {
	t.client.mu.Lock()
	if cur, ok := t.client.termSlots[t.Info.Slot]; ok && cur == t {
		delete(t.client.termSlots, t.Info.Slot)
		t.client.termSlotFast[t.Info.Slot].Store(nil)
	}
	t.closeLocal()
	t.client.mu.Unlock()
	return nil
}

// --- Scripts ---

// ListScripts lists a workspace's scripts. configErr says what is wrong with its kaji.yaml, in which case only the scripts still running are listed.
func (c *Client) ListScripts(ctx context.Context, workspaceID, cwd string) (list []protocol.ScriptStatus, configErr string, err error) {
	resp, err := c.roundTrip(ctx, protocol.MsgScriptListReq, map[string]string{"workspaceId": workspaceID, "cwd": cwd})
	if err != nil {
		return nil, "", err
	}
	if len(resp.Data) > 0 {
		err = jsonUnmarshal(resp.Data, &list)
	}
	return list, resp.Error, err
}

// RunningScripts lists the scripts that run in every workspace, without their output. An older daemon, which cannot say, gives none.
func (c *Client) RunningScripts(ctx context.Context) ([]protocol.ScriptStatus, error) {
	if !c.ServerInfo().Features.RunningScripts {
		return nil, nil
	}
	var out []protocol.ScriptStatus
	return out, c.Call(ctx, protocol.MsgScriptRunningReq, nil, &out)
}

// ScriptOutput reads what a script's current or last run wrote from req.Offset on.
func (c *Client) ScriptOutput(ctx context.Context, req protocol.ScriptOutputRequest) (protocol.ScriptOutputResponse, error) {
	var out protocol.ScriptOutputResponse
	if !c.ServerInfo().Features.ScriptOutput {
		return out, errors.New("this daemon cannot follow the output of a script; update it")
	}
	return out, c.Call(ctx, protocol.MsgScriptOutputReq, req, &out)
}

func (c *Client) StartScript(ctx context.Context, workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error) {
	var out protocol.ScriptStatus
	return out, c.Call(ctx, protocol.MsgScriptStartReq, map[string]string{"workspaceId": workspaceID, "cwd": cwd, "scriptId": scriptID}, &out)
}

// StopScriptRun stops only the instance whose log is displayed.
func (c *Client) StopScriptRun(ctx context.Context, st protocol.ScriptStatus) error {
	if !c.ServerInfo().Features.ScriptRunTarget || st.StartedAt == nil {
		return errors.New("this daemon cannot target a specific script run")
	}
	return c.Call(ctx, protocol.MsgScriptStopReq, map[string]any{"workspaceId": st.WorkspaceID, "cwd": st.Cwd, "scriptId": st.ScriptID, "startedAt": st.StartedAt}, nil)
}

// StopScript stops a script of a workspace, or of the directory cwd when that is no workspace.
func (c *Client) StopScript(ctx context.Context, workspaceID, cwd, scriptID string) error {
	return c.Call(ctx, protocol.MsgScriptStopReq, map[string]string{"workspaceId": workspaceID, "cwd": cwd, "scriptId": scriptID}, nil)
}

// --- Schedules ---

func (c *Client) ListSchedules(ctx context.Context) ([]protocol.Schedule, error) {
	var out []protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleListReq, nil, &out)
}

func (c *Client) CreateSchedule(ctx context.Context, sc protocol.Schedule) (protocol.Schedule, error) {
	var out protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleCreateReq, sc, &out)
}

func (c *Client) UpdateSchedule(ctx context.Context, sc protocol.Schedule) (protocol.Schedule, error) {
	var out protocol.Schedule
	return out, c.Call(ctx, protocol.MsgScheduleUpdateReq, sc, &out)
}

func (c *Client) DeleteSchedule(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgScheduleDeleteReq, map[string]string{"scheduleId": id}, nil)
}

func (c *Client) RunScheduleOnce(ctx context.Context, id string) (protocol.ScheduleRun, error) {
	var out protocol.ScheduleRun
	return out, c.Call(ctx, protocol.MsgScheduleRunOnceReq, map[string]string{"scheduleId": id}, &out)
}

func (c *Client) ScheduleLogs(ctx context.Context, id string, limit int) ([]protocol.ScheduleRun, error) {
	var out []protocol.ScheduleRun
	return out, c.Call(ctx, protocol.MsgScheduleLogsReq, map[string]any{"scheduleId": id, "limit": limit}, &out)
}

// --- Plugins ---

func (c *Client) ListPlugins(ctx context.Context) ([]protocol.PluginManifest, error) {
	var out []protocol.PluginManifest
	return out, c.Call(ctx, protocol.MsgPluginListReq, nil, &out)
}

func (c *Client) InstallPluginDir(ctx context.Context, path string) (protocol.PluginManifest, error) {
	var out protocol.PluginManifest
	return out, c.Call(ctx, protocol.MsgPluginInstallReq, map[string]string{"path": path}, &out)
}

func (c *Client) TogglePlugin(ctx context.Context, id string, enabled bool) (protocol.PluginManifest, error) {
	var out protocol.PluginManifest
	return out, c.Call(ctx, protocol.MsgPluginToggleReq, map[string]any{"pluginId": id, "enabled": enabled}, &out)
}

func (c *Client) RemovePlugin(ctx context.Context, id string) error {
	return c.Call(ctx, protocol.MsgPluginRemoveReq, map[string]string{"pluginId": id}, nil)
}

// --- Daemon ---

func (c *Client) DaemonStatus(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	return out, c.Call(ctx, protocol.MsgDaemonStatusReq, nil, &out)
}

func (c *Client) GetDaemonConfig(ctx context.Context) (protocol.DaemonConfig, error) {
	var out protocol.DaemonConfig
	return out, c.Call(ctx, protocol.MsgDaemonConfigGetReq, nil, &out)
}

func (c *Client) SetDaemonConfig(ctx context.Context, cfg protocol.DaemonConfig) (protocol.DaemonConfig, error) {
	var out protocol.DaemonConfig
	return out, c.Call(ctx, protocol.MsgDaemonConfigSetReq, cfg, &out)
}

func (c *Client) Tailnet(ctx context.Context, req protocol.TailnetRequest) (protocol.TailnetStatus, error) {
	var out protocol.TailnetStatus
	return out, c.Call(ctx, protocol.MsgTailnetReq, req, &out)
}

func (c *Client) GetPairingOffer(ctx context.Context) (protocol.PairingOffer, error) {
	var out protocol.PairingOffer
	return out, c.Call(ctx, protocol.MsgDaemonPairingReq, nil, &out)
}

var errRulesUnsupported = errors.New("update the daemon to use task rules")
