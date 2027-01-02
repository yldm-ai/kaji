//go:build !js

package providers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// catalogTTL is how long a discovered model/mode catalog is reused before a background refresh.
	catalogTTL = 10 * time.Minute
	// catalogRefreshTimeout bounds one catalog probe (Paseo's default catalogRefreshTimeoutMs).
	catalogRefreshTimeout = 2 * time.Minute
)

// profileProvider applies one providers.<id> config entry to a provider adapter: its identity (id, label, extends), launch overrides, static or additional models, option defaults and enablement, plus the runtime-discovered catalog cache.
type profileProvider struct {
	id   string
	kind string // built-in provider id the adapter implements, or "acp"
	base Provider
	// turns runs the turns of base: base itself, or base with its sessions in worker processes.
	turns  Provider
	conf   protocol.ProviderUserConf
	launch LaunchOverride
	// launchErr is why the launch cannot work here at all.
	launchErr error
	// builtinProfile keeps a bundled profile's source distinct from user profiles.
	builtinProfile bool
	// localGateway is the address of the gateway on this computer that the profile needs, or "".
	localGateway string
	// routed marks a built-in EveryAPI profile, which runs the adapter of the provider it extends.
	routed          bool
	everyAPIToolStr string
	everyAPIExtends string

	// ctx is the owning registry's lifetime; probes stop when it is canceled.
	ctx context.Context
	// announce tells the registry that the first answer about the models is there. Nil for a profile without a registry.
	announce   func()
	mu         sync.Mutex
	catalog    *ProviderCatalog
	catalogAt  time.Time
	catalogErr error
	refreshing bool
	// signedOut is what the agent's own program said about its account when the catalog was read.
	signedOut bool
	// catalogRouted is whether the catalog was read through EveryAPI because the agent has no account of its own.
	catalogRouted bool
	refreshDone   chan struct{}
	// remapSrc is the list of base that remappedModels was made from. Keeping it keeps its memory from being given to another list, which would pass for the same one.
	remapSrc       []protocol.AgentModelDefinition
	remappedModels []protocol.AgentModelDefinition
}

func newProfileProvider(id, kind string, base Provider, conf protocol.ProviderUserConf) *profileProvider {
	label := conf.Label
	cmd := append([]string(nil), conf.Command...)
	return &profileProvider{
		id:              id,
		kind:            kind,
		base:            base,
		turns:           base,
		conf:            conf,
		everyAPIToolStr: everyAPITool(cmd),
		launch: LaunchOverride{
			Command:         cmd,
			Env:             conf.Env,
			DisallowedTools: conf.DisallowedTools,
			ProfileID:       id,
			ProfileLabel:    label,
		},
	}
}

func (p *profileProvider) ID() string { return p.id }

// Unwrap returns the underlying adapter wrapped by this profile.
func (p *profileProvider) Unwrap() Provider { return p.base }

// autoRefreshEnabled reports whether listing providers may start background catalog discovery. KAJI_PROVIDER_CATALOG_REFRESH=manual limits discovery to explicit refreshes (Settings > Providers > Refresh, `kaji provider refresh`).
func autoRefreshEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("KAJI_PROVIDER_CATALOG_REFRESH")), "manual")
}

// Kind returns the adapter kind (built-in provider id or "acp").
func (p *profileProvider) Kind() string { return p.kind }

// Disabled reports whether the entry is hidden with `disabled: true`.
func (p *profileProvider) Disabled() bool { return p.conf.Disabled }

func (p *profileProvider) Capabilities() protocol.AgentCapabilityFlags {
	caps := p.base.Capabilities()
	if v, set := optionBool(p.conf.Options, "supportsMcpServers"); set && !v {
		caps.SupportsMcpServers = false
	}
	return caps
}

func (p *profileProvider) isCustom() bool { return p.conf.Extends != "" && p.id != p.kind }

func (p *profileProvider) Snapshot(ctx context.Context) protocol.ProviderSnapshotEntry {
	return p.snapshot(ctx, nil)
}

