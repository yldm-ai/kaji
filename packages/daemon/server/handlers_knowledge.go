//go:build !js

package server

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleKnowledgeRPC serves knowledge.list, knowledge.get, knowledge.set and knowledge.delete with optimistic locking.
func (d *Daemon) handleKnowledgeRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgKnowledgeListReq:
		var req protocol.KnowledgeListRequest
		err := json.Unmarshal(sm.Data, &req)
		if len(sm.Data) == 0 {
			err = nil
		}
		var list []protocol.KnowledgeSummary
		if err == nil {
			list, err = d.store.ListKnowledge(req)
		}
		d.sendSessionReply(client, protocol.MsgKnowledgeListResp, sm.RequestID, protocol.KnowledgeListResponse{Entries: list}, err)
	case protocol.MsgKnowledgeGetReq:
		var req protocol.KnowledgeGetRequest
		err := json.Unmarshal(sm.Data, &req)
		var entry protocol.KnowledgeEntry
		if err == nil {
			var ok bool
			entry, ok, err = d.store.GetKnowledge(req)
			if err == nil && !ok {
				err = fmt.Errorf("knowledge entry not found")
			}
		}
		d.sendSessionReply(client, protocol.MsgKnowledgeGetResp, sm.RequestID, protocol.KnowledgeGetResponse{Entry: entry}, err)
	case protocol.MsgKnowledgeSetReq:
		var req protocol.KnowledgeSetRequest
		err := json.Unmarshal(sm.Data, &req)
		var saved protocol.KnowledgeEntry
		if err == nil {
			saved, err = d.setKnowledge(client, req)
		}
		d.sendSessionReply(client, protocol.MsgKnowledgeSetResp, sm.RequestID, protocol.KnowledgeSetResponse{Entry: saved}, err)
	case protocol.MsgKnowledgeDeleteReq:
		var req protocol.KnowledgeDeleteRequest
		err := json.Unmarshal(sm.Data, &req)
		var resp protocol.KnowledgeDeleteResponse
		if err == nil {
			ver, derr := d.deleteKnowledge(client, req)
			err = derr
			if err == nil {
				resp = protocol.KnowledgeDeleteResponse{Deleted: true, Version: ver}
			}
		}
		d.sendSessionReply(client, protocol.MsgKnowledgeDeleteResp, sm.RequestID, resp, err)
	default:
		return false
	}
	return true
}

func (d *Daemon) setKnowledge(client *wsClient, req protocol.KnowledgeSetRequest) (protocol.KnowledgeEntry, error) {
	entry := req.Entry
	entry.Normalize()
	if err := d.authorizeKnowledgeScope(client, entry.Scope); err != nil {
		return protocol.KnowledgeEntry{}, err
	}
	if entry.ProjectID != "" {
		if _, ok, err := d.store.GetProject(entry.ProjectID); err != nil || !ok {
			return protocol.KnowledgeEntry{}, cmp.Or(err, fmt.Errorf("project %q not found", entry.ProjectID))
		}
	}
	if entry.ID != "" {
		if old, ok, err := d.store.GetKnowledge(protocol.KnowledgeGetRequest{ID: entry.ID}); err != nil {
			return protocol.KnowledgeEntry{}, err
		} else if ok {
			if err := d.authorizeKnowledgeScope(client, old.Scope); err != nil {
				return protocol.KnowledgeEntry{}, err
			}
		}
	}
	entry.AuthorID, entry.Author = client.principalID, ""
	if entry.AuthorID != protocol.OwnerPrincipalID {
		entry.Author = cmp.Or(client.principalName, client.principalID)
	}
	saved, err := d.store.SetKnowledge(entry, req.ExpectedVersion)
	if err == nil {
		d.broadcastSessionEvent(protocol.MsgKnowledgeChangedEvent, struct{}{})
	}
	return saved, err
}

func (d *Daemon) deleteKnowledge(client *wsClient, req protocol.KnowledgeDeleteRequest) (int, error) {
	existing, ok, err := d.store.GetKnowledge(protocol.KnowledgeGetRequest{
		ID:        req.ID,
		Kind:      req.Kind,
		Scope:     req.Scope,
		ProjectID: req.ProjectID,
		Key:       req.Key,
	})
	if err != nil {
		return 0, err
	}
	if ok {
		if err := d.authorizeKnowledgeScope(client, existing.Scope); err != nil {
			return 0, err
		}
	} else if scope := strings.ToLower(strings.TrimSpace(req.Scope)); scope != "" {
		if err := d.authorizeKnowledgeScope(client, scope); err != nil {
			return 0, err
		}
	}
	ver, err := d.store.DeleteKnowledge(req)
	if err == nil {
		d.broadcastSessionEvent(protocol.MsgKnowledgeChangedEvent, struct{}{})
	}
	return ver, err
}

func (d *Daemon) authorizeKnowledgeScope(client *wsClient, scope string) error {
	need := protocol.PermDaemonManage
	if scope == protocol.KnowledgeScopeProject {
		need = protocol.PermWorkspaceManage
	}
	if !client.permissions().has(need) {
		return fmt.Errorf("permission denied: knowledge of scope %s require %s", scope, need)
	}
	return nil
}
