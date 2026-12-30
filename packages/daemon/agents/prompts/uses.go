//go:build !js

package prompts

import (
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// KeepUse adds u to the history of its prompt, that of its repository when it comes from one. A prompt that was not filled in has nothing to repeat, and one with more text than protocol.PromptUseMaxBytes is not kept either.
func (l *Library) KeepUse(u protocol.PromptUse) error {
	size := 0
	for name, value := range u.Fields {
		size += len(name) + len(value)
	}
	if len(u.Fields) == 0 || size > protocol.PromptUseMaxBytes {
		return nil
	}
	u.Scope, u.Repository = usesScope(u.Scope), ""
	if u.Scope == protocol.PromptScopeRepo {
		ws, err := l.Workspace(u.WorkspaceID)
		if err != nil {
			return err
		}
		if ws != nil {
			u.Repository = ws.PromptRepository()
		}
	}
	return l.store.KeepPromptUse(u)
}

// usesScope is the scope that the uses of a prompt of scope are kept under. An edited built-in prompt goes on with the history of the original.
func usesScope(scope protocol.PromptScope) protocol.PromptScope {
	if scope == protocol.PromptScopeBuiltin {
		return protocol.PromptScopeDaemon
	}
	return scope
}

// Uses returns the kept uses of the prompt that req means, the newest first, each with the title its session has now. A use from before scopes were kept could be of any prompt of the name, but not of a repository's when its workspace belongs to another one.
func (l *Library) Uses(req protocol.PromptUsesRequest) ([]protocol.PromptUse, error) {
	scope := usesScope(req.Scope)
	uses, err := l.store.PromptUses(req.Name, scope, req.Repository)
	if err != nil {
		return nil, err
	}
	if scope == protocol.PromptScopeRepo {
		uses = slices.DeleteFunc(uses, func(u protocol.PromptUse) bool {
			if u.Scope != "" {
				return false
			}
			ws, ok, err := l.store.GetWorkspace(u.WorkspaceID)
			return err == nil && ok && ws.PromptRepository() != req.Repository
		})
	}
	uses = uses[:min(len(uses), protocol.PromptUsesKept)]
	for i := range uses {
		if s, ok := l.sessions.Get(uses[i].SessionID); ok {
			uses[i].SessionTitle = s.Title
		}
	}
	return uses, nil
}

// ForgetUses removes the use id of the prompt name from its history, or when id is empty all uses of every prompt of that name.
func (l *Library) ForgetUses(name, id string) error {
	return l.store.ForgetPromptUses(name, id)
}
