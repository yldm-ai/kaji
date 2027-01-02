package state

import (
	"context"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TaskSelection is the tasks of the board that were picked to be accepted, rejected or moved together. Each is changed by itself, so one that is refused does not stop the others.
type TaskSelection struct {
	// On is whether a press on a card picks it in place of opening it.
	On *core.Signal[bool]
	// Note is the evidence of an acceptance, or the reason of a rejection.
	Note *core.Signal[string]
	// Failed is why nothing was sent.
	Failed *core.Signal[string]
	// Refused are the tasks that the host did not change, and why.
	Refused *core.Signal[[]TaskRefusal]
	// Done counts the answers to the Total changes that were sent. Total is 0 while nothing is on its way.
	Done, Total *core.Signal[int]

	ids *core.Signal[[]string]
	// run tells the answers of the last changes from those of earlier ones.
	run int
}

// TaskRefusal is a task that the host did not change.
type TaskRefusal struct {
	Task protocol.TaskRecord
	Why  string
}

func newTaskSelection(cx *core.Scope) *TaskSelection {
	return &TaskSelection{
		On: core.NewSignal(cx, false), Note: core.NewSignal(cx, ""), Failed: core.NewSignal(cx, ""),
		Refused: core.NewSignalFunc(cx, []TaskRefusal(nil), nil),
		Done:    core.NewSignal(cx, 0), Total: core.NewSignal(cx, 0),
		ids: core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
	}
}

// Busy reports whether changes are on their way (tracked).
func (s *TaskSelection) Busy() bool { return s.Total.Get() > 0 }

// Select starts to pick tasks, or ends it.
func (b *TaskBoardState) Select(on bool) {
	s := b.Selection
	s.run++
	b.app.Scope.Batch(func() {
		s.On.Set(on)
		s.ids.Set(nil)
		s.Note.Set("")
		s.Failed.Set("")
		s.Refused.Set(nil)
		s.Done.Set(0)
		s.Total.Set(0)
	})
}

// Picked reports whether a task is picked (tracked).
func (b *TaskBoardState) Picked(id string) bool { return slices.Contains(b.Selection.ids.Get(), id) }

// Pick picks a task, or takes it out.
func (b *TaskBoardState) Pick(id string) {
	ids := b.Selection.ids.GetUntracked()
	if i := slices.Index(ids, id); i >= 0 {
		b.Selection.ids.Set(slices.Delete(slices.Clone(ids), i, i+1))
		return
	}
	b.Selection.ids.Set(append(slices.Clip(ids), id))
}

// PickedAll reports whether all tasks that a column shows are picked (tracked).
func (b *TaskBoardState) PickedAll(column string) bool {
	tasks := b.Tasks(column)
	return len(tasks) > 0 && !slices.ContainsFunc(tasks, func(t protocol.TaskRecord) bool { return !b.Picked(t.ID) })
}

// PickAll picks all tasks that a column shows, or takes them out.
func (b *TaskBoardState) PickAll(column string, on bool) {
	ids := slices.Clone(b.Selection.ids.GetUntracked())
	b.app.Scope.Untrack(func() {
		for _, t := range b.Tasks(column) {
			i := slices.Index(ids, t.ID)
			if on && i < 0 {
				ids = append(ids, t.ID)
			} else if !on && i >= 0 {
				ids = slices.Delete(ids, i, i+1)
			}
		}
	})
	b.Selection.ids.Set(ids)
}

// PickedTasks are the picked tasks among those that the board shows, each once (tracked). What a filter hides is not changed unseen.
func (b *TaskBoardState) PickedTasks() []protocol.TaskRecord {
	var out []protocol.TaskRecord
	for _, c := range protocol.TaskColumns {
		for _, t := range b.Tasks(c) {
			if b.Picked(t.ID) && !slices.ContainsFunc(out, func(have protocol.TaskRecord) bool { return have.ID == t.ID }) {
				out = append(out, t)
			}
		}
	}
	return out
}

// Acceptable are the picked tasks that are not accepted yet (tracked).
func (b *TaskBoardState) Acceptable() []protocol.TaskRecord {
	return slices.DeleteFunc(b.PickedTasks(), func(t protocol.TaskRecord) bool { return t.Card.Column == protocol.TaskColumnDone })
}

// Rejectable are the picked tasks that ended, which a check can reject (tracked).
func (b *TaskBoardState) Rejectable() []protocol.TaskRecord {
	return slices.DeleteFunc(b.PickedTasks(), func(t protocol.TaskRecord) bool {
		return t.Card.Column != protocol.TaskColumnReview && t.Card.Column != protocol.TaskColumnDone
	})
}

// AcceptPicked accepts the picked tasks with the same evidence.
func (b *TaskBoardState) AcceptPicked() {
	tasks := b.untrackedTasks(b.Acceptable)
	evidence := taskEvidenceFrom(b.Selection.Note.GetUntracked())
	if len(evidence) == 0 && slices.ContainsFunc(tasks, func(t protocol.TaskRecord) bool { return !t.HasEvidence() }) {
		b.Selection.Failed.Set(locales.TaskBoardNeedsEvidence(b.app.Scope))
		return
	}
	b.changeAll(tasks, func(ctx context.Context, cl *client.Client, t protocol.TaskRecord) (protocol.TaskRecord, error) {
		return cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: t.ID, Column: protocol.TaskColumnDone, Evidence: evidence, By: taskBoardActor})
	}, func(done []protocol.TaskRecord) {
		b.app.NotifyInfo(locales.TaskBoardManyAccepted(b.app.Scope, len(done)))
	})
}

