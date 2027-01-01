//go:build !js

package session

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A turn whose model fails for good, because its quota is used up, the login is refused or the service stays down, goes on with the next of the configured backup models (after Alma's chat.fallbackModels). The session moves to that model through the ordinary provider switch and the turn runs again as the session's next one, ahead of the queue.

// backupAfterRetries is how often a passing failure is tried again while another model is still left to go on.
const backupAfterRetries = 3

// backupPrompt goes on with work another model left unfinished.
const backupPrompt = "The model that worked on this could not go on, and you take over. Continue where it left off, without repeating what is already done."

// backupState is what a session remembers while backup models go on with one piece of work. It is guarded by the session's mutex.
type backupState struct {
	// tried are the models that failed on it, the session's own first.
	tried []protocol.BackupModel
	// ownThinking, ownLimit and ownError belong to the session's own model.
	ownThinking string
	ownLimit    *protocol.SessionUsageLimit
	ownError    string
	// ownRow is the error row of that model's failure, which the conversation shows when no other model could go on.
	ownRow protocol.TimelineItem
	// goingOn is set from the failure of one model until the turn of the next one ends.
	goingOn bool
	// rateLimited records that the fallback sequence began from a rate-limit or connection failure, so auth/refusal errors on explicit backup_models never escalate into automatic provider rotation.
	rateLimited bool
	// output records that any of the models got something done.
	output      bool
	prompt      string
	attachments []protocol.SessionAttachment
}

// backupPlan is the model a failed turn goes on with.
type backupPlan struct {
	to       protocol.BackupModel
	thinking string
	budget   int
	// back returns to the session's own model, because no backup could go on: that model waits for its usage limit to reset, or the last backup was refused or failed before it did anything.
	back bool
	// row is the error row of the failure of the session's own model.
	row protocol.TimelineItem
}

func currentModel(s *protocol.SessionSnapshot) protocol.BackupModel {
	return protocol.BackupModel{Provider: s.Provider, Model: s.Model}
}

// backupsLeftLocked returns the configured backups that have not failed on the running work. Caller holds la.mu.
func (la *liveSession) backupsLeftLocked(cfg protocol.DaemonConfig) []protocol.BackupModel {
	var left []protocol.BackupModel
	for _, b := range cfg.BackupModels {
		if b != currentModel(&la.snap) && !slices.Contains(la.backup.tried, b) {
			left = append(left, b)
		}
	}
	return left
}

// pickedModel is a choice of model made while a turn ran: the turn, and the model it ran on until then.
type pickedModel struct {
	turnID string
	from   protocol.BackupModel
}

// backupUnwantedLocked reports whether no other model may go on with turn turnID, because the session goes away or back, or because somebody chose the model that comes next. Caller holds la.mu.
func (la *liveSession) backupUnwantedLocked(turnID string) bool {
	return la.rewinding || la.deleted || la.snap.Archived || la.snap.ActiveTurnID != turnID || la.stalledTurnID == turnID || la.snap.Labels[providerSwitchFromLabel] != "" ||
		la.picked.turnID == turnID && la.picked.from != currentModel(&la.snap)
}

func providerTried(tried []protocol.BackupModel, provider string) bool {
	return slices.ContainsFunc(tried, func(b protocol.BackupModel) bool { return b.Provider == provider })
}

// providerExtends returns the base provider ID a custom profile extends, or "" for built-in providers.
func (m *Manager) providerExtends(provider string) string {
	prov, ok := m.getRegistry().Get(provider)
	if !ok {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	return prov.Snapshot(ctx).Extends
}

// planBackup picks the model that goes on with turn turnID after it failed with err, or returns nil. It reads the provider catalogs, so it runs before the session is locked.
func (m *Manager) planBackup(la *liveSession, turnID string, err error) *backupPlan {
	cfg := m.limitConfig()
	if err == nil {
		return nil
	}
	la.mu.Lock()
	snap, state, output := la.snap, la.backup, la.usage.output
	left := la.backupsLeftLocked(cfg)
	blocked := la.backupUnwantedLocked(turnID)
	la.mu.Unlock()
	if blocked {
		return nil
	}
	// A model that took over and is refused or fails before it did anything, because nobody signed in to its provider for example, says nothing about the ones after it. The refusal of the session's own model stays visible.
	underWay := len(state.tried) > 0
	neverBegan := underWay && !output && providerFailed(err)
	if !neverBegan && !modelFailed(err) {
		return nil
	}
	row := state.ownRow
	if !underWay {
		row = m.failedTurnRow(la, turnID, err, snap.Provider)
	}
	autoRotate := cfg.ProviderFallback && (state.rateLimited || isRateLimitOrConnectionError(err))
	var candidates []protocol.BackupModel
	origin := currentModel(&snap)
	if underWay {
		origin = state.tried[0]
	}
	// Only an account whose quota is used up hands its work to the pool, which ends at a service that is billed by use. A failed connection or a missing sign-in says nothing about the quota.
	if cfg.AccountPool && m.accountQuota(origin.Provider, origin.Model, m.pool.clockNow()).exhausted {
		for _, b := range m.poolBackupCandidates(origin.Provider, snap, state.tried) {
			if !slices.Contains(candidates, b) {
				candidates = append(candidates, b)
			}
		}
	}
	for _, b := range left {
		if !slices.Contains(candidates, b) {
			candidates = append(candidates, b)
		}
	}
	if autoRotate {
		ring := protocol.ProviderFallbackRotation(snap.Provider, "")
		if ring == nil {
			ring = protocol.ProviderFallbackRotation(snap.Provider, m.providerExtends(snap.Provider))
		}
		originExtends := ""
		if len(state.tried) > 0 {
			originExtends = m.providerExtends(state.tried[0].Provider)
		}
		for _, provID := range ring {
			if provID == snap.Provider || provID == originExtends || providerTried(state.tried, provID) {
				continue
			}
			b := protocol.BackupModel{Provider: provID}
			if !slices.Contains(candidates, b) {
				candidates = append(candidates, b)
			}
		}
	}
	for _, b := range candidates {
		if thinking, ok := m.canTakeOver(b, snap); ok && (b.Provider == snap.Provider || !m.signedOut(b.Provider)) {
			return &backupPlan{to: b, thinking: thinking, budget: m.handoffBudgetTokens(b.Provider, b.Model), row: row}
		}
	}
	if state.ownLimit.WaitingForReset() || neverBegan || underWay && !isRateLimitOrConnectionError(err) {
		own := state.tried[0]
		return &backupPlan{to: own, thinking: state.ownThinking, budget: m.handoffBudgetTokens(own.Provider, own.Model), back: true, row: row}
	}
	return nil
}

// signInCheckLimit bounds how long the program of another provider may take to say whether somebody is signed in. Without an answer in time the provider is tried.
const signInCheckLimit = 10 * time.Second

func (m *Manager) signedOut(provider string) bool {
	prov, ok := m.getRegistry().Get(provider)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), signInCheckLimit)
	defer cancel()
	return providers.SignedOut(ctx, prov)
}

