//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// handleExtendedSessionRPC handles all Phase A–D extended RPCs (search, queue, profiles, skills,
// provider install/updates, GitHub forge, worktrees, usage, plugin settings/RPC, workflows,
// tunnels, hub hosts, directory sync, push notifications, speech/voice, browser results).
func (d *Daemon) handleExtendedSessionRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	// --- Session Search & Queue ---
	case protocol.MsgSessionSearchReq:
		var req protocol.SearchSessionsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.sessions.SearchTimeline(req)
		d.sendSessionReply(client, protocol.MsgSessionSearchResp, sm.RequestID, res, err)
		return true

	case protocol.MsgSessionFindByFileReq:
		var req protocol.FindSessionsRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.sessions.FindSessions(req)
		d.sendSessionReply(client, protocol.MsgSessionFindByFileResp, sm.RequestID, res, err)
		return true

	case protocol.MsgSessionFilesReq:
		var req protocol.SessionFilesRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.sessions.SessionFiles(req.SessionID)
		d.sendSessionReply(client, protocol.MsgSessionFilesResp, sm.RequestID, res, err)
		return true

	case protocol.MsgSessionQueueRemoveReq:
		var req protocol.QueueRemoveRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		before, _ := d.sessions.Get(req.SessionID)
		ag, err := d.sessions.RemoveQueuedMessage(req.SessionID, req.MessageID)
		if ship := ag.Labels[protocol.LabelShip]; err == nil && ship != "" && slices.ContainsFunc(before.QueuedMessages, func(q protocol.QueuedMessage) bool { return q.ID == req.MessageID && q.ClientMessageID == ship }) {
			// Its turn never comes, so nothing else would end the ship.
			ag, err = d.sessions.Update(protocol.UpdateSessionRequest{SessionID: ag.ID, Labels: map[string]string{protocol.LabelShip: ""}})
		}
		d.sendSessionReply(client, protocol.MsgSessionQueueRemoveResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionQueueReorderReq:
		var req protocol.QueueReorderRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		ag, err := d.sessions.ReorderQueue(req)
		d.sendSessionReply(client, protocol.MsgSessionQueueReorderResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionQueueSendNowReq:
		var req protocol.QueueSendNowRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		ag, err := d.sessions.PromoteQueuedMessageNow(req.SessionID, req.MessageID)
		d.sendSessionReply(client, protocol.MsgSessionQueueSendNowResp, sm.RequestID, ag, err)
		return true

	case protocol.MsgSessionQuestionAnswerReq:
		var req protocol.QuestionAnswerRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		req, err := d.saveQuestionAttachments(req)
		if err == nil {
			err = d.sessions.ResolveQuestion(req)
		}
		d.sendSessionReply(client, protocol.MsgSessionQuestionAnswerResp, sm.RequestID, rawJSONOKTrue, err)
		return true

	// --- Profiles & Skills ---
	case protocol.MsgProfileListReq:
		list, err := d.profiles.ListProfiles()
		d.sendSessionReply(client, protocol.MsgProfileListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgProfileSaveReq:
		var req protocol.SessionProfile
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgProfileSaveResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.profiles.SaveProfile(req)
		d.sendSessionReply(client, protocol.MsgProfileSaveResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgProfileDeleteReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.profiles.DeleteProfile(req.ID)
		d.sendSessionReply(client, protocol.MsgProfileDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)
		return true

	case protocol.MsgSkillListReq:
		var req struct {
			Cwd string `json:"cwd"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		list := d.profiles.DiscoverSkills(req.Cwd)
		d.sendSessionReply(client, protocol.MsgSkillListResp, sm.RequestID, list, nil)
		return true

	// --- Provider Install & Update Checks ---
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

	// --- Forge (GitHub, GitLab, Gitea family), Clone & Worktrees ---
	case protocol.MsgForgePRListReq:
		var req struct {
			Cwd   string `json:"cwd"`
			State string `json:"state"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		prs, err := d.git.ListPRs(ctx, req.Cwd, req.State, 0)
		d.sendSessionReply(client, protocol.MsgForgePRListResp, sm.RequestID, prs, err)
		return true

	case protocol.MsgForgePRChecksReq:
		var req struct {
			Cwd    string `json:"cwd"`
			Number int    `json:"number"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		pr, err := d.git.ChangeRequestChecks(ctx, req.Cwd, req.Number)
		d.sendSessionReply(client, protocol.MsgForgePRChecksResp, sm.RequestID, pr, err)
		return true

	case protocol.MsgForgeRepoSearchReq:
		var req struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		repos, err := d.git.SearchGitHubRepos(ctx, req.Query, req.Limit)
		d.sendSessionReply(client, protocol.MsgForgeRepoSearchResp, sm.RequestID, repos, err)
		return true

	case protocol.MsgGitCloneReq:
		var req struct {
			Repo      string `json:"repo"`
			TargetDir string `json:"targetDir"`
			Protocol  string `json:"protocol"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		dir, err := d.git.CloneRepo(ctx, req.Repo, expandHome(strings.TrimSpace(req.TargetDir)), req.Protocol)
		var proj *protocol.Project
		if err == nil {
			if p, perr := d.createProject(ctx, protocol.CreateProjectRequest{Path: dir}); perr == nil {
				proj = &p
			} else {
				err = fmt.Errorf("cloned into %s, but it could not be added as a project: %w", dir, perr)
			}
		}
		d.sendSessionReply(client, protocol.MsgGitCloneResp, sm.RequestID, map[string]any{
			"path":    dir,
			"project": proj,
		}, err)
		return true

	case protocol.MsgWorktreeListReq:
		var req struct {
			Cwd string `json:"cwd"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		list, err := d.git.ListWorktrees(ctx, req.Cwd)
		d.sendSessionReply(client, protocol.MsgWorktreeListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgWorktreeCreateReq:
		var req protocol.WorktreeCreateRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		var res protocol.WorktreeCreateResult
		err := requireDirectory(req.RepoRoot)
		if err == nil {
			// A bare repository has worktrees too.
			if gitDir, _ := resolveGitDirs(req.RepoRoot); gitDir == "" {
				err = notARepository(req.RepoRoot)
			}
		}
		if err != nil {
			d.sendSessionReply(client, protocol.MsgWorktreeCreateResp, sm.RequestID, nil, err)
			return true
		}
		if (req.Action == "" || req.Action == protocol.WorktreeActionBranchOff) && req.CheckoutSource == nil && strings.TrimSpace(req.RefName) == "" {
			// A plain branch-off goes through the plugin worktree lifecycle (worktree.create.before/after, worktree managers).
			var wtDir, branch string
			if req.BaseBranch == "" {
				req.BaseBranch = d.git.ChosenBase(ctx, req.RepoRoot)
			}
			wtDir, branch, err = d.createWorktreeWithPlugins(ctx, req.RepoRoot, req.Branch, req.BaseBranch, req.TargetDir)
			res = protocol.WorktreeCreateResult{Path: wtDir, Branch: branch, BaseBranch: req.BaseBranch}
		} else {
			res, err = d.git.CreateWorktreeFromRequest(ctx, req)
			if err == nil && res.UntrustedSource == nil {
				// A fork's PR is untrusted: its setup hooks wait until the user trusts the checkout.
				d.runWorktreeSetup(ctx, req.RepoRoot, res.Path, res.Branch, res.BaseBranch)
			}
		}
		if err == nil && res.UntrustedSource == nil {
			d.dispatchWorkflowHook(hookWorktreeCreated, res.Path, map[string]string{"repoRoot": req.RepoRoot, "worktreeDir": res.Path, "branch": res.Branch, "baseBranch": res.BaseBranch})
		}
		d.sendSessionReply(client, protocol.MsgWorktreeCreateResp, sm.RequestID, res, err)
		return true

	case protocol.MsgWorktreeRemoveReq:
		var req struct {
			RepoRoot    string `json:"repoRoot"`
			WorktreeDir string `json:"worktreeDir"`
			Force       bool   `json:"force"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.removeWorktreeWithPlugins(ctx, req.RepoRoot, req.WorktreeDir, req.Force)
		d.sendSessionReply(client, protocol.MsgWorktreeRemoveResp, sm.RequestID, rawJSONRemovedTrue, err)
		return true

	// --- Usage Dashboard ---
	case protocol.MsgUsageSnapshotReq:
		var req struct {
			Refresh bool `json:"refresh"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		snaps := d.usage.Snapshot(ctx, req.Refresh)
		d.sendSessionReply(client, protocol.MsgUsageSnapshotResp, sm.RequestID, snaps, nil)
		return true

	case protocol.MsgUsageHistoryReq:
		var req protocol.UsageHistoryRequest
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			err = req.Validate()
		}
		var out protocol.UsageHistory
		if err == nil {
			out, err = d.store.UsageHistory(req.Starts)
		}
		d.sendSessionReply(client, protocol.MsgUsageHistoryResp, sm.RequestID, out, err)
		return true

	// --- Plugin Settings & RPC ---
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

	// --- Workflows ---
	case protocol.MsgWorkflowListReq:
		list, err := d.workflows.List()
		d.sendSessionReply(client, protocol.MsgWorkflowListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgWorkflowSaveReq:
		var req protocol.WorkflowSpec
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgWorkflowSaveResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.workflows.Save(req)
		d.sendSessionReply(client, protocol.MsgWorkflowSaveResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgWorkflowDeleteReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.workflows.Delete(req.ID)
		d.sendSessionReply(client, protocol.MsgWorkflowDeleteResp, sm.RequestID, rawJSONDeletedTrue, err)
		return true

	case protocol.MsgWorkflowRunReq:
		var req struct {
			WorkflowID string            `json:"workflowId"`
			Cwd        string            `json:"cwd"`
			Variables  map[string]string `json:"variables"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		if d.restartHeld() {
			// A run started now would be cut short by the restart the hold prepares.
			d.sendSessionReply(client, protocol.MsgWorkflowRunResp, sm.RequestID, protocol.WorkflowRun{}, errRestartHold)
			return true
		}
		run, err := d.workflows.Run(req.WorkflowID, req.Cwd, req.Variables)
		d.sendSessionReply(client, protocol.MsgWorkflowRunResp, sm.RequestID, run, err)
		return true

	case protocol.MsgWorkflowRunsReq:
		var req struct {
			WorkflowID string `json:"workflowId"`
			Limit      int    `json:"limit"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		runs, err := d.workflows.ListRuns(req.WorkflowID, req.Limit)
		d.sendSessionReply(client, protocol.MsgWorkflowRunsResp, sm.RequestID, runs, err)
		return true

	case protocol.MsgWorkflowCancelReq:
		var req struct {
			RunID string `json:"runId"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.workflows.Cancel(req.RunID)
		d.sendSessionReply(client, protocol.MsgWorkflowCancelResp, sm.RequestID, rawJSONCanceledTrue, err)
		return true

	case protocol.MsgWorkflowGateResolveReq:
		var req protocol.WorkflowGateResolveRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.workflows.ResolveGateWithNote(req.RunID, req.Choice, req.Note, req.Actor)
		d.sendSessionReply(client, protocol.MsgWorkflowGateResolveResp, sm.RequestID, rawJSONResolvedTrue, err)
		return true

	case protocol.MsgAutomationSeenReq:
		var req protocol.AutomationSeenRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		d.sendSessionReply(client, protocol.MsgAutomationSeenResp, sm.RequestID, map[string]bool{"seen": true}, d.markAutomationSeen(req))
		return true

	case protocol.MsgAutomationAlertsReq:
		alerts, err := d.automationAlerts()
		d.sendSessionReply(client, protocol.MsgAutomationAlertsResp, sm.RequestID, alerts, err)
		return true

	// --- Tunnels ---
	case protocol.MsgTunnelStatusReq:
		d.sendSessionReply(client, protocol.MsgTunnelStatusResp, sm.RequestID, d.tunnels.Status(), nil)
		return true

	case protocol.MsgTunnelStartReq:
		var req struct {
			Provider  string `json:"provider"`
			LocalAddr string `json:"localAddr"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		if req.LocalAddr == "" {
			req.LocalAddr = "http://" + d.listenAddr
		}
		st, err := d.tunnels.Start(req.Provider, req.LocalAddr)
		d.sendSessionReply(client, protocol.MsgTunnelStartResp, sm.RequestID, st, err)
		return true

	case protocol.MsgTunnelStopReq:
		var req struct {
			Provider string `json:"provider"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.tunnels.Stop(req.Provider)
		d.sendSessionReply(client, protocol.MsgTunnelStopResp, sm.RequestID, rawJSONStoppedTrue, err)
		return true

	// --- Hub Hosts & Directory Sync ---
	case protocol.MsgHubHostsReq:
		list, err := d.fleetHosts()
		d.sendHosts(client, protocol.MsgHubHostsResp, sm.RequestID, list, err)
		return true

	case protocol.MsgHubAddHostReq:
		var req protocol.ConnectedHost
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgHubAddHostResp, sm.RequestID, nil, err)
			return true
		}
		saved, err := d.hub.AddHost(req)
		if err == nil {
			d.conn.links.Sync()
		}
		d.sendHost(client, protocol.MsgHubAddHostResp, sm.RequestID, saved, err)
		return true

	case protocol.MsgHubRemoveReq:
		var req struct {
			ID string `json:"id"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		var err error
		if d.cloud.OwnsHost(req.ID) {
			err = errors.New("this host is a cloud node, whose machine costs money until it is destroyed; run `kaji cloud destroy` instead")
		} else {
			// While it can still be reached.
			d.nodeCreds.Release(ctx, req.ID)
			if err = d.hub.RemoveHostFromFleet(req.ID); err == nil {
				d.conn.links.Sync()
				d.nodeCreds.Wake()
			}
		}
		d.sendSessionReply(client, protocol.MsgHubRemoveResp, sm.RequestID, rawJSONRemovedTrue, err)
		return true

	case protocol.MsgHubProbeReq:
		list, err := d.hub.ProbeHosts(ctx)
		d.sendHosts(client, protocol.MsgHubProbeResp, sm.RequestID, list, err)
		return true

	case protocol.MsgDirSyncReq:
		var req protocol.DirectorySyncRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.hub.SyncDirectoryWithContext(context.Background(), req)
		d.sendSessionReply(client, protocol.MsgDirSyncResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDirSyncManifestReq:
		var req protocol.DirSyncManifestRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncManifestResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.hub.BuildManifest(req.Dir, req.Exclude, d.readableTo(ctx, client))
		d.sendSessionReply(client, protocol.MsgDirSyncManifestResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDirSyncReadReq:
		var req protocol.DirSyncReadRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncReadResp, sm.RequestID, nil, err)
			return true
		}
		files, err := d.hub.ReadSyncFiles(req, d.readableTo(ctx, client))
		d.sendSessionReply(client, protocol.MsgDirSyncReadResp, sm.RequestID, protocol.DirSyncReadResponse{Files: files}, err)
		return true

	case protocol.MsgDirSyncApplyReq:
		var req protocol.DirSyncApplyRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgDirSyncApplyResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.hub.ApplySyncBatch(req)
		d.sendSessionReply(client, protocol.MsgDirSyncApplyResp, sm.RequestID, res, err)
		return true

	// --- Push Notifications ---
	case protocol.MsgPushRegisterReq:
		var req protocol.PushDevice
		_ = unmarshalWireJSON(sm.Data, &req)
		dev, err := d.hub.RegisterPushDevice(req)
		d.sendSessionReply(client, protocol.MsgPushRegisterResp, sm.RequestID, dev, err)
		return true

	case protocol.MsgPushUnregisterReq:
		var req struct {
			Token string `json:"token"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.hub.UnregisterPushDevice(req.Token)
		d.sendSessionReply(client, protocol.MsgPushUnregisterResp, sm.RequestID, rawJSONRemovedTrue, err)
		return true

	case protocol.MsgPushListReq:
		list, err := d.hub.ListPushDevices()
		d.sendSessionReply(client, protocol.MsgPushListResp, sm.RequestID, list, err)
		return true

	case protocol.MsgPushTestReq:
		var req struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}
		_ = unmarshalWireJSON(sm.Data, &req)
		if req.Title == "" {
			req.Title = "Kaji Notification Test"
		}
		if req.Body == "" {
			req.Body = "Push notification delivery from Kaji daemon."
		}
		sent, err := d.hub.SendPushNotification(ctx, req.Title, req.Body, nil)
		d.sendSessionReply(client, protocol.MsgPushTestResp, sm.RequestID, map[string]int{"sent": sent}, err)
		return true

	// --- Speech / Dictation / Voice ---
	case protocol.MsgSpeechStatusReq:
		d.sendSessionReply(client, protocol.MsgSpeechStatusResp, sm.RequestID, d.speech.Status(), nil)
		return true

	case protocol.MsgSpeechKeySetReq:
		var req protocol.SpeechKeySetRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		err := d.setSpeechKey(req.Key)
		d.sendSessionReply(client, protocol.MsgSpeechKeySetResp, sm.RequestID, d.speech.Status(), err)
		return true

	case protocol.MsgSpeechVoicesReq:
		voices, err := d.speech.Voices(ctx)
		if err != nil {
			err = errors.New(d.secretRedactor("").Redact(err.Error()))
		}
		d.sendSessionReply(client, protocol.MsgSpeechVoicesResp, sm.RequestID, voices, err)
		return true

	case protocol.MsgSpeechTranscribeReq:
		var req protocol.SpeechTranscribeRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.speech.Transcribe(ctx, req)
		d.sendSessionReply(client, protocol.MsgSpeechTranscribeResp, sm.RequestID, res, err)
		return true

	case protocol.MsgSpeechSynthesizeReq:
		var req protocol.SpeechSynthesizeRequest
		_ = unmarshalWireJSON(sm.Data, &req)
		res, err := d.speech.Synthesize(ctx, req)
		d.sendSessionReply(client, protocol.MsgSpeechSynthesizeResp, sm.RequestID, res, err)
		return true

	case protocol.MsgDictationStartReq, protocol.MsgDictationChunk, protocol.MsgDictationFinishReq, protocol.MsgDictationCancel,
		protocol.MsgSpeechLocalModelsListReq, protocol.MsgSpeechLocalModelsDownloadReq, protocol.MsgSpeechLocalModelsDeleteReq,
		protocol.MsgVoiceSessionEnsureReq:
		return d.handleSpeechStreamRPC(ctx, client, sm)

	// --- Browser Automation Result from UI WebView ---
	case protocol.MsgBrowserResultReq:
		var res protocol.BrowserCommandResult
		_ = unmarshalWireJSON(sm.Data, &res)
		d.resolveBrowserCommand(res)
		d.sendSessionReply(client, protocol.MsgBrowserResultResp, sm.RequestID, rawJSONOKTrue, nil)
		return true

	// --- Plugin Executable Slash Command ---
	case protocol.MsgPluginExecCommandReq:
		var req protocol.PluginExecCommandRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgPluginExecCommandResp, sm.RequestID, nil, err)
			return true
		}
		res, err := d.plugins.ExecuteCommand(ctx, req.Command, req.Args, req.Cwd)
		d.sendSessionReply(client, protocol.MsgPluginExecCommandResp, sm.RequestID, res, err)
		return true

	// --- Mid-Turn Session Steer ---
	case protocol.MsgSessionSteerReq:
		var req protocol.SteerSessionRequest
		if err := unmarshalWireJSON(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgSessionSteerResp, sm.RequestID, nil, err)
			return true
		}
		ag, err := d.sessions.Steer(req)
		d.sendSessionReply(client, protocol.MsgSessionSteerResp, sm.RequestID, ag, err)
		d.wakeOnUserInput(ag, err, req.Text)
		return true
	}
	if d.handleCheckoutOpsRPC(ctx, client, sm) {
		return true
	}
	if d.handleReviewNotesRPC(client, sm) {
		return true
	}
	if d.handleBoardsRPC(ctx, client, sm) {
		return true
	}
	if d.handleBotsRPC(ctx, client, sm) {
		return true
	}
	if d.handlePromptsRPC(ctx, client, sm) {
		return true
	}
	if d.handleReviewRPC(ctx, client, sm) {
		return true
	}
	if d.handleShipRPC(ctx, client, sm) {
		return true
	}
	if d.handleFileObservationRPC(ctx, client, sm) {
		return true
	}
	if d.handleSkillsSessionRPC(ctx, client, sm) {
		return true
	}
	if d.handleSharedPagesRPC(ctx, client, sm) {
		return true
	}
	if d.handleSecretsRPC(client, sm) {
		return true
	}
	return d.handleOrcaSessionRPC(ctx, client, sm)
}

// ExecuteBrowserCommand dispatches a browser automation command to connected UI clients
// hosting a live NSGo WebView and waits for the result.
func (d *Daemon) ExecuteBrowserCommand(ctx context.Context, cmd protocol.BrowserCommand) (protocol.BrowserCommandResult, error) {
	if cmd.ID == "" {
		cmd.ID = "br-" + uuid.NewString()[:8]
	}
	ch := make(chan protocol.BrowserCommandResult, 1)
	d.browserMu.Lock()
	if d.browserWaiters == nil {
		d.browserWaiters = make(map[string]chan protocol.BrowserCommandResult)
	}
	d.browserWaiters[cmd.ID] = ch
	d.browserMu.Unlock()
	defer func() {
		d.browserMu.Lock()
		delete(d.browserWaiters, cmd.ID)
		d.browserMu.Unlock()
	}()

	d.broadcastSessionEvent(protocol.MsgBrowserCommandEvent, cmd)
	select {
	case res := <-ch:
		if !res.OK && res.Error != "" {
			return res, errors.New(res.Error)
		}
		return res, nil
	case <-ctx.Done():
		return protocol.BrowserCommandResult{}, ctx.Err()
	case <-time.After(12 * time.Second):
		return protocol.BrowserCommandResult{}, fmt.Errorf("browser command %q timed out (no active UI browser pane responded)", cmd.Action)
	}
}

func (d *Daemon) resolveBrowserCommand(res protocol.BrowserCommandResult) {
	d.browserMu.Lock()
	ch := d.browserWaiters[res.ID]
	d.browserMu.Unlock()
	if ch != nil {
		select {
		case ch <- res:
		default:
		}
	}
}

// handleHookActivity receives terminal/session activity notifications from `kaji hooks <session> <event>`.
func (d *Daemon) handleHookActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		TerminalID string `json:"terminalId"`
		Provider   string `json:"provider"`
		Event      string `json:"event"`
		State      string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	d.broadcastSessionEvent("hook_activity", body)
	d.handleTerminalHookActivity(body.TerminalID, body.Provider, body.Event, body.State)
	d.dispatchWorkflowHook(body.Event, "", map[string]string{"provider": body.Provider, "terminalId": body.TerminalID, "state": body.State})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

// maybeAutoArchiveMergedPR implements Paseo's auto-archive-on-merge latch, the real-time half of the workspace cleanup merged rule: remember the URL of an open PR per checkout, and when that same PR is later seen merged, hand off to autoArchiveIfSafe, which re-reads the checkout and archives only when it is safe.
func (d *Daemon) maybeAutoArchiveMergedPR(cwd string, status protocol.CheckoutStatus) {
	on := d.mergedCleanupRuleOn()
	d.prLatchMu.Lock()
	if d.openPRLatch == nil {
		d.openPRLatch = make(map[string]string)
	}
	if !on {
		delete(d.openPRLatch, cwd)
		d.prLatchMu.Unlock()
		return
	}
	pr := status.PullRequest
	state := ""
	if pr != nil {
		state = strings.ToLower(strings.TrimSpace(pr.State))
	}
	if state != "merged" {
		if state == "open" && pr.URL != "" {
			d.openPRLatch[cwd] = pr.URL
		} else {
			delete(d.openPRLatch, cwd)
		}
		d.prLatchMu.Unlock()
		return
	}
	latched := d.openPRLatch[cwd]
	delete(d.openPRLatch, cwd)
	d.prLatchMu.Unlock()
	if latched == "" || latched != pr.URL {
		return
	}
	go d.autoArchiveIfSafe(cwd, pr.URL)
}
