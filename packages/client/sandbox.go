package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// PrepareSandbox asks the daemon whether it may run commands for a repository, and which commits of it are there.
func (c *Client) PrepareSandbox(ctx context.Context, req protocol.SandboxPrepareRequest) (protocol.SandboxPrepareResponse, error) {
	var out protocol.SandboxPrepareResponse
	return out, c.Call(ctx, protocol.MsgSandboxPrepareReq, req, &out)
}

// StartSandbox starts a command on uploaded files. It can be sent again under the same ID.
func (c *Client) StartSandbox(ctx context.Context, req protocol.SandboxStartRequest) (protocol.SandboxStartResponse, error) {
	var out protocol.SandboxStartResponse
	return out, c.Call(ctx, protocol.MsgSandboxStartReq, req, &out)
}

// ReadSandbox returns output of a command from an offset on.
func (c *Client) ReadSandbox(ctx context.Context, req protocol.SandboxReadRequest) (protocol.SandboxReadResponse, error) {
	var out protocol.SandboxReadResponse
	return out, c.Call(ctx, protocol.MsgSandboxReadReq, req, &out)
}

// StopSandbox ends a command and everything that it started.
func (c *Client) StopSandbox(ctx context.Context, id string) (protocol.SandboxJob, error) {
	var out protocol.SandboxJob
	return out, c.Call(ctx, protocol.MsgSandboxStopReq, protocol.SandboxStopRequest{ID: id}, &out)
}

// ListSandbox lists the commands that the daemon ran for other hosts, the newest first.
func (c *Client) ListSandbox(ctx context.Context) ([]protocol.SandboxJob, error) {
	var out []protocol.SandboxJob
	return out, c.Call(ctx, protocol.MsgSandboxListReq, nil, &out)
}
