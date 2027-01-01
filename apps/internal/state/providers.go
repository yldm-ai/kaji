package state

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/shell"
)

// providerSliceIndex caches an O(1) provider-ID-to-index map for a []protocol.ProviderSnapshotEntry
// snapshot. Retaining list prevents GC from reusing its backing array at the same address (ABA-safe).
type providerSliceIndex struct {
	ptr    *protocol.ProviderSnapshotEntry
	length int
	list   []protocol.ProviderSnapshotEntry
	byID   map[string]int
}

var cachedProviderSliceIndex atomic.Pointer[providerSliceIndex]

func getProviderSliceIndex(list []protocol.ProviderSnapshotEntry) *providerSliceIndex {
	n := len(list)
	if n == 0 {
		return nil
	}
	ptr := sliceHead(list)
	if ix := cachedProviderSliceIndex.Load(); ix != nil && ix.ptr == ptr && ix.length == n {
		return ix
	}
	byID := make(map[string]int, n)
	for i := range list {
		if _, exists := byID[list[i].Provider]; !exists {
			byID[list[i].Provider] = i
		}
	}
	ix := &providerSliceIndex{ptr: ptr, length: n, list: list, byID: byID}
	cachedProviderSliceIndex.Store(ix)
	return ix
}

// LocalProviderHost excludes explicitly configured remote endpoints even when they occupy the default host slot.
func (s *AppState) LocalProviderHost() bool {
	if s.ActiveHostID.Get() != "local" {
		return false
	}
	if s.opts.DaemonURL == "" {
		return s.opts.AutoStartLocal
	}
	u, err := url.Parse(s.opts.DaemonURL)
	return err == nil && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}

// ProviderByID returns the provider snapshot with the given id.
func (s *AppState) ProviderByID(id string) *protocol.ProviderSnapshotEntry {
	if id == "" {
		return nil
	}
	list := s.Providers.Get()
	ix := getProviderSliceIndex(list)
	if ix == nil {
		return nil
	}
	if idx, ok := ix.byID[id]; ok && idx < len(list) && list[idx].Provider == id {
		return &list[idx]
	}
	return nil
}

// ProviderExtends returns the built-in provider a custom provider profile extends, empty for built-in and unknown providers.
func (s *AppState) ProviderExtends(id string) string {
	if p := s.ProviderByID(id); p != nil {
		return p.Extends
	}
	return ""
}

// ComposerProviderEntry returns the composer's provider snapshot.
func (s *AppState) ComposerProviderEntry() *protocol.ProviderSnapshotEntry {
	return s.ProviderByID(s.ComposerProvider.Get())
}

// ComposerModelEntry returns the composer's selected model, or the provider's default model when none is selected. A model the catalog does not list, such as a full model name, keeps its own id and takes the default model's thinking levels.
func (s *AppState) ComposerModelEntry() *protocol.AgentModelDefinition {
	p := s.ComposerProviderEntry()
	if p == nil {
		return nil
	}
	id := s.ComposerModel.Get()
	def := findModelDef(*p, id)
	if def == nil || id == "" || def.ID == id {
		return def
	}
	return &protocol.AgentModelDefinition{Provider: p.Provider, ID: id, Label: id, ThinkingOptions: def.ThinkingOptions, DefaultThinkingOptionID: def.DefaultThinkingOptionID}
}

// SubagentModel is what the sessions that sessions create run on the active host, without a provider when they run what their creator runs (tracked).
func (s *AppState) SubagentModel() protocol.ChildSessionModel {
	return s.DaemonConfig.Get().ChildSessionModel
}

// SelectSubagentModel sets what such sessions run from now on, in every conversation on the active host.
func (s *AppState) SelectSubagentModel(m protocol.ChildSessionModel) {
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.ChildSessionModel = m }, nil)
}

