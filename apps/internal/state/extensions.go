package state

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TrackWorkspaceTab ensures workspaceID appears in the open workspace tab bar.
func (s *AppState) TrackWorkspaceTab(workspaceID string) {
	if workspaceID == "" {
		return
	}
	tabs := s.OpenWorkspaceTabs.GetUntracked()
	if slices.Contains(tabs, workspaceID) {
		return
	}
	next := make([]string, len(tabs)+1)
	copy(next, tabs)
	next[len(tabs)] = workspaceID
	s.OpenWorkspaceTabs.Set(next)
}

// CloseWorkspaceTab removes a workspace from the open workspace tab bar.
func (s *AppState) CloseWorkspaceTab(workspaceID string) {
	tabs := s.OpenWorkspaceTabs.GetUntracked()
	next := make([]string, 0, len(tabs))
	for _, id := range tabs {
		if id != workspaceID {
			next = append(next, id)
		}
	}
	s.OpenWorkspaceTabs.Set(next)
	if s.SelectedWorkspaceID.GetUntracked() == workspaceID && len(next) > 0 {
		s.SelectWorkspace(next[len(next)-1])
	}
}

// queueMove moves the source to the target's slot without modifying the live snapshot.
func queueMove(sessionID string, rows []protocol.QueuedMessage, source, target string) (protocol.QueueReorderRequest, bool) {
	ids := make([]string, len(rows))
	for i, q := range rows {
		ids[i] = q.ID
	}
	next, ok := protocol.MoveInOrder(ids, source, target)
	if !ok {
		return protocol.QueueReorderRequest{}, false
	}
	return protocol.QueueReorderRequest{SessionID: sessionID, ExpectedIDs: ids, MessageIDs: next}, true
}

func (s *AppState) QueueMoving(sessionID string) bool {
	return s.Chat.queueMoving.Get()[s.Chat.SessionDraftKey(sessionID)]
}

func (s *AppState) MoveQueuedMessage(sessionID, source, target string) {
	cl, ag := s.askedClient(), s.Session(sessionID)
	if cl == nil || ag == nil || s.QueueMoving(sessionID) {
		return
	}
	if _, _, _, moved := protocol.SessionMovedTo(*ag); moved {
		return
	}
	req, ok := queueMove(sessionID, ag.QueuedMessages, source, target)
	if !ok {
		return
	}
	key := s.Chat.SessionDraftKey(sessionID)
	moving := s.Chat.queueMoving
	pending := maps.Clone(moving.GetUntracked())
	pending[key] = true
	moving.Set(pending)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := cl.ReorderQueue(ctx, req)
		s.Scope.Post(func() {
			next := maps.Clone(moving.GetUntracked())
			delete(next, key)
			moving.Set(next)
			// Session updates are broadcast before the reply. A late reply must not replace a newer turn.
			if s.Client() != cl || err == nil {
				return
			}
			if strings.Contains(err.Error(), "QUEUE_CHANGED:") {
				s.NotifyError(locales.QueueChanged(s.Scope))
				return
			}
			s.NotifyError(err.Error())
		})
	}()
}

// EditQueuedMessage puts the prompt ahead of the draft in its composer once the daemon has withdrawn it.
func (s *AppState) EditQueuedMessage(sessionID string, msg protocol.QueuedMessage) {
	s.withdrawQueuedMessage(sessionID, msg, true)
}

// RemoveQueuedMessage offers to recover the withdrawn prompt as a draft.
func (s *AppState) RemoveQueuedMessage(sessionID string, msg protocol.QueuedMessage) {
	s.withdrawQueuedMessage(sessionID, msg, false)
}

