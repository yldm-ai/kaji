package state

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DispatchTask is the task of the task board that a new conversation works on.
type DispatchTask struct{ ID, Title string }

// Task is the task of the board that the draft is for; its ID is empty for none (tracked).
func (h *HomeState) Task() DispatchTask {
	p := h.Project()
	return h.dispatches.Get().Tasks[homeKey(h.app.ActiveHostID.Get(), p)]
}

// SetTask says which task of the board the draft is for.
func (h *HomeState) SetTask(t DispatchTask) {
	key := homeKey(h.app.ActiveHostID.GetUntracked(), core.Untracked(h.app.Scope, h.Project))
	b := h.dispatches.GetUntracked().copy()
	if t.ID == "" {
		delete(b.Tasks, key)
	} else {
		b.Tasks[key] = t
	}
	h.save(b)
}

// StartTask opens what starts a conversation with what the task says, in the project of its links. The session takes the task over once it starts.
func (h *HomeState) StartTask(t protocol.TaskRecord) {
	s := h.app
	s.Scope.Batch(func() {
		repos := t.Repos()
		for _, p := range s.Projects.GetUntracked() {
			if repo := projectRepo(p); repo != "" && slices.ContainsFunc(repos, func(r string) bool { return strings.EqualFold(r, repo) }) {
				h.SetProject(p.ID)
				break
			}
		}
		if id := t.Provider; id != "" && core.Untracked(s.Scope, func() bool {
			return slices.ContainsFunc(s.TaskBoard.ProviderOptions(), func(o TaskOption) bool { return o.Value == id })
		}) {
			h.SetProviderModel(id, t.Model)
		}
		h.Count.Set(1)
		if t.Card != nil && t.Card.Host != "" {
			if i := slices.IndexFunc(s.TaskBoard.Board.GetUntracked().Hosts, func(c protocol.TaskHost) bool { return c.Name == t.Card.Host && c.ServerID != "" }); i >= 0 {
				h.SendTo(s.TaskBoard.Board.GetUntracked().Hosts[i].ServerID)
			}
		}
		was, task := core.Untracked(s.Scope, h.Draft), core.Untracked(s.Scope, h.Task)
		text := t.StartPrompt()
		h.SetDraft(text)
		h.SetTask(DispatchTask{ID: t.ID, Title: TaskTitle(s.Scope, t)})
		if strings.TrimSpace(was) != "" && was != text {
			seq := s.Shell.offerUndo(func() {
				h.SetDraft(was)
				h.SetTask(task)
			})
			s.Toasts.Show(ui.ToastContent{Title: locales.TaskBoardDraftReplaced(s.Scope), Action: locales.ShellUndo(s.Scope), OnAction: func() { s.Shell.runUndo(seq) }, Duration: undoWindow, OnClose: func() { s.Shell.closeUndo(seq) }})
		}
		h.Show(true)
	})
}
