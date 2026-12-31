//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/tunnels"
	"github.com/yldm-ai/kaji/packages/daemon/plugins"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// worktreeOwnersKey stores which worktree manager plugin created each worktree path, in the plugin settings table.
const worktreeOwnersKey = "__kaji.worktree-managers"

// pluginHost routes plugin runtime output to clients, timelines and registries.
type pluginHost struct{ d *Daemon }

func (h pluginHost) PluginNotification(n protocol.PluginNotification) {
	n.ServerID = h.d.cfgMgr.ServerID()
	h.d.broadcastSessionEvent(protocol.MsgPluginNotificationEvent, n)
	if h.d.hub != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			data := map[string]any{"kind": "plugin", "pluginId": n.PluginID, "notificationId": n.NotificationID}
			if n.Open != nil && n.Open.Type == "session" {
				data["sessionId"] = n.Open.SessionID
			}
			_, _ = h.d.hub.SendPushNotification(ctx, n.Title, n.Body, data)
		}()
	}
}

func (h pluginHost) PluginRPCEvent(owner string, ev protocol.PluginRPCEventPayload) {
	h.d.sendSessionEventTo(owner, protocol.MsgPluginRPCEvent, ev)
}

func (h pluginHost) PluginRPCClosed(owner string, ev protocol.PluginRPCClosedPayload) {
	h.d.sendSessionEventTo(owner, protocol.MsgPluginRPCClosedEvent, ev)
}

func (h pluginHost) PluginTimelineAppend(req protocol.SessionTimelineAppendRequest) error {
	if h.d.sessions == nil {
		return errors.New("sessions are unavailable")
	}
	_, err := h.d.sessions.AppendPluginTimeline(req)
	return err
}

func (h pluginHost) PluginSetWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error) {
	return h.d.editWorkspaceLabels(req)
}

func (h pluginHost) PluginContributionsChanged() {
	if h.d.providers() != nil && h.d.sessions != nil {
		h.d.syncPluginProviders()
	}
	if h.d.bots != nil {
		h.d.bots.PluginsChanged()
	}
	if list, err := h.d.plugins.List(); err == nil {
		h.d.broadcastSessionEvent(protocol.MsgPluginListChangedEvent, list)
	}
}

// sessionPluginHooks adapts session lifecycle positions to plugin hooks.
type sessionPluginHooks struct{ d *Daemon }

