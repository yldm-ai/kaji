package client

import (
	"context"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SharedPages lists what is shared on the daemon's pages server. Failures of the calls here are *protocol.SharedPageError.
func (c *Client) SharedPages(ctx context.Context) (protocol.SharedPageList, error) {
	var out protocol.SharedPageList
	err := c.Call(ctx, protocol.MsgSharedPageListReq, struct{}{}, &out)
	return out, err
}

// SetSharedPageServer sets or removes the pages server, after it answered to the key.
func (c *Client) SetSharedPageServer(ctx context.Context, req protocol.SharedPageServerRequest) error {
	return c.Call(ctx, protocol.MsgSharedPageServerReq, req, nil)
}

// PrepareSharedPage says what would leave the computer if a visual were shared.
func (c *Client) PrepareSharedPage(ctx context.Context, sessionID, visualID string) (protocol.SharedPagePrepared, error) {
	var out protocol.SharedPagePrepared
	err := c.Call(ctx, protocol.MsgSharedPagePrepareReq, protocol.SharedPagePrepareRequest{SessionID: sessionID, VisualID: visualID}, &out)
	return out, err
}

// ShareVisual makes a visual public. Call it only for a person who saw what goes out and asked for it.
func (c *Client) ShareVisual(ctx context.Context, req protocol.SharedPageShareRequest) (protocol.SharedPage, error) {
	var out protocol.SharedPage
	err := c.Call(ctx, protocol.MsgSharedPageShareReq, req, &out)
	return out, err
}

// ChangeSharedPage sets how long a page is shared from now on, or its passcode.
func (c *Client) ChangeSharedPage(ctx context.Context, req protocol.SharedPageChangeRequest) (protocol.SharedPage, error) {
	var out protocol.SharedPage
	err := c.Call(ctx, protocol.MsgSharedPageChangeReq, req, &out)
	return out, err
}

// StopSharedPage deletes a page from the server.
func (c *Client) StopSharedPage(ctx context.Context, id string) (protocol.SharedPageStopResponse, error) {
	var out protocol.SharedPageStopResponse
	err := c.Call(ctx, protocol.MsgSharedPageStopReq, protocol.SharedPageStopRequest{ID: id}, &out)
	return out, err
}
