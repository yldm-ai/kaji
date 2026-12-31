//go:build !js

package screens

import (
	"testing"

	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSavingANewCardAgainIsTheSameRequest saves a card whose first answer got lost, corrects it and saves again.
func TestSavingANewCardAgainIsTheSameRequest(t *testing.T) {
	var asked []protocol.BoardCard
	var answer func(ok bool)
	form := func(card protocol.BoardCard) func(cx *core.Scope, s *state.AppState) core.Node {
		return func(cx *core.Scope, s *state.AppState) core.Node {
			return BoardCardForm(cx, s, card, func(c protocol.BoardCard, done func(bool)) {
				asked, answer = append(asked, c), done
			}, func() {})
		}
	}
	r, _ := startAway(t, form(protocol.BoardCard{}))
	r.Type("id:board-card-title", "Report the version")
	r.Press("id:board-card-save")
	r.Post(func() { answer(false) })
	r.Settle()
	r.Type("id:board-card-prompt", "In the footer")
	r.Press("id:board-card-save")
	r.Settle()
	if len(asked) != 2 || asked[0].Key == "" || asked[1].Key != asked[0].Key || asked[1].Prompt != "In the footer" {
		t.Fatalf("asked for %+v, want the same key twice", asked)
	}

	r, _ = startAway(t, form(protocol.BoardCard{}))
	r.Type("id:board-card-title", "Report the version")
	r.Press("id:board-card-save")
	r.Settle()
	if len(asked) != 3 || asked[2].Key == asked[0].Key {
		t.Errorf("another form asks with the key of the first one")
	}

	r, _ = startAway(t, form(protocol.BoardCard{ID: "card-1", Title: "Report the version"}))
	r.Press("id:board-card-save")
	r.Settle()
	if len(asked) != 4 || asked[3].Key != "" {
		t.Errorf("a card that exists is edited with a key: %+v", asked[len(asked)-1])
	}
}

// TestACardIsCalledByItsTitle gives a card another title while it is shown.
func TestACardIsCalledByItsTitle(t *testing.T) {
	var card *core.Signal[protocol.BoardCard]
	r, _ := startAway(t, func(cx *core.Scope, s *state.AppState) core.Node {
		card = core.NewSignalFunc(cx, protocol.BoardCard{ID: "one", Title: "Report the version"}, nil)
		return dragdrop.Area{Children: []core.Node{BoardCardView(cx, s, card.Get, "", "")}}
	})
	card.Set(protocol.BoardCard{ID: "one", Title: "Report the version and the date"})
	r.Settle()
	if got := r.Find("id:board-card-one").Props.Label; got != "Report the version and the date" {
		t.Errorf("assistive technology calls the card %q", got)
	}
}
