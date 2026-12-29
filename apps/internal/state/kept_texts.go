package state

import (
	"maps"

	"github.com/nsgo-dev/nsgo/core"
)

// KeptTexts are the texts being written about a checkout in fields that leave the screen with their pane. Each stays, while another pane, workspace or host is on screen, until it is sent or given up.
type KeptTexts struct {
	app   *AppState
	texts *core.Signal[map[string]string]
}

func newKeptTexts(cx *core.Scope, s *AppState) *KeptTexts {
	return &KeptTexts{app: s, texts: core.NewSignalFunc(cx, map[string]string{}, nil)}
}

// KeptText is one text among KeptTexts.
type KeptText struct {
	in  *KeptTexts
	key string
}

// Of returns the text of field in the checkout shown (tracked). It stays that checkout's when another one is chosen.
func (k *KeptTexts) Of(field string) KeptText {
	return KeptText{in: k, key: k.app.ActiveHostID.Get() + "/" + k.app.CheckoutID() + "/" + field}
}

// Get returns the text (tracked).
func (t KeptText) Get() string { return t.in.texts.Get()[t.key] }

// GetUntracked is Get without tracking.
func (t KeptText) GetUntracked() string { return t.in.texts.GetUntracked()[t.key] }

// Set keeps text, and forgets the field when it is empty.
func (t KeptText) Set(text string) {
	if t.GetUntracked() == text {
		return
	}
	next := maps.Clone(t.in.texts.GetUntracked())
	if text == "" {
		delete(next, t.key)
	} else {
		next[t.key] = text
	}
	t.in.texts.Set(next)
}