func (s *AppState) withdrawQueuedMessage(sessionID string, msg protocol.QueuedMessage, edit bool) {
	cl := s.Client()
	if cl == nil {
		return
	}
	key := s.Chat.SessionDraftKey(sessionID)
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if edit {
			s.Chat.editQueued(key, msg)
		} else {
			s.Chat.recoverQueued(key, msg)
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		// The session update already carries the new queue. Reapplying the reply
		// could overwrite changes that arrived while this callback was pending.
		_, err := cl.RemoveQueuedMessage(ctx, sessionID, msg.ID)
		s.Scope.Post(func() {
			if err == nil && edit {
				restore()
				return
			}
			if s.Client() != cl {
				return
			}
			if err == nil {
				preview := strings.Join(strings.Fields(msg.Text), " ")
				if preview == "" && len(msg.Attachments) > 0 {
					preview = msg.Attachments[0].Name
				}
				s.Toasts.Show(ui.ToastContent{
					ID:          "queue-removed-" + msg.ID,
					Title:       locales.QueueRemoved(s.Scope),
					Description: clipRunes(preview, 60),
					Action:      locales.QueueRestore(s.Scope),
					OnAction:    restore,
				})
				return
			}
			if strings.Contains(err.Error(), "queued message") && strings.Contains(err.Error(), "not found") {
				toast := ui.ToastContent{Title: locales.QueueLeft(s.Scope)}
				if edit {
					toast.Action, toast.OnAction = locales.QueueCopyAsNew(s.Scope), restore
				}
				s.Toasts.Show(toast)
				return
			}
			s.NotifyError(err.Error())
		})
	}()
}

// SendQueuedMessageNow aborts any active turn and immediately dispatches a queued message.
func (s *AppState) SendQueuedMessageNow(sessionID, messageID string) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		_, err := cl.SendQueuedMessageNow(ctx, sessionID, messageID)
		s.Scope.Post(func() {
			if s.Client() != cl {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
			}
		})
	}()
}

// ComposerProfile is the name of the profile the composer shows: the one the selected session was created from, else the one the next new session starts from; "" for none.
func (s *AppState) ComposerProfile() string {
	if ag := s.SelectedSession(); ag != nil {
		return ag.ProfileName
	}
	id := s.SelectedProfileID.Get()
	for _, p := range s.Profiles.Get() {
		if p.ID == id {
			return p.Name
		}
	}
	return ""
}

// UsesProfile reports whether p is the composer's profile (see ComposerProfile).
func (s *AppState) UsesProfile(p protocol.SessionProfile) bool {
	if ag := s.SelectedSession(); ag != nil {
		return ag.ProfileID == p.ID
	}
	return s.SelectedProfileID.Get() == p.ID
}

// ApplyProfile starts the composer's new session from a saved SessionProfile. A session that already exists only takes its provider, model, mode, thinking level and options.
func (s *AppState) ApplyProfile(p protocol.SessionProfile) {
	ag := s.SelectedSession()
	if ag == nil {
		s.draftChosen = true
		s.SelectedProfileID.Set(p.ID)
		if p.Provider != "" && p.Provider != s.ComposerProvider.GetUntracked() {
			// The model and options chosen so far belong to the previous provider, and so does its default mode.
			s.ComposerModel.Set("")
			s.ComposerOptions.Set(nil)
			if next := s.ProviderByID(p.Provider); s.modeUnchosen() || next != nil && !hasModeID(*next, s.ComposerMode.GetUntracked()) {
				s.ComposerMode.Set(s.defaultModeOf(p.Provider))
			}
		}
	}
	if p.Provider != "" {
		s.ComposerProvider.Set(p.Provider)
	}
	if p.Model != "" {
		s.ComposerModel.Set(p.Model)
	}
	if ag == nil {
		if model := s.ComposerModelEntry(); model != nil && !hasThinking(model, s.ComposerThinking.GetUntracked()) {
			s.ComposerThinking.Set(defaultThinking(model))
		}
	}
	if p.Mode != "" {
		s.ComposerMode.Set(p.Mode)
		if ag == nil {
			s.modeChosen = true
		}
	}
	if p.ThinkingOption != "" {
		s.ComposerThinking.Set(p.ThinkingOption)
	}
	if p.ProviderOptions != nil {
		s.ComposerOptions.Set(p.ProviderOptions)
	}
	applied := func(protocol.SessionSnapshot) { s.NotifyInfo(locales.ProfileApplied(s.Scope, p.Name)) }
	if ag != nil {
		if p.SystemPrompt != "" || len(p.McpServers) > 0 {
			applied = func(protocol.SessionSnapshot) { s.NotifyInfo(locales.ProfileAppliedToSession(s.Scope, p.Name)) }
		}
		s.changeSession(protocol.UpdateSessionRequest{
			SessionID:       ag.ID,
			Provider:        p.Provider,
			Model:           p.Model,
			Mode:            p.Mode,
			ThinkingOption:  p.ThinkingOption,
			ProviderOptions: p.ProviderOptions,
		}, applied)
		return
	}
	applied(protocol.SessionSnapshot{})
}

