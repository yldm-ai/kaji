package chatview

import "github.com/yldm-ai/kaji/packages/protocol"

// PhoneUnread finds what of entries came after the row read, in a conversation whose last row was opened when it was opened: the key of the first entry the user did not write, "" for none, and how many messages there are from it on.
func PhoneUnread(entries []PhoneEntry, read, opened int64) (key string, messages int) {
	for i := range entries {
		e := &entries[i]
		seq := phoneFirstSeq(e)
		if seq <= read || e.Kind == PhoneRow && e.Row.Item.Type == protocol.TimelineUserMessage {
			continue
		}
		if key == "" {
			if seq > opened {
				return "", 0
			}
			key = e.Key
		}
		if e.Kind == PhoneRow {
			messages++
		}
	}
	return key, messages
}

// phoneFirstSeq is the row an entry begins with, 0 for a line that only says the time.
func phoneFirstSeq(e *PhoneEntry) int64 {
	switch {
	case e.Row != nil:
		return e.Row.Sequence
	case len(e.Steps) > 0:
		return e.Steps[0].Sequence
	}
	return e.Turn
}