func hookSession(snap protocol.SessionSnapshot) map[string]any {
	return map[string]any{
		"id":              snap.ID,
		"workspaceId":     nullable(snap.WorkspaceID),
		"parentSessionId": nullable(snap.ParentSessionID),
		"provider":        snap.Provider,
		"cwd":             snap.Cwd,
		"title":           nullable(snap.Title),
		"background":      false,
		"labels":          snap.Labels,
		"metadata":        map[string]any{},
	}
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (h sessionPluginHooks) BeforeCreate(ctx context.Context, req *protocol.CreateSessionRequest) (map[string]string, error) {
	out, err := h.d.plugins.SessionCreateBefore(ctx, plugins.SessionCreateHookRequest{
		Config:      req.Config,
		Cwd:         req.Cwd,
		WorkspaceID: req.WorkspaceID,
	})
	if err != nil {
		return nil, err
	}
	req.Config = out.Config
	return out.Env, nil
}

func (h sessionPluginHooks) AfterCreate(snap protocol.SessionSnapshot) {
	h.d.plugins.Notify(plugins.HookSessionCreateAfter, snap.Cwd, map[string]any{"session": hookSession(snap)})
}

func (h sessionPluginHooks) BeforeOpen(ctx context.Context, snap protocol.SessionSnapshot, reason string, env map[string]string) (session.OpenLaunch, error) {
	launch, err := h.d.plugins.SessionOpenBefore(ctx, plugins.SessionOpenRequest{
		SessionID:       snap.ID,
		WorkspaceID:     snap.WorkspaceID,
		ParentSessionID: snap.ParentSessionID,
		Provider:        snap.Provider,
		Cwd:             snap.Cwd,
		Title:           snap.Title,
		Labels:          snap.Labels,
		Reason:          reason,
		Purpose:         "interactive",
		Env:             env,
	})
	if err != nil {
		return session.OpenLaunch{}, err
	}
	return session.OpenLaunch{Env: launch.Env, Wrap: launch.Wrap, AppendSystemPrompt: launch.AppendSystemPrompt, McpServers: launch.McpServers}, nil
}

func (h sessionPluginHooks) BeforeTurn(ctx context.Context, snap protocol.SessionSnapshot, turnID string, prompt session.TurnPrompt) session.TurnPromptResult {
	attachments := prompt.Attachments
	if attachments == nil {
		attachments = []protocol.SessionAttachment{}
	}
	res := h.d.plugins.SessionTurnBefore(ctx, plugins.TurnBeforeRequest{
		Session:   hookSession(snap),
		TurnID:    turnID,
		Prompt:    plugins.TurnPrompt{Text: prompt.Text, Attachments: attachments},
		Source:    prompt.Source,
		SessionID: snap.ID,
		Cwd:       snap.Cwd,
	})
	return session.TurnPromptResult{Text: res.Text, CanceledBy: res.CanceledBy, Reason: res.Reason}
}

// TurnFinished runs session.turn.after off the session's path and hands the first continue request back to the session manager, which refuses it when the session took other work, has a goal or input waiting, or the plugin's loop guard tripped.
func (h sessionPluginHooks) TurnFinished(snap protocol.SessionSnapshot, turnID string, outcome map[string]any) {
	h.dropToolsOfArchived(snap)
	go func() {
		next, ok := h.d.plugins.SessionTurnAfter(context.Background(), plugins.TurnAfterRequest{Session: hookSession(snap), TurnID: turnID, Outcome: outcome, SessionID: snap.ID, Cwd: snap.Cwd})
		if !ok {
			return
		}
		if outcome["kind"] != "completed" {
			h.d.plugins.LogHookNote(next.PluginID, "session.turn.after continue ignored: the turn did not complete")
			return
		}
		if err := h.d.sessions.ContinueFromPlugin(snap.ID, turnID, next.PluginID, next.Text); err != nil {
			h.d.plugins.LogHookNote(next.PluginID, err.Error())
		}
	}()
}

func (h sessionPluginHooks) BeforePermission(ctx context.Context, snap protocol.SessionSnapshot, req protocol.SessionPermissionRequest, action session.PermissionAction) (session.PermissionVerdict, bool) {
	paths := action.Paths
	if paths == nil {
		paths = []string{}
	}
	res, ok := h.d.plugins.ToolPermissionBefore(ctx, plugins.PermissionBeforeRequest{
		Session:   hookSession(snap),
		Request:   req,
		Action:    plugins.PermissionAction{Kind: action.Kind, Tool: action.Tool, Paths: paths, Command: action.Command, Cwd: action.Cwd},
		SessionID: snap.ID,
		Cwd:       snap.Cwd,
	})
	if !ok {
		return session.PermissionVerdict{}, false
	}
	return session.PermissionVerdict{PluginID: res.PluginID, Decision: res.Decision, Reason: res.Reason, UpdatedInput: res.UpdatedInput}, true
}

// dropToolsOfArchived detaches the plugin tools from an archived session once no turn runs in it, which is when its agent ends too.
func (h sessionPluginHooks) dropToolsOfArchived(snap protocol.SessionSnapshot) {
	if snap.Archived && snap.Status != protocol.SessionStatusRunning && snap.Status != protocol.SessionStatusInitializing {
		h.d.plugins.DropSessionTools(snap.ID)
	}
}

func (h sessionPluginHooks) Archived(snap protocol.SessionSnapshot) {
	h.dropToolsOfArchived(snap)
	h.d.plugins.Notify(plugins.HookSessionArchiveAfter, snap.Cwd, map[string]any{"session": hookSession(snap), "archivedAt": time.Now().UTC().Format(time.RFC3339)})
}

// initPluginRuntime wires the plugin manager into the daemon before any client connects.
func (d *Daemon) initPluginRuntime() {
	d.plugins.Configure(d.cfgMgr.HomeDir(), pluginHost{d: d})
	d.plugins.InitGlobalEnabled(d.cfgMgr.Config().PluginsEnabled)
	d.sessions.SetLifecycleHooks(sessionPluginHooks{d: d})
	d.usage.SetExternalSources(d.plugins.UsageSnapshots)
	d.tunnels.SetExternalProviders(func() []tunnels.ExternalProvider {
		var out []tunnels.ExternalProvider
		for _, tp := range d.plugins.TunnelProviders() {
			out = append(out, tp)
		}
		return out
	})
}

// startPluginRuntime starts plugin processes once the HTTP listener (which serves plugin session tools) is bound.
func (d *Daemon) startPluginRuntime() {
	d.plugins.SetToolsBaseURL("http://" + d.listenAddr)
	go d.plugins.StartAll()
}

// sendSessionEventTo sends a session event to one connected client.
func (d *Daemon) sendSessionEventTo(clientID, eventType string, data any) {
	d.mu.RLock()
	c := d.clients[clientID]
	d.mu.RUnlock()
	if c == nil {
		return
	}
	raw, err := protocol.MarshalSessionPayload(data)
	if err != nil {
		return
	}
	smBytes, err := json.Marshal(protocol.SessionMessage{Type: eventType, Data: raw})
	if err != nil {
		return
	}
	envBytes, err := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeSession, Payload: smBytes})
	if err != nil {
		return
	}
	c.enqueue(websocket.MessageText, envBytes)
}