// RefreshUsage fetches provider quota, token, and spend usage across all sources.
func (s *AppState) RefreshUsage(force bool) {
	cl := s.Client()
	if cl == nil {
		return
	}
	asked, askedAt := s.usageAsked.Add(1), s.Scope.Now()
	s.usageInFlight.Add(1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		snaps, err := cl.UsageSnapshot(ctx, force)
		s.Scope.Post(func() {
			defer s.usageInFlight.Add(-1)
			// Requests overlap (connecting, opening Usage, the Refresh button), and their answers can land out of order.
			// An answer of a host the app has left is about another computer's accounts.
			if err != nil || asked < s.usageShown || s.Client() != cl {
				return
			}
			s.usageShown, s.usageReadAt = asked, askedAt
			s.UsageSnapshots.Set(snaps)
		})
	}()
}

// UsageRefreshing reports whether a RefreshUsage request has not been answered yet.
func (s *AppState) UsageRefreshing() bool { return s.usageInFlight.Load() > 0 }

// RefreshWorkflows loads saved YAML workflows and recent execution runs.
func (s *AppState) RefreshWorkflows() {
	cl := s.Client()
	if cl == nil {
		return
	}
	s.mu.Lock()
	s.workflowsSeq++
	seq, runMark := s.workflowsSeq, s.workflowRunSeq
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		wfs, wfsErr := cl.ListWorkflows(ctx)
		runs, runsErr := cl.ListWorkflowRuns(ctx, "", 30)
		s.Scope.Post(func() {
			// An answer of a host the app has left is about another computer's workflows.
			if s.Client() != cl {
				return
			}
			s.mu.Lock()
			latest := seq == s.workflowsSeq
			newer := map[string]bool{}
			for id, at := range s.workflowRunAt {
				switch {
				case at > runMark:
					newer[id] = true
				case latest && runsErr == nil:
					// The loaded list already carries this state.
					delete(s.workflowRunAt, id)
				}
			}
			s.mu.Unlock()
			if !latest {
				return
			}
			if wfsErr == nil {
				s.Workflows.Set(wfs)
			}
			if runsErr == nil {
				s.WorkflowRuns.Set(mergeLoadedWorkflowRuns(runs, s.WorkflowRuns.GetUntracked(), newer))
			}
		})
	}()
}

// mergeLoadedWorkflowRuns is the run list loaded from the daemon with the runs in current that newer names kept as they are: a run pushed or started while the list loaded is newer than the loaded copy, or missing from it.
func mergeLoadedWorkflowRuns(loaded, current []protocol.WorkflowRun, newer map[string]bool) []protocol.WorkflowRun {
	merged := slices.Clone(loaded)
	for _, cur := range current {
		if !newer[cur.ID] {
			continue
		}
		if i := slices.IndexFunc(merged, func(r protocol.WorkflowRun) bool { return r.ID == cur.ID }); i >= 0 {
			merged[i] = cur
		} else {
			merged = append([]protocol.WorkflowRun{cur}, merged...)
		}
	}
	return merged
}

// RefreshHubHosts loads the connected hosts of the active daemon and, when reached through another computer, that entry's connected hosts. Safe from any goroutine.
func (s *AppState) RefreshHubHosts() {
	s.Scope.Post(s.refreshHubHosts)
}

