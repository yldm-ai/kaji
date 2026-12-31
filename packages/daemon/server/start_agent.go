//go:build !js

package server

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// providerDefaultMode returns the default session mode of provider, or "" when unknown.
func (d *Daemon) providerDefaultMode(provider string) string {
	p, ok := d.providers().Get(provider)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return p.Snapshot(ctx).DefaultModeID
}

// startAgent picks from list what the host starts new work with, and the model saved for it: the agent of the session preferences, else the first one that is ready and not the demo. Both are empty when there is none.
func (d *Daemon) startAgent(list []protocol.ProviderSnapshotEntry) (provider, model string) {
	prefs, err := d.sessionPreferences(nil)
	if err != nil {
		d.log.Warn("read session preferences", "error", err)
	}
	for _, p := range list {
		if !p.Enabled || p.Status != protocol.ProviderStatusReady {
			continue
		}
		if p.Provider == prefs.Provider {
			provider = p.Provider
			break
		}
		if provider == "" && p.Provider != "demo" {
			provider = p.Provider
		}
	}
	return provider, prefs.ProviderPreferences[provider].Model
}

// moveDefaultAgentBot gives the primary bot an agent that list has ready, while its own is not on this host and nobody has chosen it.
func (d *Daemon) moveDefaultAgentBot(list []protocol.ProviderSnapshotEntry) {
	b := d.bots.DefaultAgentBot()
	if b == nil {
		return
	}
	for _, p := range list {
		if p.Provider == b.Provider && p.Enabled && (p.Status == protocol.ProviderStatusReady || p.Status == protocol.ProviderStatusLoading) {
			return
		}
	}
	if err := d.bots.FollowDefaultAgent(d.startAgent(list)); err != nil {
		d.log.Warn("give the primary bot an agent that is ready", "error", err)
	}
}

// agentForDir is the agent of work that starts in a folder and names none: that of the project whose workspace the folder is, or else of the innermost project around it, and without one the host's default.
func (d *Daemon) agentForDir(dir string) protocol.ProjectAgent {
	projects, err := d.store.ListProjects()
	if err != nil {
		d.log.Warn("read the projects for the agent of a workflow step", "error", err)
	}
	workspaces, err := d.store.ListWorkspaces(false)
	if err != nil {
		d.log.Warn("read the workspaces for the agent of a workflow step", "error", err)
	}
	var found protocol.Project
	if i := slices.IndexFunc(workspaces, func(w protocol.Workspace) bool { return w.Cwd == dir && w.ProjectID != "" }); i >= 0 {
		id := workspaces[i].ProjectID
		if j := slices.IndexFunc(projects, func(p protocol.Project) bool { return p.ID == id }); j >= 0 {
			found = projects[j]
		}
	} else {
		for _, p := range projects {
			if rel, err := filepath.Rel(p.Path, dir); err == nil && filepath.IsLocal(rel) && len(p.Path) > len(found.Path) {
				found = p
			}
		}
	}
	if found.Agent.Provider != "" {
		return found.Agent
	}
	cfg := d.cfgMgr.Config()
	return protocol.ProjectAgent{Provider: cfg.DefaultProvider, Model: cfg.DefaultModel}
}