// SubagentModelEntry is the catalog's entry of the model such sessions run, nil when they follow their creator or the catalog does not list it (tracked).
func (s *AppState) SubagentModelEntry() *protocol.AgentModelDefinition {
	m := s.SubagentModel()
	p := s.ProviderByID(m.Provider)
	if p == nil {
		return nil
	}
	if def := findModelDef(*p, m.Model); def != nil && (m.Model == "" || def.ID == m.Model) {
		return def
	}
	return nil
}

func findModelDef(p protocol.ProviderSnapshotEntry, id string) *protocol.AgentModelDefinition {
	var def *protocol.AgentModelDefinition
	for i := range p.Models {
		m := p.Models[i]
		if m.ID == id {
			return &m
		}
		if def == nil && m.IsDefault {
			def = &m
		}
	}
	if def == nil && len(p.Models) > 0 {
		m := p.Models[0]
		def = &m
	}
	return def
}

// ThinkingLevels are the thinking levels of a provider's model, or of its default model when model is empty or not in its list.
func ThinkingLevels(p protocol.ProviderSnapshotEntry, model string) []protocol.AgentSelectOption {
	if m := findModelDef(p, model); m != nil {
		return m.ThinkingOptions
	}
	return nil
}

// VisibleModels returns a provider's models in pickers: its shown-model curation when set (always keeping current), otherwise every model. A curation whose models are all gone from the catalog counts as unset.
func VisibleModels(p protocol.ProviderSnapshotEntry, current string) []protocol.AgentModelDefinition {
	if len(p.ShownModels) == 0 {
		return p.Models
	}
	shown := make(map[string]bool, len(p.ShownModels))
	for _, id := range p.ShownModels {
		shown[id] = true
	}
	if !slices.ContainsFunc(p.Models, func(m protocol.AgentModelDefinition) bool { return shown[m.ID] }) {
		return p.Models
	}
	out := make([]protocol.AgentModelDefinition, 0, len(p.ShownModels))
	for _, m := range p.Models {
		if shown[m.ID] || m.ID == current {
			out = append(out, m)
		}
	}
	return out
}

// ControlsForModel returns the provider option controls that apply to model.
func ControlsForModel(p protocol.ProviderSnapshotEntry, model string) []protocol.AgentOptionControl {
	var out []protocol.AgentOptionControl
	for _, c := range p.Controls {
		if c.AppliesTo(model) {
			out = append(out, c)
		}
	}
	return out
}

func defaultThinking(m *protocol.AgentModelDefinition) string {
	if m == nil || len(m.ThinkingOptions) == 0 {
		return ""
	}
	if m.DefaultThinkingOptionID != "" {
		return m.DefaultThinkingOptionID
	}
	for _, o := range m.ThinkingOptions {
		if o.IsDefault {
			return o.ID
		}
	}
	return m.ThinkingOptions[0].ID
}

func hasThinking(m *protocol.AgentModelDefinition, id string) bool {
	if m == nil {
		return false
	}
	for _, o := range m.ThinkingOptions {
		if o.ID == id {
			return true
		}
	}
	return false
}

func hasModeID(p protocol.ProviderSnapshotEntry, id string) bool {
	for _, m := range p.Modes {
		if m.ID == id {
			return true
		}
	}
	return false
}

