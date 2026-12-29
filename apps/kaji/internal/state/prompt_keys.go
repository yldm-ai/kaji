package state

import (
	"slices"
	"strings"
)

// A saved prompt can have a key of the operating system on this device, which opens it over any app. The key is an override of the shortcuts like any other (ShellUIState.ShortcutOverrides), so that no two actions of Kaji get the same one.
const promptKeyPrefix = "prompt."

// PromptKeyID is the ID of the shortcut action that opens the saved prompt name.
func PromptKeyID(name string) string { return promptKeyPrefix + name }

// PromptOfKey is the name of the saved prompt that the shortcut action id opens, "" for another action.
func PromptOfKey(id string) string {
	name, ok := strings.CutPrefix(id, promptKeyPrefix)
	if !ok {
		return ""
	}
	return name
}

// Keys are the keys of the prompts in List that have one, by their action IDs (tracked).
func (p *PromptsState) Keys() map[string]string {
	out := map[string]string{}
	overrides := p.app.Shell.ShortcutOverrides.Get()
	for _, sp := range p.List.Get() {
		if id := PromptKeyID(sp.Name); overrides[id] != "" {
			out[id] = overrides[id]
		}
	}
	return out
}

// KeyTitle names the saved prompt whose key has the ID id: by its title, or by its handle where the host on screen does not have it (tracked).
func (p *PromptsState) KeyTitle(id string) string {
	name := PromptOfKey(id)
	for _, sp := range p.List.Get() {
		if sp.Name == name {
			return sp.DisplayTitle()
		}
	}
	return "/" + name
}

func promptKeyAction(id string) (ShortcutAction, bool) {
	if PromptOfKey(id) == "" {
		return ShortcutAction{}, false
	}
	return ShortcutAction{ID: id, Group: ShortcutGroupGeneral, Scope: ScopeSystem}, true
}

// PromptKeyIDs are the shortcut actions of the saved prompts that have a key (tracked), also of prompts that the host on screen does not have.
func (sh *ShellUIState) PromptKeyIDs() []string {
	var out []string
	for id, combo := range sh.ShortcutOverrides.Get() {
		if combo != "" && PromptOfKey(id) != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}
