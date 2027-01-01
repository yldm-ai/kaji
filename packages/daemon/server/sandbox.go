//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/sandbox"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startSandbox takes up the commands that run here for other hosts.
func (d *Daemon) startSandbox() {
	var err error
	d.sandbox, err = sandbox.New(sandbox.Options{
		Dir: filepath.Join(d.cfgMgr.HomeDir(), "sandbox"), Home: d.opts.SandboxHome, Log: d.logger(),
		Seed: func(ctx context.Context, remoteURL string) string {
			p, err := d.findMoveProject(ctx, remoteURL)
			if err != nil || p == nil {
				return ""
			}
			return p.Path
		},
		Bundle: func(id string) string { return filepath.Join(d.moveStagingDir(id), protocol.SandboxPartBundle) },
	})
	if err != nil {
		d.logger().Error("this host runs no commands for others", "error", err)
	}
}

// handleSandboxRPC serves sandbox.*. The requests wait for Git or for output, so they run off the client's read loop.
func (d *Daemon) handleSandboxRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	serve := func(respType string, req any, fn func() (any, error)) {
		if req != nil {
			if err := json.Unmarshal(sm.Data, req); err != nil {
				d.sendSessionReply(client, respType, sm.RequestID, nil, err)
				return
			}
		}
		if d.sandbox == nil {
			d.sendSessionReply(client, respType, sm.RequestID, nil, errors.New("the commands of this host could not be read at its start; see the log of its daemon"))
			return
		}
		go func() {
			data, err := fn()
			d.sendSessionReply(client, respType, sm.RequestID, data, err)
		}()
	}
	switch sm.Type {
	case protocol.MsgSandboxPrepareReq:
		var req protocol.SandboxPrepareRequest
		serve(protocol.MsgSandboxPrepareResp, &req, func() (any, error) { return d.sandbox.Prepare(ctx, req) })
	case protocol.MsgSandboxStartReq:
		var req protocol.SandboxStartRequest
		serve(protocol.MsgSandboxStartResp, &req, func() (any, error) {
			// A command would outlive a restart, but the owner of a cloud node holds work the same way before it destroys the machine.
			if d.restartHeld() {
				return protocol.SandboxStartResponse{Held: true}, nil
			}
			job, err := d.sandbox.Start(req)
			return protocol.SandboxStartResponse{Job: &job}, err
		})
	case protocol.MsgSandboxReadReq:
		var req protocol.SandboxReadRequest
		serve(protocol.MsgSandboxReadResp, &req, func() (any, error) { return d.sandbox.Read(ctx, req) })
	case protocol.MsgSandboxStopReq:
		var req protocol.SandboxStopRequest
		serve(protocol.MsgSandboxStopResp, &req, func() (any, error) { return d.sandbox.Stop(req.ID) })
	case protocol.MsgSandboxListReq:
		serve(protocol.MsgSandboxListResp, nil, func() (any, error) { return d.sandbox.List(), nil })
	default:
		return false
	}
	return true
}