// pruneOptions keeps only the option keys the controls still offer.
func pruneOptions(opts map[string]any, controls []protocol.AgentOptionControl) map[string]any {
	if len(opts) == 0 {
		return nil
	}
	offered := make(map[string]bool, len(controls))
	for _, c := range controls {
		offered[c.Key] = true
	}
	out := make(map[string]any, len(opts))
	for k, v := range opts {
		if offered[k] {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SelectComposerProvider switches the composer to a provider with the model, mode and thinking level last used with it, else the provider's defaults.
func (s *AppState) SelectComposerProvider(id string) { s.selectComposerProvider(id, "") }

// SelectModel switches the composer (and active session) to a model of any provider.
func (s *AppState) SelectModel(provider, model string) {
	if provider == s.ComposerProvider.GetUntracked() {
		s.SelectComposerModel(model)
		return
	}
	s.selectComposerProvider(provider, model)
}

// defaultModeOf is the mode that new sessions of a provider start in unless the user chooses another.
func (s *AppState) defaultModeOf(id string) string {
	for _, p := range s.Providers.GetUntracked() {
		if p.Provider != id {
			continue
		}
		if p.DefaultModeID == "" && len(p.Modes) > 0 {
			return p.Modes[0].ID
		}
		return cmp.Or(p.DefaultModeID, protocol.SessionModeDefault)
	}
	return protocol.SessionModeDefault
}

// modeUnchosen reports whether the mode of the new session being composed is only its provider's default (or not explicitly chosen yet), which says nothing about another provider.
func (s *AppState) modeUnchosen() bool {
	mode := s.ComposerMode.GetUntracked()
	return s.SelectedSessionID.GetUntracked() == "" && (!s.modeChosen || mode == "" || mode == s.defaultModeOf(s.ComposerProvider.GetUntracked()))
}

// newSessionComposerMode returns the mode to send for a newly created session, or "" when the user has not chosen one (so the host applies the provider's authoritative default mode).
func (s *AppState) newSessionComposerMode() string {
	provider := s.ComposerProvider.GetUntracked()
	prefMode := s.Chat.Preferences.GetUntracked().ProviderPreferences[provider].Mode
	if s.SelectedSessionID.GetUntracked() != "" {
		return prefMode
	}
	if s.modeUnchosen() && prefMode == "" {
		return ""
	}
	return s.ComposerMode.GetUntracked()
}

// selectComposerProvider is SelectComposerProvider with the model wanted, "" for the one last used.
func (s *AppState) selectComposerProvider(id, wanted string) {
	p := s.ProviderByID(id)
	if p == nil {
		return
	}
	s.composeWith(*p, wanted)
	if ag := s.SelectedSession(); ag != nil {
		s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: ag.ID, Provider: id, Model: s.ComposerModel.GetUntracked(), Mode: s.ComposerMode.GetUntracked(), ThinkingOption: s.ComposerThinking.GetUntracked()})
	}
	s.RememberComposerSelection()
	s.RefreshComposerCommands()
}

// composeWith sets the composer up for provider p and the model wanted, "" for the one last used, with the mode and thinking level last used with them.
func (s *AppState) composeWith(p protocol.ProviderSnapshotEntry, wanted string) {
	id := p.Provider
	pref := s.Chat.Preferences.GetUntracked().ProviderPreferences[id]
	unchosen := s.modeUnchosen()
	s.Scope.Batch(func() {
		s.ComposerProvider.Set(id)
		model := findModelDef(p, cmp.Or(wanted, pref.Model))
		if model != nil {
			s.ComposerModel.Set(model.ID)
		} else {
			s.ComposerModel.Set("")
		}
		if pref.Mode != "" && hasModeID(p, pref.Mode) {
			s.ComposerMode.Set(pref.Mode)
		} else if unchosen || !hasModeID(p, s.ComposerMode.GetUntracked()) {
			s.ComposerMode.Set(s.defaultModeOf(id))
		}
		thinking := defaultThinking(model)
		if model != nil {
			if t := pref.ThinkingByModel[model.ID]; t != "" && hasThinking(model, t) {
				thinking = t
			}
		}
		s.ComposerThinking.Set(thinking)
		modelID := ""
		if model != nil {
			modelID = model.ID
		}
		s.ComposerOptions.Set(pruneOptions(s.ComposerOptions.GetUntracked(), ControlsForModel(p, modelID)))
	})
}

// SelectComposerModel switches the composer model, keeping the thinking level when the model offers it and otherwise using the model's default.
func (s *AppState) SelectComposerModel(id string) {
	p := s.ComposerProviderEntry()
	if p == nil {
		return
	}
	model := findModelDef(*p, id)
	s.Scope.Batch(func() {
		s.ComposerModel.Set(id)
		if !hasThinking(model, s.ComposerThinking.GetUntracked()) {
			s.ComposerThinking.Set(defaultThinking(model))
		}
		s.ComposerOptions.Set(pruneOptions(s.ComposerOptions.GetUntracked(), ControlsForModel(*p, id)))
	})
	if ag := s.SelectedSession(); ag != nil {
		s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: ag.ID, Model: id, ThinkingOption: s.ComposerThinking.GetUntracked()})
	}
	s.RememberComposerSelection()
}