// applyGlobalPluginSwitch persists and applies DaemonConfig.PluginsEnabled.
func (d *Daemon) applyGlobalPluginSwitch(enabled bool) (protocol.DaemonConfig, error) {
	saved, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.PluginsEnabled = enabled })
	if err != nil {
		return saved, err
	}
	d.plugins.SetGlobalEnabled(saved.PluginsEnabled)
	return saved, nil
}

// createWorktreeWithPlugins runs worktree.create.before, a plugin worktree manager or git, then worktree.create.after (which aborts and removes the worktree on failure).
func (d *Daemon) createWorktreeWithPlugins(ctx context.Context, repoRoot, branch, baseBranch, targetDir string) (string, string, error) {
	if branch == "" {
		branch = d.git.AutoBranchName("workspace")
	}
	// Before a plugin sees them, which may hand them to git itself.
	if err := d.git.CheckNewWorktree(ctx, branch, baseBranch); err != nil {
		return "", "", err
	}
	if targetDir == "" {
		targetDir = d.git.WorktreeDir(repoRoot, branch)
	}
	req, err := d.plugins.WorktreeCreateBefore(ctx, plugins.WorktreeCreateRequest{
		Kind:           "branch-off",
		Branch:         branch,
		BaseRef:        baseBranch,
		Slug:           git.SanitizeBranchSlug(branch),
		Path:           targetDir,
		RepoRoot:       repoRoot,
		SourceCheckout: repoRoot,
	})
	if err != nil {
		return "", "", creationRejectedError{err}
	}
	// A worktree manager gets the revision git would start from as its base, so its worktrees are as fresh as git's.
	start := d.git.WorktreeStart(ctx, repoRoot, req.Branch, req.BaseRef)
	managed := req
	managed.BaseRef = start
	wtDir, ownerID, handled, err := d.plugins.WorktreeManagerCreate(ctx, managed)
	if err != nil {
		return "", "", err
	}
	if handled {
		if fi, serr := os.Stat(wtDir); serr != nil || !fi.IsDir() || !d.git.IsGitRepo(ctx, wtDir) {
			return "", "", errors.New("Plugin " + ownerID + " worktree.create failed: " + wtDir + " is not a git worktree")
		}
		d.recordWorktreeOwner(wtDir, ownerID)
	} else {
		// It removes what it made when it fails, and says so in its error. A worktree still at the path is another creation's.
		if wtDir, err = d.git.AddWorktree(ctx, repoRoot, req.Branch, start, req.Path); err != nil {
			return "", "", err
		}
	}
	if d.plugins.IsEnabled("worktree-include") {
		d.copyWorktreeIncludes(ctx, repoRoot, wtDir)
	}
	d.shareWorktreeDirectories(ctx, repoRoot, wtDir)
	if err := d.plugins.WorktreeCreateAfter(ctx, plugins.WorktreeInfo{Path: wtDir, Branch: req.Branch, BaseRef: req.BaseRef, SourceCheckout: repoRoot}); err != nil {
		if d.removeWorktreeWithPlugins(ctx, repoRoot, wtDir, true) == nil {
			err = creationRejectedError{err}
		}
		return "", "", err
	}
	return wtDir, req.Branch, nil
}

