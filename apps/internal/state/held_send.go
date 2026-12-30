package state

import (
	"maps"
	"strings"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// HeldMessage is a message that was sent while files for it were still on their way. It goes once they are there.
type HeldMessage struct {
	ComposerDraftEntry
	// Files are how many have not arrived.
	Files int
	// send sends it with its files to where it was written, whatever is on screen by then.
	send func([]protocol.SessionAttachment)
}

// Line is the message's first line, "" when it has files only.
func (m HeldMessage) Line() string { return PromptStashSnippet(PromptStashEntry{Text: m.Text}) }

// heldPrefix marks the draft key a held message is kept under, so that quitting the app before it goes does not lose it, and its uploads with it.
const heldPrefix = "held:"

// Held is the message of composer key that waits for its files (tracked).
func (u *ChatUXState) Held(key string) (HeldMessage, bool) {
	m, ok := u.held.Get()[key]
	if !ok {
		return m, false
	}
	m.Files = len(u.filterUploads(u.uploads.Get(), heldPrefix+key))
	return m, true
}

// HeldInSession is Held for a session's composer, or for the new session's on screen when sessionID is empty.
func (u *ChatUXState) HeldInSession(sessionID string) (HeldMessage, bool) {
	return u.Held(u.composerKey(sessionID))
}

// composerKey is the key of the composer that writes to session sessionID, or of the new session's on screen when that is empty (tracked).
func (u *ChatUXState) composerKey(sessionID string) string {
	if sessionID == "" {
		return u.draftKey()
	}
	return hostDraftKey(u.app.ActiveHostID.Get(), "session:"+sessionID)
}

// SendBlocked reports whether the composer that writes to session sessionID cannot send now (tracked): the message before waits for its files, or one of the next one's failed and has to be sent again or removed.
func (u *ChatUXState) SendBlocked(sessionID string) bool {
	key := u.composerKey(sessionID)
	if _, held := u.held.Get()[key]; held {
		return true
	}
	for _, up := range u.uploads.Get() {
		if up.key == key && up.Error != "" {
			return true
		}
	}
	return false
}

// holds reports whether a message sent from composer key now waits for its files and then goes by itself.
func (u *ChatUXState) holds(key string) bool {
	if _, held := u.held.GetUntracked()[key]; held {
		return false
	}
	waits := false
	for _, up := range u.uploads.GetUntracked() {
		if up.key == key {
			if up.Error != "" {
				return false
			}
			waits = true
		}
	}
	return waits
}

// waitsBehindHeld reports whether the message before of composer key still waits for its files, and says so: another one would overtake it.
func (u *ChatUXState) waitsBehindHeld(key string) bool {
	_, held := u.held.GetUntracked()[key]
	if held {
		u.app.NotifyInfo(locales.ComposerHeldFirst(u.app.Scope))
	}
	return held
}

// hold keeps a message of composer key and has send take it once the files that are on their way have arrived. The composer is free for the next one.
func (u *ChatUXState) hold(key, text string, attachments []protocol.SessionAttachment, send func([]protocol.SessionAttachment)) {
	u.moveUploads(key, heldPrefix+key)
	u.setHeld(key, &HeldMessage{ComposerDraftEntry: ComposerDraftEntry{Text: text, Attachments: attachments}, send: send})
}

func (u *ChatUXState) setHeld(key string, m *HeldMessage) {
	next := maps.Clone(u.held.GetUntracked())
	if next == nil {
		next = map[string]HeldMessage{}
	}
	if m == nil {
		delete(next, key)
		u.put(heldPrefix+key, ComposerDraftEntry{})
	} else {
		next[key] = *m
		u.put(heldPrefix+key, m.ComposerDraftEntry)
	}
	u.held.Set(next)
}

func (u *ChatUXState) moveUploads(from, to string) {
	next := append([]ComposerUpload(nil), u.uploads.GetUntracked()...)
	for i := range next {
		if next[i].key == from {
			next[i].key = to
		}
	}
	u.uploads.Set(next)
}

// addToHeld adds a file that arrived to the held message of composer key.
func (u *ChatUXState) addToHeld(key string, att protocol.SessionAttachment) {
	if m, ok := u.held.GetUntracked()[key]; ok {
		m.Attachments = append(append([]protocol.SessionAttachment(nil), m.Attachments...), att)
		u.setHeld(key, &m)
	}
}

// settleHeld looks at the held message whose uploads are under uploadKey once one of them has come to an end: it goes when all are there, and comes back into its composer when one failed.
func (u *ChatUXState) settleHeld(uploadKey string) {
	key, ok := strings.CutPrefix(uploadKey, heldPrefix)
	m, held := u.held.GetUntracked()[key]
	if !ok || !held {
		return
	}
	left := u.filterUploads(u.uploads.GetUntracked(), uploadKey)
	for _, up := range left {
		if up.Error != "" {
			u.TakeBackHeld(key)
			return
		}
	}
	if len(left) > 0 {
		return
	}
	u.setHeld(key, nil)
	m.send(m.Attachments)
}

// TakeBackHeld puts the held message of composer key back into it with its files, ahead of what was written there since.
func (u *ChatUXState) TakeBackHeld(key string) {
	m, ok := u.held.GetUntracked()[key]
	if !ok {
		return
	}
	u.setHeld(key, nil)
	u.moveUploads(heldPrefix+key, key)
	u.RestoreDraft(key, m.Text, m.Attachments)
	u.takeArrived(key)
}

// TakeBackHeldInSession is TakeBackHeld for a session's composer, or for the new session's on screen when sessionID is empty.
func (u *ChatUXState) TakeBackHeldInSession(sessionID string) {
	u.app.Scope.Untrack(func() { u.TakeBackHeld(u.composerKey(sessionID)) })
}

// returnUnsentHeld puts messages that were still held when the app ended back into their composers. Their files on the way are lost, so they do not go by themselves.
func (u *ChatUXState) returnUnsentHeld() {
	for k, e := range u.store.GetUntracked() {
		key, ok := strings.CutPrefix(k, heldPrefix)
		if !ok || e.empty() {
			continue
		}
		u.put(k, ComposerDraftEntry{})
		u.RestoreDraft(key, e.Text, e.Attachments)
	}
}