// SelectComposerMode switches the composer (and active session) mode.
func (s *AppState) SelectComposerMode(id string) {
	s.ComposerMode.Set(id)
	if s.SelectedSessionID.GetUntracked() == "" {
		s.modeChosen = true
	}
	if ag := s.SelectedSession(); ag != nil {
		s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: ag.ID, Mode: id})
	}
	s.RememberComposerSelection()
}

// SelectComposerThinking switches the composer (and active session) thinking level.
func (s *AppState) SelectComposerThinking(id string) {
	s.ComposerThinking.Set(id)
	if ag := s.SelectedSession(); ag != nil {
		s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: ag.ID, ThinkingOption: id})
	}
	s.RememberComposerSelection()
}

// SetComposerOption sets one provider option (a feature toggle or select); nil clears it.
func (s *AppState) SetComposerOption(key string, value any) {
	next := make(map[string]any)
	for k, v := range s.ComposerOptions.GetUntracked() {
		next[k] = v
	}
	if value == nil {
		delete(next, key)
	} else {
		next[key] = value
	}
	if len(next) == 0 {
		next = nil
	}
	s.ComposerOptions.Set(next)
	if s.SelectedSessionID.GetUntracked() == "" {
		s.draftChosen = true
	}
	if ag := s.SelectedSession(); ag != nil {
		s.UpdateActiveSession(protocol.UpdateSessionRequest{SessionID: ag.ID, ProviderOptions: map[string]any{key: value}})
	}
}

// RefreshComposerCommands reloads slash commands (built-in, plugin and the composer provider's own) and the provider's subagents for the selected workspace.
func (s *AppState) RefreshComposerCommands() {
	cl := s.Client()
	if cl == nil {
		return
	}
	of := s.askCommands()
	s.loadSubagents(cl)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		cmds, err := cl.ListCommandsFor(ctx, of.provider, of.cwd)
		if err != nil {
			return
		}
		s.Scope.Post(func() {
			if s.Client() == cl && s.commandsOf == of && s.ComposerProvider.GetUntracked() == of.provider {
				s.Commands.Set(cmds)
			}
		})
	}()
}

// commandSource says which provider and directory slash commands are read for.
type commandSource struct{ provider, cwd string }

// askCommands returns what the composer needs the slash commands of, and has answers about anything else dropped from now on.
func (s *AppState) askCommands() commandSource {
	s.commandsOf = commandSource{s.ComposerProvider.GetUntracked(), s.selectedWorkspaceCwdUntracked()}
	return s.commandsOf
}

// loadSubagents reads the subagents of the composer's provider in the selected workspace. A daemon from before subagents were listed answers with an error, which leaves none.
func (s *AppState) loadSubagents(cl *client.Client) {
	of := protocol.SubagentDefinitionsRequest{Provider: s.ComposerProvider.GetUntracked(), Cwd: s.selectedWorkspaceCwdUntracked()}
	if of != s.subagentsOf {
		s.subagentsOf = of
		s.Subagents.Set(nil)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		list, _ := cl.ListSubagentDefinitions(ctx, of.Provider, of.Cwd)
		s.Scope.Post(func() {
			if s.Client() == cl && s.subagentsOf == of {
				s.Subagents.Set(list)
			}
		})
	}()
}