// removeWorktreeWithPlugins lets the owning worktree manager plugin remove a worktree it created, falling back to git when it declines or is gone.
func (d *Daemon) removeWorktreeWithPlugins(ctx context.Context, repoRoot, wtDir string, force bool) error {
	if owner := d.worktreeOwner(wtDir); owner != "" {
		if !force {
			if err := d.git.RefuseLosingRepositories(ctx, wtDir); err != nil {
				return err
			}
		}
		handled, err := d.plugins.WorktreeManagerRemove(ctx, owner, plugins.WorktreeRemoveRequest{RepoRoot: repoRoot, Path: wtDir, Force: force})
		if err != nil {
			return err
		}
		if handled {
			d.recordWorktreeOwner(wtDir, "")
			return nil
		}
	}
	if err := d.git.RemoveWorktree(ctx, repoRoot, wtDir, force); err != nil {
		return err
	}
	d.recordWorktreeOwner(wtDir, "")
	return nil
}

func (d *Daemon) worktreeOwner(wtDir string) string {
	vals, err := d.store.GetPluginSettings(worktreeOwnersKey)
	if err != nil {
		return ""
	}
	owner, _ := vals[filepath.Clean(wtDir)].(string)
	return owner
}

func (d *Daemon) recordWorktreeOwner(wtDir, pluginID string) {
	d.worktreeOwnersMu.Lock()
	defer d.worktreeOwnersMu.Unlock()
	vals, err := d.store.GetPluginSettings(worktreeOwnersKey)
	if err != nil {
		// Saving now would drop the owners of all other worktrees.
		d.logger().Warn("worktree manager not recorded", "path", wtDir, "plugin", pluginID, "err", err)
		return
	}
	if vals == nil {
		vals = map[string]any{}
	}
	key := filepath.Clean(wtDir)
	if pluginID == "" {
		if _, ok := vals[key]; !ok {
			return
		}
		delete(vals, key)
	} else {
		vals[key] = pluginID
	}
	if err := d.store.SavePluginSettings(worktreeOwnersKey, vals); err != nil {
		d.logger().Warn("worktree manager not recorded", "path", wtDir, "plugin", pluginID, "err", err)
	}
}

// defaultTerminalShell is the shell a wrapped default terminal starts behind the wrap.
func defaultTerminalShell() string {
	if sh := strings.TrimSpace(os.Getenv("SHELL")); sh != "" {
		return sh
	}
	if _, err := os.Stat("/bin/zsh"); err == nil {
		return "/bin/zsh"
	}
	return "/bin/sh"
}

