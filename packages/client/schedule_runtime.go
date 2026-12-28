package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ScheduleRuntime returns the daemon's live schedule run state: runs holding slots, runs waiting for one and deferred schedules.
func (c *Client) ScheduleRuntime(ctx context.Context) (protocol.ScheduleRuntimeSnapshot, error) {
	var out protocol.ScheduleRuntimeSnapshot
	return out, c.Call(ctx, protocol.MsgScheduleRuntimeReq, nil, &out)
}

// ScheduleResults returns the latest runs of all schedules that have something to tell.
func (c *Client) ScheduleResults(ctx context.Context) (protocol.ScheduleResults, error) {
	var out protocol.ScheduleResults
	return out, c.Call(ctx, protocol.MsgScheduleResultsReq, nil, &out)
}
