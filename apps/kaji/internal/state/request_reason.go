package state

import (
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// requestRead is how long a request has to be on show before text begun in an empty message box can be about it: what is written sooner was meant for something else.
const requestRead = time.Second

// RequestReason tells for one message box whether its text is the reason to deny the request on show. It is only when the user began to write it with that request in view: a request that comes while they write, or finds text in the box, leaves the text a message, and Return never answers it.
type RequestReason struct {
	app *AppState
	// shown is the key of the request on show and since when it is there.
	shown string
	since time.Time
	// about is the key of the request the text was begun for, "" for text that is a message.
	about *core.Signal[string]
}

// NewRequestReason follows the request request returns, which it tracks, for a message box that lives as long as cx.
func (s *AppState) NewRequestReason(cx *core.Scope, request func() (SlotCard, bool)) *RequestReason {
	r := &RequestReason{app: s, about: core.NewSignal(cx, "")}
	cx.Effect(func() {
		c, _ := request()
		if c.Key != r.shown {
			r.shown, r.since = c.Key, s.Scope.Now()
		}
	})
	return r
}

// Begin says that the user begins to write in the empty box.
func (r *RequestReason) Begin() {
	about := ""
	if r.shown != "" && r.app.Scope.Now().Sub(r.since) >= requestRead {
		about = r.shown
	}
	r.about.Set(about)
}

// Denies reports whether sending the box's text denies request key (tracked).
func (r *RequestReason) Denies(key string) bool { return key != "" && r.about.Get() == key }

// followDraft has r follow the main message box while cx lives.
func (r *RequestReason) followDraft(cx *core.Scope) *RequestReason {
	s := r.app
	s.draftReasons = append(s.draftReasons, r)
	cx.Cleanup(func() {
		s.draftReasons = slices.DeleteFunc(slices.Clone(s.draftReasons), func(o *RequestReason) bool { return o == r })
	})
	return r
}

// NewDraftReason is NewRequestReason for the main message box.
func (s *AppState) NewDraftReason(cx *core.Scope, request func() (SlotCard, bool)) *RequestReason {
	r := s.NewRequestReason(cx, request).followDraft(cx)
	// Once the box is empty again, what the app itself puts there next, such as a message taken back, is no reason.
	cx.Effect(func() {
		if strings.TrimSpace(s.ComposerDraft.Get()) == "" {
			r.about.Set("")
		}
	})
	return r
}

// beginDraft says that the user begins to write or speak a message, unless the main message box already has text.
func (s *AppState) beginDraft() {
	if strings.TrimSpace(s.ComposerDraft.GetUntracked()) != "" {
		return
	}
	for _, r := range s.draftReasons {
		r.Begin()
	}
}

// resumeReason has text, which the host did not take as the reason to deny permission id, go on to be that once it is back in the main message box, alone and for the draft with key.
func (s *AppState) resumeReason(draft, id, text string) {
	if s.Chat.ActiveDraftKey() != draft || strings.TrimSpace(s.ComposerDraft.GetUntracked()) != text {
		return
	}
	for _, r := range s.draftReasons {
		r.about.Set("permission:" + id)
	}
}