// applyTerminalCreateHook runs terminal.create.before and folds its env and wrap into the terminal profile.
func (d *Daemon) applyTerminalCreateHook(ctx context.Context, req protocol.CreateTerminalRequest, profile *protocol.TerminalProfile) (*protocol.TerminalProfile, error) {
	hreq := plugins.TerminalCreateRequest{WorkspaceID: req.WorkspaceID, Cwd: req.Cwd, Source: "client", Name: req.Title}
	if profile != nil {
		hreq.Command = profile.Shell
		hreq.Args = profile.Args
		hreq.Env = profile.Env
	}
	out, err := d.plugins.TerminalCreateBefore(ctx, hreq)
	if err != nil {
		return profile, err
	}
	if len(out.Env) == 0 && len(out.Wrap) == 0 {
		return profile, nil
	}
	next := protocol.TerminalProfile{}
	if profile != nil {
		next = *profile
	}
	next.Env = out.Env
	if len(out.Wrap) > 0 {
		shell := next.Shell
		args := next.Args
		if shell == "" {
			shell = defaultTerminalShell()
			args = []string{"-l"}
		}
		argv := plugins.ApplyLaunchWrap(out.Wrap, append([]string{shell}, args...))
		next.Shell = argv[0]
		next.Args = argv[1:]
	}
	return &next, nil
}

