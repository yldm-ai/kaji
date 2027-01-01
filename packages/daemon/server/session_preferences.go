//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const sessionPreferencesKey = "session-preferences"

// sessionPreferencesRaw returns the pre-marshaled JSON of the current stored session preferences
// when cached, avoiding per-request json.Marshal reflection on MsgSessionPreferencesGetReq.
func (d *Daemon) sessionPreferencesRaw() (json.RawMessage, error) {
	d.preferencesMu.Lock()
	if d.preferencesLoaded && d.preferencesStored && len(d.preferencesRaw) > 0 {
		raw := d.preferencesRaw
		d.preferencesMu.Unlock()
		return raw, nil
	}
	d.preferencesMu.Unlock()
	prefs, err := d.sessionPreferences(nil)
	if err != nil {
		return nil, err
	}
	d.preferencesMu.Lock()
	if d.preferencesStored && len(d.preferencesRaw) > 0 {
		raw := d.preferencesRaw
		d.preferencesMu.Unlock()
		return raw, nil
	}
	d.preferencesMu.Unlock()
	b, err := marshalWireJSON(prefs)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(b), nil
}

// Serialize changes on the host so concurrent edits from paired clients cannot replace unrelated choices. Background services keep their separately configured defaults.
func (d *Daemon) sessionPreferences(change *protocol.SessionPreferenceChange) (protocol.SessionPreferences, error) {
	d.preferencesMu.Lock()
	defer d.preferencesMu.Unlock()
	var prefs protocol.SessionPreferences
	if d.preferencesLoaded {
		if d.preferencesStored {
			prefs = d.preferencesCached
		} else {
			cfg := d.cfgMgr.Config()
			prefs.Provider = cfg.DefaultProvider
			if cfg.DefaultProvider != "" && cfg.DefaultModel != "" {
				prefs.ProviderPreferences = map[string]protocol.ProviderPreference{cfg.DefaultProvider: {Model: cfg.DefaultModel}}
			}
		}
	} else {
		data, found, err := d.secrets.GetInternal(sessionPreferencesKey)
		if err != nil {
			return prefs, err
		}
		if found {
			if err := unmarshalWireJSON([]byte(data), &prefs); err != nil {
				return protocol.SessionPreferences{}, err
			}
			prefs = prefs.DropUnchosenModes()
			d.preferencesCached = prefs
			if encoded, merr := marshalWireJSON(prefs); merr == nil {
				d.preferencesRaw = json.RawMessage(encoded)
			}
			d.preferencesStored = true
		} else {
			cfg := d.cfgMgr.Config()
			prefs.Provider = cfg.DefaultProvider
			if cfg.DefaultProvider != "" && cfg.DefaultModel != "" {
				prefs.ProviderPreferences = map[string]protocol.ProviderPreference{cfg.DefaultProvider: {Model: cfg.DefaultModel}}
			}
			d.preferencesStored = false
			d.preferencesRaw = nil
		}
		d.preferencesLoaded = true
	}
	if change == nil {
		return prefs, nil
	}
	if change.Provider == "" {
		if len(change.WorktreeByProject) == 0 || len(change.WorktreeByProject) > 2 || change.Model != nil || change.Mode != "" || change.Thinking != "" {
			return prefs, errors.New("invalid project preference")
		}
		for path := range change.WorktreeByProject {
			if strings.TrimSpace(path) == "" || len(path) > 4096 || strings.ContainsRune(path, 0) {
				return prefs, errors.New("invalid project path")
			}
		}
	} else {
		if len(change.WorktreeByProject) != 0 || len(change.Provider) > 512 || len(change.Mode) > 512 || len(change.Thinking) > 512 || change.Model != nil && len(*change.Model) > 1024 {
			return prefs, errors.New("invalid session preference")
		}
	}
	next := prefs.With(*change)
	next.Revision++
	next.ModesChosen, next.AllModesChosen = true, true
	encoded, err := marshalWireJSON(next)
	if err != nil {
		return prefs, err
	}
	if len(encoded) > 1<<20 {
		return prefs, errors.New("session preferences exceed storage limit")
	}
	if err = d.secrets.SetInternal(sessionPreferencesKey, string(encoded)); err != nil {
		return prefs, err
	}
	d.preferencesCached = next
	d.preferencesRaw = json.RawMessage(encoded)
	d.preferencesLoaded = true
	d.preferencesStored = true
	d.broadcastSessionEvent(protocol.MsgSessionPreferencesEvent, d.preferencesRaw)
	return next, nil
}

