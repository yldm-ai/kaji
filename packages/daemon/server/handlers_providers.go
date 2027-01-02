//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/agents/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const acpLookPathCacheTTL = 5 * time.Second

// handleProviderCatalogRPC serves provider catalog refresh, diagnostics, installation, update checks and updates, provider-native commands, and the ACP preset catalog.
func (d *Daemon) handleProviderCatalogRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgSessionPreferencesGetReq:
		raw, err := d.sessionPreferencesRaw()
		d.sendSessionReply(client, protocol.MsgSessionPreferencesGetResp, sm.RequestID, raw, err)
		return true
	case protocol.MsgSessionPreferencesUpdateReq:
		var change protocol.SessionPreferenceChange
		if err := unmarshalWireJSON(sm.Data, &change); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionPreferencesUpdateResp, sm.RequestID, nil, err)
			return true
		}
		prefs, err := d.sessionPreferences(&change)
		if err == nil && change.Default {
			err = d.bots.FollowDefaultAgent(change.Provider, prefs.ProviderPreferences[change.Provider].Model)
		}
		d.sendSessionReply(client, protocol.MsgSessionPreferencesUpdateResp, sm.RequestID, prefs, err)
		return true
	case protocol.MsgProviderVerifyReq:
		var req protocol.ProviderVerifyRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProviderVerifyResp, sm.RequestID, nil, err)
			return true
		}
		result := metadata.VerifyProvider(ctx, d.providers(), req, session.RefusalReason)
		d.sendSessionReply(client, protocol.MsgProviderVerifyResp, sm.RequestID, result, nil)
		return true

	case protocol.MsgProviderRefreshReq:
		var req protocol.ProviderTargetRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		snap, err := d.providers().RefreshIn(ctx, req.Provider, req.Cwd)
		if err != nil && providers.IsSignInError(err) {
			err = &protocol.ProviderError{Code: protocol.ProviderErrSignIn, Message: err.Error()}
		}
		d.sendSessionReply(client, protocol.MsgProviderRefreshResp, sm.RequestID, snap, err)
		return true

	case protocol.MsgProviderDiagnosticReq:
		var req protocol.ProviderTargetRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		diag, err := d.providers().Diagnostic(ctx, req.Provider)
		d.sendSessionReply(client, protocol.MsgProviderDiagnosticResp, sm.RequestID, diag, err)
		return true

	case protocol.MsgProviderUpdateCheckReq:
		var req protocol.ProviderTargetRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		check, err := d.providers().CheckUpdate(ctx, req.Provider, req.Force)
		d.sendSessionReply(client, protocol.MsgProviderUpdateCheckResp, sm.RequestID, check, err)
		return true

	case protocol.MsgProviderUpdateReq:
		var req protocol.ProviderTargetRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		if req.WhenIdle && d.providerAtWork(req.Provider) {
			d.sendSessionReply(client, protocol.MsgProviderUpdateResp, sm.RequestID, protocol.ProviderUpdateResult{Provider: req.Provider, Busy: true}, nil)
			return true
		}
		res, err := d.providers().UpdateProvider(ctx, req.Provider)
		d.sendSessionReply(client, protocol.MsgProviderUpdateResp, sm.RequestID, res, err)
		return true

	case protocol.MsgProviderCommandsReq:
		var req protocol.ProviderCommandsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		cmds, err := d.providers().ListCommands(ctx, req.Provider, req.Cwd)
		d.sendSessionReply(client, protocol.MsgProviderCommandsResp, sm.RequestID, cmds, err)
		return true

	case protocol.MsgSubagentDefinitionsReq:
		var req protocol.SubagentDefinitionsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		list, err := d.providers().ListSubagentDefinitions(ctx, req.Provider, req.Cwd)
		d.sendSessionReply(client, protocol.MsgSubagentDefinitionsResp, sm.RequestID, list, err)
		return true

	case protocol.MsgACPCatalogListReq:
		d.sendSessionReply(client, protocol.MsgACPCatalogListResp, sm.RequestID, d.acpCatalog(), nil)
		return true

	case protocol.MsgACPCatalogAddReq:
		var req protocol.ACPCatalogAddRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		cfg, err := d.addACPCatalogEntry(req.ID)
		d.sendSessionReply(client, protocol.MsgACPCatalogAddResp, sm.RequestID, d.clientConfig(cfg), err)
		return true

	case protocol.MsgProviderAccountAddReq:
		var req protocol.ProviderAccountAddRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		id, cfg, err := d.addProviderAccount(req.Provider, req.Name)
		d.sendSessionReply(client, protocol.MsgProviderAccountAddResp, sm.RequestID, protocol.ProviderAccountAddResult{Provider: id, Config: d.clientConfig(cfg)}, err)
		return true

	case protocol.MsgProviderPoolStatusReq:
		var req protocol.ProviderPoolStatusRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		if d.usage != nil {
			uCtx, uCancel := context.WithTimeout(ctx, 10*time.Second)
			d.usage.Snapshot(uCtx, req.Refresh)
			uCancel()
		}
		d.sendSessionReply(client, protocol.MsgProviderPoolStatusResp, sm.RequestID, d.sessions.PoolStatus(req.Kind), nil)
		return true

	case protocol.MsgProviderCheckUpdatesReq:
		var req protocol.ProviderTargetRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		snaps := d.providers().CheckUpdates(ctx, req.Force)
		d.sendSessionReply(client, protocol.MsgProviderCheckUpdatesResp, sm.RequestID, snaps, nil)
		return true

	case protocol.MsgProviderInstallReq:
		var req struct {
			Provider string `json:"provider"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		out, err := d.providers().InstallProvider(ctx, req.Provider)
		d.sendSessionReply(client, protocol.MsgProviderInstallResp, sm.RequestID, map[string]any{
			"provider": req.Provider,
			"output":   out,
		}, err)
		return true
	}
	return false
}

// providerSlashCommands returns the provider-native commands for an optional {provider, cwd} commands.list payload.
func (d *Daemon) providerSlashCommands(ctx context.Context, data json.RawMessage) []protocol.SlashCommand {
	var req protocol.ProviderCommandsRequest
	if len(data) == 0 || unmarshalWireJSON(data, &req) != nil || req.Provider == "" {
		return nil
	}
	cmds, _ := d.providers().ListCommands(ctx, req.Provider, req.Cwd)
	return cmds
}

func (d *Daemon) acpInstalledBins(entries []protocol.ACPCatalogEntry) map[string]bool {
	pathEnv := os.Getenv("PATH")
	now := time.Now()
	d.acpPathMu.Lock()
	if d.acpPathCached != nil && d.acpPathEnv == pathEnv && now.Before(d.acpPathExpires) {
		cached := d.acpPathCached
		d.acpPathMu.Unlock()
		return cached
	}
	d.acpPathMu.Unlock()

	// Deduplicate Command[0] binaries (many presets share npx/uvx/node) and probe PATH in parallel.
	uniqueBins := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for i := range entries {
		if len(entries[i].Command) == 0 || entries[i].Command[0] == "" {
			continue
		}
		bin := entries[i].Command[0]
		if _, ok := seen[bin]; !ok {
			seen[bin] = struct{}{}
			uniqueBins = append(uniqueBins, bin)
		}
	}
	installedSlice := make([]bool, len(uniqueBins))
	if len(uniqueBins) > 0 {
		workers := min(len(uniqueBins), 8)
		if workers == 1 {
			_, err := exec.LookPath(uniqueBins[0])
			installedSlice[0] = err == nil
		} else {
			ch := make(chan int, len(uniqueBins))
			for i := range uniqueBins {
				ch <- i
			}
			close(ch)
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for idx := range ch {
						_, err := exec.LookPath(uniqueBins[idx])
						installedSlice[idx] = err == nil
					}
				}()
			}
			wg.Wait()
		}
	}
	result := make(map[string]bool, len(uniqueBins))
	for i, bin := range uniqueBins {
		result[bin] = installedSlice[i]
	}

	d.acpPathMu.Lock()
	d.acpPathEnv = pathEnv
	d.acpPathExpires = now.Add(acpLookPathCacheTTL)
	d.acpPathCached = result
	d.acpPathMu.Unlock()
	return result
}

func (d *Daemon) acpCatalog() []protocol.ACPCatalogEntry {
	cfg := d.cfgMgr.Config()
	entries := providers.ACPCatalog()
	installed := d.acpInstalledBins(entries)

	var customAdded map[string]struct{}
	if len(cfg.CustomACP) > 0 {
		customAdded = make(map[string]struct{}, len(cfg.CustomACP))
		for _, c := range cfg.CustomACP {
			customAdded[c.ID] = struct{}{}
		}
	}

	for i := range entries {
		e := &entries[i]
		if len(e.Command) > 0 && e.Command[0] != "" {
			e.Installed = installed[e.Command[0]]
		}
		if e.Plugin != "" {
			e.Added = d.plugins.IsEnabled(e.Plugin)
			continue
		}
		if _, ok := cfg.Providers[e.ID]; ok {
			e.Added = true
		} else if customAdded != nil {
			if _, ok := customAdded[e.ID]; ok {
				e.Added = true
			}
		}
	}
	return entries
}

// addACPCatalogEntry writes an `extends: acp` profile for the preset (or enables its bundled plugin) and re-registers providers.
func (d *Daemon) addACPCatalogEntry(id string) (protocol.DaemonConfig, error) {
	entry, ok := providers.FindACPCatalogEntry(id)
	if !ok {
		return protocol.DaemonConfig{}, fmt.Errorf("unknown ACP preset %q", id)
	}
	if entry.Plugin != "" {
		if _, err := d.plugins.SetEnabled(entry.Plugin, true); err != nil {
			return protocol.DaemonConfig{}, err
		}
		d.syncPluginProviders()
		return d.cfgMgr.Config(), nil
	}
	if providers.IsBuiltinProvider(entry.ID) {
		return protocol.DaemonConfig{}, fmt.Errorf("%s is already a built-in provider", entry.Title)
	}
	saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		if c.Providers == nil {
			c.Providers = make(map[string]protocol.ProviderUserConf)
		}
		conf := c.Providers[entry.ID]
		conf.Extends = cmp.Or(entry.Extends, "acp")
		conf.Label = entry.Title
		conf.Description = entry.Description
		conf.Command = entry.Command
		conf.Disabled = false
		if len(entry.Env) > 0 {
			conf.Env = providers.MergeEnv(conf.Env, entry.Env)
		}
		if len(entry.Options) > 0 {
			conf.Options = providers.MergeProviderOptions(entry.Options, conf.Options)
		}
		c.Providers[entry.ID] = conf
	})
	if err != nil {
		return protocol.DaemonConfig{}, err
	}
	d.replaceProviders()
	return saved, nil
}

// addProviderAccount adds a profile of the agent kind that signs in to an account of its own, and makes the folder for it, or one of Kaji's own agent for another model service.
func (d *Daemon) addProviderAccount(kind, name string) (string, protocol.DaemonConfig, error) {
	name = strings.Join(strings.Fields(name), " ")
	if !protocol.ProviderTakesAnother(kind) {
		return "", protocol.DaemonConfig{}, fmt.Errorf("provider %q cannot have a second account", kind)
	}
	if name == "" || utf8.RuneCountInString(name) > protocol.MaxProviderAccountName {
		return "", protocol.DaemonConfig{}, fmt.Errorf("an account needs a name of at most %d characters", protocol.MaxProviderAccountName)
	}
	var id, dir string
	saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		var conf protocol.ProviderUserConf
		id, conf = providers.NewAccount(kind, name, func(id string) bool {
			if _, ok := c.Providers[id]; ok {
				return true
			}
			_, ok := d.providers().Get(id)
			return ok
		})
		dir = providers.AccountDir(conf)
		if c.Providers == nil {
			c.Providers = make(map[string]protocol.ProviderUserConf)
		}
		c.Providers[id] = conf
	})
	if err != nil {
		return "", protocol.DaemonConfig{}, err
	}
	if dir != "" {
		// Codex refuses to start with a folder that is not there.
		if err := os.MkdirAll(dir, 0o700); err != nil {
			// Without its folder it is no account, so it does not stay among the providers.
			if _, undo := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { delete(c.Providers, id) }); undo != nil {
				d.logger().Warn("take back an account without a folder", "provider", id, "err", undo)
			}
			return "", protocol.DaemonConfig{}, &protocol.ProviderError{Code: protocol.ProviderErrAccountFolder, Message: "make the folder of the account: " + err.Error()}
		}
	}
	if kind == "antigravity" && d.plugins != nil && !d.plugins.IsEnabled("antigravity-provider") {
		if _, err := d.plugins.SetEnabled("antigravity-provider", true); err != nil {
			d.logger().Warn("enable antigravity-provider plugin for new account", "provider", id, "err", err)
		}
	}
	d.replaceProviders()
	return id, saved, nil
}

// registerOptionProviders adds the providers Options brought to reg.
func (d *Daemon) registerOptionProviders(reg *providers.Registry) {
	for _, p := range d.opts.Providers {
		reg.Register(p)
	}
}

// providers returns the provider registry of the current config. A long request keeps the one it began with, which stays usable after it was replaced.
func (d *Daemon) providers() *providers.Registry { return d.registry.Load() }

// syncPluginProviders brings the providers of the plugins up to date. It takes turns with replaceProviders, so that a change of the plugins meanwhile does not end up only in the registry that is on its way out.
func (d *Daemon) syncPluginProviders() {
	d.replaceProvidersMu.Lock()
	defer d.replaceProvidersMu.Unlock()
	if d.providersClosed {
		return
	}
	d.plugins.SyncProviders(d.providers(), d.cfgMgr.Config())
}

// replaceProviders rebuilds the provider registry from the current config and retires the previous one: its background probes stop, and its helper processes and in-flight quota questions stay alive until they finish or the daemon closes. Requests that change the config run beside each other, so the config is read here: the registry that is made last has every change.
func (d *Daemon) replaceProviders() {
	d.replaceProvidersMu.Lock()
	defer d.replaceProvidersMu.Unlock()
	if d.providersClosed {
		return
	}
	cfg := d.cfgMgr.Config()
	old := d.providers()
	reg := d.opts.providerRegistry(cfg, d.cfgMgr.HomeDir(), d.agentWorkers)
	d.plugins.SyncProviders(reg, cfg)
	d.registerOptionProviders(reg)
	reg.OnModels(d.announceProviders)
	d.registry.Store(reg)
	d.sessions.SetProviders(reg)
	if old != nil {
		old.Retire()
		d.retiredProviders = append(d.retiredProviders, old)
	}
	d.announceProviders()
}

// announceProviders has every client read the settings and the models of the providers again.
func (d *Daemon) announceProviders() {
	d.broadcastSessionEvent(protocol.MsgProviderSettingsChanged, struct{}{})
}

// closeProviders closes the current provider registry together with every registry that replaceProviders retired while the daemon ran, so no in-flight quota question or helper process outlives the daemon.
func (d *Daemon) closeProviders() {
	d.replaceProvidersMu.Lock()
	d.providersClosed = true
	cur := d.providers()
	retired := d.retiredProviders
	d.retiredProviders = nil
	d.replaceProvidersMu.Unlock()

	var wg sync.WaitGroup
	closeOne := func(r *providers.Registry) {
		if r == nil {
			return
		}
		wg.Go(r.Close)
	}
	closeOne(cur)
	for _, r := range retired {
		closeOne(r)
	}
	wg.Wait()
}

// providerAtWork reports whether a session is working with the provider's program, which an update would replace under it.
func (d *Daemon) providerAtWork(id string) bool {
	shared := d.providers().SharedProgram(id)
	return slices.ContainsFunc(d.sessions.List("", false), func(s protocol.SessionSnapshot) bool {
		return slices.Contains(shared, s.Provider) && protocol.SessionHasOwnWork(s)
	})
}
