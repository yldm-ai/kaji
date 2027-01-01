package state

import (
	"cmp"
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// UpdateActiveSession sends a change of a session's settings. A refused one is reported, and the composer goes back to what the session has.
func (s *AppState) UpdateActiveSession(req protocol.UpdateSessionRequest) { s.changeSession(req, nil) }

// changeSession is UpdateActiveSession that calls done with the session once its host took the change.
func (s *AppState) changeSession(req protocol.UpdateSessionRequest, done func(protocol.SessionSnapshot)) {
	if req.SessionID == "" {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.composerKeepsSession(req)
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.UpdateSession(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.composerKeepsSession(req)
				s.NotifyError(locales.SessionNotChanged(s.Scope, s.FailureReason(err)))
				return
			}
			s.upsertSession(ag)
			if done != nil {
				done(ag)
			}
		})
	}()
}

// composerKeepsSession puts the composer back on the session's own settings where it still shows those of the refused change req. What was chosen since then stays.
func (s *AppState) composerKeepsSession(req protocol.UpdateSessionRequest) {
	list := s.Sessions.GetUntracked()
	i := s.sessionIdx.findSession(list, req.SessionID)
	if i < 0 || s.SelectedSessionID.GetUntracked() != req.SessionID {
		return
	}
	a := list[i]
	s.Scope.Batch(func() {
		if req.Provider != "" && s.ComposerProvider.GetUntracked() == req.Provider {
			s.ComposerProvider.Set(a.Provider)
		}
		if req.Model != "" && s.ComposerModel.GetUntracked() == req.Model {
			s.ComposerModel.Set(a.Model)
		}
		if req.Mode != "" && s.ComposerMode.GetUntracked() == req.Mode {
			s.ComposerMode.Set(a.Mode)
		}
		if req.ThinkingOption != "" && s.ComposerThinking.GetUntracked() == req.ThinkingOption {
			s.ComposerThinking.Set(a.ThinkingOption)
		}
		if req.Provider != "" || req.Model != "" {
			s.SelectedProfileID.Set(s.knownProfile(a.ProfileID))
		}
		options := s.ComposerOptions.GetUntracked()
		for key, value := range req.ProviderOptions {
			if reflect.DeepEqual(options[key], value) {
				s.ComposerOptions.Set(a.ProviderOptions)
				break
			}
		}
	})
}

// switchModeByName is "/mode name". A name the agent does not have leaves the command in the composer and says which ones it has.
func (s *AppState) switchModeByName(text, name string) {
	mode := name
	if p := s.ProviderByID(s.ComposerProvider.GetUntracked()); p != nil && len(p.Modes) > 0 {
		mode = ""
		var names []string
		for _, m := range p.Modes {
			if strings.EqualFold(m.ID, name) || strings.EqualFold(m.Label, name) {
				mode = m.ID
			}
			names = append(names, m.ID)
		}
		if mode == "" {
			s.ComposerDraft.Set(text)
			s.NotifyError(locales.ComposerNoSuchMode(s.Scope, name, strings.Join(names, ", ")))
			return
		}
	}
	s.ComposerMode.Set(mode)
	said := func(protocol.SessionSnapshot) { s.NotifyInfo(locales.ComposerModeSet(s.Scope, mode)) }
	if id := s.SelectedSessionID.GetUntracked(); id != "" {
		s.changeSession(protocol.UpdateSessionRequest{SessionID: id, Mode: mode}, said)
		return
	}
	s.draftChosen = true
	s.modeChosen = true
	said(protocol.SessionSnapshot{})
}

// handOffByName is "/handoff name". A name no ready agent has leaves the command in the composer and says which ones there are.
func (s *AppState) handOffByName(text, name string) {
	target, label := "", ""
	var names []string
	for _, p := range s.Providers.GetUntracked() {
		if !p.Enabled || p.Status != protocol.ProviderStatusReady {
			continue
		}
		if strings.EqualFold(p.Provider, name) || strings.EqualFold(p.Label, name) {
			target, label = p.Provider, cmp.Or(p.Label, p.Provider)
		}
		names = append(names, p.Provider)
	}
	if target == "" {
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.ComposerNoSuchAgent(s.Scope, name, strings.Join(names, ", ")))
		return
	}
	id := s.SelectedSessionID.GetUntracked()
	if id == "" {
		s.SelectComposerProvider(target)
		s.NotifyInfo(locales.ComposerHandedOff(s.Scope, label))
		return
	}
	s.changeSession(protocol.UpdateSessionRequest{SessionID: id, Provider: target}, func(ag protocol.SessionSnapshot) {
		if s.SelectedSessionID.GetUntracked() == ag.ID {
			s.showSession(ag.ID)
			s.RefreshComposerCommands()
		}
		s.NotifyInfo(locales.ComposerHandedOff(s.Scope, label))
	})
}