// The provider registry needs the original environments. Never alter its maps or send their contents back to a client.
func publicDaemonConfig(cfg protocol.DaemonConfig) protocol.DaemonConfig {
	cfg.Providers = maps.Clone(cfg.Providers)
	for id, p := range cfg.Providers {
		p.HasSecret = slices.ContainsFunc(protocol.ProviderSecretEnvs, func(name string) bool {
			return name != protocol.KajiAgentHeadersEnv && name != protocol.KajiAgentSearchKeyEnv && p.Env[name] != ""
		})
		p.HasSearchKey = p.Env[protocol.KajiAgentSearchKeyEnv] != ""
		// Headers that cannot be read are reported by the provider itself.
		headers, _ := protocol.ParseHeaderLines(p.Env[protocol.KajiAgentHeadersEnv])
		p.HeaderNames = slices.Sorted(maps.Keys(headers))
		p.Env = nil
		cfg.Providers[id] = p
	}
	cfg.CustomACP = slices.Clone(cfg.CustomACP)
	for i := range cfg.CustomACP {
		cfg.CustomACP[i].Env = nil
	}
	cfg.TerminalProfiles = slices.Clone(cfg.TerminalProfiles)
	for i := range cfg.TerminalProfiles {
		cfg.TerminalProfiles[i].Env = nil
	}
	return cfg
}

func isKajiAgentConf(id string, p protocol.ProviderUserConf) bool {
	return id == protocol.KajiAgentProviderID || p.Extends == protocol.KajiAgentProviderID
}

// outdatedSecrets are the variables of Kaji's own agent that were entered for a service it no longer uses, so that the next one does not get them.
func outdatedSecrets(next, old map[string]any) []string {
	var names []string
	if protocol.KajiAgentServiceOrigin(next) != protocol.KajiAgentServiceOrigin(old) {
		names = append(names, protocol.KajiAgentAPIKeyEnv, protocol.KajiAgentHeadersEnv)
	}
	service, address := protocol.KajiAgentSearch(next)
	if oldService, oldAddress := protocol.KajiAgentSearch(old); service != oldService || address != oldAddress {
		names = append(names, protocol.KajiAgentSearchKeyEnv)
	}
	return names
}

// nextEnvironment is the environment a profile has once a client sent it with sent. outdated names the saved variables that do not stay.
func nextEnvironment(sent, old map[string]string, outdated []string) map[string]string {
	if slices.ContainsFunc(outdated, func(name string) bool { return old[name] != "" }) {
		old = maps.Clone(old)
		for _, name := range outdated {
			delete(old, name)
		}
	}
	if sent == nil {
		return old
	}
	sent = maps.Clone(sent)
	if text, ok := sent[protocol.KajiAgentHeadersEnv]; ok {
		sent[protocol.KajiAgentHeadersEnv] = protocol.KeepHeaderValues(text, old[protocol.KajiAgentHeadersEnv])
	}
	// The settings form sends secrets alone, because it never sees the other variables.
	for name := range sent {
		if !slices.Contains(protocol.ProviderSecretEnvs, name) {
			return sent
		}
	}
	if len(sent) == 0 {
		return sent
	}
	env := maps.Clone(old)
	if env == nil {
		env = make(map[string]string)
	}
	for name, secret := range sent {
		env[name] = secret
		if secret == "" {
			delete(env, name)
		}
	}
	return env
}

// Omitted environments in a settings round trip keep their previous values. Removing a profile removes its environment too.
func preserveEnvironments(next *protocol.DaemonConfig, previous protocol.DaemonConfig) {
	for id, p := range next.Providers {
		p.HasSecret, p.HasSearchKey, p.HeaderNames = false, false, nil
		old := previous.Providers[id]
		var outdated []string
		if isKajiAgentConf(id, p) {
			outdated = outdatedSecrets(p.Options, old.Options)
		}
		p.Env = nextEnvironment(p.Env, old.Env, outdated)
		next.Providers[id] = p
	}
	for i, p := range next.CustomACP {
		if p.Env == nil && p.ID != "" {
			for _, old := range previous.CustomACP {
				if old.ID == p.ID {
					next.CustomACP[i].Env = old.Env
					break
				}
			}
		}
	}
	for i, p := range next.TerminalProfiles {
		if p.Env == nil && p.ID != "" {
			for _, old := range previous.TerminalProfiles {
				if old.ID == p.ID {
					next.TerminalProfiles[i].Env = old.Env
					break
				}
			}
		}
	}
}