// SaveProviderConf edits one providers.<id> config entry and saves the daemon config.
func (s *AppState) SaveProviderConf(id string, edit func(*protocol.ProviderUserConf)) {
	s.SaveProviderConfThen(id, edit, func() {})
}

// SaveProviderConfThen is SaveProviderConf with after, which runs on the UI thread once the daemon has the edit.
func (s *AppState) SaveProviderConfThen(id string, edit func(*protocol.ProviderUserConf), after func()) {
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) {
		next := make(map[string]protocol.ProviderUserConf, len(cfg.Providers)+1)
		for k, v := range cfg.Providers {
			next[k] = v
		}
		conf := next[id]
		edit(&conf)
		next[id] = conf
		cfg.Providers = next
	}, func(protocol.DaemonConfig) {
		after()
		s.RefreshProviders()
	})
}

// ParseCustomACPCommand splits a custom ACP agent command line into the executable and its arguments with POSIX shell rules, so quoted paths such as `"/Applications/My Session/session" --acp` stay one word. The command runs on the connected daemon's host, which may not be this machine, so nothing expands against this app's environment: `~` and `$HOME` become a leading `~` that the daemon resolves to its own home, and any other variable stays as written.
func ParseCustomACPCommand(line string) (command string, args []string, err error) {
	fields, err := shell.Fields(line, func(name string) string {
		switch name {
		case "IFS":
			// Unset, so words split on the default blanks.
			return ""
		case "HOME":
			return "~"
		}
		return "$" + name
	})
	if err != nil {
		return "", nil, err
	}
	if len(fields) == 0 || fields[0] == "" {
		return "", nil, errors.New("empty command")
	}
	return fields[0], fields[1:], nil
}

// RemoveProvider deletes a custom provider (an `extends` profile or a custom ACP entry) from the daemon config.
func (s *AppState) RemoveProvider(id string) {
	if s.Client() == nil {
		return
	}
	if s.ComposerProvider.GetUntracked() == id {
		s.ComposerProvider.Set("demo")
	}
	s.saveDaemonConfig(func(cfg *protocol.DaemonConfig) {
		next := make(map[string]protocol.ProviderUserConf, len(cfg.Providers))
		for k, v := range cfg.Providers {
			if k != id {
				next[k] = v
			}
		}
		cfg.Providers = next
		custom := make([]protocol.CustomACPProviderConfig, 0, len(cfg.CustomACP))
		for _, c := range cfg.CustomACP {
			if c.ID != id {
				custom = append(custom, c)
			}
		}
		cfg.CustomACP = custom
	})
}

// saveDaemonConfig edits and saves the daemon config, then reloads the providers once it is saved.
func (s *AppState) saveDaemonConfig(edit func(*protocol.DaemonConfig)) {
	s.UpdateDaemonConfig(edit, func(protocol.DaemonConfig) { s.RefreshProviders() })
}

// RefreshProviders reloads provider snapshots.
func (s *AppState) RefreshProviders() {
	cl := s.Client()
	if cl == nil {
		return
	}
	reads := s.providerReads
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		provs, err := cl.ListProviders(ctx)
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if err == nil {
				s.setProviders(provs, reads)
			} else if s.Shell.OnboardingOpen.GetUntracked() {
				s.NotifyError(err.Error())
			}
		})
	}()
}

// setProviders applies a provider list asked for when providerReads was since. A provider refreshed on its own meanwhile keeps that newer entry, as the list may still lack the models the refresh found.
func (s *AppState) setProviders(list []protocol.ProviderSnapshotEntry, since uint64) {
	list = slices.Clone(list)
	for _, cur := range s.Providers.GetUntracked() {
		if s.providerReadAt[cur.Provider] <= since {
			continue
		}
		if i := slices.IndexFunc(list, func(p protocol.ProviderSnapshotEntry) bool { return p.Provider == cur.Provider }); i >= 0 {
			list[i] = cur
		}
	}
	s.showProviders(list)
}

