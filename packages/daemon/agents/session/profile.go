//go:build !js

package session

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Profile returns the session profile with this ID or name.
func (m *Manager) Profile(ref string) (protocol.SessionProfile, error) { return m.profiles.Find(ref) }

// applyProfile resolves the profile req names into the configuration itself, so what the session starts with is saved with it and later edits of the profile leave it alone. What the request sets wins over the profile; the profile's prompt goes ahead of the request's. It returns the zero profile when the request names none.
func (m *Manager) applyProfile(req *protocol.CreateSessionRequest) (protocol.SessionProfile, error) {
	cfg := &req.Config
	if strings.TrimSpace(cfg.ProfileID) == "" {
		return protocol.SessionProfile{}, nil
	}
	p, err := m.profiles.Find(cfg.ProfileID)
	if err != nil {
		return protocol.SessionProfile{}, err
	}
	if cfg.Provider == "" {
		cfg.Provider = p.Provider
		// A request that names its provider has settled the options too: one it leaves out may be one the user turned off.
		cfg.ProviderOptions = providers.MergeProviderOptions(p.ProviderOptions, cfg.ProviderOptions)
	}
	// Models and thinking levels belong to a provider, so a request for another provider takes neither.
	if cfg.Provider == p.Provider {
		if cfg.Model == "" {
			cfg.Model = p.Model
		}
		if cfg.ThinkingOption == "" {
			cfg.ThinkingOption = p.ThinkingOption
		}
	}
	if cfg.Mode == "" && p.Mode != "" {
		cfg.Mode = p.Mode
		if caller, ok := m.Get(req.CallerSessionID); ok {
			cfg.Mode = profileModeUnder(p.Mode, caller.Mode)
		}
	}
	cfg.SystemPrompt = strings.TrimSpace(p.SystemPrompt + "\n\n" + cfg.SystemPrompt)
	if len(p.McpServers) > 0 {
		servers := maps.Clone(p.McpServers)
		maps.Copy(servers, cfg.McpServers)
		cfg.McpServers = servers
	}
	return p, nil
}

// startMode is the mode of a session whose request names none: the default mode of its provider. A child of a session that asks before it acts asks too, since leaving the mode out must not give it more authority than its caller has.
func (m *Manager) startMode(provider, callerID string) string {
	p, ok := m.getRegistry().Get(provider)
	if !ok {
		return protocol.SessionModeDefault
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	snap := p.Snapshot(ctx)
	mode := snap.DefaultModeID
	if mode == "" || mode == protocol.ResolveSessionMode(snap.Modes, protocol.SessionModeDefault) {
		// Providers have names of their own for the mode that asks, such as OpenCode's "build".
		return protocol.SessionModeDefault
	}
	caller, ok := m.Get(callerID)
	if !ok {
		return mode
	}
	if asksFirst(caller.Mode) {
		return protocol.SessionModeDefault
	}
	mode = profileModeUnder(mode, caller.Mode)
	if !slices.ContainsFunc(snap.Modes, func(o protocol.SessionMode) bool { return o.ID == mode }) {
		return protocol.SessionModeDefault
	}
	return mode
}

// RemoteChildMode is the mode to send to another host for a child of callerID. That host does not know the caller, so the caller's mode ceiling is enforced here for both omitted and explicit modes unless the caller has full access and does not work for an outside sender.
func (m *Manager) RemoteChildMode(callerID, mode string) string {
	caller, ok := m.Get(callerID)
	if !ok {
		return mode
	}
	if isOutsideSession(caller) {
		if mode == "" {
			return protocol.SessionModeDefault
		}
		return profileModeUnder(mode, callerModeCeiling(caller))
	}
	if providers.IsFullAccessMode(caller.Mode) {
		return mode
	}
	if mode == "" {
		if caller.Mode == protocol.SessionModeAuto {
			return caller.Mode
		}
		return protocol.SessionModeDefault
	}
	return profileModeUnder(mode, caller.Mode)
}

// clampChildMode clamps an explicitly requested child mode so a session cannot spawn a child with more authority than itself.
func (m *Manager) clampChildMode(callerID, mode string) string {
	caller, ok := m.Get(callerID)
	if !ok {
		return mode
	}
	ceiling := callerModeCeiling(caller)
	if ceiling == "" {
		return mode
	}
	return profileModeUnder(mode, ceiling)
}

// CallerModeCeiling returns the highest session mode callerID may grant to itself or drive in another session, and whether it is restricted below full access.
func (m *Manager) CallerModeCeiling(callerID string) (string, bool) {
	if callerID == "" {
		return "", false
	}
	caller, ok := m.Get(callerID)
	if !ok {
		return "", false
	}
	ceiling := callerModeCeiling(caller)
	return ceiling, ceiling != ""
}

// isOutsideSession reports whether a session works for an untrusted outside sender (e.g., external chat/connector or a child descended from one).
func isOutsideSession(a protocol.SessionSnapshot) bool {
	if a.Labels["kaji.bot_outside"] != "" {
		return true
	}
	role := a.Labels["kaji.bot_role"]
	return (role == "incoming" || role == "worker") && !providers.IsFullAccessMode(a.Mode)
}

// callerModeCeiling returns the ceiling for an in-daemon session, or "" when the session has unrestricted full access.
func callerModeCeiling(caller protocol.SessionSnapshot) string {
	if isOutsideSession(caller) {
		if caller.Mode != "" && protocol.ClampSessionMode(caller.Mode, protocol.SessionModePlan) == caller.Mode {
			return caller.Mode
		}
		return protocol.SessionModeDefault
	}
	if providers.IsFullAccessMode(caller.Mode) {
		return ""
	}
	if caller.Mode == "" {
		return protocol.SessionModeDefault
	}
	return caller.Mode
}

// ClampChildMode limits an explicit requested mode to callerID's own authority, so a session that asks cannot switch itself or another session to approval-skipping full access.
func (m *Manager) ClampChildMode(callerID, mode string) string {
	if callerID == "" || mode == "" {
		return mode
	}
	caller, ok := m.Get(callerID)
	if !ok || providers.IsFullAccessMode(caller.Mode) {
		return mode
	}
	if asksFirst(caller.Mode) {
		return protocol.ClampSessionMode(mode, protocol.SessionModeDefault)
	}
	return profileModeUnder(mode, caller.Mode)
}

// CallerIsFullAccess reports whether callerID runs with full access.
func (m *Manager) CallerIsFullAccess(callerID string) bool {
	caller, ok := m.Get(callerID)
	return ok && providers.IsFullAccessMode(caller.Mode)
}

// asksFirst reports whether mode is one that asks before it acts, or only reads.
func asksFirst(mode string) bool {
	return mode == "" || protocol.ClampSessionMode(mode, protocol.SessionModeDefault) == mode
}

// profileModeUnder is the mode a profile gives a child of a session running in callerMode: a profile never gives a child more authority than its caller has. Modes above default have no order among themselves, so a caller in one of them other than full access passes on its own.
func profileModeUnder(mode, callerMode string) string {
	if callerMode == "" {
		callerMode = protocol.SessionModeDefault
	}
	mode = protocol.ClampSessionMode(mode, callerMode)
	if !providers.IsFullAccessMode(callerMode) && protocol.ClampSessionMode(mode, protocol.SessionModeDefault) != mode {
		return callerMode
	}
	return mode
}