// canTakeOver reports whether b can run a turn of snap now, and the thinking option it runs with. Another provider is passed over when it cannot keep the session's permission mode, since what it does instead could allow more than the user chose, and so is an NSGo Bot, whose work is on a computer of its own.
func (m *Manager) canTakeOver(b protocol.BackupModel, snap protocol.SessionSnapshot) (thinking string, ok bool) {
	prov, ok := m.getRegistry().Get(b.Provider)
	if !ok {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), contextWindowLookupTimeout)
	defer cancel()
	entry := prov.Snapshot(ctx)
	if !entry.Enabled || entry.Status != protocol.ProviderStatusReady {
		return "", false
	}
	if b.Provider != snap.Provider {
		own, known := m.getRegistry().Get(snap.Provider)
		if entry.IsNSGoBot() || known && own.Snapshot(ctx).IsNSGoBot() || !keepsMode(entry.Modes, snap.Mode) {
			return "", false
		}
	}
	for _, md := range entry.Models {
		if b.Model == "" && !md.IsDefault || b.Model != "" && md.ID != b.Model && !slices.Contains(md.Aliases, b.Model) {
			continue
		}
		if slices.ContainsFunc(md.ThinkingOptions, func(o protocol.AgentSelectOption) bool { return o.ID == snap.ThinkingOption }) {
			return snap.ThinkingOption, true
		}
		return "", true
	}
	return "", b.Model == "" || !entry.ModelsComplete
}

