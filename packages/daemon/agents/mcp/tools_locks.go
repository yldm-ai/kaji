//go:build !js

package mcp

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type acquireLockInput struct {
	Resource   string `json:"resource,omitempty" jsonschema:"Name of a shared resource such as desktop or port-5173; leave out to lock the repository or a device"`
	Device     string `json:"device,omitempty" jsonschema:"Name or serial of a test device, emulator, or simulator to lock exclusively across the fleet"`
	DeviceHost string `json:"deviceHost,omitempty" jsonschema:"Host name or server ID that owns the device (default the calling session's host)"`
	Cwd        string `json:"cwd,omitempty" jsonschema:"Folder in the repository to lock (default your working directory)"`
	Reason     string `json:"reason,omitempty" jsonschema:"What you need the lock for, shown to the sessions that wait and back to you when you get it"`
	NoWait     bool   `json:"noWait,omitempty" jsonschema:"Do not join the queue when another session holds the lock"`
	TTLSeconds int    `json:"ttlSeconds,omitempty" jsonschema:"Optional lease duration in seconds; renew before expiry with renew_lock"`
}

type releaseLockInput struct {
	Resource   string `json:"resource,omitempty" jsonschema:"Name of the resource; leave out for the repository or device"`
	Device     string `json:"device,omitempty" jsonschema:"Name or serial of the test device to release"`
	DeviceHost string `json:"deviceHost,omitempty" jsonschema:"Host name or server ID that owns the device (default the calling session's host)"`
	Cwd        string `json:"cwd,omitempty" jsonschema:"Folder in the repository (default your working directory)"`
}

type renewLockInput struct {
	Resource   string `json:"resource,omitempty" jsonschema:"Name of the resource; leave out for the repository or device"`
	Device     string `json:"device,omitempty" jsonschema:"Name or serial of the test device to renew"`
	DeviceHost string `json:"deviceHost,omitempty" jsonschema:"Host name or server ID that owns the device (default the calling session's host)"`
	Cwd        string `json:"cwd,omitempty" jsonschema:"Folder in the repository (default your working directory)"`
	Reason     string `json:"reason,omitempty" jsonschema:"Updated reason for holding the lock"`
	TTLSeconds int    `json:"ttlSeconds,omitempty" jsonschema:"New lease duration in seconds (default keeps the current lease duration)"`
}

func (s *Server) registerLockTools(c *catalog) {
	const g = protocol.KajiToolGroupOrchestration
	table := s.deps.Locks
	if table == nil {
		return
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "list_locks",
		Description: "List the active project, test-device, and resource locks across the hub (or this host), with who holds and waits for each.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in struct{}) (*sdkmcp.CallToolResult, any, error) {
		list, err := table.List(ctx)
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(list), nil, nil
	})
	if c.caller == "" {
		return
	}
	addTool(c, g, &sdkmcp.Tool{
		Name:        "acquire_lock",
		Description: "Take a lock respected across all sessions in the fleet. Lock the repository (all worktrees and clones sharing the same git remote share one global project lock) before merging into or pushing main or publishing a release; lock a test device (device + optional deviceHost) before running device/simulator tests; or lock a named resource. If another session holds it you join a queue: end your turn, and a message wakes you when the lock is yours. Do not poll.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in acquireLockInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := table.Acquire(ctx, protocol.SessionLockRequest{
			SessionID:  c.caller,
			Resource:   in.Resource,
			Device:     in.Device,
			DeviceHost: in.DeviceHost,
			Cwd:        in.Cwd,
			Reason:     in.Reason,
			NoWait:     in.NoWait,
			TTLSeconds: in.TTLSeconds,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
	addTool(c, g, &sdkmcp.Tool{
		Name:        "renew_lock",
		Description: "Extend the lease of a lock you currently hold and reset its idle timer.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in renewLockInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := table.Renew(ctx, protocol.SessionLockRequest{
			SessionID:  c.caller,
			Resource:   in.Resource,
			Device:     in.Device,
			DeviceHost: in.DeviceHost,
			Cwd:        in.Cwd,
			Reason:     in.Reason,
			TTLSeconds: in.TTLSeconds,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
	addTool(c, g, &sdkmcp.Tool{
		Name:        "release_lock",
		Description: "Give up a lock you hold, or your place in its queue. The next session in the queue gets it at once. Release as soon as the work it covers is done, also when that work failed.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in releaseLockInput) (*sdkmcp.CallToolResult, any, error) {
		res, err := table.Release(ctx, protocol.SessionLockRequest{
			SessionID:  c.caller,
			Resource:   in.Resource,
			Device:     in.Device,
			DeviceHost: in.DeviceHost,
			Cwd:        in.Cwd,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(res), nil, nil
	})
}