// showProviders puts the host's agents up and has the new session's draft follow them.
func (s *AppState) showProviders(list []protocol.ProviderSnapshotEntry) {
	unchosen := s.modeUnchosen()
	s.Providers.Set(list)
	// The preferences may come before the list that says what the provider's default mode is.
	if id := s.ComposerProvider.GetUntracked(); unchosen && s.Chat.Preferences.GetUntracked().ProviderPreferences[id].Mode == "" {
		s.ComposerMode.Set(s.defaultModeOf(id))
	}
	s.followStartAgent()
}

// upsertProvider replaces one provider snapshot in the list.
func (s *AppState) upsertProvider(p protocol.ProviderSnapshotEntry) {
	if s.providerReadAt == nil {
		s.providerReadAt = make(map[string]uint64)
	}
	s.providerReads++
	s.providerReadAt[p.Provider] = s.providerReads
	list := append([]protocol.ProviderSnapshotEntry(nil), s.Providers.GetUntracked()...)
	for i := range list {
		if list[i].Provider == p.Provider {
			list[i] = p
			s.showProviders(list)
			return
		}
	}
	s.showProviders(append(list, p))
}

// RefreshProviderCatalog re-discovers one provider's models and modes; done runs on the UI thread, also without an answer.
func (s *AppState) RefreshProviderCatalog(id string, done func(err error)) {
	cl := s.Client()
	if cl == nil {
		if done != nil {
			done(s.offline())
		}
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		snap, err := cl.RefreshProvider(ctx, id)
		s.Scope.Post(func() {
			// The connection may have been made anew meanwhile, or to another host. The caller waits either way.
			if s.Client() == cl && snap.Provider != "" {
				s.upsertProvider(snap)
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// LoadProviderDiagnostic fetches a provider's diagnostic report; done runs on the UI thread.
func (s *AppState) LoadProviderDiagnostic(id string, done func(protocol.ProviderDiagnostic, error)) {
	cl := s.Client()
	if cl == nil {
		done(protocol.ProviderDiagnostic{}, s.offline())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		diag, err := cl.ProviderDiagnostic(ctx, id)
		s.Scope.Post(func() { done(diag, err) })
	}()
}

// CheckProviderUpdate checks one provider for a newer release; done runs on the UI thread.
func (s *AppState) CheckProviderUpdate(id string, done func(protocol.ProviderUpdateCheck, error)) {
	cl := s.Client()
	if cl == nil {
		done(protocol.ProviderUpdateCheck{}, s.offline())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		check, err := cl.CheckProviderUpdate(ctx, id, true)
		s.Scope.Post(func() { done(check, err) })
	}()
}

// UpdateProviderCLI runs a provider's own updater; done runs on the UI thread.
func (s *AppState) UpdateProviderCLI(id string, done func(protocol.ProviderUpdateResult, error)) {
	cl := s.Client()
	if cl == nil {
		done(protocol.ProviderUpdateResult{}, s.offline())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
		defer cancel()
		res, err := cl.UpdateProvider(ctx, id)
		s.Scope.Post(func() { done(res, err) })
		if err == nil {
			s.RefreshProviders()
		}
	}()
}

// CheckProviderUpdates looks for newer releases of all agents; the daemon asks the vendors at most once an hour. It is called when the list of agents opens, so a failure says nothing.
func (s *AppState) CheckProviderUpdates() {
	cl := s.Client()
	if cl == nil {
		return
	}
	reads := s.providerReads
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		list, err := cl.CheckProviderUpdates(ctx, false)
		s.Scope.Post(func() {
			if err == nil && s.Client() == cl {
				s.setProviders(list, reads)
			}
		})
	}()
}

// ProviderUpdates is the outcome of UpdateAllProviders: the labels of the agents by what became of them.
type ProviderUpdates struct {
	Updated, Busy []string
	// Failed are the errors, which name their agent.
	Failed []string
}

// UpdateAllProviders updates every outdated agent of the active host in turn. working runs on the UI thread with the label of the one that begins, and done with the outcome.
func (s *AppState) UpdateAllProviders(working func(label string), done func(ProviderUpdates)) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	outdated := protocol.OutdatedProviders(s.Providers.GetUntracked())
	go func() {
		var out ProviderUpdates
		var refused []error
		for _, p := range outdated {
			s.Scope.Post(func() { working(p.Label) })
			ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
			res, err := cl.UpdateIdleProvider(ctx, p.Provider)
			cancel()
			switch {
			case err != nil:
				refused = append(refused, err)
			case res.Busy:
				out.Busy = append(out.Busy, p.Label)
			default:
				out.Updated = append(out.Updated, p.Label)
			}
		}
		s.Scope.Post(func() {
			for _, err := range refused {
				out.Failed = append(out.Failed, s.UserError(err))
			}
			done(out)
		})
		s.RefreshProviders()
	}()
}

// LoadACPCatalog fetches the ACP agent presets; done runs on the UI thread.
func (s *AppState) LoadACPCatalog(done func([]protocol.ACPCatalogEntry, error)) {
	cl := s.Client()
	if cl == nil {
		done(nil, s.offline())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		entries, err := cl.ListACPCatalog(ctx)
		s.Scope.Post(func() { done(entries, err) })
	}()
}

// AddProviderAccount adds a further account of an agent under name. done gets the provider it became, once the list of providers has it, on the UI thread.
func (s *AppState) AddProviderAccount(agent, name string, done func(provider string, err error)) {
	cl := s.Client()
	if cl == nil {
		done("", errNotConnected)
		return
	}
	reads := s.providerReads
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.AddProviderAccount(ctx, agent, name)
		var list []protocol.ProviderSnapshotEntry
		if err == nil {
			list, err = cl.ListProviders(ctx)
		}
		s.Scope.Post(func() {
			if s.Client() == cl && res.Provider != "" {
				s.applyDaemonConfigRead(res.Config)
			}
			if s.Client() == cl && err == nil {
				s.setProviders(list, reads)
			}
			done(res.Provider, err)
		})
	}()
}

// AddACPPreset adds an ACP preset as a provider; done runs on the UI thread.
func (s *AppState) AddACPPreset(id string, done func(error)) {
	cl := s.Client()
	if cl == nil {
		done(s.offline())
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cfg, err := cl.AddACPCatalogEntry(ctx, id)
		s.Scope.Post(func() {
			if err == nil && s.Client() == cl {
				s.applyDaemonConfigRead(cfg)
			}
			done(err)
		})
		if err == nil {
			s.RefreshProviders()
		}
	}()
}

// SaveSessionProfile creates or updates a session profile; done runs on the UI thread.
func (s *AppState) SaveSessionProfile(p protocol.SessionProfile, done func(error)) {
	cl := s.Client()
	if cl == nil {
		done(errors.New(locales.DaemonNotConnected(s.Scope)))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := cl.SaveProfile(ctx, p)
		s.Scope.Post(func() { done(err) })
		if err == nil {
			s.RefreshTunnelsAndHub()
		}
	}()
}

// ApplicableProfiles returns the session profiles whose provider is registered and enabled (Paseo agent-profiles/internal/applicable-profiles.ts).
func (s *AppState) ApplicableProfiles() []protocol.SessionProfile {
	provs := s.Providers.Get()
	ix := getProviderSliceIndex(provs)
	var out []protocol.SessionProfile
	for _, p := range s.Profiles.Get() {
		if p.Provider == "" {
			out = append(out, p)
			continue
		}
		if ix != nil {
			if idx, ok := ix.byID[p.Provider]; ok && idx < len(provs) && provs[idx].Enabled {
				out = append(out, p)
			}
		}
	}
	return out
}
