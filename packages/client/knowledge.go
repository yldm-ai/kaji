package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// ListKnowledge returns lightweight knowledge summaries matching req.
func (c *Client) ListKnowledge(ctx context.Context, req protocol.KnowledgeListRequest) ([]protocol.KnowledgeSummary, error) {
	var out protocol.KnowledgeListResponse
	err := c.Call(ctx, protocol.MsgKnowledgeListReq, req, &out)
	return out.Entries, err
}

// GetKnowledge fetches a full knowledge entry (including body) by ID or key.
func (c *Client) GetKnowledge(ctx context.Context, req protocol.KnowledgeGetRequest) (protocol.KnowledgeEntry, error) {
	var out protocol.KnowledgeGetResponse
	err := c.Call(ctx, protocol.MsgKnowledgeGetReq, req, &out)
	return out.Entry, err
}

// SetKnowledge creates or updates a knowledge entry with optimistic locking.
func (c *Client) SetKnowledge(ctx context.Context, req protocol.KnowledgeSetRequest) (protocol.KnowledgeEntry, error) {
	var out protocol.KnowledgeSetResponse
	err := c.Call(ctx, protocol.MsgKnowledgeSetReq, req, &out)
	return out.Entry, err
}

// DeleteKnowledge deletes a knowledge entry with optional optimistic locking.
func (c *Client) DeleteKnowledge(ctx context.Context, req protocol.KnowledgeDeleteRequest) (protocol.KnowledgeDeleteResponse, error) {
	var out protocol.KnowledgeDeleteResponse
	err := c.Call(ctx, protocol.MsgKnowledgeDeleteReq, req, &out)
	return out, err
}
