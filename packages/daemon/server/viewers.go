//go:build !js

package server

import (
	"bytes"
	"strings"

	"github.com/coder/websocket"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// onlyReads reports whether c belongs to somebody who may not change files in workspaces, so keys in conversation-bearing frames are masked for it.
func (c *wsClient) onlyReads() bool {
	perms := c.permissions()
	return perms != 0 && !perms.has(protocol.PermWorkspaceWrite)
}

// forReader returns a message as c may see it: in what comes from a conversation, a client that only reads finds the access keys masked. Whoever may write can read the same key from the disk, so they see it as it is and know what to replace.
func (c *wsClient) forReader(msgType websocket.MessageType, data []byte) []byte {
	if msgType != websocket.MessageText || !c.onlyReads() || !fromConversation(data) {
		return data
	}
	return protocol.MaskKeysBytes(data)
}

var (
	sessionFrame          = []byte(`{"type":"session","payload":{"type":"`)
	conversationTagSes    = []byte("session")
	conversationTagSwm    = []byte("swarm")
	conversationTagCtrl   = []byte("control.")
	conversationTagTask   = []byte("task.")
	conversationTagBotGrp = []byte("bot.group.")
	conversationTagDirChg = []byte("directory.changes.response")
)

// fromConversation reports whether a frame holds messages, titles, requests or tool calls of sessions. Files and diffs go as they are: a reader may open them, and clients count on their length.
func fromConversation(frame []byte) bool {
	rest, ok := bytes.CutPrefix(frame, sessionFrame)
	if !ok {
		return false
	}
	name := rest
	if q := bytes.IndexByte(rest, '"'); q >= 0 {
		name = rest[:q]
	}
	return bytes.Contains(name, conversationTagSes) ||
		bytes.HasPrefix(name, conversationTagSwm) ||
		bytes.HasPrefix(name, conversationTagCtrl) ||
		bytes.HasPrefix(name, conversationTagTask) ||
		bytes.HasPrefix(name, conversationTagBotGrp) ||
		bytes.Equal(name, conversationTagDirChg)
}

// readerEvent is ev for clients that only read: a key that is still being written is held back until it can be masked. It returns nil when nothing is left to say yet.
func readerEvent(ev *protocol.SessionStreamEvent) *protocol.SessionStreamEvent {
	if ev.Row == nil {
		return ev
	}
	item := &ev.Row.Item
	if d := item.Detail; d != nil && item.ToolStatus == protocol.ToolCallRunning && d.Output != "" {
		out, row, detail := *ev, *ev.Row, *d
		detail.Output = protocol.MaskGrowingText(d.Output)
		row.Item.Detail = &detail
		out.Row = &row
		return &out
	}
	if !item.Streaming {
		return ev
	}
	out, row := *ev, *ev.Row
	row.Item.Text = protocol.MaskGrowingText(item.Text)
	out.Row = &row
	if ev.Delta == "" {
		return &out
	}
	before, ok := strings.CutSuffix(item.Text, ev.Delta)
	if !ok {
		// A long text is cut, and does not say where the new part begins.
		out.Delta = protocol.MaskGrowingText(ev.Delta)
		return &out
	}
	seen := protocol.MaskGrowingText(before)
	if out.Delta, ok = strings.CutPrefix(row.Item.Text, seen); !ok || out.Delta == "" {
		return nil
	}
	return &out
}