func (s *AppState) refreshHubHosts() {
	cl := s.Client()
	if cl == nil {
		return
	}
	hostPushes, linkPushes := s.hubHostPushes, s.entryLinkPushes
	s.hubHostsRefreshes++
	refresh := s.hubHostsRefreshes
	via := s.activeVia()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), nodesTimeout)
		defer cancel()
		hosts, hostsErr := cl.ListHubHosts(ctx)
		var links []protocol.ConnectedHost
		linksErr := errNotConnected
		if entry := s.hostClient(via); via != "" && entry != nil {
			links, linksErr = entry.ListHubHosts(ctx)
		}
		s.Scope.Post(func() {
			if s.Client() != cl || refresh < s.hubHostsRefreshed {
				return
			}
			s.hubHostsRefreshed = refresh
			// Before HubHosts, with which the app counts as knowing every computer it can reach.
			if linksErr == nil && linkPushes == s.entryLinkPushes {
				s.entryLinkPushes++
				s.setEntryLinks(via, links)
			}
			if hostsErr == nil && hostPushes == s.hubHostPushes {
				s.hubHostPushes++
				s.HubHosts.Set(knownHosts(hosts))
				if s.ActiveHostID.GetUntracked() == localHostID && s.Mirror != nil {
					s.Mirror.Hosts.Set(hosts)
				}
			}
		})
	}()
}

// RefreshTunnelsAndHub loads tunnel states, hub hosts, push devices, and speech status. It may be called from any goroutine (daemon events and action goroutines call it); the selected workspace is read on the graph goroutine through Scope.Post.
func (s *AppState) RefreshTunnelsAndHub() {
	s.Scope.Post(s.refreshTunnelsAndHub)
}

func (s *AppState) refreshTunnelsAndHub() {
	cl := s.Client()
	if cl == nil {
		return
	}
	skillsCwd := s.askSkills()
	hostPushes, linkPushes := s.hubHostPushes, s.entryLinkPushes
	s.hubRefreshes++
	refresh := s.hubRefreshes
	via := s.activeVia()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		tuns, tunsErr := cl.TunnelStatus(ctx)
		hosts, hostsErr := cl.ListHubHosts(ctx)
		var links []protocol.ConnectedHost
		linksErr := errNotConnected
		if entry := s.hostClient(via); via != "" && entry != nil {
			links, linksErr = entry.ListHubHosts(ctx)
		}
		devs, devsErr := cl.ListPushDevices(ctx)
		sp, spErr := cl.SpeechStatus(ctx)
		profs, profsErr := cl.ListProfiles(ctx)
		skills, skillsErr := cl.ListSkills(ctx, skillsCwd)
		s.Scope.Post(func() {
			// An answer of a host the app has left is about another computer.
			if s.Client() != cl {
				return
			}
			// A refresh that began later has read what changed since, such as a push address that was removed.
			if refresh < s.hubRefreshed {
				return
			}
			s.hubRefreshed = refresh
			if tunsErr == nil {
				s.Tunnels.Set(tuns)
			}
			// Before HubHosts, with which the app counts as knowing every computer it can reach.
			if linksErr == nil && linkPushes == s.entryLinkPushes {
				s.entryLinkPushes++
				s.setEntryLinks(via, links)
			}
			if hostsErr == nil && hostPushes == s.hubHostPushes {
				s.hubHostPushes++
				s.HubHosts.Set(knownHosts(hosts))
			}
			if devsErr == nil {
				s.PushDevices.Set(devs)
			}
			if spErr == nil {
				s.SpeechStatus.Set(sp)
			}
			if profsErr == nil {
				s.Profiles.Set(profs)
				if !slices.ContainsFunc(profs, func(p protocol.SessionProfile) bool { return p.ID == s.SelectedProfileID.GetUntracked() }) {
					s.SelectedProfileID.Set("")
				}
			}
			if skillsErr == nil && s.skillsCwd == skillsCwd {
				s.Skills.Set(skills)
			}
		})
	}()
}

// askSkills returns the directory of the selected workspace, whose skills are to be read. Those of the project before are no longer offered, and answers about it are dropped from now on.
func (s *AppState) askSkills() string {
	if cwd := s.selectedWorkspaceCwdUntracked(); cwd != s.skillsCwd {
		s.skillsCwd = cwd
		s.Skills.Set(slices.DeleteFunc(slices.Clone(s.Skills.GetUntracked()), func(sk protocol.AgentSkill) bool { return sk.Source == "workspace" }))
	}
	return s.skillsCwd
}

// loadSkills reads the skills of the host and of the selected workspace's project.
func (s *AppState) loadSkills() {
	cl := s.Client()
	if cl == nil {
		return
	}
	cwd := s.askSkills()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		skills, err := cl.ListSkills(ctx, cwd)
		s.Scope.Post(func() {
			if err == nil && s.Client() == cl && s.skillsCwd == cwd {
				s.Skills.Set(skills)
			}
		})
	}()
}

