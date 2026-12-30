package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// LaunchArena spins up N isolated Git worktrees + concurrent sessions for one prompt.
func (c *Client) LaunchArena(ctx context.Context, req protocol.ArenaLaunchRequest) (protocol.ArenaLaunchResponse, error) {
	var out protocol.ArenaLaunchResponse
	if len(req.Rules) > 0 && !c.ServerInfo().Features.TaskRules {
		return out, errRulesUnsupported
	}
	err := c.Call(ctx, protocol.MsgArenaLaunchReq, req, &out)
	return out, err
}

// AdoptArenaWinner merges the winning worktree branch back into the base repo and optionally archives losers.
func (c *Client) AdoptArenaWinner(ctx context.Context, winnerWorkspaceID string, archiveLosers bool) (protocol.ArenaAdoptResponse, error) {
	var out protocol.ArenaAdoptResponse
	err := c.Call(ctx, protocol.MsgArenaAdoptReq, protocol.ArenaAdoptRequest{
		WinnerWorkspaceID: winnerWorkspaceID,
		ArchiveLosers:     archiveLosers,
	}, &out)
	return out, err
}

// RunArenaCheck runs an arena entry's check again; the workspace update tells its outcome.
func (c *Client) RunArenaCheck(ctx context.Context, workspaceID string) error {
	return c.Call(ctx, protocol.MsgArenaCheckReq, protocol.ArenaCheckRequest{WorkspaceID: workspaceID}, nil)
}

// ArenaStandings says how the agents did in the decided arenas of a project, or of all projects with an empty id.
func (c *Client) ArenaStandings(ctx context.Context, projectID string) ([]protocol.ArenaStanding, error) {
	var out []protocol.ArenaStanding
	return out, c.Call(ctx, protocol.MsgArenaStandingsReq, protocol.ArenaStandingsRequest{ProjectID: projectID}, &out)
}
