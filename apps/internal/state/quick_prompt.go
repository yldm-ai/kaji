package state

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// OpenQuick puts the saved prompt name into the quick task panel, for the workspace on screen or else the one used last. What was filled in for it before stays until it is run. It reports whether the host has the prompt.
func (p *PromptsState) OpenQuick(name string) bool {
	if form := core.Untracked(p.app.Scope, p.QuickForm); form != nil && form.Prompt.Name == name {
		return true
	}
	sp, ok := p.Find(name)
	if !ok {
		return false
	}
	s := p.app
	wsID, problem := s.SelectedWorkspaceID.GetUntracked(), ""
	if offered := core.Untracked(s.Scope, p.QuickWorkspaces); !slices.ContainsFunc(offered, func(w protocol.Workspace) bool { return w.ID == wsID }) {
		wsID, problem = "", locales.SavedPromptNeedsWorkspace(s.Scope)
		if len(offered) > 0 {
			wsID, problem = offered[0].ID, ""
		}
	}
	s.Scope.Batch(func() {
		p.QuickProblem.Set(problem)
		p.QuickWorkspace.Set(wsID)
		p.quick.Set(&PromptForm{Prompt: sp, Action: PromptRun, Values: fieldDefaults(sp, nil), hostID: s.ActiveHostID.GetUntracked(), at: -1})
	})
	return true
}

// QuickForm is the saved prompt in the quick task panel, nil for none: also once the app shows another host (tracked).
func (p *PromptsState) QuickForm() *PromptForm {
	form := p.quick.Get()
	if form == nil || form.hostID != p.app.ActiveHostID.Get() {
		return nil
	}
	return form
}

// CloseQuick takes the prompt out of the quick task panel, with what was filled in for it.
func (p *PromptsState) CloseQuick() { p.quick.Set(nil) }

// QuickWorkspaces are the workspaces a prompt in the quick task panel can work in, the one used last first (tracked).
func (p *PromptsState) QuickWorkspaces() []protocol.Workspace {
	var list []protocol.Workspace
	for _, w := range p.app.Workspaces.Get() {
		if !w.Archived {
			list = append(list, w)
		}
	}
	slices.SortStableFunc(list, func(a, b protocol.Workspace) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return list
}

// RunQuick starts a session with the prompt in the quick task panel, which then shows its answer. When that fails the form stays with the reason.
func (p *PromptsState) RunQuick(values map[string]string) {
	s := p.app
	form := core.Untracked(s.Scope, p.QuickForm)
	if form == nil || p.QuickRunning.GetUntracked() {
		return
	}
	next := *form
	next.Values = values
	s.Scope.Batch(func() {
		p.QuickRunning.Set(true)
		p.QuickProblem.Set("")
	})
	p.send(p.newSession(next, p.QuickWorkspace.GetUntracked()), func(res protocol.PromptRunResponse, err error) {
		s.Scope.Batch(func() {
			p.QuickRunning.Set(false)
			// The user may have closed the form or opened another one meanwhile.
			here := p.quick.GetUntracked() == form
			if err != nil {
				if here {
					p.QuickProblem.Set(s.UserError(err))
				} else {
					s.NotifyError(err.Error())
				}
				return
			}
			if here {
				p.quick.Set(nil)
			}
			if s.ActiveHostID.GetUntracked() != form.hostID {
				return
			}
			s.upsertSession(res.Session)
			s.Home.quick.Set(QuickAnswer{Key: "prompt:" + res.Session.ID, HostID: form.hostID, Text: res.Text, SessionID: res.Session.ID})
			s.LoadTimeline(res.Session.ID)
		})
	})
}
