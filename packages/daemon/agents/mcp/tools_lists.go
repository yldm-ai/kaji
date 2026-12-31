//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// serverAll is the server_id with which a list covers every host.
	serverAll = "all"
	// listRows is how many rows a list shows unless the caller asks for more, up to listRowsMost: every row stays in the context of the caller and is paid for again with each of its requests.
	listRows     = 30
	listRowsMost = 200
	// listHostTimeout bounds how long a list over all hosts waits for one of them.
	listHostTimeout = 8 * time.Second
)

// sessionRow is a session in a list: what one needs to tell sessions apart and to see which of them work or wait. get_session_status has the rest. What a session asks permission for is left out, because it can hold the contents of files.
type sessionRow struct {
	SessionID string                 `json:"sessionId"`
	Title     string                 `json:"title"`
	Status    protocol.SessionStatus `json:"status"`
	// WaitsFor says why a session does not go on: approval, answer or usage limit.
	WaitsFor string `json:"waitsFor,omitempty"`
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	// Host and ServerID name the host in a list over all of them.
	Host               string `json:"host,omitempty"`
	ServerID           string `json:"serverId,omitempty"`
	Cwd                string `json:"cwd"`
	WorkspaceID        string `json:"workspaceId,omitempty"`
	ParentSessionID    string `json:"parentSessionId,omitempty"`
	Archived           bool   `json:"archived,omitempty"`
	QueuedMessages     int    `json:"queuedMessages,omitempty"`
	AwaitingQuestionID string `json:"awaitingQuestionId,omitempty"`
	AwaitingLock       string `json:"awaitingLock,omitempty"`
	UpdatedAt          string `json:"updatedAt"`
}

type sessionList struct {
	Sessions []sessionRow `json:"sessions"`
	// More is how many sessions match besides those shown.
	More int `json:"more,omitempty"`
	// Unreachable are the hosts whose sessions are missing here.
	Unreachable []unreachableHost `json:"unreachable,omitempty"`
}

type unreachableHost struct {
	Host     string `json:"host"`
	ServerID string `json:"serverId,omitempty"`
	Reason   string `json:"reason"`
}

func rowOf(a protocol.SessionSnapshot) sessionRow {
	r := sessionRow{
		SessionID: a.ID, Title: a.Title, Status: a.Status, Provider: a.Provider, Model: a.Model, Cwd: a.Cwd, WorkspaceID: a.WorkspaceID,
		ParentSessionID: a.ParentSessionID, Archived: a.Archived, QueuedMessages: len(a.QueuedMessages), UpdatedAt: a.UpdatedAt.UTC().Format(time.RFC3339),
	}
	switch {
	case len(a.PendingQuestions) > 0:
		r.WaitsFor = "answer"
	case protocol.SessionNeedsInput(a):
		r.WaitsFor = "approval"
	case a.UsageLimit != nil:
		r.WaitsFor = "usage limit"
	}
	return r
}

// hasStatus reports whether a session belongs in a list of status, which is one of running, waiting, idle and error, or empty for all.
func hasStatus(r sessionRow, status string) bool {
	runs := r.Status == protocol.SessionStatusRunning || r.Status == protocol.SessionStatusInitializing
	switch status {
	case "":
		return true
	case "running":
		return runs
	case "waiting":
		return r.WaitsFor != ""
	case "idle":
		return !runs && r.Status != protocol.SessionStatusError
	}
	return string(r.Status) == status
}