// UpsertWorkflowRun inserts or updates a live workflow run from daemon push events.
func (s *AppState) UpsertWorkflowRun(run protocol.WorkflowRun) {
	s.mu.Lock()
	s.workflowRunSeq++
	if s.workflowRunAt == nil {
		s.workflowRunAt = map[string]uint64{}
	}
	s.workflowRunAt[run.ID] = s.workflowRunSeq
	s.mu.Unlock()
	s.WorkflowRuns.Update(func(list []protocol.WorkflowRun) []protocol.WorkflowRun {
		out := append([]protocol.WorkflowRun(nil), list...)
		for i := range out {
			if out[i].ID == run.ID {
				out[i] = run
				return out
			}
		}
		return append([]protocol.WorkflowRun{run}, out...)
	})
}

// ToggleVoiceDictation stops the current microphone owner before routing new recordings.
func (s *AppState) ToggleVoiceDictation(cx *core.Scope) {
	if s.Call.active() {
		s.NotifyInfo(locales.CallHasMicrophone(cx))
		return
	}
	s.mu.Lock()
	hasMic := s.micStream != nil
	s.mu.Unlock()
	if hasMic {
		s.ToggleServerMicDictation(false)
		return
	}

	if s.VoiceRecording.GetUntracked() {
		if s.Speech.stopLocal != nil {
			s.Speech.stopLocal(true)
			return
		}
		s.mu.Lock()
		sess := s.speechSession
		s.speechSession = nil
		s.mu.Unlock()
		if sess != nil {
			sess.Stop()
		}
		s.VoiceRecording.Set(false)
		s.VoiceLiveTranscript.Set("")
		return
	}

	switch s.DictationEngine.GetUntracked() {
	case DictationServer:
		s.ToggleServerMicDictation(false)
		return
	case DictationLocal:
		if s.Speech.startLocal != nil {
			s.Speech.startLocal()
		} else {
			s.NotifyError(locales.VoiceLocalUnavailable(cx))
		}
		return
	}
	if !core.Untracked(s.Scope, s.Scope.Env().CanRecognizeSpeech) {
		s.listenOnHost()
		return
	}
	draft := s.newDictationDraft()
	sess, err := cx.StartSpeech(core.SpeechOptions{
		Interim: true,
		OnResult: func(text string, final bool) {
			if !draft.live() {
				return
			}
			s.VoiceLiveTranscript.Set(text)
			added := draft.write(text)
			// A held message listens until OnEnd, also behind a result the recognizer will not change.
			if final && !draft.talk {
				s.VoiceRecording.Set(false)
				s.VoiceLiveTranscript.Set("")
				if s.VoiceModeEnabled.GetUntracked() && added != "" {
					s.SendPrompt(s.ComposerDraft.GetUntracked())
				}
			}
		},
		OnEnd: func(text string, err error) {
			s.VoiceRecording.Set(false)
			s.VoiceLiveTranscript.Set("")
			switch {
			case text == "" && draft.live() && (errors.Is(err, core.SpeechUnavailable) || errors.Is(err, core.SpeechLanguageUnsupported)):
				s.listenOnHost()
				if !s.VoiceRecording.GetUntracked() {
					draft.end(err)
				}
				return
			case err != nil:
				s.NotifySpeechError(err, text)
			}
			draft.end(err)
		},
	})
	if err != nil {
		s.listenOnHost()
		return
	}
	s.mu.Lock()
	s.speechSession = sess
	s.mu.Unlock()
	s.VoiceRecording.Set(true)
	if !draft.talk {
		s.NotifyInfo(locales.VoiceListeningToast(s.Scope))
	}
}

// listenOnHost has the host listen because this device's own recognition cannot start, if the host has a program of its own or the user set a service up for speech there, and says what to choose otherwise.
func (s *AppState) listenOnHost() {
	if s.standInSite() == "" {
		s.NotifyError(locales.VoiceDictationFallback(s.Scope))
		return
	}
	s.ToggleServerMicDictation(true)
}

