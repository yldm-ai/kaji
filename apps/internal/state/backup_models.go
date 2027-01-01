package state

import (
	"cmp"
	"slices"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// SetBackupModels saves the models that go on with a turn whose own model fails.
func (s *AppState) SetBackupModels(list []protocol.BackupModel) {
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.BackupModels = list }, nil)
}

// SetProviderFallback saves whether rate limits (429) and connection failures automatically rotate across providers.
func (s *AppState) SetProviderFallback(enabled bool) {
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.ProviderFallback = enabled }, nil)
}

// SetAccountPool saves whether local subscription accounts of the same provider family rotate by remaining quota and overflow to EveryAPI when exhausted.
func (s *AppState) SetAccountPool(enabled bool) {
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.AccountPool = enabled }, nil)
}

// ProviderFallbackInfo describes an active provider fallback on a session.
type ProviderFallbackInfo struct {
	SessionID    string
	FromProvider string
	FromModel    string
	ToProvider   string
	ToModel      string
	Error        string
}

// SessionProviderFallback returns the active provider fallback metadata from ag, or the zero value when none is active.
func SessionProviderFallback(ag *protocol.SessionSnapshot) ProviderFallbackInfo {
	if ag == nil || len(ag.Labels) == 0 {
		return ProviderFallbackInfo{}
	}
	from := ag.Labels[protocol.LabelProviderFallbackFrom]
	if from == "" || from == ag.Provider {
		return ProviderFallbackInfo{}
	}
	return ProviderFallbackInfo{
		SessionID:    ag.ID,
		FromProvider: from,
		FromModel:    ag.Labels[protocol.LabelProviderFallbackModel],
		ToProvider:   ag.Provider,
		ToModel:      ag.Model,
		Error:        ag.Labels[protocol.LabelProviderFallbackError],
	}
}

// SelectedSessionProviderFallback returns the active provider fallback on the selected session (tracked).
func (s *AppState) SelectedSessionProviderFallback() ProviderFallbackInfo {
	return SessionProviderFallback(s.SelectedSession())
}

// SessionProviderFallbackByID returns the active provider fallback on session id (tracked).
func (s *AppState) SessionProviderFallbackByID(id string) ProviderFallbackInfo {
	if id == "" {
		return ProviderFallbackInfo{}
	}
	list := s.Sessions.Get()
	if i := s.sessionIdx.findSession(list, id); i >= 0 {
		return SessionProviderFallback(&list[i])
	}
	return ProviderFallbackInfo{}
}

// RestoreProviderFallback switches a session back to the provider (and model, if set) it fell back from.
func (s *AppState) RestoreProviderFallback(info ProviderFallbackInfo) {
	if info.SessionID == "" || info.FromProvider == "" {
		return
	}
	if info.SessionID == s.SelectedSessionID.GetUntracked() {
		s.Scope.Batch(func() {
			s.ComposerProvider.Set(info.FromProvider)
			s.ComposerModel.Set(info.FromModel)
		})
	}
	s.UpdateActiveSession(protocol.UpdateSessionRequest{
		SessionID: info.SessionID,
		Provider:  info.FromProvider,
		Model:     info.FromModel,
	})
}

// DismissProviderFallback clears the provider fallback notice labels on sessionID without changing its current provider.
func (s *AppState) DismissProviderFallback(sessionID string) {
	if sessionID == "" {
		return
	}
	s.UpdateActiveSession(protocol.UpdateSessionRequest{
		SessionID: sessionID,
		Labels: map[string]string{
			protocol.LabelProviderFallbackFrom:  "",
			protocol.LabelProviderFallbackModel: "",
			protocol.LabelProviderFallbackError: "",
		},
	})
}

// ModelTitle names a provider with one of its models as "Claude Code · Opus" (tracked).
func (s *AppState) ModelTitle(provider, model string) string {
	p := s.ProviderByID(provider)
	if p == nil {
		return protocol.BackupModel{Provider: provider, Model: model}.String()
	}
	if m := findModelDef(*p, model); m != nil && m.Label != "" && (m.ID == model || slices.Contains(m.Aliases, model)) {
		model = m.Label
	}
	return protocol.BackupModel{Provider: cmp.Or(p.Label, provider), Model: model}.String()
}