// snapshot describes the provider with inProject, its catalog in one project, or with the catalog it keeps when that is nil.
func (p *profileProvider) snapshot(ctx context.Context, inProject *ProviderCatalog) protocol.ProviderSnapshotEntry {
	snap := p.base.Snapshot(ctx)
	snap.Provider = p.id
	if p.conf.Label != "" {
		snap.Label = p.conf.Label
	}
	if snap.Label == "" {
		snap.Label = p.id
	}
	if p.conf.Description != "" {
		snap.Description = p.conf.Description
	}
	if p.isCustom() {
		snap.Extends = p.conf.Extends
		snap.Source = "custom"
		snap.AccountDir = accountDir(p.kind, p.conf.Env)
	}
	if p.builtinProfile {
		snap.Source = "builtin"
	}
	snap.Enabled = !p.conf.Disabled
	launchResolved := false
	launchOK := false
	if len(p.launch.Command) > 0 {
		bin, ok := p.launch.resolveBinary("", "")
		launchResolved = true
		launchOK = ok
		snap.BinaryPath = bin
		snap.Version = ""
		snap.Error = ""
		if ok {
			snap.Status, snap.Version, snap.Error = installed(ctx, bin, true, p.launch.ownPath())
		} else {
			snap.Status = protocol.ProviderStatusUnavailable
		}
		if err := p.everyAPIProblem(ctx, ok); err != nil {
			snap.Status = protocol.ProviderStatusUnavailable
			snap.Error = err.Error()
			snap.SignedOut = errors.Is(err, errEveryAPISignedOut)
		}
	}
	if p.routed {
		p.describeEveryAPI(&snap, launchResolved, launchOK)
	}

	if snap.Enabled && snap.Status == protocol.ProviderStatusReady {
		if err := p.gatewayProblem(ctx); err != nil {
			snap.Status, snap.Error = protocol.ProviderStatusUnavailable, err.Error()
		}
	}

	cat, catalogErr := inProject, error(nil)
	if cat == nil {
		cat, catalogErr = p.cachedCatalog(snap.Status == protocol.ProviderStatusReady && snap.Enabled)
		_, snap.ProjectCatalog = p.base.(ProjectCatalogProvider)
	}
	if cat != nil {
		if len(cat.Models) > 0 {
			snap.Models = cat.Models
		}
		snap.ModelsComplete = cat.ModelsComplete
		if len(cat.Modes) > 0 {
			snap.Modes = cat.Modes
			if !hasMode(cat.Modes, snap.DefaultModeID) {
				snap.DefaultModeID = cat.Modes[0].ID
			}
		}
		if len(cat.Controls) > 0 {
			snap.Controls = cat.Controls
		}
	} else {
		_, snap.CatalogPending = p.base.(CatalogProvider)
	}
	if catalogErr != nil {
		snap.CatalogError = catalogErr.Error()
		// On a busy computer the probe of the version can give up, and only the catalog knows that the program is too old.
		if old := (*openCodeOutdatedError)(nil); errors.As(catalogErr, &old) && snap.Status == protocol.ProviderStatusReady {
			snap.Status, snap.Error = protocol.ProviderStatusUnavailable, old.Error()
		}
		if IsSignInError(catalogErr) {
			snap.CatalogErrorCode = protocol.ProviderErrSignIn
		}
	}

	if snap.Enabled && snap.Status == protocol.ProviderStatusReady && p.isSignedOut() && !p.canBorrowEveryAPI() {
		snap.Status = protocol.ProviderStatusUnavailable
		snap.SignedOut = true
		snap.Error = p.base.(interface{ signInError() error }).signInError().Error()
	}

	hasOverrides := len(p.conf.Models) > 0 || len(p.conf.AdditionalModels) > 0
	if hasOverrides || p.conf.DefaultModel != "" {
		describe := func(string) (protocol.AgentModelDefinition, bool) { return protocol.AgentModelDefinition{}, false }
		if d, ok := p.base.(ModelDescriber); ok {
			describe = d.DescribeModel
		}
		if hasOverrides {
			snap.Models = applyProfileModels(snap.Models, p.conf.Models, p.conf.AdditionalModels, describe)
		} else if len(snap.Models) > 0 {
			snap.Models = append([]protocol.AgentModelDefinition(nil), snap.Models...)
		}
		if id := p.conf.DefaultModel; id != "" && len(p.conf.Models) == 0 && findModel(snap.Models, id) == nil {
			if md, ok := describe(id); ok {
				snap.Models = append(snap.Models, md)
			}
		}
		if len(p.conf.Models) > 0 {
			// The user's own list may leave out models that the provider runs.
			snap.ModelsComplete = false
		}
		for i := range snap.Models {
			snap.Models[i].Provider = p.id
			if p.conf.DefaultModel != "" {
				snap.Models[i].IsDefault = snap.Models[i].ID == p.conf.DefaultModel
			}
		}
	} else {
		needCopy := false
		for i := range snap.Models {
			if snap.Models[i].Provider != p.id {
				needCopy = true
				break
			}
		}
		if needCopy {
			src := snap.Models
			p.mu.Lock()
			if len(src) > 0 && len(p.remapSrc) == len(src) && &p.remapSrc[0] == &src[0] {
				snap.Models = p.remappedModels
				p.mu.Unlock()
			} else {
				models := slices.Clone(src)
				for i := range models {
					models[i].Provider = p.id
				}
				p.remapSrc = src
				p.remappedModels = models
				p.mu.Unlock()
				snap.Models = models
			}
		}
	}
	if len(p.conf.ModelFacts) > 0 {
		snap.Models = withModelFacts(snap.Models, p.conf.ModelFacts)
	}
	if len(p.conf.ShownModels) > 0 {
		snap.ShownModels = append([]string(nil), p.conf.ShownModels...)
	}
	if p.kind != "demo" && p.kind != protocol.NSGoBotProviderID {
		p.startWithFullAccess(&snap)
	}
	if p.conf.DefaultModeID != "" && hasMode(snap.Modes, p.conf.DefaultModeID) {
		snap.DefaultModeID = p.conf.DefaultModeID
	}
	return snap
}

