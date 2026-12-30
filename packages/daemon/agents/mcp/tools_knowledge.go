//go:build !js

package mcp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type knowledgeListInput struct {
	Kind      string `json:"kind,omitempty" jsonschema:"Optional filter: experience, rule, or skill"`
	Scope     string `json:"scope,omitempty" jsonschema:"Optional filter: project, host, or global"`
	ProjectID string `json:"projectId,omitempty" jsonschema:"Optional project ID (defaults to caller session's project when omitted)"`
	Query     string `json:"query,omitempty" jsonschema:"Optional case-insensitive substring filter over key, title, summary and tags"`
	Tag       string `json:"tag,omitempty" jsonschema:"Optional exact tag filter"`
}

type knowledgeGetInput struct {
	ID        string `json:"id,omitempty" jsonschema:"Entry ID (preferred when known from knowledge_list or the session index)"`
	Kind      string `json:"kind,omitempty" jsonschema:"Entry kind (experience, rule, skill) when looking up by key"`
	Scope     string `json:"scope,omitempty" jsonschema:"Entry scope (project, host, global) when looking up by key"`
	ProjectID string `json:"projectId,omitempty" jsonschema:"Project ID when looking up a project-scoped entry by key"`
	Key       string `json:"key,omitempty" jsonschema:"Entry key when ID is not provided"`
}

type knowledgeSetInput struct {
	ID              string   `json:"id,omitempty" jsonschema:"Existing entry ID when updating"`
	Kind            string   `json:"kind" jsonschema:"Entry kind: experience, rule, or skill"`
	Scope           string   `json:"scope,omitempty" jsonschema:"Scope: project (default when in a project), host, or global"`
	ProjectID       string   `json:"projectId,omitempty" jsonschema:"Project ID for project-scoped entries (defaults to caller's project)"`
	Key             string   `json:"key" jsonschema:"Stable slug key unique within (kind, scope, projectId)"`
	Title           string   `json:"title,omitempty" jsonschema:"Short human-readable title (defaults to key)"`
	Summary         string   `json:"summary,omitempty" jsonschema:"One-line summary injected into the lightweight session index"`
	Body            string   `json:"body" jsonschema:"Full markdown content retrieved on demand via knowledge_get"`
	Tags            []string `json:"tags,omitempty" jsonschema:"Optional tags for filtering"`
	ExpectedVersion *int     `json:"expectedVersion,omitempty" jsonschema:"Optimistic lock version: pass 0 to create a new entry, or the current version from knowledge_get/knowledge_list to update"`
}

type knowledgeDeleteInput struct {
	ID              string `json:"id,omitempty" jsonschema:"Entry ID to delete"`
	Kind            string `json:"kind,omitempty" jsonschema:"Entry kind when deleting by key"`
	Scope           string `json:"scope,omitempty" jsonschema:"Entry scope when deleting by key"`
	ProjectID       string `json:"projectId,omitempty" jsonschema:"Project ID when deleting a project-scoped entry by key"`
	Key             string `json:"key,omitempty" jsonschema:"Entry key when ID is not provided"`
	ExpectedVersion *int   `json:"expectedVersion,omitempty" jsonschema:"Optimistic lock version: must match the current version to prevent deleting concurrent edits"`
}