// listSessions is what list_sessions answers.
func (s *Server) listSessions(ctx context.Context, in listSessionsInput) (sessionList, error) {
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if !slices.Contains([]string{"", "running", "waiting", "idle", "error"}, status) {
		return sessionList{}, fmt.Errorf("unknown status %q: use running, waiting, idle or error", in.Status)
	}
	req := map[string]any{"workspaceId": in.WorkspaceID, "includeArchived": in.IncludeArchived}
	var rows []sessionRow
	var out sessionList
	add := func(host, serverID string, list []protocol.SessionSnapshot) {
		for _, a := range list {
			r := rowOf(a)
			r.Host, r.ServerID = host, serverID
			rows = append(rows, r)
		}
	}
	all := in.ServerID == serverAll
	if all || s.remote.isLocal(in.ServerID) {
		for _, a := range s.sessions.List(in.WorkspaceID, in.IncludeArchived) {
			r, awaits := rowOf(a), s.summarizeAwaiting(a)
			r.AwaitingQuestionID, r.AwaitingLock = awaits.AwaitingQuestionID, awaits.AwaitingLock
			if all {
				r.Host = "this host"
			}
			rows = append(rows, r)
		}
	} else {
		var list []protocol.SessionSnapshot
		if err := s.remote.get().Call(ctx, in.ServerID, protocol.MsgFetchSessionsReq, req, &list); err != nil {
			return out, err
		}
		add("", "", list)
	}
	if h := s.remote.get(); all && h != nil {
		hosts, err := h.AllHosts(ctx)
		if err != nil {
			return out, err
		}
		lists, errs := make([][]protocol.SessionSnapshot, len(hosts)), make([]error, len(hosts))
		var wg sync.WaitGroup
		for i, host := range hosts {
			if host.Status != "online" {
				continue
			}
			wg.Go(func() {
				cctx, cancel := context.WithTimeout(ctx, listHostTimeout)
				defer cancel()
				errs[i] = h.Call(cctx, cmp.Or(host.ServerID, host.ID), protocol.MsgFetchSessionsReq, req, &lists[i])
			})
		}
		wg.Wait()
		for i, host := range hosts {
			switch {
			case host.Status != "online":
				out.Unreachable = append(out.Unreachable, unreachableHost{host.Name, host.ServerID, cmp.Or(host.Status, "offline")})
			case errs[i] != nil:
				out.Unreachable = append(out.Unreachable, unreachableHost{host.Name, host.ServerID, errs[i].Error()})
			default:
				add(host.Name, cmp.Or(host.ServerID, host.ID), lists[i])
			}
		}
	}
	rows = slices.DeleteFunc(rows, func(r sessionRow) bool { return !hasStatus(r, status) })
	// What waits for somebody first, then what works, then the newest.
	rank := func(r sessionRow) int {
		switch {
		case r.WaitsFor != "":
			return 0
		case hasStatus(r, "running"):
			return 1
		}
		return 2
	}
	slices.SortStableFunc(rows, func(a, b sessionRow) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(b.UpdatedAt, a.UpdatedAt))
	})
	out.Sessions, out.More = firstRows(rows, in.Limit)
	return out, nil
}

// firstRows cuts a list to limit rows, or to listRows when that is not set, and counts the others.
func firstRows[T any](rows []T, limit int) ([]T, int) {
	if limit <= 0 {
		limit = listRows
	}
	n := min(len(rows), limit, listRowsMost)
	return append([]T{}, rows[:n]...), len(rows) - n
}

// workspaceRow is a workspace in a list. Its environment is left out, because it can hold secrets.
type workspaceRow struct {
	ID                string                        `json:"id"`
	Title             string                        `json:"title"`
	ProjectID         string                        `json:"projectId,omitempty"`
	Cwd               string                        `json:"cwd"`
	Kind              protocol.WorkspaceKind        `json:"kind"`
	Branch            string                        `json:"branch,omitempty"`
	BoardStatus       protocol.WorkspaceBoardStatus `json:"boardStatus,omitempty"`
	Comment           string                        `json:"comment,omitempty"`
	ParentWorkspaceID string                        `json:"parentWorkspaceId,omitempty"`
	Archived          bool                          `json:"archived,omitempty"`
	UpdatedAt         string                        `json:"updatedAt"`
}

type workspaceList struct {
	Workspaces []workspaceRow `json:"workspaces"`
	// More is how many workspaces there are besides those shown.
	More int `json:"more,omitempty"`
}

// listWorkspaces is what list_workspaces answers.
func (s *Server) listWorkspaces(ctx context.Context, in listWorkspacesInput) (out workspaceList, err error) {
	var list []protocol.Workspace
	if s.remote.isLocal(in.ServerID) {
		list, err = s.st.ListWorkspaces(in.IncludeArchived)
	} else {
		err = s.remote.get().Call(ctx, in.ServerID, protocol.MsgFetchWorkspacesReq, map[string]any{"includeArchived": in.IncludeArchived}, &list)
	}
	if err != nil {
		return out, err
	}
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b protocol.Workspace) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	list, out.More = firstRows(list, in.Limit)
	out.Workspaces = make([]workspaceRow, len(list))
	for i, w := range list {
		out.Workspaces[i] = workspaceRow{
			ID: w.ID, Title: w.Title, ProjectID: w.ProjectID, Cwd: w.Cwd, Kind: w.Kind, Branch: w.Branch, BoardStatus: w.BoardStatus, Comment: w.Comment,
			ParentWorkspaceID: w.ParentWorkspaceID, Archived: w.Archived, UpdatedAt: w.UpdatedAt.UTC().Format(time.RFC3339),
		}
	}
	return out, nil
}

// rowsResult writes a list without indentation, which would be a third of it.
func rowsResult(v any) *sdkmcp.CallToolResult {
	b, _ := json.Marshal(v)
	return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: string(b)}}}
}

type limitedCallerKey struct{}

// CallerIsLimited reports whether a call of a tool comes from a session that has less than the owner's rights. Such a session reaches only the hosts that this daemon connects to itself, as before the others were listed.
func CallerIsLimited(ctx context.Context) bool { return ctx.Value(limitedCallerKey{}) != nil }