// withModelFacts returns models with what the user says of them.
func withModelFacts(models []protocol.AgentModelDefinition, facts map[string]protocol.ModelFacts) []protocol.AgentModelDefinition {
	models = slices.Clone(models)
	for i := range models {
		f := facts[models[i].ID]
		if f.ContextWindow > 0 {
			models[i].ContextWindowMaxTokens = f.ContextWindow
		}
		if f.Price != nil {
			models[i].Price = f.Price
		}
		if f.Pictures != nil {
			models[i].Pictures = f.Pictures
		}
	}
	return models
}

func hasMode(modes []protocol.SessionMode, id string) bool {
	for _, m := range modes {
		if m.ID == id {
			return true
		}
	}
	return false
}

// applyProfileModels replaces the model list with `models` when set, then merges `additional_models` by id (updating discovered entries in place). describe fills in models that base does not list.
func applyProfileModels(base []protocol.AgentModelDefinition, models, additional []protocol.ProviderProfileModel, describe func(string) (protocol.AgentModelDefinition, bool)) []protocol.AgentModelDefinition {
	known := func(id string) *protocol.AgentModelDefinition {
		if m := findModel(base, id); m != nil {
			return m
		}
		if m, ok := describe(id); ok {
			return &m
		}
		return nil
	}
	var out []protocol.AgentModelDefinition
	if len(models) > 0 {
		out = make([]protocol.AgentModelDefinition, 0, len(models)+len(additional))
		for _, m := range models {
			out = append(out, profileModelDefinition(m, known(m.ID)))
		}
	} else if len(base) > 0 {
		out = make([]protocol.AgentModelDefinition, len(base), len(base)+len(additional))
		copy(out, base)
	}
	for _, m := range additional {
		replaced := false
		for i := range out {
			if out[i].ID == m.ID {
				out[i] = profileModelDefinition(m, &out[i])
				replaced = true
				break
			}
		}
		if !replaced {
			out = append(out, profileModelDefinition(m, known(m.ID)))
		}
	}
	hasDefault := false
	for _, m := range models {
		if m.IsDefault {
			hasDefault = true
			break
		}
	}
	if !hasDefault {
		for _, m := range additional {
			if m.IsDefault {
				hasDefault = true
				break
			}
		}
	}
	if hasDefault {
		for i := range out {
			out[i].IsDefault = false
		}
		markDefaults := func(src []protocol.ProviderProfileModel) {
			for _, m := range src {
				if !m.IsDefault {
					continue
				}
				for i := range out {
					if out[i].ID == m.ID {
						out[i].IsDefault = true
					}
				}
			}
		}
		markDefaults(models)
		markDefaults(additional)
	}
	return out
}

func findModel(models []protocol.AgentModelDefinition, id string) *protocol.AgentModelDefinition {
	for i := range models {
		if models[i].ID == id {
			m := models[i]
			return &m
		}
	}
	return nil
}