func (s *Server) registerKnowledgeTools(c *catalog) {
	if s.st == nil {
		return
	}

	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "knowledge_list",
		Description: "List lightweight metadata summaries (id, kind, scope, key, title, summary, tags, version) of reusable knowledge entries (experiences, rules, skills) without loading full bodies. Use knowledge_get to fetch full content on demand.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in knowledgeListInput) (*sdkmcp.CallToolResult, any, error) {
		projectID := strings.TrimSpace(in.ProjectID)
		if projectID == "" && c.caller != "" {
			projectID = s.callerProjectID(c.caller)
		}
		entries, err := s.st.ListKnowledge(protocol.KnowledgeListRequest{
			Kind:      in.Kind,
			Scope:     in.Scope,
			ProjectID: projectID,
			Query:     in.Query,
			Tag:       in.Tag,
		})
		if err != nil {
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"entries": entries}), nil, nil
	})

	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "knowledge_get",
		Description: "Fetch the full body and current version of a single knowledge entry (experience, rule, or skill) by id or key.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in knowledgeGetInput) (*sdkmcp.CallToolResult, any, error) {
		projectID := strings.TrimSpace(in.ProjectID)
		if projectID == "" && c.caller != "" && (in.Scope == "" || strings.EqualFold(in.Scope, protocol.KnowledgeScopeProject)) {
			projectID = s.callerProjectID(c.caller)
		}
		entry, ok, err := s.st.GetKnowledge(protocol.KnowledgeGetRequest{
			ID:        in.ID,
			Kind:      in.Kind,
			Scope:     in.Scope,
			ProjectID: projectID,
			Key:       in.Key,
		})
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			return nil, nil, fmt.Errorf("knowledge entry not found")
		}
		return jsonTextResult(map[string]any{"entry": entry}), nil, nil
	})

	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "knowledge_set",
		Description: "Create or update a knowledge entry (experience, rule, or skill) with optimistic locking. Pass expectedVersion=0 to create a new entry, or the current version from knowledge_get/knowledge_list to update. On version conflict, returns conflict=true with the latest entry so you can merge and retry.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in knowledgeSetInput) (*sdkmcp.CallToolResult, any, error) {
		scope := strings.ToLower(strings.TrimSpace(in.Scope))
		projectID := strings.TrimSpace(in.ProjectID)
		if scope == "" {
			if projectID == "" && c.caller != "" {
				projectID = s.callerProjectID(c.caller)
			}
			if projectID != "" {
				scope = protocol.KnowledgeScopeProject
			} else {
				scope = protocol.KnowledgeScopeHost
			}
		} else if scope == protocol.KnowledgeScopeProject && projectID == "" && c.caller != "" {
			projectID = s.callerProjectID(c.caller)
		}
		p, _, err := c.livePrincipal()
		if err != nil {
			return nil, nil, err
		}
		if err := authorizeMCPKnowledgeWrite(p, scope); err != nil {
			return nil, nil, err
		}
		if in.ID != "" {
			if old, ok, err := s.st.GetKnowledge(protocol.KnowledgeGetRequest{ID: in.ID}); err != nil {
				return nil, nil, err
			} else if ok {
				if err := authorizeMCPKnowledgeWrite(p, old.Scope); err != nil {
					return nil, nil, err
				}
			}
		}
		if projectID != "" {
			if _, ok, err := s.st.GetProject(projectID); err != nil || !ok {
				return nil, nil, cmp.Or(err, fmt.Errorf("project %q not found", projectID))
			}
		}
		title, summary, body, tags := in.Title, in.Summary, in.Body, slices.Clone(in.Tags)
		if c.caller != "" && s.sessions != nil {
			title = s.sessions.RedactForSession(c.caller, title)
			summary = s.sessions.RedactForSession(c.caller, summary)
			body = s.sessions.RedactForSession(c.caller, body)
			for i := range tags {
				tags[i] = s.sessions.RedactForSession(c.caller, tags[i])
			}
		}
		entry := protocol.KnowledgeEntry{
			ID:        in.ID,
			Kind:      in.Kind,
			Scope:     scope,
			ProjectID: projectID,
			Key:       in.Key,
			Title:     title,
			Summary:   summary,
			Body:      body,
			Tags:      tags,
		}
		if p.ID != "" && p.ID != protocol.OwnerPrincipalID {
			entry.AuthorID = p.ID
			entry.Author = cmp.Or(p.Name, p.ID)
		}
		saved, err := s.st.SetKnowledge(entry, in.ExpectedVersion)
		if err != nil {
			var conflict *store.KnowledgeConflictError
			if errors.As(err, &conflict) {
				return jsonTextResult(map[string]any{
					"conflict":        true,
					"error":           conflict.Error(),
					"expectedVersion": conflict.ExpectedVersion,
					"currentVersion":  conflict.CurrentVersion,
					"current":         conflict.Current,
					"guidance":        "Reload the current entry, merge your changes, and call knowledge_set again with expectedVersion set to currentVersion.",
				}), nil, nil
			}
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"entry": saved}), nil, nil
	})

	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "knowledge_delete",
		Description: "Delete a knowledge entry by id or key with optimistic locking. Pass expectedVersion matching the current version so concurrent edits are not lost.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in knowledgeDeleteInput) (*sdkmcp.CallToolResult, any, error) {
		projectID := strings.TrimSpace(in.ProjectID)
		if projectID == "" && c.caller != "" && (in.Scope == "" || strings.EqualFold(in.Scope, protocol.KnowledgeScopeProject)) {
			projectID = s.callerProjectID(c.caller)
		}
		existing, ok, err := s.st.GetKnowledge(protocol.KnowledgeGetRequest{
			ID:        in.ID,
			Kind:      in.Kind,
			Scope:     in.Scope,
			ProjectID: projectID,
			Key:       in.Key,
		})
		if err != nil {
			return nil, nil, err
		}
		scope := strings.ToLower(strings.TrimSpace(in.Scope))
		if ok {
			scope = existing.Scope
		}
		if scope != "" {
			p, _, err := c.livePrincipal()
			if err != nil {
				return nil, nil, err
			}
			if err := authorizeMCPKnowledgeWrite(p, scope); err != nil {
				return nil, nil, err
			}
		}
		ver, err := s.st.DeleteKnowledge(protocol.KnowledgeDeleteRequest{
			ID:              in.ID,
			Kind:            in.Kind,
			Scope:           in.Scope,
			ProjectID:       projectID,
			Key:             in.Key,
			ExpectedVersion: in.ExpectedVersion,
		})
		if err != nil {
			var conflict *store.KnowledgeConflictError
			if errors.As(err, &conflict) {
				return jsonTextResult(map[string]any{
					"conflict":        true,
					"error":           conflict.Error(),
					"expectedVersion": conflict.ExpectedVersion,
					"currentVersion":  conflict.CurrentVersion,
					"current":         conflict.Current,
				}), nil, nil
			}
			return nil, nil, err
		}
		return jsonTextResult(map[string]any{"deleted": true, "version": ver}), nil, nil
	})
}

func (s *Server) callerProjectID(sessionID string) string {
	if s.sessions == nil || sessionID == "" {
		return ""
	}
	snap, ok := s.sessions.Get(sessionID)
	if !ok {
		return ""
	}
	if snap.ProjectID != "" {
		return snap.ProjectID
	}
	if snap.WorkspaceID != "" && s.st != nil {
		if ws, ok, err := s.st.GetWorkspace(snap.WorkspaceID); err == nil && ok {
			return ws.ProjectID
		}
	}
	return ""
}

// authorizeMCPKnowledgeWrite checks p, which is the zero value for the daemon's own sessions, as livePrincipal returns it.
func authorizeMCPKnowledgeWrite(p protocol.AccessPrincipal, scope string) error {
	if p.ID == "" || p.ID == protocol.OwnerPrincipalID {
		return nil
	}
	if scope != protocol.KnowledgeScopeProject && !slices.Contains(p.Permissions, protocol.PermDaemonManage) {
		return fmt.Errorf("permission denied: knowledge of scope %s requires %s", scope, protocol.PermDaemonManage)
	}
	return nil
}
