package protocol

import (
	"maps"
	"slices"
)

const (
	MsgSessionPreferencesGetReq     = "session_preferences.get.request"
	MsgSessionPreferencesGetResp    = "session_preferences.get.response"
	MsgSessionPreferencesUpdateReq  = "session_preferences.update.request"
	MsgSessionPreferencesUpdateResp = "session_preferences.update.response"
	MsgSessionPreferencesEvent      = "session_preferences.changed"
	MsgProviderSettingsChanged      = "providers.settings.changed"
)

type ProviderPreference struct {
	Model           string            `json:"model,omitempty"`
	Mode            string            `json:"mode,omitempty"`
	ThinkingByModel map[string]string `json:"thinkingByModel,omitempty"`
}

// SessionPreferences belongs to one daemon. Project paths are relative to that host's filesystem, independent of client-side host aliases.
type SessionPreferences struct {
	Revision            uint64                        `json:"revision"`
	Provider            string                        `json:"provider,omitempty"`
	ProviderPreferences map[string]ProviderPreference `json:"providerPreferences,omitempty"`
	WorktreeByProject   map[string]bool               `json:"worktreeByProject,omitempty"`
	// ModesChosen says that every mode in here of a provider that runs through EveryAPI was chosen. Clients used to save the mode that asks along with a model (see DropUnchosenModes).
	ModesChosen bool `json:"modesChosen,omitempty"`
	// AllModesChosen is ModesChosen for all providers.
	AllModesChosen bool `json:"allModesChosen,omitempty"`
}

// DropUnchosenModes forgets the mode that asks where it was saved before ModesChosen or AllModesChosen, so that sessions start in the provider's default mode again. Without these nothing tells such a mode from a chosen one.
// Note: see .agents/notes/implemented/bug-fix/2026-12-27-everyapi-sessions-do-not-ask.md.
func (p SessionPreferences) DropUnchosenModes() SessionPreferences {
	if p.AllModesChosen {
		return p
	}
	everyAPI := []string{EveryAPIClaudeProviderID, EveryAPICodexProviderID, EveryAPIAntigravityProviderID, EveryAPIPiProviderID, EveryAPIOpenCodeProviderID, EveryAPIGrokProviderID}
	p.ProviderPreferences = maps.Clone(p.ProviderPreferences)
	for id, pref := range p.ProviderPreferences {
		if p.ModesChosen && slices.Contains(everyAPI, id) || !slices.Contains(SessionModeAliases(SessionModeDefault), pref.Mode) {
			continue
		}
		pref.Mode = ""
		p.ProviderPreferences[id] = pref
	}
	p.ModesChosen, p.AllModesChosen = true, true
	return p
}

// SessionPreferenceChange describes one selection. An omitted model preserves the previous selection. An explicit empty model resets it to the CLI default. With FromProject the project's own ProjectAgent gave provider and model, so only the mode and the thinking level of that model are remembered, and the sessions of other projects start as before. Default says that the user set the agent up as the one the host starts with, not only used it for one session, so that the primary bot follows it (see Bot.DefaultAgent).
type SessionPreferenceChange struct {
	Provider          string          `json:"provider,omitempty"`
	Model             *string         `json:"model,omitempty"`
	Mode              string          `json:"mode,omitempty"`
	Thinking          string          `json:"thinking,omitempty"`
	FromProject       bool            `json:"fromProject,omitempty"`
	Default           bool            `json:"default,omitempty"`
	WorktreeByProject map[string]bool `json:"worktreeByProject,omitempty"`
}

// With applies only the fields a client edited, without mutating a published snapshot.
func (p SessionPreferences) With(change SessionPreferenceChange) SessionPreferences {
	if id := change.Provider; id != "" {
		if !change.FromProject {
			p.Provider = id
		}
		entries := make(map[string]ProviderPreference, len(p.ProviderPreferences)+1)
		maps.Copy(entries, p.ProviderPreferences)
		pref := entries[id]
		model := pref.Model
		if change.Model != nil {
			model = *change.Model
		}
		if !change.FromProject {
			pref.Model = model
		}
		if change.Mode != "" {
			pref.Mode = change.Mode
		}
		if change.Thinking != "" && model != "" {
			levels := make(map[string]string, len(pref.ThinkingByModel)+1)
			maps.Copy(levels, pref.ThinkingByModel)
			levels[model] = change.Thinking
			pref.ThinkingByModel = levels
		}
		entries[id] = pref
		p.ProviderPreferences = entries
	}
	if len(change.WorktreeByProject) > 0 {
		choices := make(map[string]bool, len(p.WorktreeByProject)+len(change.WorktreeByProject))
		maps.Copy(choices, p.WorktreeByProject)
		maps.Copy(choices, change.WorktreeByProject)
		p.WorktreeByProject = choices
	}
	return p
}