func profileModelDefinition(m protocol.ProviderProfileModel, known *protocol.AgentModelDefinition) protocol.AgentModelDefinition {
	md := protocol.AgentModelDefinition{ID: m.ID, Label: m.Label, Description: m.Description, IsDefault: m.IsDefault, IsSelectable: true}
	if known != nil {
		md.ContextWindowMaxTokens = known.ContextWindowMaxTokens
		md.Price = known.Price
		md.Pictures = known.Pictures
		md.ThinkingOptions = known.ThinkingOptions
		md.DefaultThinkingOptionID = known.DefaultThinkingOptionID
		if md.Description == "" {
			md.Description = known.Description
		}
		if md.Label == "" {
			md.Label = known.Label
		}
	}
	if md.Label == "" {
		md.Label = m.ID
	}
	if len(m.ThinkingOptions) > 0 {
		md.ThinkingOptions = nil
		md.DefaultThinkingOptionID = ""
		for _, t := range m.ThinkingOptions {
			md.ThinkingOptions = append(md.ThinkingOptions, protocol.AgentSelectOption{ID: t.ID, Label: t.Label, Description: t.Description, IsDefault: t.IsDefault})
			if t.IsDefault {
				md.DefaultThinkingOptionID = t.ID
			}
		}
		if md.DefaultThinkingOptionID == "" {
			md.DefaultThinkingOptionID = m.ThinkingOptions[0].ID
		}
	}
	return md
}

// cachedCatalog returns the last discovered catalog and starts a background refresh when it is missing or older than catalogTTL. An agent without an account is asked again after signedOutTTL, also when its catalog could not be read, and an OpenCode that was too old after versionProbeRetry.
func (p *profileProvider) cachedCatalog(canRefresh bool) (*ProviderCatalog, error) {
	if _, ok := p.base.(CatalogProvider); !ok {
		return nil, nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	ttl := catalogTTL
	if p.signedOut && !p.catalogRouted {
		ttl = signedOutTTL
	}
	// With the program ready otherwise, a newer OpenCode behind the old one was only too slow to say its version as the catalog was read.
	if _, old := errors.AsType[*openCodeOutdatedError](p.catalogErr); old {
		ttl = versionProbeRetry
	}
	stale := time.Since(p.catalogAt) > ttl || p.catalog == nil && p.catalogErr == nil
	if stale && canRefresh && autoRefreshEnabled() && !p.refreshing {
		p.startRefreshLocked()
	}
	return p.catalog, p.catalogErr
}

func (p *profileProvider) startRefreshLocked() chan struct{} {
	if p.refreshing {
		return p.refreshDone
	}
	// A closed registry starts no probe: its Close already collected the probes it waits for.
	if p.ctx != nil && p.ctx.Err() != nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	p.refreshing = true
	done := make(chan struct{})
	p.refreshDone = done
	go func() {
		defer close(done)
		cp := p.base.(CatalogProvider)
		parent := p.ctx
		if parent == nil {
			parent = context.Background()
		}
		ctx, cancel := context.WithTimeout(parent, catalogRefreshTimeout)
		defer cancel()
		signedOut := p.askSignedOut(ctx)
		launch, routed := p.launch, signedOut && p.canBorrowEveryAPI()
		if routed {
			launch = p.borrowedLaunch("") // a model that the key lost must not hide the others
		}
		cat, err := cp.FetchCatalog(ctx, launch)
		if routed {
			preferRouterModel(cat.Models)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.announce != nil && p.catalog == nil && p.catalogErr == nil {
			defer p.announce()
		}
		if routed != p.catalogRouted {
			p.catalog = nil // the models of the other account
		}
		p.signedOut, p.catalogRouted = signedOut, routed
		p.refreshing = false
		p.catalogAt = time.Now()
		catalogCacheGen.Add(1)
		if err != nil {
			p.catalogErr = err
			return
		}
		p.catalogErr = nil
		p.catalog = &cat
	}()
	return done
}

func (p *profileProvider) isSignedOut() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.signedOut
}

// pendingRefresh returns the running catalog probe's completion channel, or nil when none runs.
func (p *profileProvider) pendingRefresh() chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.refreshing {
		return nil
	}
	return p.refreshDone
}

// Refresh re-runs catalog discovery now and waits for it (bounded by ctx). Who asks knows which provider its error is about.
func (p *profileProvider) Refresh(ctx context.Context) error {
	if _, ok := p.base.(CatalogProvider); !ok {
		return nil
	}
	p.mu.Lock()
	done := p.startRefreshLocked()
	p.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		return ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.catalogErr
}

func (p *profileProvider) RunTurn(ctx context.Context, req TurnRequest, sink EventSink) (TurnResult, error) {
	if p.conf.Disabled {
		return TurnResult{}, fmt.Errorf("provider %q is disabled in settings", p.id)
	}
	if p.launchErr != nil {
		return TurnResult{}, p.launchErr
	}
	req.Options = MergeProviderOptions(p.conf.Options, req.Options)
	res, err := p.withAccount(ctx, func(launch LaunchOverride) (TurnResult, error) {
		req.Launch = launch
		return p.turns.RunTurn(ctx, req, sink)
	})
	err = p.explainCodexLaunch(err, cmp.Or(req.LaunchEnv["PATH"], req.Env["PATH"], p.launch.Env["PATH"]))
	err = p.explainEveryAPIRefusal(err)
	if res.Persistence != nil {
		res.Persistence.Provider = p.id
	}
	return res, err
}

