package state

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// suggestRepliesTimeout is a little longer than the daemon tries.
const suggestRepliesTimeout = 75 * time.Second

// SuggestedRepliesState holds what the user may want to say after the last turn of the session on screen, which the host's metadata model writes while MetadataGenerationConfig.SuggestReplies is on. They are only offered: picking one puts it into the message box.
type SuggestedRepliesState struct {
	app *AppState
	// turn names the finished turn on screen, "" while there is none to reply to.
	turn func() string
	got  *core.Signal[suggestedReplies]
	// asked is the last turn the host was asked about.
	asked string
}

type suggestedReplies struct {
	turn    string
	replies []string
}

func newSuggestedRepliesState(cx *core.Scope, s *AppState) *SuggestedRepliesState {
	r := &SuggestedRepliesState{app: s, got: core.NewSignalFunc(cx, suggestedReplies{}, nil)}
	r.turn = core.NewMemo(cx, r.finishedTurn).Get
	cx.Effect(func() {
		turn, cl := r.turn(), s.Client()
		if turn == "" || turn == r.asked || cl == nil || !r.kept() {
			return
		}
		r.asked = turn
		id := core.Untracked(cx, s.SelectedSessionID.Get)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), suggestRepliesTimeout)
			defer cancel()
			// Without an answer there is nothing to offer, which is not worth a notice.
			replies, err := cl.SuggestReplies(ctx, id)
			cx.Post(func() {
				if err == nil && r.asked == turn {
					r.got.Set(suggestedReplies{turn, replies})
				}
			})
		}()
	})
	return r
}

// kept reports whether the host's daemon has the switch on (tracked). The app shows an edit before it is saved, and a daemon that is asked before the save arrives has nothing to suggest for that turn.
func (r *SuggestedRepliesState) kept() bool {
	cfg := r.app.DaemonConfig.Get()
	if q := &r.app.cfgSave; q.busy {
		cfg = q.confirmed
	}
	return cfg.MetadataGeneration.SuggestReplies
}

// Available reports whether the host suggests replies for this client when switched on (tracked).
func (r *SuggestedRepliesState) Available() bool {
	info := r.app.ServerInfo.Get()
	return info.Features.SuggestReplies && info.Access.Allows(protocol.PermWorkspaceWrite)
}

func (r *SuggestedRepliesState) finishedTurn() string {
	if !r.app.DaemonConfig.Get().MetadataGeneration.SuggestReplies || !r.Available() || r.app.ConnStatus.Get() != "connected" {
		return ""
	}
	a := r.app.SelectedSession()
	if a == nil || a.Status != protocol.SessionStatusIdle || a.ActiveTurnID != "" || len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 || len(a.QueuedMessages) > 0 {
		return ""
	}
	return r.app.ActiveHostID.Get() + "/" + a.ID + "/" + strconv.Itoa(a.Epoch) + "/" + strconv.FormatInt(a.LastSequence, 10)
}

// List is what the message box offers, nothing once it holds a text or an attachment (tracked).
func (r *SuggestedRepliesState) List() []string {
	got := r.got.Get()
	if len(got.replies) == 0 || got.turn != r.turn() || strings.TrimSpace(r.app.ComposerDraft.Get()) != "" || len(r.app.PendingAttachments.Get()) > 0 {
		return nil
	}
	return got.replies
}

// Offered is what a computer offers over the message box: to go on, after a turn that ended before it was done, and then what the model suggests (tracked). A phone has the first among the quick replies over its box.
func (r *SuggestedRepliesState) Offered() []string {
	list := r.List()
	if !r.cutShort() || strings.TrimSpace(r.app.ComposerDraft.Get()) != "" || len(r.app.PendingAttachments.Get()) > 0 {
		return list
	}
	next := locales.QuickReplyContinue(r.app.Scope)
	if slices.Contains(list, next) {
		return list
	}
	return append([]string{next}, list...)
}

// cutShort reports whether the last turn on screen was stopped, cut off or failed after its agent had begun, and neither goes on nor waits for something else than a word of the user (tracked). An agent that had not begun needs its message again, not a word to go on.
func (r *SuggestedRepliesState) cutShort() bool {
	a := r.app.SelectedSession()
	if a == nil || a.Archived || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing || len(a.PendingPermissions) > 0 || len(a.PendingQuestions) > 0 || len(a.QueuedMessages) > 0 {
		return false
	}
	rows := r.app.TimelineSignal(a.ID).Get()
	if len(rows) == 0 {
		return false
	}
	switch last := rows[len(rows)-1].Item; {
	case last.Type == protocol.TimelineTurnInterrupted:
	case last.Type == protocol.TimelineError && (last.ErrorCode == "" || last.ErrorCode == protocol.ErrorCodeTurnStalled):
	default:
		return false
	}
	for _, row := range slices.Backward(rows) {
		switch row.Item.Type {
		case protocol.TimelineAssistantMessage, protocol.TimelineToolCall:
			return true
		case protocol.TimelineUserMessage:
			return false
		}
	}
	return false
}

// Take puts a reply into the message box, where the user changes or sends it.
func (r *SuggestedRepliesState) Take(reply string) {
	r.app.UpdateComposerDraft(reply)
	r.app.Shell.FocusComposer.Set(true)
}
