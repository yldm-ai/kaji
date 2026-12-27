package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RewindPreviewState tells what going back to a message would do to the files, before the user chooses. A host that cannot tell, such as one with an older daemon, leaves Result nil and sets Unknown, and every way to go back stays open.
type RewindPreviewState struct {
	app     *AppState
	asked   int
	Result  *core.Signal[*protocol.RewindPreview]
	Unknown *core.Signal[bool]
}

func newRewindPreviewState(cx *core.Scope, app *AppState) *RewindPreviewState {
	return &RewindPreviewState{app: app, Result: core.NewSignal[*protocol.RewindPreview](cx, nil), Unknown: core.NewSignal(cx, false)}
}

// Load asks the host about the message row, which replaces what is known about another one.
func (r *RewindPreviewState) Load(row protocol.TimelineRow) {
	r.asked++
	asked := r.asked
	r.Result.Set(nil)
	r.Unknown.Set(false)
	cl := r.app.Client()
	if cl == nil || row.SessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.RewindPreview(ctx, row.SessionID, row.Sequence)
		r.app.Scope.Post(func() {
			switch {
			case r.asked != asked:
			case err != nil:
				r.Unknown.Set(true)
			default:
				r.Result.Set(&res)
			}
		})
	}()
}

// Told reports whether there is something to say about the files (tracked).
func (r *RewindPreviewState) Told() bool { return r.Unknown.Get() || r.Result.Get() != nil }

// FilesStay reports whether the files cannot go back to the message. Reactive.
func (r *RewindPreviewState) FilesStay() bool {
	p := r.Result.Get()
	return p != nil && p.Unavailable != ""
}

// Mode is chosen, or "conversation" when the files cannot go back. Reactive.
func (r *RewindPreviewState) Mode(chosen string) string {
	if r.FilesStay() {
		return "conversation"
	}
	return chosen
}

// rewindNeighbor is the prompt of the target's session delta prompts after the one to go back to, among those the chat holds (tracked).
func (s *AppState) rewindNeighbor(delta int) (protocol.TimelineRow, bool) {
	target := s.RewindTargetRow.Get()
	if target == nil || target.SessionID == "" {
		return protocol.TimelineRow{}, false
	}
	var prompts []protocol.TimelineRow
	at := -1
	for _, row := range s.TimelineSignal(target.SessionID).Get() {
		if row.Item.Type != protocol.TimelineUserMessage {
			continue
		}
		if row.Sequence == target.Sequence {
			at = len(prompts)
		}
		prompts = append(prompts, row)
	}
	if at < 0 || at+delta < 0 || at+delta >= len(prompts) {
		return protocol.TimelineRow{}, false
	}
	return prompts[at+delta], true
}

// CanStepRewind reports whether StepRewind has a prompt to go to (tracked).
func (s *AppState) CanStepRewind(delta int) bool {
	_, ok := s.rewindNeighbor(delta)
	return ok
}

// StepRewind makes the prompt delta prompts after the chosen one the one to go back to.
func (s *AppState) StepRewind(delta int) {
	core.Untracked(s.Scope, func() bool {
		row, ok := s.rewindNeighbor(delta)
		if ok {
			s.RewindTargetRow.Set(&row)
		}
		return ok
	})
}