// OpenFileLink opens the file a message or a step names, at the line it names after the path.
func (s *AppState) OpenFileLink(rawPath string) {
	if ws := s.SelectedWorkspace(); ws != nil {
		s.OpenFileReference(chatview.FileReference(rawPath, ws.Cwd))
	}
}

// CreateOrUpdateLabel creates or updates a colored workspace label on the daemon, and tells answered whether the daemon has it now.
func (s *AppState) CreateOrUpdateLabel(id, name, color string, answered func(saved bool)) {
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		answered(false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		lbl, err := cl.SaveLabel(ctx, protocol.WorkspaceLabel{ID: id, Name: strings.TrimSpace(name), Color: color})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			} else {
				s.upsertLabel(lbl)
			}
			answered(err == nil)
		})
	}()
}

// ToggleWorkspaceLabel assigns or removes a label on a workspace. A request names all labels of the workspace, so one toggled while another is on its way builds on that one and goes out after it.
func (s *AppState) ToggleWorkspaceLabel(workspaceID, labelID string, assigned bool) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	current, sending := s.labelEdits[workspaceID]
	if !sending {
		if w := s.workspaceByID(workspaceID); w != nil {
			current = w.LabelIDs
		}
	}
	next := make([]string, 0, len(current)+1)
	seen := false
	for _, id := range current {
		if id == labelID {
			seen = true
			if assigned {
				next = append(next, id)
			}
			continue
		}
		next = append(next, id)
	}
	if assigned && !seen {
		next = append(next, labelID)
	}
	if s.labelEdits == nil {
		s.labelEdits = map[string][]string{}
	}
	s.labelEdits[workspaceID] = next
	if !sending {
		s.sendLabels(cl, workspaceID)
	}
}

// sendLabels assigns the labels in labelEdits to a workspace, again while they changed during the request.
func (s *AppState) sendLabels(cl *client.Client, workspaceID string) {
	ids := s.labelEdits[workspaceID]
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		ws, err := cl.AssignLabels(ctx, workspaceID, ids)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			} else {
				s.upsertWorkspace(ws)
			}
			if !slices.Equal(s.labelEdits[workspaceID], ids) {
				s.sendLabels(cl, workspaceID)
				return
			}
			delete(s.labelEdits, workspaceID)
		})
	}()
}

// DeleteLabel removes a workspace label from the daemon.
func (s *AppState) DeleteLabel(labelID string) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := cl.DeleteLabel(ctx, labelID); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			s.labelWrites.remove(labelID)
			s.Labels.Update(func(list []protocol.WorkspaceLabel) []protocol.WorkspaceLabel {
				next := make([]protocol.WorkspaceLabel, 0, len(list))
				for _, l := range list {
					if l.ID != labelID {
						next = append(next, l)
					}
				}
				return next
			})
			if s.SelectedLabelID.GetUntracked() == labelID {
				s.SelectedLabelID.Set("")
			}
		})
	}()
}

// AnswerQuestion sends a structured question or plan approval response back to a paused session; a session of another host, which Home lists beside the active host's, hears it through that host.
func (s *AppState) AnswerQuestion(req protocol.QuestionAnswerRequest) {
	if h, ok := s.remoteHostOf(req.SessionID); ok {
		s.routeToRemote(h, protocol.MsgSessionQuestionAnswerReq, req, func(a *protocol.SessionSnapshot) {
			a.PendingQuestions = slices.DeleteFunc(slices.Clone(a.PendingQuestions), func(q protocol.SessionQuestionRequest) bool { return q.ID == req.QuestionID })
		}, req.SessionID, s.takeQuestionDraft(req.QuestionID))
		return
	}
	cl := s.askedClient()
	if cl == nil {
		return
	}
	// The question goes away with its answer, which is then no longer written in vain.
	open, begun := s.openAnswers[req.QuestionID]
	delete(s.openAnswers, req.QuestionID)
	if s.answering == nil {
		s.answering = map[string]bool{}
	}
	s.answering[req.QuestionID] = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.AnswerQuestion(ctx, req); err != nil {
			s.Scope.Post(func() {
				delete(s.answering, req.QuestionID)
				s.NotifyError(err.Error())
				if begun {
					s.openAnswers[req.QuestionID] = open
					s.returnAnswers()
				}
			})
			return
		}
		s.Scope.Post(func() {
			delete(s.answering, req.QuestionID)
			s.clearQuestionDraft(req.QuestionID)
		})
	}()
}

