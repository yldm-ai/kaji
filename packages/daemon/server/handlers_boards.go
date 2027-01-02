//go:build !js

package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/automation/boards"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleBoardsRPC serves the Kanban boards that dispatch work: boards and their cards, starting a card in its own workspace and session, sending it back, accepting it and auto-run. Every change reaches all clients as a board.changed event.
func (d *Daemon) handleBoardsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	var (
		respType string
		out      any
		err      error
	)
	switch sm.Type {
	case protocol.MsgBoardListReq:
		respType = protocol.MsgBoardListResp
		var req protocol.BoardListRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			var list []protocol.Board
			list, err = d.boards.ListBoards(req.ProjectID)
			out = protocol.BoardListResponse{Boards: list}
		}
	case protocol.MsgBoardUpsertReq:
		respType = protocol.MsgBoardUpsertResp
		var req protocol.BoardUpsertRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.UpsertBoard(req.Board)
		}
	case protocol.MsgBoardDeleteReq:
		respType = protocol.MsgBoardDeleteResp
		var req protocol.BoardDeleteRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.boards.DeleteBoard(req.BoardID)
		}
	case protocol.MsgBoardCardListReq:
		respType = protocol.MsgBoardCardListResp
		var req protocol.BoardCardListRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			var b protocol.Board
			var cards []protocol.BoardCard
			if req.CardID != "" {
				b, cards, err = d.boards.BoardOf(req.CardID)
			} else {
				b, cards, err = d.boards.Cards(req.BoardID)
			}
			out = protocol.BoardCardListResponse{Board: b, Cards: cards}
		}
	case protocol.MsgBoardCardUpsertReq:
		respType = protocol.MsgBoardCardUpsertResp
		var req protocol.BoardCardUpsertRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			if req.Publication != nil {
				out, err = d.boards.EditPublication(req.Card.BoardID, req.Card.ID, *req.Publication)
			} else if req.Issue != nil {
				out, err = d.boards.AddIssueCard(ctx, req.Card, *req.Issue)
			} else {
				out, err = d.boards.UpsertCard(req.Card)
			}
		}
	case protocol.MsgBoardCardDeleteReq:
		respType = protocol.MsgBoardCardDeleteResp
		var req protocol.BoardCardDeleteRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = rawJSONOKTrue, d.boards.DeleteCard(req.CardID)
		}
	case protocol.MsgBoardCardMoveReq:
		respType = protocol.MsgBoardCardMoveResp
		var req protocol.BoardCardMoveRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.MoveCard(req)
		}
	case protocol.MsgBoardCardStartReq:
		respType = protocol.MsgBoardCardStartResp
		var req protocol.BoardCardStartRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.StartCard(context.WithoutCancel(ctx), req)
		}
	case protocol.MsgBoardCardSendBackReq:
		respType = protocol.MsgBoardCardSendBackResp
		var req protocol.BoardCardSendBackRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.SendBack(req)
		}
	case protocol.MsgBoardCardAcceptReq:
		respType = protocol.MsgBoardCardAcceptResp
		var req protocol.BoardCardAcceptRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.Accept(req)
		}
	case protocol.MsgBoardAutoRunSetReq:
		respType = protocol.MsgBoardAutoRunSetResp
		var req protocol.BoardAutoRunSetRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.SetAutoRun(req)
		}
	case protocol.MsgBoardProjectListReq:
		respType = protocol.MsgBoardProjectListResp
		var req protocol.BoardProjectListRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			var list []protocol.BoardProject
			list, err = d.boardProjects(ctx, req)
			out = protocol.BoardProjectListResponse{Projects: list}
		}
	case protocol.MsgBoardProjectSetReq:
		respType = protocol.MsgBoardProjectSetResp
		var req protocol.BoardProjectSetRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.SetProject(ctx, req)
		}
	case protocol.MsgBoardProjectSyncReq:
		respType = protocol.MsgBoardProjectSyncResp
		var req protocol.BoardProjectSyncRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.SyncProject(ctx, req.BoardID)
		}
	case protocol.MsgBoardProjectAddReq:
		respType = protocol.MsgBoardProjectAddResp
		var req protocol.BoardProjectAddRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.AddToProject(ctx, req.CardID)
		}
	case protocol.MsgBoardIssuesSetReq:
		respType = protocol.MsgBoardIssuesSetResp
		var req protocol.BoardIssuesSetRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.SetIssues(ctx, req)
		}
	case protocol.MsgBoardIssuesSyncReq:
		respType = protocol.MsgBoardIssuesSyncResp
		var req protocol.BoardIssuesSyncRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.SyncIssues(ctx, req.BoardID)
		}
	case protocol.MsgBoardIssueOpenReq:
		respType = protocol.MsgBoardIssueOpenResp
		var req protocol.BoardIssueOpenRequest
		if err = unmarshalWireJSON(sm.Data, &req); err == nil {
			out, err = d.boards.OpenIssue(ctx, req.CardID)
		}
	default:
		return false
	}
	if err != nil {
		d.sendSessionReply(client, respType, sm.RequestID, nil, err)
		return true
	}
	d.sendSessionReply(client, respType, sm.RequestID, out, nil)
	return true
}

