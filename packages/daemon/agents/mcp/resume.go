//go:build !js

package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// MCP sessions live in the memory of the daemon, while the agents that hold them outlive it (see packages/daemon/agents/agentworker). The protocol has an agent start a new session when the server does not know its own any more. Not every client does: agy fails each call of Kaji's tools from then on, so its session can neither report nor open a pull request. The daemon therefore goes on with the session under the same ID.
//
// Note: .agents/notes/implemented/bug-fix/2026-12-27-waiting-sessions-get-their-answers.md

const (
	mcpSessionHeader = "Mcp-Session-Id"
	mcpVersionHeader = "Mcp-Protocol-Version"
	// mcpVersionUnsaid is what the protocol has a server assume when a client does not name its version.
	mcpVersionUnsaid = "2025-03-26"
)

// mcpSessionID is what the daemon gives out as an ID.
var mcpSessionID = regexp.MustCompile(`^[A-Z2-7]{26,64}$`)

type resumedKey struct{}

func resumedMCPSession(ctx context.Context) string {
	id, _ := ctx.Value(resumedKey{}).(string)
	return id
}

// maxResumedSessionsPerCaller bounds how many synthetic MCP sessions one in-daemon caller may recreate, so forged Mcp-Session-Id headers cannot exhaust daemon memory.
const maxResumedSessionsPerCaller = 8

// resumeMCPSession starts the MCP session that r belongs to again when it is one of the daemon before. Only the sessions of this daemon get that, which have proved who they are; an outside client is told that its session is gone.
func (s *Server) resumeMCPSession(r *http.Request, owner string) {
	id := r.Header.Get(mcpSessionHeader)
	if CallerFrom(r.Context()) == "" || r.Method == http.MethodDelete || !mcpSessionID.MatchString(id) {
		return
	}
	if _, known := s.mcpSessions.Load(id); known {
		return
	}
	if _, known := s.sessionOwner(id); known {
		return
	}
	// The stream and a call can arrive at the same time.
	s.resumeMu.Lock()
	defer s.resumeMu.Unlock()
	if _, known := s.mcpSessions.Load(id); known {
		return
	}
	s.sessionOwnerMu.Lock()
	if _, known := s.sessionOwners[id]; known {
		s.sessionOwnerMu.Unlock()
		return
	}
	if s.resumedByOwner[owner] >= maxResumedSessionsPerCaller {
		s.sessionOwnerMu.Unlock()
		return
	}
	s.sessionOwnerMu.Unlock()
	version := r.Header.Get(mcpVersionHeader)
	if version == "" {
		version = mcpVersionUnsaid
	}
	send := func(ctx context.Context, sessionID string, msg map[string]any) {
		body, _ := json.Marshal(msg)
		req := r.Clone(ctx)
		req.Method, req.Body, req.ContentLength = http.MethodPost, io.NopCloser(strings.NewReader(string(body))), int64(len(body))
		req.Header = http.Header{"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}}
		if sessionID != "" {
			req.Header.Set(mcpSessionHeader, sessionID)
			req.Header.Set(mcpVersionHeader, version)
		}
		s.handler.ServeHTTP(&unreadResponse{header: http.Header{}}, req)
	}
	send(context.WithValue(r.Context(), resumedKey{}, id), "", map[string]any{"jsonrpc": "2.0", "id": "kaji-resume", "method": "initialize", "params": map[string]any{
		"protocolVersion": version, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "kaji-resumed", "version": "1"},
	}})
	send(r.Context(), id, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
	s.sessionOwnerMu.Lock()
	if s.sessionOwners == nil {
		s.sessionOwners = make(map[string]string)
	}
	if s.resumedByOwner == nil {
		s.resumedByOwner = make(map[string]int)
	}
	s.sessionOwners[id] = owner
	s.resumedByOwner[owner]++
	s.sessionOwnerMu.Unlock()
}

// unreadResponse takes the answers that the agent got from the daemon before.
type unreadResponse struct{ header http.Header }

func (w *unreadResponse) Header() http.Header         { return w.header }
func (w *unreadResponse) Write(p []byte) (int, error) { return len(p), nil }
func (w *unreadResponse) WriteHeader(int)             {}
func (w *unreadResponse) Flush()                      {}