// handlePluginRuntimeRPC serves plugin runtime RPCs: settings, calls and commands, logs, reload, managed sources, updates, RPC subscriptions, the global switch, and timeline cards.
func (d *Daemon) handlePluginRuntimeRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgPluginLogsReq:
		var req protocol.PluginLogsRequest
		_ = json.Unmarshal(sm.Data, &req)
		logs, err := d.plugins.Logs(req.PluginID, req.Limit)
		d.sendSessionReply(client, protocol.MsgPluginLogsResp, sm.RequestID, logs, err)
		return true

	case protocol.MsgPluginReloadReq:
		var req struct {
			PluginID string `json:"pluginId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		p, err := d.plugins.Reload(req.PluginID)
		d.sendSessionReply(client, protocol.MsgPluginReloadResp, sm.RequestID, p, err)
		return true

	case protocol.MsgPluginCatalogReq:
		go func() {
			d.sendSessionReply(client, protocol.MsgPluginCatalogResp, sm.RequestID, d.plugins.Directory(context.Background()), nil)
		}()
		return true

	case protocol.MsgPluginSourceInstallReq:
		var req protocol.PluginSourceInstallRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPluginSourceInstallResp, sm.RequestID, nil, err)
			return true
		}
		// Git/npm acquisition can take minutes; answer asynchronously so the session keeps serving.
		go func() {
			ictx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			p, err := d.plugins.InstallSource(ictx, req)
			d.sendSessionReply(client, protocol.MsgPluginSourceInstallResp, sm.RequestID, p, err)
		}()
		return true

	case protocol.MsgPluginUpdatePreviewReq:
		var req protocol.PluginUpdatePreviewRequest
		_ = json.Unmarshal(sm.Data, &req)
		go func() {
			pctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			out, err := d.plugins.PreviewUpdates(pctx, req)
			d.sendSessionReply(client, protocol.MsgPluginUpdatePreviewResp, sm.RequestID, out, err)
		}()
		return true

	case protocol.MsgPluginUpdateApplyReq:
		var req protocol.PluginUpdateApplyRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPluginUpdateApplyResp, sm.RequestID, nil, err)
			return true
		}
		go func() {
			actx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
			defer cancel()
			out := d.plugins.ApplyUpdates(actx, req.Proposals)
			d.sendSessionReply(client, protocol.MsgPluginUpdateApplyResp, sm.RequestID, out, nil)
		}()
		return true

	case protocol.MsgPluginRPCSubscribeReq:
		var req protocol.PluginRPCSubscribeRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPluginRPCSubscribeResp, sm.RequestID, nil, err)
			return true
		}
		subID, err := d.plugins.Subscribe(ctx, client.id, req.PluginID, req.Method, req.Input)
		d.sendSessionReply(client, protocol.MsgPluginRPCSubscribeResp, sm.RequestID, protocol.PluginRPCSubscribeResponse{SubscriptionID: subID}, err)
		return true

	case protocol.MsgPluginRPCUnsubscribeReq:
		var req struct {
			SubscriptionID string `json:"subscriptionId"`
		}
		_ = json.Unmarshal(sm.Data, &req)
		err := d.plugins.Unsubscribe(client.id, req.SubscriptionID)
		d.sendSessionReply(client, protocol.MsgPluginRPCUnsubscribeResp, sm.RequestID, map[string]bool{"ok": err == nil}, err)
		return true

	case protocol.MsgPluginGlobalSetReq:
		var req protocol.PluginGlobalSetRequest
		_ = json.Unmarshal(sm.Data, &req)
		saved, err := d.applyGlobalPluginSwitch(req.Enabled)
		d.sendSessionReply(client, protocol.MsgPluginGlobalSetResp, sm.RequestID, map[string]bool{"pluginsEnabled": saved.PluginsEnabled}, err)
		return true

	case protocol.MsgSessionTimelineAppendReq:
		var req protocol.SessionTimelineAppendRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionTimelineAppendResp, sm.RequestID, nil, err)
			return true
		}
		if _, ok := d.plugins.Get(req.PluginID); !ok {
			d.sendSessionReply(client, protocol.MsgSessionTimelineAppendResp, sm.RequestID, nil, errors.New("plugin "+req.PluginID+" is not installed"))
			return true
		}
		row, err := d.sessions.AppendPluginTimeline(req)
		d.sendSessionReply(client, protocol.MsgSessionTimelineAppendResp, sm.RequestID, row, err)
		return true

	case protocol.MsgPluginSettingsGetReq:
		var req struct {
			PluginID string `json:"pluginId"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		vals, err := d.plugins.GetSettings(req.PluginID)
		d.sendSessionReply(client, protocol.MsgPluginSettingsGetResp, sm.RequestID, vals, err)
		return true

	case protocol.MsgPluginSettingsSetReq:
		var req struct {
			PluginID string         `json:"pluginId"`
			Values   map[string]any `json:"values"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.plugins.SaveSettings(req.PluginID, req.Values)
		if err == nil {
			d.plugins.SettingsChanged(req.PluginID)
		}
		if err == nil && req.PluginID == "cloudflared-tunnel" {
			if bp, _ := req.Values["binaryPath"].(string); bp != "" {
				d.tunnels.SetBinaryPath("cloudflared", bp)
			}
		}
		d.sendSessionReply(client, protocol.MsgPluginSettingsSetResp, sm.RequestID, rawJSONSavedTrue, err)
		return true

	case protocol.MsgPluginInvokeReq:
		var req struct {
			PluginID string         `json:"pluginId"`
			Method   string         `json:"method"`
			Params   map[string]any `json:"params"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.plugins.InvokeContext(ctx, req.PluginID, req.Method, req.Params)
		d.sendSessionReply(client, protocol.MsgPluginInvokeResp, sm.RequestID, res, err)
		return true

	case protocol.MsgPluginExecCommandReq:
		var req protocol.PluginExecCommandRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPluginExecCommandResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.plugins.ExecuteCommand(ctx, req.Command, req.Args, req.Cwd)
		d.sendSessionReply(client, protocol.MsgPluginExecCommandResp, sm.RequestID, res, err)
		return true
	}
	return false
}

func hookWorkspace(ws protocol.Workspace) map[string]any {
	var archivedAt any
	if ws.ArchivedAt != nil {
		archivedAt = ws.ArchivedAt.Format(time.RFC3339)
	}
	return map[string]any{
		"id":         ws.ID,
		"projectId":  ws.ProjectID,
		"cwd":        ws.Cwd,
		"name":       nullable(ws.Title),
		"archivedAt": archivedAt,
		"metadata":   map[string]any{},
	}
}