// boardProjects lists the GitHub projects a board can be put in step with.
func (d *Daemon) boardProjects(ctx context.Context, req protocol.BoardProjectListRequest) ([]protocol.BoardProject, error) {
	b, ok, err := d.store.GetBoard(req.BoardID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("board %q not found", req.BoardID)
	}
	dir, err := boardOps{d: d}.dir(b)
	if err != nil {
		return nil, err
	}
	return d.git.GitHubProjects(ctx, dir, req.Owner)
}

// newBoardDispatcher builds the board dispatcher on the daemon's store and subsystems; Start in Daemon.Start runs its auto-run.
func (d *Daemon) newBoardDispatcher() *boards.Dispatcher {
	return boards.New(d.store, boardOps{d: d})
}

// boardOps adapts the daemon to the board dispatcher.
type boardOps struct{ d *Daemon }

var _ boards.Ops = boardOps{}

func (o boardOps) ProjectExists(projectID string) bool {
	_, ok, err := o.d.store.GetProject(projectID)
	return err == nil && ok
}

// StartWorkspace creates the card's workspace the way workspace.create does, as a worktree of the board's project when it is a git repository, then its session with the card's prompt and attachments. A workspace whose session cannot start is archived again, keeping its worktree.
func (o boardOps) StartWorkspace(ctx context.Context, b protocol.Board, c protocol.BoardCard, auto bool) error {
	proj, ok, err := o.d.store.GetProject(b.ProjectID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("project %q not found", b.ProjectID)
	}
	cfg := protocol.BoardCardSessionConfig(b, c, o.DefaultAgent(b.ProjectID))
	team, err := o.d.store.ProjectTeam(proj.ID)
	if err != nil {
		return err
	}
	// Without the bots the project works as one that has no team, as in the app.
	if team.ID != "" && o.d.cfgMgr.Config().Bots.EffectiveEnabled() {
		lead, err := o.d.bots.ProjectSession(protocol.PrimaryBotTarget, proj.ID)
		if err != nil {
			return err
		}
		// An explicit runtime selection stays local to the card. A board cannot grant the lead broader permissions.
		cfg.BotModelOverride = c.Provider != "" || b.Provider != "" || proj.Agent.Provider != "" || c.Model != "" || b.Model != "" || cfg.ThinkingOption != "" || cfg.Mode == "plan"
		if c.Provider == "" && b.Provider == "" && proj.Agent.Provider == "" {
			cfg.Provider = lead.Provider
			if cfg.Model == "" {
				cfg.Model = lead.Model
			}
		}
		applyBotOptions(&lead, cfg)
		lead.Title = cfg.Title
		cfg = lead
	}
	if auto {
		if cfg.Labels == nil {
			cfg.Labels = map[string]string{}
		}
		cfg.Labels[protocol.LabelAutomation] = protocol.AutomationByBoard
	}
	ws, err := o.d.provisionWorkspace(ctx, protocol.CreateWorkspaceRequest{
		ProjectID:      proj.ID,
		Cwd:            proj.Path,
		Title:          c.Title,
		CreateWorktree: proj.IsGitRepo,
		BaseBranch:     b.BaseBranch,
		FromIssue:      c.Issue,
	}, c.WorkspaceID)
	if err != nil {
		return err
	}
	// The setup of the worktree has started and may have written to the record.
	if saved, ok, err := o.d.store.UpdateWorkspace(ws.ID, func(cur *protocol.Workspace) bool {
		cur.BoardCardID, cur.BoardStatus = c.ID, protocol.BoardInProgress
		return true
	}); err == nil && ok {
		ws = saved
		o.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
	if _, err := o.d.sessions.Create(protocol.CreateSessionRequest{
		SessionID:   c.SessionID,
		WorkspaceID: ws.ID,
		Cwd:         ws.Cwd,
		Config:      cfg,
		Prompt:      protocol.BoardCardRunPrompt(c),
		Attachments: c.Attachments,
	}); err != nil {
		if _, aerr := o.d.archiveWorkspace(ws, false, false); aerr != nil {
			o.d.logger().Warn("archive card workspace after failed start", "workspace", ws.ID, "err", aerr)
		}
		return err
	}
	return nil
}

// IssuePrompt fills the issue prompt of the board's project, as a workspace started from the issue would be asked.
func (o boardOps) IssuePrompt(ctx context.Context, b protocol.Board, issue protocol.ForgeIssue) string {
	return worktree.RenderIssuePrompt(o.d.issuePromptTemplate(ctx, o.d.workspaceRequestDir(protocol.CreateWorkspaceRequest{ProjectID: b.ProjectID})), issue)
}

// dir is the folder of the board's project, whose repository says which GitHub gh talks to.
func (o boardOps) dir(b protocol.Board) (string, error) {
	proj, ok, err := o.d.store.GetProject(b.ProjectID)
	if err == nil && !ok {
		err = fmt.Errorf("project %q not found", b.ProjectID)
	}
	return proj.Path, err
}

func (o boardOps) ParseProject(ctx context.Context, b protocol.Board, ref string) (protocol.BoardProject, error) {
	dir, err := o.dir(b)
	if err != nil {
		return protocol.BoardProject{}, err
	}
	return o.d.git.ParseGitHubProject(ctx, dir, ref)
}

func (o boardOps) ReadProject(ctx context.Context, b protocol.Board, p protocol.BoardProject) (git.GitHubProject, error) {
	dir, err := o.dir(b)
	if err != nil {
		return git.GitHubProject{}, err
	}
	return o.d.git.ReadGitHubProject(ctx, dir, p)
}

func (o boardOps) SetItemStatus(ctx context.Context, b protocol.Board, p git.GitHubProject, itemID, optionID string) error {
	dir, err := o.dir(b)
	if err != nil {
		return err
	}
	return o.d.git.SetGitHubProjectStatus(ctx, dir, b.Project.Host, p, itemID, optionID)
}

// AddItem adds an issue of the project's GitHub as it is. Of any other card the project gets a draft, which leads to the issue of another tracker.
func (o boardOps) AddItem(ctx context.Context, b protocol.Board, p git.GitHubProject, c protocol.BoardCard) (string, error) {
	dir, err := o.dir(b)
	if err != nil {
		return "", err
	}
	if c.Issue != nil && strings.HasPrefix(c.Issue.URL, "https://"+b.Project.Host+"/") {
		return o.d.git.AddToGitHubProject(ctx, dir, b.Project.Host, p, c.Issue.URL, "", "")
	}
	body := c.Prompt
	if c.Issue != nil && c.Issue.URL != "" {
		body = c.Issue.URL + "\n\n" + body
	}
	return o.d.git.AddToGitHubProject(ctx, dir, b.Project.Host, p, "", c.Title, strings.TrimSpace(body))
}

func (o boardOps) ReadIssues(ctx context.Context, b protocol.Board, label string, since time.Time) (git.IssueFeed, error) {
	dir, err := o.dir(b)
	if err != nil {
		return git.IssueFeed{}, err
	}
	return o.d.git.ReadIssueFeed(ctx, dir, label, since)
}

func (o boardOps) NewestIssues(ctx context.Context, b protocol.Board) ([]git.FeedIssue, error) {
	dir, err := o.dir(b)
	if err != nil {
		return nil, err
	}
	return o.d.git.NewestIssues(ctx, dir)
}

func (o boardOps) ReadIssue(ctx context.Context, b protocol.Board, number int) (protocol.ForgeIssue, error) {
	dir, err := o.dir(b)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	return o.d.git.ReadIssue(ctx, dir, number)
}

func (o boardOps) OpenIssue(ctx context.Context, b protocol.Board, title, body, label string) (protocol.ForgeIssue, error) {
	dir, err := o.dir(b)
	if err != nil {
		return protocol.ForgeIssue{}, err
	}
	return o.d.git.OpenIssue(ctx, dir, title, body, label)
}

func (o boardOps) CloseIssue(ctx context.Context, b protocol.Board, number int) error {
	dir, err := o.dir(b)
	if err != nil {
		return err
	}
	return o.d.git.CloseIssue(ctx, dir, number)
}

func (o boardOps) Session(sessionID string) (protocol.SessionSnapshot, bool) {
	return o.d.sessions.Get(sessionID)
}

func (o boardOps) SessionGone(sessionID string) bool { return o.d.sessions.Gone(sessionID) }

func (o boardOps) SendMessage(sessionID, text string, attachments []protocol.SessionAttachment) error {
	_, err := o.d.sessions.SendMessage(protocol.SendSessionMessageRequest{SessionID: sessionID, Text: text, Attachments: attachments})
	return err
}

func (o boardOps) TurnReply(sessionID, turnID string) string {
	return o.d.sessions.TurnReply(sessionID, turnID)
}

func (o boardOps) ArchiveWorkspace(workspaceID string) error {
	ws, ok, err := o.d.store.GetWorkspace(workspaceID)
	if err != nil {
		return err
	}
	if !ok || ws.Archived {
		return nil
	}
	_, err = o.d.archiveWorkspace(ws, false, false)
	return err
}

func (o boardOps) MirrorWorkspaceStatus(workspaceID, cardID string, status protocol.WorkspaceBoardStatus) {
	saved, ok, err := o.d.store.UpdateWorkspace(workspaceID, func(ws *protocol.Workspace) bool {
		if ws.BoardCardID != cardID || ws.BoardStatus == status {
			return false
		}
		ws.BoardStatus = status
		return true
	})
	if err == nil && ok {
		o.d.broadcastSessionEvent(protocol.MsgWorkspaceUpdateEvent, saved)
	}
}

func (o boardOps) DefaultAgent(projectID string) protocol.ProjectAgent {
	if p, ok, err := o.d.store.GetProject(projectID); err == nil && ok && p.Agent.Provider != "" {
		return p.Agent
	}
	return protocol.ProjectAgent{Provider: o.d.cfgMgr.Config().DefaultProvider}
}

func (o boardOps) ProviderModes(providerID string) []protocol.SessionMode {
	p, ok := o.d.providers().Get(providerID)
	if !ok {
		return nil
	}
	return p.Snapshot(context.Background()).Modes
}

func (o boardOps) ScheduleCapReached() bool {
	rt := o.d.schedules.Runtime()
	return rt.MaxConcurrentRuns > 0 && rt.SlotsInUse >= rt.MaxConcurrentRuns
}

func (o boardOps) AutomationsStoppedUntil() time.Time { return o.d.sessions.AutomationsStoppedUntil() }

// ReviewFull has auto-run wait too while the backlog cannot be counted: it looks again within a minute.
func (o boardOps) ReviewFull(projectID string) bool {
	waiting, limit, err := o.d.reviewBacklog(context.Background(), o.d.workspaceRequestDir(protocol.CreateWorkspaceRequest{ProjectID: projectID}))
	if err != nil {
		o.d.logger().Warn("board: count the tasks in review", "project", projectID, "error", err)
		return true
	}
	return limit > 0 && waiting > limit
}

func (o boardOps) Changed(ev protocol.BoardChanged) {
	o.d.broadcastSessionEvent(protocol.MsgBoardChangedEvent, ev)
}