// keepsMode reports whether a provider with these modes can run a session whose permission mode is mode. A session without one asks before it acts, which providers call by different names, such as OpenCode's "build". One that offers no such mode, only full access for example, would act without asking.
func keepsMode(modes []protocol.SessionMode, mode string) bool {
	switch mode {
	case "", protocol.SessionModeDefault:
		return protocol.ResolveSessionMode(modes, protocol.SessionModeDefault) != ""
	case protocol.SessionModePlan, protocol.SessionModeFullAccess:
		return protocol.ResolveSessionMode(modes, mode) != ""
	default:
		return slices.ContainsFunc(modes, func(m protocol.SessionMode) bool { return m.ID == mode })
	}
}

// isRateLimitOrConnectionError reports whether err is a rate/usage limit, billing depletion, or connection/transient service error that justifies automatic provider rotation.
func isRateLimitOrConnectionError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, providers.ErrTurnDetached) || isContextWindowExceeded(err) || lostSession(err) {
		return false
	}
	text := err.Error()
	if _, limited := classifyUsageLimit(err, nil, time.Now()); limited || isBillingDepletionText(text) {
		return true
	}
	return providers.IsPassingError(text) || providers.IsConnectionRefusedError(text)
}

// providerFailed reports whether err comes from the provider at all, not from a stop, a limit of the session or its own conversation.
func providerFailed(err error) bool {
	return !errors.Is(err, context.Canceled) && !errors.Is(err, providers.ErrTurnDetached) && !isContextWindowExceeded(err) && !lostSession(err) && turnErrorItem("", err).ErrorCode == ""
}

// modelFailed reports whether another model may succeed where this one ended with err.
func modelFailed(err error) bool {
	if isRateLimitOrConnectionError(err) {
		return true
	}
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, providers.ErrTurnDetached) || isContextWindowExceeded(err) || lostSession(err) {
		return false
	}
	return providers.IsRefusedError(err.Error()) || providers.IsSignInError(err)
}

func setProviderFallbackLabelsLocked(la *liveSession, from protocol.BackupModel, toProvider, errText string) {
	if existing := la.snap.Labels[protocol.LabelProviderFallbackFrom]; existing != "" {
		if existing == toProvider {
			clearProviderFallbackLabelsLocked(la)
			return
		}
		la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{
			protocol.LabelProviderFallbackError: errText,
		})
		return
	}
	if from.Provider == "" || from.Provider == toProvider {
		return
	}
	la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{
		protocol.LabelProviderFallbackFrom:  from.Provider,
		protocol.LabelProviderFallbackModel: from.Model,
		protocol.LabelProviderFallbackError: errText,
	})
}

func clearProviderFallbackLabelsLocked(la *liveSession) {
	if la.snap.Labels == nil {
		return
	}
	if la.snap.Labels[protocol.LabelProviderFallbackFrom] == "" &&
		la.snap.Labels[protocol.LabelProviderFallbackModel] == "" &&
		la.snap.Labels[protocol.LabelProviderFallbackError] == "" {
		return
	}
	la.snap.Labels = mergeLabels(la.snap.Labels, map[string]string{
		protocol.LabelProviderFallbackFrom:  "",
		protocol.LabelProviderFallbackModel: "",
		protocol.LabelProviderFallbackError: "",
	})
}