// RejectPicked sends the picked tasks back to To Do with the same reason.
func (b *TaskBoardState) RejectPicked() {
	note := strings.TrimSpace(b.Selection.Note.GetUntracked())
	b.changeAll(b.untrackedTasks(b.Rejectable), func(ctx context.Context, cl *client.Client, t protocol.TaskRecord) (protocol.TaskRecord, error) {
		return cl.AcceptTask(ctx, protocol.TaskAcceptRequest{ID: t.ID, Status: protocol.TaskRejected, By: taskBoardActor, Note: note})
	}, func(done []protocol.TaskRecord) {
		b.app.NotifyInfo(locales.TaskBoardManyRejected(b.app.Scope, len(done)))
	})
}

// MovePicked puts the picked tasks into another column. Done is for AcceptPicked.
func (b *TaskBoardState) MovePicked(column string) {
	tasks := slices.DeleteFunc(b.untrackedTasks(b.PickedTasks), func(t protocol.TaskRecord) bool { return t.Card.Column == column })
	b.changeAll(tasks, func(ctx context.Context, cl *client.Client, t protocol.TaskRecord) (protocol.TaskRecord, error) {
		return cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: t.ID, Column: column, By: taskBoardActor})
	}, func(done []protocol.TaskRecord) {
		if column == protocol.TaskColumnNone {
			b.offerBack(done)
			return
		}
		b.app.NotifyInfo(locales.TaskBoardManyMoved(b.app.Scope, len(done), TaskColumnLabel(b.app.Scope, column)))
	})
}

func (b *TaskBoardState) untrackedTasks(of func() []protocol.TaskRecord) (out []protocol.TaskRecord) {
	b.app.Scope.Untrack(func() { out = of() })
	return out
}

// changeAll sends a change for each of the tasks, one after the other. Those that are refused stay picked with the reason, and told gets the tasks that were changed, as they were before.
func (b *TaskBoardState) changeAll(tasks []protocol.TaskRecord, call func(context.Context, *client.Client, protocol.TaskRecord) (protocol.TaskRecord, error), told func([]protocol.TaskRecord)) {
	s := b.Selection
	if len(tasks) == 0 || s.Total.GetUntracked() > 0 {
		return
	}
	cl := b.app.Client()
	if cl == nil {
		s.Failed.Set(locales.DaemonNotConnected(b.app.Scope))
		return
	}
	s.run++
	run := s.run
	s.Failed.Set("")
	s.Refused.Set(nil)
	s.Done.Set(0)
	s.Total.Set(len(tasks))
	var done []protocol.TaskRecord
	var refused []TaskRefusal
	for _, t := range tasks {
		b.change(cl, func(ctx context.Context, cl *client.Client) (protocol.TaskRecord, error) { return call(ctx, cl, t) }, func(_ protocol.TaskRecord, err error) {
			if err != nil {
				refused = append(refused, TaskRefusal{Task: t, Why: b.app.UserError(err)})
			} else {
				done = append(done, t)
			}
			last := len(done)+len(refused) == len(tasks)
			if last && len(done) > 0 {
				told(done)
			}
			if s.run != run {
				// The selection ended meanwhile, so nothing on the board says it.
				if err != nil {
					b.app.NotifyError(TaskTitle(b.app.Scope, t) + ": " + b.app.UserError(err))
				}
				return
			}
			s.Done.Set(len(done) + len(refused))
			if !last {
				return
			}
			if len(refused) == 0 {
				b.Select(false)
				return
			}
			ids := make([]string, len(refused))
			for i, r := range refused {
				ids[i] = r.Task.ID
			}
			s.ids.Set(ids)
			s.Refused.Set(refused)
			s.Total.Set(0)
		})
	}
}

// offerBack says that tasks left the board, and puts each back where it was on Undo.
func (b *TaskBoardState) offerBack(tasks []protocol.TaskRecord) {
	app, host := b.app, b.app.ActiveHostID.GetUntracked()
	seq := app.Shell.offerUndo(func() {
		cl := app.Client()
		if cl == nil || app.ActiveHostID.GetUntracked() != host {
			app.NotifyError(locales.DaemonNotConnected(app.Scope))
			return
		}
		for _, t := range tasks {
			b.change(cl, func(ctx context.Context, cl *client.Client) (protocol.TaskRecord, error) {
				return cl.UpdateTask(ctx, protocol.TaskUpdateRequest{ID: t.ID, Column: t.Card.Column, By: taskBoardActor})
			}, func(_ protocol.TaskRecord, err error) {
				if err != nil {
					app.NotifyError(TaskTitle(app.Scope, t) + ": " + app.UserError(err))
				}
			})
		}
	})
	app.Toasts.Show(ui.ToastContent{Title: locales.TaskBoardManyOff(app.Scope, len(tasks)), Action: locales.ShellUndo(app.Scope), OnAction: func() { app.Shell.runUndo(seq) }, Duration: undoWindow, OnClose: func() { app.Shell.closeUndo(seq) }})
}

// taskEvidenceFrom reads evidence from one field: the first web address in it is the address of the evidence, and the rest is what was checked.
func taskEvidenceFrom(text string) []protocol.TaskEvidence {
	var e protocol.TaskEvidence
	words := strings.Fields(text)
	if i := slices.IndexFunc(words, func(w string) bool { return strings.HasPrefix(w, "https://") || strings.HasPrefix(w, "http://") }); i >= 0 {
		e.URL = words[i]
		words = slices.Delete(words, i, i+1)
	}
	if e.Text = strings.Join(words, " "); e.Text == "" && e.URL == "" {
		return nil
	}
	return []protocol.TaskEvidence{e}
}
