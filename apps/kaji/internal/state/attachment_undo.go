package state

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// removalsKept is how many removed attachments can come back, over all message boxes.
const removalsKept = 20

// removedAttachment is an attachment the user took out of the draft of a message box: the place it had, and the box's text then.
type removedAttachment struct {
	box  string
	att  protocol.SessionAttachment
	at   int
	text string
}

// AttachmentUndo brings the attachments the user took out of one message box back, the last one first. Undo of the text goes before it: an attachment comes back only while the text is what it was when it was taken out, so undoing the typing since leads to it.
type AttachmentUndo struct {
	chat *ChatUXState
	// box names the draft on show, and text and list are its text and attachments (tracked).
	box  func() string
	text func() string
	list func() []protocol.SessionAttachment
	// put replaces the draft's attachments, back being the one that returned.
	put func(list []protocol.SessionAttachment, back protocol.SessionAttachment)
}

// ComposerUndo is the AttachmentUndo of the main composer.
func (s *AppState) ComposerUndo() AttachmentUndo {
	return AttachmentUndo{chat: s.Chat, box: s.Chat.draftKey, text: s.ComposerDraft.Get, list: s.PendingAttachments.Get, put: func(list []protocol.SessionAttachment, back protocol.SessionAttachment) {
		if protocol.IsForgeAttachment(back) {
			delete(s.ForgeComposer.removed, forgeAttachmentRefKey(back))
		}
		if back.Type == protocol.AttachmentSessionRef {
			delete(s.Chat.removedSessionRefs, back.Path)
		}
		s.PendingAttachments.Set(list)
	}}
}

// SplitUndo is the AttachmentUndo of the split composer.
func (s *AppState) SplitUndo() AttachmentUndo {
	return AttachmentUndo{chat: s.Chat, box: func() string { return s.Chat.SessionDraftKey(s.SplitSessionID.Get()) }, text: s.SplitDraft.Get, list: s.SplitAttachments.Get, put: func(list []protocol.SessionAttachment, _ protocol.SessionAttachment) {
		s.SplitAttachments.Set(list)
	}}
}

// Undo is the AttachmentUndo of the dispatch bar.
func (h *HomeState) Undo() AttachmentUndo {
	key := func() string { return homeKey(h.app.ActiveHostID.Get(), h.Project()) }
	return AttachmentUndo{chat: h.app.Chat, box: func() string { return homeUploadKey(key()) }, text: h.Draft, list: h.Attachments, put: func(list []protocol.SessionAttachment, _ protocol.SessionAttachment) {
		b := h.dispatches.GetUntracked().copy()
		b.Attachments[core.Untracked(h.app.Scope, key)] = list
		h.save(b)
	}}
}

// last is the place of the removed attachment that comes back next, -1 for none (tracked).
func (u AttachmentUndo) last() int {
	box := u.box()
	all := u.chat.removed.Get()
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].box != box {
			continue
		}
		if all[i].text != u.text() {
			return -1
		}
		return i
	}
	return -1
}

// Can reports whether an attachment can come back now (tracked).
func (u AttachmentUndo) Can() bool { return u.last() >= 0 }

// Undo puts the last removed attachment back in the place it had, unless the user attached it anew.
func (u AttachmentUndo) Undo() {
	core.Untracked(u.chat.app.Scope, func() bool {
		i := u.last()
		if i < 0 {
			return false
		}
		all := u.chat.removed.GetUntracked()
		r := all[i]
		u.chat.removed.Set(slices.Delete(slices.Clone(all), i, i+1))
		list := u.list()
		if slices.ContainsFunc(list, func(a protocol.SessionAttachment) bool { return AttachmentKey(a) == AttachmentKey(r.att) }) {
			return false
		}
		u.put(slices.Insert(slices.Clone(list), min(r.at, len(list)), r.att), r.att)
		return true
	})
}

// note remembers that the user takes att out of the box, before it goes.
func (u AttachmentUndo) note(att protocol.SessionAttachment) {
	core.Untracked(u.chat.app.Scope, func() bool {
		at := slices.IndexFunc(u.list(), func(a protocol.SessionAttachment) bool { return AttachmentKey(a) == AttachmentKey(att) })
		if at < 0 {
			return false
		}
		all := append(slices.Clone(u.chat.removed.GetUntracked()), removedAttachment{box: u.box(), att: att, at: at, text: u.text()})
		u.chat.removed.Set(all[max(0, len(all)-removalsKept):])
		return true
	})
}

// forget drops what was taken out of the box's draft: once its message is sent, it belongs to no draft.
func (u AttachmentUndo) forget() {
	box := core.Untracked(u.chat.app.Scope, u.box)
	all := u.chat.removed.GetUntracked()
	if kept := slices.DeleteFunc(slices.Clone(all), func(r removedAttachment) bool { return r.box == box }); len(kept) < len(all) {
		u.chat.removed.Set(kept)
	}
}