// handOverLocked moves the session to plan.to and queues the work of the failed turn turnID as its next turn. from is the provider the session left, or "" when only the model changed. ok is false when the turn's prompt is not known, and nothing changed then. Caller holds la.mu and has applied the turn's result.
func (m *Manager) handOverLocked(la *liveSession, plan *backupPlan, in usageLimitInputs, turnID string, cause error) (from string, ok bool) {
	b := &la.backup
	if len(b.tried) == 0 {
		prompt, attachments, found := m.turnPrompt(la.snap.ID, turnID)
		if !found {
			return "", false
		}
		*b = backupState{prompt: prompt, attachments: attachments, ownThinking: la.snap.ThinkingOption, ownLimit: in.classifyLocked(la, turnID, cause, time.Now()), ownError: m.redactorFor(la.snap).Redact(cause.Error()), ownRow: plan.row, rateLimited: isRateLimitOrConnectionError(cause)}
	}
	origin := currentModel(&la.snap)
	if len(b.tried) > 0 {
		origin = b.tried[0]
	}
	b.output = b.output || la.usage.output
	errText := clip(m.redactorFor(la.snap).Redact(strings.TrimSpace(cause.Error())), turnRetryErrorLimit)
	source := &protocol.SessionMessageSource{Kind: protocol.SessionMessageKindModelBackup, SessionID: la.snap.ID, TurnID: turnID, Handover: &protocol.ModelHandover{
		FromModel: la.snap.Model,
		ToModel:   plan.to.Model,
		Error:     errText,
	}, FromProvider: la.snap.Provider}
	from = m.moveToModelLocked(la, plan)
	if from != "" {
		m.pool.markUsed(plan.to.Provider)
		setProviderFallbackLabelsLocked(la, origin, plan.to.Provider, errText)
	}
	msg := protocol.QueuedMessage{ID: "q-" + uuid.NewString()[:8], Text: b.prompt, Attachments: b.attachments, CreatedAt: time.Now().UTC(), Source: source, TurnStallMinutes: la.snap.TurnStallMinutes, Spoken: la.promptSpoken}
	if b.output {
		msg.Text, msg.Attachments = backupPrompt, nil
	}
	la.snap.QueuedMessages = append([]protocol.QueuedMessage{msg}, la.snap.QueuedMessages...)
	return from, true
}

// goBackLocked returns the session to its own model and to the failure of that one. A usage limit that resets lets it go on by itself then. Caller holds la.mu.
func (m *Manager) goBackLocked(la *liveSession, plan *backupPlan) (from string) {
	lim := la.backup.ownLimit
	if lim != nil && (la.backup.output || la.usage.output) {
		lim.Mode = protocol.UsageResumeContinue
	}
	from = m.moveToModelLocked(la, plan)
	clearProviderFallbackLabelsLocked(la)
	la.snap.UsageLimit = lim
	la.snap.LastError = la.backup.ownError
	la.backup = backupState{}
	return from
}

// moveToModelLocked sets the session's model to plan.to and returns the provider it left, or "" when that stays the same.
func (m *Manager) moveToModelLocked(la *liveSession, plan *backupPlan) (from string) {
	la.backup.tried = append(la.backup.tried, currentModel(&la.snap))
	left := la.snap.Provider
	la.snap.Provider, la.snap.Model, la.snap.ThinkingOption = plan.to.Provider, plan.to.Model, plan.thinking
	log.Printf("session %s: %s failed for good, %s goes on", la.snap.ID, la.backup.tried[len(la.backup.tried)-1], plan.to)
	if left == plan.to.Provider {
		return ""
	}
	m.applyProviderSwitchLocked(la, left, plan.budget)
	return left
}

// handoverItem is the row recorded for a turn another model goes on with. It takes the place of the prompt, which the conversation already shows.
func handoverItem(item protocol.TimelineItem, src *protocol.SessionMessageSource, to protocol.BackupModel) protocol.TimelineItem {
	h := *src.Handover
	from := protocol.BackupModel{Provider: src.FromProvider, Model: h.FromModel}
	return protocol.TimelineItem{
		Type:          protocol.TimelineModelBackup,
		ID:            item.ID,
		TurnID:        item.TurnID,
		Text:          protocol.HandoverText(from, to, h.Error),
		FromProvider:  src.FromProvider,
		ToProvider:    to.Provider,
		Handover:      &h,
		CheckpointRef: item.CheckpointRef,
	}
}
