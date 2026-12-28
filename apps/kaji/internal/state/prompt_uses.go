package state

import (
	"context"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The history of saved prompts: a form can be filled in as it was before, and leads to the session that got the prompt.

// Uses asks the host for the earlier uses of the prompt name, the newest first. got runs on the graph goroutine, unless they did not come, which the user is told.
func (p *PromptsState) Uses(name string, got func([]protocol.PromptUse)) {
	cl := p.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		uses, err := cl.PromptUses(ctx, name)
		p.app.Scope.Post(func() {
			if err != nil {
				p.app.NotifyError(err.Error())
				return
			}
			got(uses)
		})
	}()
}

// ForgetUse removes the use id of the prompt name from its history. The session stays.
func (p *PromptsState) ForgetUse(name, id string, done func()) {
	cl := p.app.Client()
	if cl == nil {
		p.app.NotifyError(locales.DaemonNotConnected(p.app.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.ForgetPromptUses(ctx, name, id)
		p.app.Scope.Post(func() {
			if err != nil {
				p.app.NotifyError(err.Error())
				return
			}
			done()
		})
	}()
}

// UseValues are the values to fill the form in with as it was for u: those of the fields the prompt still has, and the starting ones elsewhere. Files stay out in another workspace than theirs, whose sessions cannot read them.
func (f PromptForm) UseValues(u protocol.PromptUse, workspaceID string) map[string]string {
	values := fieldDefaults(f.Prompt, nil)
	for _, field := range f.Prompt.Fields {
		if v, ok := u.Fields[field.Name]; ok && (!field.TakesFiles() || u.WorkspaceID == workspaceID) {
			values[field.Name] = v
		}
	}
	return values
}