// RewindSessionWithMode rewinds conversation, files (via git checkpoint), or both back to toSeq.
func (s *AppState) RewindSessionWithMode(sessionID string, toSeq int64, mode string) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	host := s.ActiveHostID.GetUntracked()
	var copies []string
	if session := s.sessionUntracked(sessionID); session != nil {
		copies = session.FilesBeforeRewind
	}
	// Rewinding the conversation at a prompt removes that prompt; like Paseo, hand its text back to the composer so it can be edited and resent.
	restoreDraft, draft := "", s.Chat.SessionDraftKey(sessionID)
	target := s.RewindTargetRow.GetUntracked()
	if target != nil && target.Sequence == toSeq && mode != "files" && target.Item.Type == protocol.TimelineUserMessage {
		restoreDraft = SentText(*target)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rewindTimeout)
		defer cancel()
		snap, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{
			SessionID:   sessionID,
			ToSequence:  toSeq,
			RewindFiles: mode == "files" || mode == "both",
			Mode:        mode,
		})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.LoadTimeline(sessionID)
		s.Scope.Post(func() {
			if ws := s.SelectedWorkspace(); ws != nil {
				s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
			if s.RewindTargetRow.GetUntracked() == target {
				s.RewindTargetRow.Set(nil)
			}
			// Files can take a while to go back, and the user may read another conversation by now.
			if restoreDraft != "" && strings.TrimSpace(s.Chat.Draft(draft).Text) == "" {
				s.Chat.RestoreDraft(draft, restoreDraft, nil)
			}
			if mode == "conversation" || len(snap.FilesBeforeRewind) == 0 || slices.Equal(copies, snap.FilesBeforeRewind) {
				s.NotifyInfo(rewindDoneMessage(s.Scope, mode))
				return
			}
			sh := s.Shell
			undo := func() { s.undoRewind(host, sessionID) }
			seq := sh.offerUndo(undo)
			s.Toasts.Show(ui.ToastContent{Title: rewindDoneMessage(s.Scope, mode), Action: locales.RewindUndoFiles(s.Scope), OnAction: func() {
				sh.closeUndo(seq)
				undo()
			}, Duration: undoWindow, OnClose: func() { sh.closeUndo(seq) }})
		})
	}()
}

// undoRewind puts the files of the session back as they were before its last rewind.
func (s *AppState) undoRewind(host, sessionID string) {
	cl := s.Client()
	if cl == nil || s.ActiveHostID.GetUntracked() != host {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rewindTimeout)
		defer cancel()
		_, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{SessionID: sessionID, Mode: protocol.RewindUndoFiles})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if ws := s.SelectedWorkspace(); ws != nil {
				s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
			s.NotifyInfo(locales.RewindFilesUndone(s.Scope))
		})
	}()
}

// rewindDoneMessage names what a rewind in mode ("conversation", "files" or "both") restored.
func rewindDoneMessage(cx *core.Scope, mode string) string {
	switch mode {
	case "conversation":
		return locales.RewindDoneConversation(cx)
	case "files":
		return locales.RewindDoneFiles(cx)
	default:
		return locales.RewindDoneBoth(cx)
	}
}

// SubagentsOf returns all child subagents spawned by parentSessionID.
func (s *AppState) SubagentsOf(parentSessionID string) []protocol.SessionSnapshot {
	if parentSessionID == "" {
		return nil
	}
	var out []protocol.SessionSnapshot
	for _, a := range s.Sessions.Get() {
		if a.ParentSessionID == parentSessionID {
			out = append(out, a)
		}
	}
	return out
}

// SkillsInUse are the skills that sessions of the host have, without those switched off.
func (s *AppState) SkillsInUse() []protocol.AgentSkill {
	cfg := s.DaemonConfig.GetUntracked()
	return slices.DeleteFunc(slices.Clone(s.Skills.GetUntracked()), func(sk protocol.AgentSkill) bool { return !cfg.SkillEnabled(sk) })
}
