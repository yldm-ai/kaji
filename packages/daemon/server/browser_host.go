package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browsertools"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// daemonBrowserTools adapts the broker and the daemon's browser tools setting to the MCP tools.
type daemonBrowserTools struct{ d *Daemon }

func (t daemonBrowserTools) Enabled() bool { return t.d.cfgMgr.Config().BrowserTools }

func (t daemonBrowserTools) ListHosts() []protocol.BrowserHostTarget {
	return t.d.browserTools.ListHosts()
}

func (t daemonBrowserTools) ListSpareHosts() []protocol.BrowserHostTarget {
	return t.d.browserTools.ListSpareHosts()
}

func (t daemonBrowserTools) Execute(ctx context.Context, in browsertools.ExecuteInput) protocol.BrowserAutomationResponse {
	return t.d.browserTools.Execute(ctx, in)
}

// handleBrowserHostRPC serves browser host registration and automation responses from UI clients.
func (d *Daemon) handleBrowserHostRPC(_ context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgBrowserHostRegisterReq:
		var reg protocol.BrowserHostRegistration
		if err := json.Unmarshal(sm.Data, &reg); err != nil {
			d.sendSessionReply(client, protocol.MsgBrowserHostRegisterResp, sm.RequestID, nil, err)
			return true
		}
		if strings.TrimSpace(reg.HostKind) == "" || len(reg.SupportedCommands) == 0 {
			d.sendSessionReply(client, protocol.MsgBrowserHostRegisterResp, sm.RequestID, nil, errors.New("browser host registration needs hostKind and supportedCommands"))
			return true
		}
		if r := []rune(reg.Label); len(r) > 160 {
			reg.Label = string(r[:160])
		}
		target, unregister := d.browserTools.Register(browsertools.HostClient{
			ConnectionID:      client.id,
			HostKind:          reg.HostKind,
			Label:             reg.Label,
			InstanceID:        reg.InstanceID,
			SupportedCommands: reg.SupportedCommands,
			Send: func(req protocol.BrowserAutomationRequest) error {
				return d.sendSessionEvent(client, protocol.MsgBrowserAutomationExecuteEvent, req)
			},
		})
		if !client.onClose("browser-host:"+target.BrowserHostID, unregister) {
			return true
		}
		d.sendSessionReply(client, protocol.MsgBrowserHostRegisterResp, sm.RequestID, protocol.BrowserHostRegisterResponse{BrowserHostID: target.BrowserHostID}, nil)
		return true

	case protocol.MsgBrowserAutomationResultReq:
		var resp protocol.BrowserAutomationResponse
		if err := json.Unmarshal(sm.Data, &resp); err != nil {
			d.sendSessionReply(client, protocol.MsgBrowserAutomationResultResp, sm.RequestID, nil, err)
			return true
		}
		accepted := d.browserTools.Receive(resp, client.id)
		d.sendSessionReply(client, protocol.MsgBrowserAutomationResultResp, sm.RequestID, map[string]bool{"accepted": accepted}, nil)
		return true

	case protocol.MsgBrowserResultReq:
		var res protocol.BrowserCommandResult
		_ = unmarshalWireJSON(sm.Data, &res)
		d.resolveBrowserCommand(res)
		d.sendSessionReply(client, protocol.MsgBrowserResultResp, sm.RequestID, rawJSONOKTrue, nil)
		return true
	}
	return false
}

// sendSessionEvent pushes one session event to a single client.
func (d *Daemon) sendSessionEvent(client *wsClient, eventType string, data any) error {
	raw, err := protocol.MarshalSessionPayload(data)
	if err != nil {
		return err
	}
	smBytes, err := json.Marshal(protocol.SessionMessage{Type: eventType, Data: raw})
	if err != nil {
		return err
	}
	envBytes, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	if err != nil {
		return err
	}
	client.mu.Lock()
	closed := client.closed
	client.mu.Unlock()
	if closed {
		return errors.New("browser host connection is closed")
	}
	client.enqueue(websocket.MessageText, envBytes)
	return nil
}

// ExecuteBrowserTool runs one browser_* command through the broker as a session tool call would, regardless of the browserTools setting.
func (d *Daemon) ExecuteBrowserTool(ctx context.Context, in browsertools.ExecuteInput) protocol.BrowserAutomationResponse {
	return d.browserTools.Execute(ctx, in)
}

// ExecuteBrowserCommand dispatches a browser automation command to connected UI clients
// hosting a live NSGo WebView and waits for the result.
func (d *Daemon) ExecuteBrowserCommand(ctx context.Context, cmd protocol.BrowserCommand) (protocol.BrowserCommandResult, error) {
	if cmd.ID == "" {
		cmd.ID = "br-" + uuid.NewString()[:8]
	}
	ch := make(chan protocol.BrowserCommandResult, 1)
	d.browserMu.Lock()
	if d.browserWaiters == nil {
		d.browserWaiters = make(map[string]chan protocol.BrowserCommandResult)
	}
	d.browserWaiters[cmd.ID] = ch
	d.browserMu.Unlock()
	defer func() {
		d.browserMu.Lock()
		delete(d.browserWaiters, cmd.ID)
		d.browserMu.Unlock()
	}()

	d.broadcastSessionEvent(protocol.MsgBrowserCommandEvent, cmd)
	select {
	case res := <-ch:
		if !res.OK && res.Error != "" {
			return res, errors.New(res.Error)
		}
		return res, nil
	case <-ctx.Done():
		return protocol.BrowserCommandResult{}, ctx.Err()
	case <-time.After(12 * time.Second):
		return protocol.BrowserCommandResult{}, fmt.Errorf("browser command %q timed out (no active UI browser pane responded)", cmd.Action)
	}
}

func (d *Daemon) resolveBrowserCommand(res protocol.BrowserCommandResult) {
	d.browserMu.Lock()
	ch := d.browserWaiters[res.ID]
	d.browserMu.Unlock()
	if ch != nil {
		select {
		case ch <- res:
		default:
		}
	}
}