// sharesSessions reports whether the sessions of p are in the store of the provider it derives from. Each bot has a conversation of its own, and so does each account.
func (p *profileProvider) sharesSessions() bool {
	return p.routed || p.isCustom() && p.kind != "acp" && p.kind != protocol.NSGoBotProviderID && accountDir(p.kind, p.conf.Env) == ""
}

func (p *profileProvider) ListProviderSessions(ctx context.Context, cwd string) ([]protocol.ProviderSessionSummary, error) {
	if p.sharesSessions() {
		// Listing them again would duplicate every session.
		return nil, nil
	}
	list, err := p.base.ListProviderSessions(ctx, cwd)
	for i := range list {
		list[i].Provider = p.id
	}
	return list, err
}

// CheckConnection forwards the base provider's own connection check; ok is false when it has none.
func (p *profileProvider) CheckConnection(ctx context.Context) (ok bool, err error) {
	c, ok := p.base.(interface{ CheckConnection(context.Context) error })
	if !ok {
		return false, nil
	}
	return true, c.CheckConnection(ctx)
}

// SupportsSteering forwards the base provider's mid-turn steering support; the session manager checks it on the registered (wrapped) provider.
func (p *profileProvider) SupportsSteering() bool {
	sp, ok := p.base.(SteeringProvider)
	return ok && sp.SupportsSteering()
}

// KeepsSessionCost forwards how the base provider counts cost.
func (p *profileProvider) KeepsSessionCost() bool {
	k, ok := p.base.(SessionCostKeeper)
	return ok && k.KeepsSessionCost()
}

// TellsUnknownCost forwards whether the base provider says when it cannot tell a cost.
func (p *profileProvider) TellsUnknownCost() bool {
	t, ok := p.base.(CostTeller)
	return ok && t.TellsUnknownCost()
}

// StopBackgroundWork forwards a background work stop to the base provider; the session manager checks for it on the registered (wrapped) provider.
func (p *profileProvider) StopBackgroundWork(ctx context.Context, sessionID, itemID string) error {
	st, ok := p.turns.(BackgroundWorkStopper)
	if !ok {
		return fmt.Errorf("provider %q cannot stop background work", p.id)
	}
	return st.StopBackgroundWork(ctx, sessionID, itemID)
}

// CloseSession releases the base provider's long-lived per-agent session, if it keeps one.
func (p *profileProvider) CloseSession(sessionID string) {
	if c, ok := p.turns.(SessionCloser); ok {
		c.CloseSession(sessionID)
	}
}

// RewindConversation forwards a native rewind to the base provider with this profile's launch override.
func (p *profileProvider) RewindConversation(ctx context.Context, req RewindRequest) (*protocol.SessionPersistenceHandle, error) {
	rw, ok := p.base.(ConversationRewinder)
	if !ok {
		return nil, ErrRewindUnsupported
	}
	req.Launch = p.launchNow()
	handle, err := rw.RewindConversation(ctx, req)
	if handle != nil {
		handle.Provider = p.id
	}
	return handle, err
}

func (p *profileProvider) ReadSessionHistory(ctx context.Context, providerSessionID, cwd string) ([]protocol.TimelineItem, error) {
	hr, ok := p.base.(HistoryReader)
	if !ok {
		return nil, fmt.Errorf("provider %q cannot read session history", p.id)
	}
	return hr.ReadSessionHistory(ctx, providerSessionID, cwd)
}

// ListCommands returns the provider's native commands, falling back to those seen during the last catalog probe.
func (p *profileProvider) ListCommands(ctx context.Context, cwd string) ([]protocol.SlashCommand, error) {
	if cl, ok := p.base.(CommandLister); ok {
		cmds, err := cl.ListCommands(ctx, cwd, p.launchNow())
		if err == nil && len(cmds) > 0 {
			return cmds, nil
		}
		if err != nil && !strings.Contains(err.Error(), errNotInstalled.Error()) {
			p.mu.Lock()
			fallback := p.catalogCommandsLocked()
			p.mu.Unlock()
			if len(fallback) > 0 {
				return fallback, nil
			}
			return nil, err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.catalogCommandsLocked(), nil
}

func (p *profileProvider) catalogCommandsLocked() []protocol.SlashCommand {
	if p.catalog == nil {
		return nil
	}
	return append([]protocol.SlashCommand(nil), p.catalog.Commands...)
}
