//go:build !js

package prompts

import "github.com/yldm-ai/kaji/packages/protocol"

// KeepUse adds u to the history of its prompt. A prompt that was not filled in has nothing to repeat, and one with more text than protocol.PromptUseMaxBytes is not kept either.
func (l *Library) KeepUse(u protocol.PromptUse) error {
	size := len(u.Selection)
	for name, value := range u.Fields {
		size += len(name) + len(value)
	}
	if len(u.Fields) == 0 || size > protocol.PromptUseMaxBytes {
		return nil
	}
	return l.store.KeepPromptUse(u)
}

// Uses returns the kept uses of the prompt name, the newest first, each with the title its session has now.
func (l *Library) Uses(name string) ([]protocol.PromptUse, error) {
	uses, err := l.store.PromptUses(name)
	if err != nil {
		return nil, err
	}
	for i := range uses {
		if s, ok := l.sessions.Get(uses[i].SessionID); ok {
			uses[i].SessionTitle = s.Title
		}
	}
	return uses, nil
}

// ForgetUses removes the use id of the prompt name from its history, or all of them when id is empty.
func (l *Library) ForgetUses(name, id string) error {
	return l.store.ForgetPromptUses(name, id)
}
