//go:build !js

package bots

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Deps wires daemon subsystems into the Orca Bots service without importing server.
type Deps struct {
	StudioPractice  bool
	HomeDir         string
	Store           *store.Store
	Secrets         *secrets.Service
	Sessions        *session.Manager
	Config          func() protocol.DaemonConfig
	SetPrimaryBotID func(botID string) error
	BaseURL         func() string
	WorkspaceEnv    func(workspaceID, cwd string) map[string]string
	RedactOutput    func(workspaceID, text string) string
	// RedactSession masks the secrets that a session can come across.
	RedactSession   func(a protocol.SessionSnapshot, text string) string
	CreateWorkspace func(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error)
	// ArchiveWorkspace archives a workspace. With removeWorktree its worktree goes too, and the call is refused when work would be lost with it.
	ArchiveWorkspace func(ctx context.Context, workspaceID string, removeWorktree bool) (protocol.Workspace, error)
	// OpenChangeRequest pushes the checkout's branch and opens a draft change request, returning its URL.
	OpenChangeRequest func(ctx context.Context, cwd, title, body string) (string, error)
	CreateSchedule    func(sc protocol.Schedule) (protocol.Schedule, error)
	OnBotChanged      func(ev protocol.BotChangedEvent)
	// OnBotsOrdered announces a new order by hand, first to last.
	OnBotsOrdered func(ids []string)
	OnItemChanged func(item protocol.BotItem)
	// OnStudioProfile announces a saved company profile to every client.
	OnStudioProfile func(protocol.StudioProfile)
	OnGroupChanged  func(ev protocol.BotGroupChangedEvent)
	OnGroupMessage  func(msg protocol.BotGroupMessage)
	OnSuggestion    func(sug protocol.BotSuggestion)
	// Record prepares an entry of the access log and returns what writes it when the error is nil. Nil keeps none.
	Record func(by protocol.AccessActor, e protocol.AccessLogEntry) func(error)
	// Admit limits how often outsiders may ask, by a key for whom they ask. Nil sets no limit.
	Admit func(key string) bool
	// Transcribe turns a voice message into text. Nil when the daemon has no speech to text.
	Transcribe func(ctx context.Context, audio []byte, mimeType string) (string, error)
	// TakesTools reports whether the agent of provider can be given Kaji's tools. Nil stands for all.
	TakesTools func(provider string) bool
	// Models are the models of a provider.
	Models func(ctx context.Context, provider string) []protocol.AgentModelDefinition
	// StartAgent is the agent the host starts new work with, with the model saved for it. Both are empty while none is ready.
	StartAgent func() (provider, model string)
	// ProviderDefaultMode returns the default session mode of provider (e.g. "full-access" for EveryAPI), or "" when unknown.
	ProviderDefaultMode func(provider string) string
	// PluginChats connects the chat service of a plugin, whose name it returns too. problem is one of the protocol.BotConnectorProblemPlugin values when there is none, and err means that nobody knows.
	PluginChats func(pluginID string) (app chatapp.App, name, problem string, err error)
	// ChatServer replaces the address of the chat services, for tests.
	ChatServer string
}

// Service owns Orca-style persistent bots, templates, memory/soul files, work items,
// multi-bot groups, read-only Look Around suggestions, nightly memory upkeep, access control,
// connectors, and safe bot import.
type Service struct {
	deps           Deps
	vault          *secrets.Service // seals the secrets of connectors
	studio         sync.WaitGroup
	reportWake     chan struct{}
	practiceStart  chan func(error)
	appLanguage    atomic.Pointer[string] // of the app that connected last, nil until one did
	lastReport     string                 // Owned by the background scheduler.
	primaryMu      sync.Mutex
	pendingPrimary string
	studioMu       sync.Mutex
	suggestionMu   sync.Mutex
	accountMu      sync.Mutex
	queueWake      chan struct{}
	studioCancels  map[string]context.CancelFunc

	mu              sync.Mutex
	stopCh          chan struct{}
	doneCh          chan struct{}
	primaryFallback string // used only when deps.SetPrimaryBotID is nil (unit tests)

	memoryMu sync.Mutex // guards every read-modify-write of the memory files of bots and groups

	groupMu       sync.Mutex
	groupTurns    map[string][]*groupTurnTracker // sessionID -> group turns that have not ended, in the order they were sent
	groupRunGen   map[string]uint64              // groupID -> generation incremented on Stop/Clear/Delete
	groupStopped  map[string]time.Time           // groupID -> when that was last
	groupWakes    map[string]*sync.Mutex         // groupID -> held while its bots are woken, so two messages do not start two sessions for one bot
	unsubSessions func()

	helpMu sync.Mutex // held while a bot is asked or its answer taken back (help.go)

	chats chats
	scans chatScans
}

// NewService constructs a Bots service.
func NewService(deps Deps) *Service {
	vault := deps.Secrets
	if vault == nil {
		vault = secrets.NewService(deps.Store, deps.HomeDir)
	}
	s := &Service{
		deps:          deps,
		vault:         vault,
		studioCancels: make(map[string]context.CancelFunc),
		queueWake:     make(chan struct{}, 1),
		reportWake:    make(chan struct{}, 1),
		practiceStart: make(chan func(error), 1),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
		groupTurns:    make(map[string][]*groupTurnTracker),
		groupRunGen:   make(map[string]uint64),
		groupStopped:  make(map[string]time.Time),
		groupWakes:    make(map[string]*sync.Mutex),
		chats: chats{
			retry: chatRetry,
			runs:  make(map[string]*chatRun), problems: make(map[string]string),
			refused: make(map[string][]protocol.BotConnectorCaller), answered: make(map[string]string), halted: make(map[string]bool),
			telling: make(map[string]bool), asks: make(map[string]*chatAsk), plugins: make(map[string]string),
		},
	}
	if deps.Sessions != nil {
		s.unsubSessions = deps.Sessions.Subscribe("bots-groups", session.Listener{
			OnTurnSettled: func(ev session.TurnSettled) {
				s.handleGroupTurnSettled(ev)
				s.handleWorkerTurnSettled(ev)
				if ev.Session.Labels["kaji.bot_role"] == "incoming" {
					go s.answerChat(ev)
				}
				if ev.Session.Labels["kaji.bot_id"] != "" {
					go s.helpTurnSettled(ev)
				}
			},
			OnAttention: func(sig session.AttentionSignal) {
				if sig.Reason == protocol.AttentionPermission && sig.Session.Labels[chatDueLabel] != "" {
					go s.askInChat(sig.Session.ID)
				}
			},
			OnSessionUpdate: func(a protocol.SessionSnapshot) {
				s.nextAsk(a)
				if a.Archived && a.Labels["kaji.bot_role"] == "worker" {
					s.handleWorkerTurnSettled(session.TurnSettled{Session: a})
				}
				if a.Archived && a.Labels["kaji.bot_id"] != "" {
					go s.helpTurnSettled(session.TurnSettled{Session: a})
				}
			},
			OnDeleted: func(id string) {
				s.nextAsk(protocol.SessionSnapshot{ID: id})
				s.workerDeleted(id)
				go s.helpSessionGone(id)
			},
		})
	}
	return s
}

// Start launches the periodic scheduler for Look Around and Memory Upkeep runs.
func (s *Service) Start() {
	if err := s.sealConnectors(); err != nil {
		slog.Warn("seal the secrets of the bots' connectors", "err", err)
	}
	s.settleOldReach()
	s.recoverWorkers()
	s.recoverHelp()
	s.recoverStudio()
	s.recordReports(time.Now().In(cronwake.Zone()))
	go s.backgroundLoop(time.Tick(10 * time.Minute))
	s.wakeQueue()
	s.PluginsChanged()
}

// Close stops the background scheduler cleanly.
func (s *Service) Close() {
	s.mu.Lock()
	select {
	case <-s.stopCh:
		s.mu.Unlock()
		return
	default:
		close(s.stopCh)
	}
	unsub := s.unsubSessions
	s.unsubSessions = nil
	s.mu.Unlock()
	// A client may have asked for the primary bot a moment ago. Its folder and the settings are written before the host is gone, and no other is begun.
	s.primaryMu.Lock()
	s.primaryMu.Unlock()
	if unsub != nil {
		unsub()
	}
	s.studioMu.Lock()
	for _, cancel := range s.studioCancels {
		cancel()
	}
	s.studioMu.Unlock()
	s.studio.Wait()
	s.closeChats()
	<-s.doneCh
}

// backgroundLoop serves the queue of the studio, the reports and the chats, and beside them the checks of the bots whenever checks says so.
func (s *Service) backgroundLoop(checks <-chan time.Time) {
	defer close(s.doneCh)
	// A check that waits for its session must not hold up the end of the daemon.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-s.stopCh
		cancel()
	}()
	// The checks wait for sessions, for the better part of a minute per bot, and nothing else here can wait that long.
	var checking sync.WaitGroup
	defer checking.Wait()
	checking.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-checks:
				s.runPeriodicChecks(ctx, now.In(cronwake.Zone()))
			}
		}
	})
	sweep := time.NewTicker(30 * time.Second)
	defer sweep.Stop()
	var practice func(error)
	runPractice := func() {
		if practice != nil {
			if err := s.practiceStep(time.Now().In(cronwake.Zone())); err != nil {
				practice(err)
			}
		}
	}
	for {
		select {
		case <-s.stopCh:
			return
		case <-s.reportWake:
			s.lastReport = ""
			s.recordReports(time.Now().In(cronwake.Zone()))
		case practice = <-s.practiceStart:
			runPractice()
		case <-s.queueWake:
			runPractice()
			s.dispatchQueue()
		case now := <-sweep.C:
			runPractice()
			s.dispatchQueue()
			s.recordReports(now.In(cronwake.Zone()))
			s.watchStep(now)
			// The settings can switch bots off as a whole.
			s.syncChats()
		}
	}
}

func (s *Service) runPeriodicChecks(ctx context.Context, now time.Time) {
	if !s.botsEnabled() {
		return
	}
	list, err := s.deps.Store.ListBots()
	if err != nil {
		return
	}
	for _, b := range list {
		if b.Paused {
			continue
		}
		if b.LookAroundEnabled && b.LookAroundHours > 0 && isWeekdayWorkHour(now) && (s.deps.Sessions == nil || s.deps.Sessions.AutomationsStoppedUntil().IsZero()) {
			due := b.LastLookAroundAt == nil || now.Sub(*b.LastLookAroundAt) >= time.Duration(b.LookAroundHours)*time.Hour
			if due {
				_, _ = s.runLookAround(ctx, b.ID, time.Now().UTC(), protocol.AutomationByBot)
			}
		}
		if b.MemoryUpkeep != "" && b.MemoryUpkeep != protocol.BotMemoryUpkeepOff {
			minGap := 24 * time.Hour
			if b.MemoryUpkeep == protocol.BotMemoryUpkeepWeekly {
				minGap = 7 * 24 * time.Hour
			}
			due := b.LastMemoryUpkeepAt == nil || now.Sub(*b.LastMemoryUpkeepAt) >= minGap
			if due && now.Hour() >= 3 {
				_, _ = s.RunMemoryUpkeep(ctx, b.ID)
			}
		}
	}
}

func isWeekdayWorkHour(t time.Time) bool {
	wd := t.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	return t.Hour() >= 8 && t.Hour() <= 20
}

func (s *Service) botsEnabled() bool {
	if s.deps.Config == nil {
		return true
	}
	return s.deps.Config().Bots.EffectiveEnabled()
}

func (s *Service) defaultConfig() protocol.DaemonConfig {
	if s.deps.Config == nil {
		return protocol.DaemonConfig{DefaultProvider: "demo"}
	}
	return s.deps.Config()
}

func (s *Service) primaryBotID() string {
	if s.deps.Config != nil {
		if id := strings.TrimSpace(s.deps.Config().Bots.PrimaryBotID); id != "" {
			return id
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.primaryFallback
}

func (s *Service) defaultPermissionForProvider(provider string) protocol.BotPermissionMode {
	if s.deps.ProviderDefaultMode != nil && provider != "" {
		return protocol.BotPermissionFor(s.deps.ProviderDefaultMode(provider))
	}
	return protocol.BotPermAsk
}

// FollowsProviderMode is Bot.FollowsProviderMode, except that a default mode below full access, which the owner set for the bots of this host, counts as their choice for the bots that somebody made.
func (s *Service) FollowsProviderMode(b protocol.Bot) bool {
	return b.FollowsProviderMode() && (b.HostMade || b.DefaultAgent || s.defaultConfig().Bots.EffectivePermissionMode() == protocol.BotPermFull)
}

// outsidePermissionMode is the mode in which b works for somebody else than its user: who writes to it in a chat service, or what a connector sends. Such a bot gets no more than it was made with until its owner chooses a mode, since others can steer it.
func (s *Service) outsidePermissionMode(b protocol.Bot) protocol.BotPermissionMode {
	if b.HostMade || b.DefaultAgent || b.PermissionModeChosen {
		return b.PermissionMode
	}
	// b has the mode it has for its user.
	stored, ok, err := s.deps.Store.GetBot(b.ID)
	if err != nil || !ok {
		return protocol.BotPermAsk
	}
	return stored.PermissionMode
}

// outsideLabel marks the session of a bot in a group that answers what came from outside. Those of the group that answer the user have the same role.
const outsideLabel = "kaji.bot_outside"

// WorksForOutside reports whether a session of a bot was started from outside and asks before it acts, or works for such a one. Once tainted with kaji.bot_outside, taint persists regardless of mode changes.
func WorksForOutside(a protocol.SessionSnapshot) bool {
	if a.Labels[outsideLabel] != "" {
		return true
	}
	role := a.Labels["kaji.bot_role"]
	return (role == "incoming" || role == "worker") && !providers.IsFullAccessMode(a.Mode)
}

// calledFromOutside is WorksForOutside for the session whose tool asks for something, and false when the user does.
func (s *Service) calledFromOutside(callerSessionID string) bool {
	if s.deps.Sessions == nil || callerSessionID == "" {
		return false
	}
	caller, ok := s.deps.Sessions.Get(callerSessionID)
	return ok && WorksForOutside(caller)
}

func (s *Service) effectivePermissionMode(b protocol.Bot) protocol.BotPermissionMode {
	if s.FollowsProviderMode(b) && b.PermissionMode != protocol.BotPermFull {
		if def := s.defaultPermissionForProvider(b.Provider); def != protocol.BotPermAsk {
			return def
		}
	}
	return b.PermissionMode
}

func (s *Service) enrichBot(b *protocol.Bot) {
	if b == nil {
		return
	}
	pid := s.primaryBotID()
	b.IsPrimary = pid != "" && b.ID == pid
	b.PermissionMode = s.effectivePermissionMode(*b)
	b.Order = 0
	if order, err := s.deps.Store.BotOrder(); err == nil {
		b.Order = slices.Index(order, b.ID) + 1
	}
	b.WaitingOn = ""
	if items, err := s.deps.Store.ListBotItems(protocol.BotItemListRequest{BotID: b.ID, Status: protocol.BotItemWaiting}); err == nil {
		b.WaitingOn = waitingOn(items, b.ID)
	}
}

func (s *Service) emitBot(bot *protocol.Bot, id string, deleted bool) {
	// It may be paused, resumed or gone.
	s.syncChats()
	if bot != nil {
		s.enrichBot(bot)
	}
	if s.deps.OnBotChanged != nil {
		s.deps.OnBotChanged(protocol.BotChangedEvent{BotID: id, Deleted: deleted, Bot: bot})
	}
}

// SetPrimaryBot designates one bot as the global Main / Chief-of-Staff bot, or clears it when idOrHandle is empty.
func (s *Service) SetPrimaryBot(idOrHandle string) (*protocol.Bot, error) {
	s.primaryMu.Lock()
	defer s.primaryMu.Unlock()
	return s.setPrimaryBot(idOrHandle)
}

func (s *Service) setPrimaryBot(idOrHandle string) (*protocol.Bot, error) {
	prevID := s.primaryBotID()
	var target *protocol.Bot
	newID := ""
	if trimmed := strings.TrimSpace(idOrHandle); trimmed != "" {
		b, err := s.GetBot(trimmed)
		if err != nil {
			return nil, err
		}
		newID = b.ID
		target = &b
	}

	if s.deps.SetPrimaryBotID != nil {
		if err := s.deps.SetPrimaryBotID(newID); err != nil {
			return nil, err
		}
	} else {
		s.mu.Lock()
		s.primaryFallback = newID
		s.mu.Unlock()
	}

	s.pendingPrimary = ""
	if prevID != "" && prevID != newID {
		if oldBot, err := s.GetBot(prevID); err == nil {
			oldBot.IsPrimary = false
			s.emitBot(&oldBot, oldBot.ID, false)
		}
	}
	if target != nil {
		target.IsPrimary = true
		s.emitBot(target, target.ID, false)
	}
	return target, nil
}

// OrderBots keeps ids, a list of bots first to last, as the order the user gave by hand. Bots that are gone are left out.
func (s *Service) OrderBots(ids []string) error {
	bots, err := s.deps.Store.ListBots()
	if err != nil {
		return err
	}
	ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		return !slices.ContainsFunc(bots, func(b protocol.Bot) bool { return b.ID == id })
	})
	order, err := s.deps.Store.OrderBots(ids)
	if err == nil && s.deps.OnBotsOrdered != nil {
		s.deps.OnBotsOrdered(order)
	}
	return err
}

// Templates returns all 24 built-in Orca bot templates.
func (s *Service) Templates() []protocol.BotTemplate {
	return BuiltinTemplates()
}

// ListBots returns all persisted bots enriched with active worker counts and primary status.
func (s *Service) ListBots() ([]protocol.Bot, error) {
	list, err := s.deps.Store.ListBots()
	if err != nil {
		return nil, err
	}
	if s.deps.Sessions != nil {
		sessions := s.deps.Sessions.List("", false)
		workersByBot := make(map[string]int)
		for _, ag := range sessions {
			if bid := ag.Labels["kaji.bot_id"]; bid != "" && ag.Labels["kaji.bot_role"] == "worker" && workerBusy(ag) {
				workersByBot[bid]++
			}
		}
		for i := range list {
			list[i].ActiveWorkers = workersByBot[list[i].ID]
		}
	}
	order, err := s.deps.Store.BotOrder()
	if err != nil {
		return nil, err
	}
	waiting, err := s.deps.Store.ListBotItems(protocol.BotItemListRequest{Status: protocol.BotItemWaiting})
	if err != nil {
		return nil, err
	}
	pid := s.primaryBotID()
	for i := range list {
		list[i].WaitingOn = waitingOn(waiting, list[i].ID)
		list[i].IsPrimary = pid != "" && list[i].ID == pid
		list[i].PermissionMode = s.effectivePermissionMode(list[i])
		list[i].Order = slices.Index(order, list[i].ID) + 1
	}
	return list, nil
}

// GetBot fetches one bot by ID or @handle.
func (s *Service) GetBot(idOrHandle string) (protocol.Bot, error) {
	b, ok, err := s.deps.Store.GetBot(idOrHandle)
	if err != nil {
		return protocol.Bot{}, err
	}
	if !ok {
		return protocol.Bot{}, fmt.Errorf("bot %q not found", idOrHandle)
	}
	s.enrichBot(&b)
	return b, nil
}

// updateBot changes the stored bot in one step. Work that read the bot earlier must save through it, never by writing its own copy back.
func (s *Service) updateBot(id string, change func(*protocol.Bot)) (protocol.Bot, error) {
	b, ok, err := s.deps.Store.UpdateBot(id, change)
	if err != nil {
		return protocol.Bot{}, err
	}
	if !ok {
		return protocol.Bot{}, fmt.Errorf("bot %q not found", id)
	}
	s.enrichBot(&b)
	return b, nil
}

// CreateBot creates a persistent bot folder (SOUL.md, MEMORY.md, skills/) and optional paused template schedules.
func (s *Service) CreateBot(req protocol.BotCreateRequest) (protocol.Bot, error) {
	if req.EnsurePrimary {
		return s.ensurePrimary()
	}
	return s.createBot(req)
}

// Two phones can join before either has seen the other's roster. Never promote an arbitrary team member or turn on background work.
func (s *Service) ensurePrimary() (protocol.Bot, error) {
	s.primaryMu.Lock()
	defer s.primaryMu.Unlock()
	if !s.botsEnabled() {
		return protocol.Bot{}, errors.New("bots are disabled")
	}
	select {
	case <-s.stopCh:
		return protocol.Bot{}, errors.New("the host is closing")
	default:
	}
	if id := s.primaryBotID(); id != "" {
		b, ok, err := s.deps.Store.GetBot(id)
		if err != nil {
			return protocol.Bot{}, err
		}
		if ok {
			s.enrichBot(&b)
			return b, nil
		}
		// The settings name a bot that is gone, so another one takes its place there.
	}
	if s.pendingPrimary == "" {
		off := false
		req := protocol.BotCreateRequest{Name: "Kaji", LookAroundEnabled: &off}
		if s.deps.StartAgent != nil {
			req.Provider, req.Model = s.deps.StartAgent()
		}
		req.PermissionMode = s.defaultPermissionForProvider(req.Provider)
		b, err := s.createBot(req)
		if err != nil {
			return protocol.Bot{}, err
		}
		if b, err = s.updateBot(b.ID, func(b *protocol.Bot) { b.DefaultAgent, b.HostMade = true, true }); err != nil {
			return protocol.Bot{}, err
		}
		s.pendingPrimary = b.ID
	}
	b, err := s.setPrimaryBot(s.pendingPrimary)
	if err != nil {
		return protocol.Bot{}, err
	}
	return *b, nil
}

// DefaultAgentBot is the primary bot while it follows the agent the host starts with, else nil.
func (s *Service) DefaultAgentBot() *protocol.Bot {
	id := s.primaryBotID()
	if id == "" || !s.botsEnabled() {
		return nil
	}
	if b, err := s.GetBot(id); err == nil && b.DefaultAgent {
		return &b
	}
	return nil
}

// FollowDefaultAgent has the primary bot run on provider with model, unless somebody has chosen for it.
func (s *Service) FollowDefaultAgent(provider, model string) error {
	// The bot may be in the making with the agent from before this choice.
	s.primaryMu.Lock()
	defer s.primaryMu.Unlock()
	b := s.DefaultAgentBot()
	if b == nil || provider == "" {
		return nil
	}
	wantPerm := s.defaultPermissionForProvider(provider)
	if b.Provider == provider && b.Model == model && (b.PermissionModeChosen || b.PermissionMode == wantPerm) {
		return nil
	}
	followed := false
	saved, err := s.updateBot(b.ID, func(b *protocol.Bot) {
		// It may have been edited since.
		if followed = b.DefaultAgent; followed {
			b.Provider, b.Model, b.HostMade = provider, model, true
			if !b.PermissionModeChosen {
				b.PermissionMode = wantPerm
			}
		}
	})
	if err != nil || !followed {
		return err
	}
	s.emitBot(&saved, saved.ID, false)
	return nil
}

func (s *Service) teamContext(team protocol.BotGroup) string {
	if team.ID == "" {
		return ""
	}
	var prompt string
	memory := readGroupMemorySnapshot(s.withGroupDir(team))
	prompt += fmt.Sprintf("\n\n## Project team: %s (group_id=%s, lead=%s)\n", team.Name, team.ID, team.ProjectLead())
	for _, m := range s.loadGroupMembers(team) {
		prompt += fmt.Sprintf("- @%s: %s\n", m.Handle, m.Purpose)
	}
	if memory.SharedMemory != "" {
		prompt += "\n### Shared project notes\n" + memory.SharedMemory
	}
	return prompt
}

// ProjectSession keeps a separate transcript in the project checkout. A project task must never replace the bot's private home conversation.
func (s *Service) ProjectSession(id, projectID string) (protocol.SessionConfig, error) {
	if !s.botsEnabled() {
		return protocol.SessionConfig{}, errors.New("bots are disabled")
	}
	team, err := s.deps.Store.ProjectTeam(projectID)
	if err != nil {
		return protocol.SessionConfig{}, err
	}
	if team.ID != "" {
		if id == protocol.PrimaryBotTarget {
			id = team.ProjectLead()
		}
		if id == "" || !slices.Contains(team.MemberBotIDs, id) {
			return protocol.SessionConfig{}, errors.New("choose a member of the project team")
		}
	}
	var b protocol.Bot
	if id == protocol.PrimaryBotTarget {
		b, err = s.ensurePrimary()
	} else {
		b, err = s.GetBot(id)
	}
	if err != nil {
		return protocol.SessionConfig{}, err
	}
	if b.Paused {
		return protocol.SessionConfig{}, fmt.Errorf("bot @%s is paused", b.Handle)
	}
	snap, err := ReadMemorySnapshot(b.ID, b.Dir)
	if err != nil {
		return protocol.SessionConfig{}, err
	}
	prompt := s.systemPrompt(b, snap)
	if b.IsPrimary {
		all, _ := s.ListBots()
		groups, _ := s.ListGroups()
		prompt += "\n\n" + BuildPrimaryBotLiveRoster(b, all, groups)
	}
	labels := map[string]string{"kaji.bot_id": b.ID, "kaji.bot_handle": b.Handle, "kaji.bot_role": "project", "kaji.bot_is_primary": fmt.Sprint(b.IsPrimary)}
	if team.ID != "" {
		labels["kaji.project_team"] = team.ID
		prompt += s.teamContext(team)
	}
	return protocol.SessionConfig{
		Provider: b.Provider, Model: b.Model, Mode: mapBotPermToSessionMode(b.PermissionMode),
		SystemPrompt: prompt, InjectKajiTools: true,
		Labels: labels,
	}, nil
}

func (s *Service) createBot(req protocol.BotCreateRequest) (protocol.Bot, error) {
	var tmpl *protocol.BotTemplate
	if strings.TrimSpace(req.TemplateID) != "" {
		found, ok := FindTemplate(req.TemplateID)
		if !ok {
			return protocol.Bot{}, fmt.Errorf("bot template %q not found", req.TemplateID)
		}
		tmpl = &found
	}

	name := strings.TrimSpace(req.Name)
	if name == "" && tmpl != nil {
		name = tmpl.Name
	}
	if name == "" {
		return protocol.Bot{}, errors.New("bot name is required")
	}

	explicitHandle := strings.TrimSpace(req.Handle) != ""
	handle := protocol.NormalizeBotHandle(req.Handle)
	if !explicitHandle {
		hasNonASCII := false
		for _, r := range name {
			if r > 127 {
				hasNonASCII = true
				break
			}
		}
		if strings.TrimSpace(req.Name) != "" && (tmpl == nil || (!hasNonASCII && !strings.EqualFold(strings.TrimSpace(req.Name), tmpl.Name))) {
			handle = protocol.NormalizeBotHandle(name)
		}
		if handle == "" && tmpl != nil {
			handle = protocol.NormalizeBotHandle(tmpl.ID)
		}
		if handle == "" {
			handle = "bot-" + uuid.NewString()[:6]
		}
		base := handle
		for suffix := 2; suffix < 100; suffix++ {
			if _, exists, err := s.deps.Store.GetBot(handle); err != nil || !exists {
				break
			}
			handle = protocol.NormalizeBotHandle(fmt.Sprintf("%s-%d", base, suffix))
		}
	}
	if err := protocol.ValidateBotHandle(handle); err != nil {
		return protocol.Bot{}, err
	}
	if _, exists, err := s.deps.Store.GetBot(handle); err == nil && exists {
		return protocol.Bot{}, fmt.Errorf("bot handle @%s already exists", handle)
	}

	cfg := s.defaultConfig()
	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		provider = cfg.DefaultProvider
		if provider == "" {
			provider = "demo"
		}
	}
	perm := req.PermissionMode
	if perm == "" {
		// Kept as BotPermAsk, which stands for a mode that nobody chose, so that the bot follows its provider from now on.
		perm = cmp.Or(cfg.Bots.DefaultPermissionMode, protocol.BotPermAsk)
	}
	lookHours := req.LookAroundHours
	if lookHours <= 0 {
		lookHours = cfg.Bots.EffectiveLookAroundHours()
	}
	lookEnabled := lookHours > 0
	if req.LookAroundEnabled != nil {
		lookEnabled = *req.LookAroundEnabled
	}
	upkeep := req.MemoryUpkeep
	if upkeep == "" {
		upkeep = cfg.Bots.EffectiveMemoryUpkeep()
	}

	mascot := strings.TrimSpace(req.Mascot)
	color := strings.TrimSpace(req.AvatarColor)
	purpose := strings.TrimSpace(req.Purpose)
	if tmpl != nil {
		if mascot == "" {
			mascot = tmpl.Mascot
		}
		if color == "" {
			color = tmpl.Color
		}
		if purpose == "" {
			purpose = tmpl.Line
		}
	}
	if mascot == "" {
		mascot = "B1"
	}
	if color == "" {
		color = "indigo"
	}

	dir := BotDir(s.deps.HomeDir, handle)
	soul := BuildTemplateSoul(name, handle, purpose, tmpl)
	if err := EnsureBotFiles(dir, soul, ""); err != nil {
		return protocol.Bot{}, fmt.Errorf("init bot files: %w", err)
	}
	if tmpl != nil {
		for _, skillSlug := range tmpl.Skills {
			if body, ok := TemplateSkills[skillSlug]; ok {
				_, _ = WriteSkill(dir, skillSlug, body)
			}
		}
	}

	bot := protocol.Bot{
		ID:                   "bot-" + uuid.NewString()[:8],
		Handle:               handle,
		Name:                 name,
		Purpose:              purpose,
		Mascot:               mascot,
		AvatarColor:          color,
		Provider:             provider,
		Model:                strings.TrimSpace(req.Model),
		PermissionMode:       perm,
		PermissionModeChosen: req.PermissionModeChosen && req.PermissionMode != "",
		TemplateID:           strings.TrimSpace(req.TemplateID),
		Dir:                  dir,
		LookAroundEnabled:    lookEnabled,
		LookAroundHours:      lookHours,
		MemoryUpkeep:         upkeep,
	}
	saved, err := s.deps.Store.SaveBot(bot)
	if err != nil {
		return protocol.Bot{}, err
	}
	s.enrichBot(&saved)

	// Template schedules start paused so they never fire before the owner chooses repos/channels.
	if tmpl != nil && s.deps.CreateSchedule != nil {
		for _, sc := range tmpl.Schedules {
			_, _ = s.deps.CreateSchedule(protocol.Schedule{
				ID:       "sched-bot-" + uuid.NewString()[:8],
				Name:     fmt.Sprintf("[%s] %s", saved.Name, sc.What),
				Cron:     sc.Cron,
				BotID:    saved.ID,
				Cwd:      saved.Dir,
				Provider: saved.Provider,
				Model:    saved.Model,
				Mode:     mapBotPermToSessionMode(saved.PermissionMode),
				Prompt:   sc.Prompt,
				Paused:   true,
			})
		}
	}

	// Seed suggested connectors in disabled state for templates so setup is one click away.
	if tmpl != nil {
		for _, kind := range tmpl.Connectors {
			_, _ = s.UpsertConnector(protocol.BotConnector{
				BotID:    saved.ID,
				Kind:     kind,
				Enabled:  false,
				HowToAsk: protocol.FormatBotHowToAsk(kind, saved.Handle, ""),
			})
		}
	}

	if req.IsPrimary {
		if _, err := s.SetPrimaryBot(saved.ID); err == nil {
			saved.IsPrimary = true
		}
	}
	s.emitBot(&saved, saved.ID, false)
	return saved, nil
}

// UpdateBot patches a bot's metadata, provider, permission mode, paused state, or proactive settings.
func (s *Service) UpdateBot(req protocol.BotUpdateRequest) (protocol.Bot, error) {
	current, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.Bot{}, err
	}
	var agentMode protocol.BotPermissionMode
	if req.Provider != nil {
		agentMode = s.defaultPermissionForProvider(strings.TrimSpace(*req.Provider))
	}
	saved, err := s.updateBot(current.ID, func(b *protocol.Bot) {
		provider, model := b.Provider, b.Model
		b.HostMade = b.HostMade || b.DefaultAgent
		if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
			b.Name = strings.TrimSpace(*req.Name)
		}
		if req.Purpose != nil {
			b.Purpose = strings.TrimSpace(*req.Purpose)
		}
		if req.Mascot != nil && strings.TrimSpace(*req.Mascot) != "" {
			b.Mascot = strings.TrimSpace(*req.Mascot)
		}
		if req.AvatarColor != nil && strings.TrimSpace(*req.AvatarColor) != "" {
			b.AvatarColor = strings.TrimSpace(*req.AvatarColor)
		}
		if req.Provider != nil && strings.TrimSpace(*req.Provider) != "" {
			provider := strings.TrimSpace(*req.Provider)
			if provider != b.Provider {
				// Models belong to a provider.
				b.Model = ""
			}
			b.Provider = provider
		}
		if req.Model != nil {
			b.Model = strings.TrimSpace(*req.Model)
		}
		if b.Provider != provider || b.Model != model {
			b.DefaultAgent = false
		}
		if b.Provider != provider && (b.HostMade || b.DefaultAgent) && b.FollowsProviderMode() {
			b.PermissionMode = agentMode
		}
		if req.PermissionMode != nil && *req.PermissionMode != "" {
			b.PermissionMode = *req.PermissionMode
			b.PermissionModeChosen = true
		}
		if req.Paused != nil {
			b.Paused = *req.Paused
		}
		if req.LookAroundEnabled != nil {
			b.LookAroundEnabled = *req.LookAroundEnabled
		}
		if req.LookAroundHours != nil && *req.LookAroundHours > 0 {
			b.LookAroundHours = *req.LookAroundHours
		}
		if req.MemoryUpkeep != nil && *req.MemoryUpkeep != "" {
			b.MemoryUpkeep = *req.MemoryUpkeep
		}
	})
	if err != nil {
		return protocol.Bot{}, err
	}
	s.emitBot(&saved, saved.ID, false)
	return saved, nil
}

// DeleteBot removes a bot's metadata and optionally keeps or deletes its disk folder.
func (s *Service) DeleteBot(idOrHandle string, removeFiles bool) error {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return err
	}
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	active, err := s.deps.Store.ListBotItems(protocol.BotItemListRequest{BotID: b.ID})
	if err != nil {
		return err
	}
	for _, it := range active {
		if it.Studio != nil && (it.Status == protocol.BotItemInProgress || it.Studio.QueuedAt != nil && it.Studio.StartedAt == nil) {
			return errors.New("stop or cancel assignments before deleting their manager")
		}
	}
	if err := s.deps.Store.DeleteBot(b.ID); err != nil {
		return err
	}
	if s.primaryBotID() == b.ID {
		_, _ = s.SetPrimaryBot("")
	}
	s.leaveGroups(b.ID)
	if removeFiles && b.Dir != "" {
		_ = os.RemoveAll(b.Dir)
		invalidateMemorySnapshotCache(b.Dir)
	}
	s.emitBot(nil, b.ID, true)
	return nil
}

// --- Soul, Memory, Topics, Skills, Upkeep & Undo ---

func (s *Service) GetMemory(idOrHandle string) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

func (s *Service) SetSoul(req protocol.BotTextUpdateRequest) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	if err := WriteSoul(b.Dir, req.Content); err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

func (s *Service) SetMemory(req protocol.BotTextUpdateRequest) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	cleaned, _ := RedactSecretLines(req.Content)
	s.memoryMu.Lock()
	defer s.memoryMu.Unlock()
	if _, err := WriteMemory(b.Dir, cleaned, true); err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

// AppendMemory adds one note to MEMORY.md, unless it is already there.
func (s *Service) AppendMemory(req protocol.BotTextUpdateRequest) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	s.memoryMu.Lock()
	defer s.memoryMu.Unlock()
	snap, err := ReadMemorySnapshot(b.ID, b.Dir)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	content := req.Content
	if strings.TrimSpace(snap.Memory) != "" || !strings.HasPrefix(strings.TrimSpace(content), "#") {
		content = appendNote(strings.TrimSpace(snap.Memory), content, time.Now())
	}
	cleaned, _ := RedactSecretLines(content)
	if _, err := WriteMemory(b.Dir, cleaned, true); err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

func (s *Service) SetMemoryTopic(req protocol.BotTextUpdateRequest) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	cleaned, _ := RedactSecretLines(req.Content)
	if _, err := WriteMemoryTopic(b.Dir, req.Slug, cleaned); err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

func (s *Service) SetSkill(req protocol.BotTextUpdateRequest) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	if _, err := WriteSkill(b.Dir, req.Slug, req.Content); err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

// RunMemoryUpkeep tidies MEMORY.md in a strict no-tools pass, backing up MEMORY.prev.md for Undo.
func (s *Service) RunMemoryUpkeep(ctx context.Context, idOrHandle string) (protocol.BotMemoryUpkeepResult, error) {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return protocol.BotMemoryUpkeepResult{}, err
	}
	s.memoryMu.Lock()
	defer s.memoryMu.Unlock()
	snap, err := ReadMemorySnapshot(b.ID, b.Dir)
	if err != nil {
		return protocol.BotMemoryUpkeepResult{}, err
	}

	// Collect recent closed/active item summaries to consolidate into MEMORY.md without invoking any tools.
	items, _ := s.deps.Store.ListBotItems(protocol.BotItemListRequest{BotID: b.ID, IncludeClosed: true})
	updatedMem, changed := refreshMemoryItems(strings.TrimSpace(snap.Memory), items)
	if changed {
		updatedMem, _ = RedactSecretLines(updatedMem)
	}
	var digestLines []string
	for _, it := range items {
		if len(digestLines) >= 6 {
			break
		}
		if line := memoryItemLine(it); !strings.Contains(updatedMem, line) {
			digestLines = append(digestLines, line)
		}
	}

	if deduped, didDedupe := dedupeMemoryBullets(updatedMem); didDedupe {
		updatedMem = deduped
		changed = true
	}
	if len(digestLines) > 0 {
		sectionHeader := fmt.Sprintf("\n\n## Upkeep %s\n", time.Now().UTC().Format("2006-01-02"))
		if !strings.Contains(updatedMem, strings.TrimSpace(sectionHeader)) {
			updatedMem += sectionHeader
		} else {
			updatedMem += "\n"
		}
		updatedMem += strings.Join(digestLines, "\n") + "\n"
		updatedMem, _ = RedactSecretLines(updatedMem)
		changed = true
	}

	summary := "Memory is already tidy; no changes needed."
	if changed {
		diff, err := WriteMemory(b.Dir, updatedMem, true)
		if err != nil {
			return protocol.BotMemoryUpkeepResult{}, err
		}
		summary = diff
	}

	now := time.Now().UTC()
	saved, err := s.updateBot(b.ID, func(b *protocol.Bot) { b.LastMemoryUpkeepAt = &now })
	if err != nil {
		return protocol.BotMemoryUpkeepResult{}, err
	}
	s.emitBot(&saved, saved.ID, false)

	nextSnap, err := ReadMemorySnapshot(b.ID, b.Dir)
	if err != nil {
		return protocol.BotMemoryUpkeepResult{}, err
	}
	return protocol.BotMemoryUpkeepResult{
		BotID:    b.ID,
		Changed:  changed,
		Summary:  summary,
		Snapshot: nextSnap,
	}, nil
}

// dedupeMemoryBullets removes a bullet that repeats another one of the same list, and keeps headings and order. The same words under another heading, paragraph or entry are about something else and stay, as does a bullet with more below it.
func dedupeMemoryBullets(raw string) (string, bool) {
	lines := strings.Split(raw, "\n")
	seen := make(map[string]bool, len(lines))
	type entry struct {
		indent int
		key    string
	}
	var above []entry
	out := make([]string, 0, len(lines))
	changed, code := false, false
	indentOf := func(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			code = !code
		}
		bullet := !code && (strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* "))
		indent := indentOf(line)
		switch {
		case bullet:
			for len(above) > 0 && above[len(above)-1].indent >= indent {
				above = above[:len(above)-1]
			}
			key := strings.ToLower(trimmed)
			if len(above) > 0 {
				key = above[len(above)-1].key + "\n" + key
			}
			more := i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" && indentOf(lines[i+1]) > indent
			if seen[key] && !more {
				changed = true
				continue
			}
			seen[key] = true
			above = append(above, entry{indent, key})
		case trimmed != "" && indent == 0:
			clear(seen)
			above = above[:0]
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n"), changed
}

// memoryItemLine is what the upkeep writes about a task.
func memoryItemLine(it protocol.BotItem) string {
	return fmt.Sprintf("- [%s] #%d %s", it.Status, it.Number, strings.Join(strings.Fields(it.Title), " "))
}

// refreshMemoryItems brings the lines that an earlier upkeep wrote about tasks up to date, and leaves one of each task.
func refreshMemoryItems(raw string, items []protocol.BotItem) (string, bool) {
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	told := make(map[int]bool, len(items))
	changed := false
	for _, line := range lines {
		i := slices.IndexFunc(items, func(it protocol.BotItem) bool {
			return slices.ContainsFunc(protocol.BotItemStatuses, func(status protocol.BotItemStatus) bool {
				return strings.HasPrefix(line, fmt.Sprintf("- [%s] #%d ", status, it.Number))
			})
		})
		if i >= 0 {
			now := memoryItemLine(items[i])
			changed = changed || told[i] || line != now
			if told[i] {
				continue
			}
			told[i], line = true, now
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n"), changed
}

// UndoMemory restores MEMORY.md from MEMORY.prev.md.
func (s *Service) UndoMemory(idOrHandle string) (protocol.BotMemorySnapshot, error) {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	s.memoryMu.Lock()
	defer s.memoryMu.Unlock()
	if err := UndoMemory(b.Dir); err != nil {
		return protocol.BotMemorySnapshot{}, err
	}
	return ReadMemorySnapshot(b.ID, b.Dir)
}

// --- Bot Chat & Worker Handoff ---

// Chat sends a prompt to a bot, reusing its home session or starting a fresh chat with Soul + Memory injected.
func (s *Service) Chat(ctx context.Context, req protocol.BotChatRequest) (protocol.BotChatResponse, error) {
	return s.chat(ctx, req, nil, nil)
}

// OpenCall returns the home session of a bot that the user calls, started if there is none that a chat would go on in. The words of the call go to that session.
func (s *Service) OpenCall(ctx context.Context, botID string) (protocol.BotChatResponse, error) {
	return s.chat(ctx, protocol.BotChatRequest{BotID: botID, OpenOnly: true}, nil, nil)
}

// chat is chatFor with the mode that the request itself asks for.
func (s *Service) chat(ctx context.Context, req protocol.BotChatRequest, outside *outsideMessage, from *inboundEvent) (protocol.BotChatResponse, error) {
	return s.chatFor(ctx, req, outside, from, outside != nil || from != nil || req.UntrustedInput)
}

// chatFor is Chat, and with outside for a message of a chat service, whose conversation goes on in one session. from is the event of a connector, through which somebody else than the owner asks, and which holds the work to its project as a group does. others says that the work is for somebody else than the user, also when another bot passes it on.
func (s *Service) chatFor(ctx context.Context, req protocol.BotChatRequest, outside *outsideMessage, from *inboundEvent, others bool) (protocol.BotChatResponse, error) {
	if !s.botsEnabled() {
		return protocol.BotChatResponse{}, errors.New("bots are currently disabled in Settings -> Bots")
	}
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotChatResponse{}, err
	}
	if b.Paused {
		return protocol.BotChatResponse{}, fmt.Errorf("bot @%s is paused; resume it before sending messages", b.Handle)
	}
	if others {
		b.PermissionMode = s.outsidePermissionMode(b)
	}
	if s.deps.Sessions == nil {
		return protocol.BotChatResponse{}, errors.New("session manager is unavailable")
	}

	snap, err := ReadMemorySnapshot(b.ID, b.Dir)
	if err != nil {
		return protocol.BotChatResponse{}, err
	}
	sysPrompt := BuildBotSystemPrompt(b, snap)
	if !others && !req.UntrustedInput {
		sysPrompt = s.systemPrompt(b, snap)
	}
	setup := chatSetup{dir: b.Dir}
	if outside != nil {
		if setup, err = s.chatSetup(outside.chat, "", b); err != nil {
			return protocol.BotChatResponse{}, err
		}
		sysPrompt += "\n\n" + chatFilesPrompt(outside.service, setup.folder()) + setup.instructions()
	} else if from != nil {
		if setup, err = s.chatSetup(from.connector, from.repository, b); err != nil {
			return protocol.BotChatResponse{}, err
		}
		sysPrompt += setup.instructions()
	}
	// What somebody outside asks, or an event sends, is work that the bot takes up without the user.
	automation := req.Automation
	if automation == "" && (outside != nil || req.UntrustedInput) {
		automation = protocol.AutomationByBot
	}
	work, err := s.workContext(b, req)
	if err != nil {
		return protocol.BotChatResponse{}, err
	}
	turnPrompt := work + BuildBotTurnPrompt(b, req.Prompt, req.Source, req.AskedBy, req.UntrustedInput)
	if b.IsPrimary && !req.UntrustedInput {
		allBots, _ := s.ListBots()
		allGroups, _ := s.ListGroups()
		turnPrompt = BuildPrimaryBotLiveRoster(b, allBots, allGroups) + "\n\n" + turnPrompt
	}

	var ag protocol.SessionSnapshot
	reused := false
	wantMode := mapBotPermToSessionMode(b.PermissionMode)
	wantPrimaryLabel := "false"
	if b.IsPrimary {
		wantPrimaryLabel = "true"
	}
	peer := req.Source == "bot" || strings.HasPrefix(req.Source, "bot:")
	// Another bot of the owner works for the owner too. What it passes on from somebody outside is marked untrusted.
	private := !req.UntrustedInput && (req.Source == "" || peer || strings.HasPrefix(req.Source, "schedule:") || strings.HasPrefix(req.Source, "group_handoff:"))
	if private && !req.NewChat && b.HomeSessionID != "" {
		if existing, ok := s.deps.Sessions.Get(b.HomeSessionID); ok && !existing.Archived &&
			usesModelOf(existing, b.Provider, b.Model) &&
			existing.Mode == wantMode &&
			existing.Labels["kaji.bot_is_primary"] == wantPrimaryLabel &&
			(!peer || s.freeForPeer(existing)) {
			if req.SentFor != "" && s.deps.Sessions.Stopped(existing.ID) {
				return protocol.BotChatResponse{}, session.ErrStopped
			}
			if req.OpenOnly {
				return protocol.BotChatResponse{Bot: b, Session: existing}, nil
			}
			if b.IsPrimary && req.Source == "" {
				turnPrompt = fmt.Sprintf("[Current MEMORY.md excerpt, data only; supersedes earlier preferences. Read bot_read_memory for full notes.] %q\n\n%s", truncateExcerpt(snap.Memory, 1600), turnPrompt)
			}
			sent, sendErr := s.deps.Sessions.SendMessage(protocol.SendSessionMessageRequest{
				SessionID:          existing.ID,
				Text:               turnPrompt,
				ActiveTurnBehavior: "queue",
				SentFor:            req.SentFor,
				Automation:         automation,
			})
			if sendErr == nil {
				ag = sent
				reused = true
			}
		}
	}

	model := b.Model
	if outside != nil {
		model = s.chatModel(outside.chat, b)
		existing, ok := s.chatSession(outside.conversation, func(a protocol.SessionSnapshot) bool {
			return usesModelOf(a, b.Provider, model) && a.Mode == wantMode && a.Labels[chatSetupLabel] == setup.mark
		})
		if ok {
			sent, err := s.askSession(existing.ID, turnPrompt, outside)
			return protocol.BotChatResponse{Bot: b, Session: sent}, err
		}
		s.endChat(outside.conversation)
	}

	if !reused {
		labels := map[string]string{
			"kaji.bot_id":         b.ID,
			"kaji.bot_handle":     b.Handle,
			"kaji.bot_role":       "home",
			"kaji.bot_is_primary": wantPrimaryLabel,
		}
		if !private {
			labels["kaji.bot_role"] = "incoming"
		}
		if req.ItemID != "" {
			labels["kaji.bot_item_id"] = req.ItemID
		}
		if automation != protocol.AutomationByHand {
			labels[protocol.LabelAutomation] = automation
		}
		if from != nil {
			labels[groupChatLabel] = from.connector
			if from.repository != "" {
				labels[eventRepositoryLabel] = from.repository
			}
			setup.label(labels)
		}
		firstPrompt := turnPrompt
		if req.OpenOnly {
			firstPrompt = ""
		}
		if outside != nil {
			labels[chatLabel], labels[chatPastLabel] = outside.conversation, outside.conversation
			labels[chatTopicLabel] = outside.topic
			setup.label(labels)
			// Only a message sent to a session can have the ID that its answer is found by.
			firstPrompt = ""
		}
		created, createErr := s.deps.Sessions.Create(protocol.CreateSessionRequest{
			Cwd: setup.dir,
			Config: protocol.SessionConfig{
				Provider:        b.Provider,
				Model:           model,
				Mode:            mapBotPermToSessionMode(b.PermissionMode),
				Title:           fmt.Sprintf("%s (@%s)", b.Name, b.Handle),
				TitleSource:     protocol.TitleSourceUser,
				SystemPrompt:    sysPrompt,
				InjectKajiTools: true,
				Labels:          labels,
				StartedBy:       req.SentFor,
			},
			Prompt: firstPrompt,
		})
		if createErr != nil {
			return protocol.BotChatResponse{}, createErr
		}
		ag = created
		if from != nil && setup.open {
			// The event is taken up all the same, so its sender hears of no fault.
			if err := s.askForProject(b.ID, from.connector, from.source); err != nil {
				slog.Warn("bots: the owner could not be asked for the project of a connector", "connector", from.connector, "error", err)
			}
		}
		if outside != nil {
			sent, err := s.askSession(created.ID, turnPrompt, outside)
			return protocol.BotChatResponse{Bot: b, Session: sent}, err
		}
		// A chat started for another bot leaves the owner's conversation with this bot where it is.
		if private && (!peer || !s.hasHome(b)) {
			saved, saveErr := s.updateBot(b.ID, func(b *protocol.Bot) { b.HomeSessionID = ag.ID })
			if saveErr != nil {
				return protocol.BotChatResponse{}, saveErr
			}
			b = saved
			s.emitBot(&b, b.ID, false)
		}
	}

	return protocol.BotChatResponse{Bot: b, Session: ag, ItemID: req.ItemID}, nil
}

// freeForPeer reports whether a message of another bot can go on in the home session a. While it works, the one who asked would get the answer to something else, and one that the owner stopped stays stopped.
func (s *Service) freeForPeer(a protocol.SessionSnapshot) bool {
	return a.Status != protocol.SessionStatusRunning && a.Status != protocol.SessionStatusInitializing && len(a.QueuedMessages) == 0 && !s.deps.Sessions.Stopped(a.ID)
}

// hasHome reports whether b has a home session that is not archived.
func (s *Service) hasHome(b protocol.Bot) bool {
	home, ok := s.deps.Sessions.Get(b.HomeSessionID)
	return ok && !home.Archived
}

// MessageBot lets one bot (typically the Primary Bot) delegate a task or ask another bot directly,
// optionally waiting for the target bot's reply.
func (s *Service) MessageBot(ctx context.Context, callerBotID, callerSessionID, targetIDOrHandle, prompt string, newChat, wait bool) (protocol.BotChatResponse, string, error) {
	target, err := s.GetBot(targetIDOrHandle)
	if err != nil {
		return protocol.BotChatResponse{}, "", err
	}
	if callerBotID != "" && target.ID == callerBotID {
		return protocol.BotChatResponse{}, "", errors.New("a bot cannot message itself")
	}
	source := "bot"
	askedBy := ""
	if callerBotID != "" {
		if caller, err := s.GetBot(callerBotID); err == nil {
			source = "bot:" + caller.Handle
			askedBy = caller.Name
		}
	}
	// A bot that works for somebody outside gets no more by asking another one, and its prompt stays marked untrusted.
	outside := s.calledFromOutside(callerSessionID)
	res, err := s.chatFor(ctx, protocol.BotChatRequest{
		BotID:          target.ID,
		Prompt:         prompt,
		NewChat:        newChat,
		Source:         source,
		AskedBy:        askedBy,
		Automation:     s.automationOf(callerSessionID),
		UntrustedInput: outside,
	}, nil, nil, outside)
	if err != nil {
		return protocol.BotChatResponse{}, "", err
	}
	if !wait || s.deps.Sessions == nil {
		return res, "", nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	waitRes, waitErr := s.deps.Sessions.WaitForFinish(waitCtx, res.Session.ID)
	if waitErr != nil {
		return res, "", nil
	}
	return res, strings.TrimSpace(waitRes.LastMessage), nil
}

// automationOf is the automation that a session works for now, empty when it works for the user.
func (s *Service) automationOf(sessionID string) string {
	if s.deps.Sessions == nil || sessionID == "" {
		return ""
	}
	snap, _ := s.deps.Sessions.Get(sessionID)
	return snap.Labels[protocol.LabelAutomation]
}

// SpawnWorker delegates code changes from a bot into an isolated git worktree workspace and worker session.
func (s *Service) SpawnWorker(ctx context.Context, req protocol.BotWorkerSpawnRequest) (protocol.BotWorkerSpawnResponse, error) {
	if !s.botsEnabled() {
		return protocol.BotWorkerSpawnResponse{}, errors.New("bots are currently disabled")
	}
	b, err := s.GetBot(req.BotID)
	if err != nil {
		return protocol.BotWorkerSpawnResponse{}, err
	}
	if s.deps.Sessions == nil {
		return protocol.BotWorkerSpawnResponse{}, errors.New("session manager is unavailable")
	}

	if strings.TrimSpace(req.Prompt) == "" {
		return protocol.BotWorkerSpawnResponse{}, errors.New("worker prompt is required")
	}
	if s.calledFromOutside(req.CallerSessionID) {
		b.PermissionMode = s.outsidePermissionMode(b)
	}
	group, err := s.keepInGroup(&req, b)
	if err != nil {
		return protocol.BotWorkerSpawnResponse{}, err
	}
	var team protocol.BotGroup
	if req.CallerSessionID != "" && group == "" {
		caller, _ := s.deps.Sessions.Get(req.CallerSessionID)
		if id := caller.Labels["kaji.project_team"]; id != "" {
			ws, ok, err := s.deps.Store.GetWorkspace(caller.WorkspaceID)
			if err != nil {
				return protocol.BotWorkerSpawnResponse{}, err
			}
			if !ok || ws.ProjectID == "" || req.ProjectID != "" && req.ProjectID != ws.ProjectID || caller.Labels["kaji.bot_id"] != b.ID {
				return protocol.BotWorkerSpawnResponse{}, errors.New("a project worker must stay with its caller's project and bot")
			}
			team, err = s.deps.Store.ProjectTeam(ws.ProjectID)
			if err != nil {
				return protocol.BotWorkerSpawnResponse{}, err
			}
			if team.ID != id || !slices.Contains(team.MemberBotIDs, b.ID) || b.Paused {
				return protocol.BotWorkerSpawnResponse{}, errors.New("project team changed or bot paused")
			}
			req.ProjectID, req.Cwd = ws.ProjectID, ""
		}
	}
	// Making the worktree takes a while, in which the caller can be stopped.
	operation := s.deps.Sessions.OperationOf(req.CallerSessionID)
	req.ItemID = strings.TrimSpace(req.ItemID)
	if req.ItemID != "" {
		item, err := s.GetItem(b.ID, req.ItemID)
		if err != nil {
			return protocol.BotWorkerSpawnResponse{}, err
		}
		if !canDelegate(item, b.ID) {
			return protocol.BotWorkerSpawnResponse{}, errors.New("item is not available for delegation")
		}
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = fmt.Sprintf("[%s] worker", b.Handle)
	}

	var ws protocol.Workspace
	// A worker that does not start has done no work, so the workspace made for it goes. One that holds changes, as from the setup of the project, is refused and stays.
	giveBack := func() {
		if ws.ID == "" || s.deps.ArchiveWorkspace == nil {
			return
		}
		if _, err := s.deps.ArchiveWorkspace(context.WithoutCancel(ctx), ws.ID, true); err != nil {
			slog.Warn("bots: the workspace of a worker that did not start stays", "workspace", ws.ID, "error", err)
		}
	}
	cwd := strings.TrimSpace(req.Cwd)
	if req.ProjectID != "" || cwd != "" {
		if s.deps.CreateWorkspace == nil {
			return protocol.BotWorkerSpawnResponse{}, errors.New("worker workspace creation is unavailable")
		}
		wsResp, wsErr := s.deps.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			ProjectID:      req.ProjectID,
			Cwd:            cwd,
			Title:          title,
			CreateWorktree: true,
			BranchName:     strings.TrimSpace(req.Branch),
		})
		if wsErr != nil {
			return protocol.BotWorkerSpawnResponse{}, fmt.Errorf("create worker worktree: %w", wsErr)
		}
		ws = wsResp.Workspace
		cwd = ws.Cwd
		if ws.Kind != protocol.WorkspaceKindWorktree || strings.TrimSpace(cwd) == "" {
			giveBack()
			return protocol.BotWorkerSpawnResponse{}, errors.New("worker requires an isolated Git worktree")
		}
	}
	if cwd == "" {
		cwd = b.Dir
	}

	provider := strings.TrimSpace(req.Provider)
	if provider == "" {
		provider = b.Provider
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = b.Model
	}

	// Link before Create starts execution so even a synchronous result has a durable destination.
	workerID := "se-" + uuid.NewString()[:8]
	item, err := s.linkWorker(b, req, title, ws.ID, workerID)
	if err != nil {
		giveBack()
		return protocol.BotWorkerSpawnResponse{}, err
	}
	labels := map[string]string{
		"kaji.bot_id":      b.ID,
		"kaji.bot_handle":  b.Handle,
		"kaji.bot_role":    "worker",
		"kaji.bot_item_id": item.ID,
	}
	// The parent hears what the worker says, and acts on it. That of a group is the session of the chat, because the bot's own conversation may work anywhere.
	parent := b.HomeSessionID
	if s.calledFromOutside(req.CallerSessionID) {
		labels[outsideLabel] = "true"
	}
	if team.ID != "" {
		labels["kaji.project_team"], parent = team.ID, req.CallerSessionID
	}
	if group != "" {
		labels[groupChatLabel], parent = group, req.CallerSessionID
		if caller, _ := s.deps.Sessions.Get(req.CallerSessionID); caller.Labels[eventRepositoryLabel] != "" {
			labels[eventRepositoryLabel] = caller.Labels[eventRepositoryLabel]
		}
	}

	ag, err := s.deps.Sessions.Create(protocol.CreateSessionRequest{
		SessionID:   workerID,
		WorkspaceID: ws.ID,
		Cwd:         cwd,
		Config: protocol.SessionConfig{
			Provider:        provider,
			Model:           model,
			Mode:            mapBotPermToSessionMode(b.PermissionMode),
			Title:           title,
			TitleSource:     protocol.TitleSourceUser,
			ParentSessionID: parent,
			InjectKajiTools: true,
			Labels:          labels,
			SystemPrompt:    s.teamContext(team),
			// The bot hears of every worker, but one that the user started for it is not stopped with it.
			StartedBy: cmp.Or(req.CallerSessionID, protocol.StartedByUser),
		},
		Prompt:          req.Prompt,
		CallerSessionID: parent,
		Operation:       operation,
		NotifyOnFinish:  parent != "",
	})
	if err != nil {
		s.finishWorker(item.ID, b.ID, workerID, "Worker could not start", s.workerText(ws.ID, err.Error()))
		giveBack()
		return protocol.BotWorkerSpawnResponse{}, err
	}

	var linkedItem *protocol.BotItem
	if latest, err := s.GetItem(b.ID, item.ID); err == nil {
		linkedItem = &latest
	}

	return protocol.BotWorkerSpawnResponse{
		Bot:       b,
		Workspace: ws,
		Session:   ag,
		Item:      linkedItem,
	}, nil
}

// --- Bot Items (Needs You / In Progress / Waiting / Planned / Closed + Reassign) ---

func (s *Service) ListItems(req protocol.BotItemListRequest) ([]protocol.BotItem, error) {
	if req.BotID != "" {
		if b, err := s.GetBot(req.BotID); err == nil {
			req.BotID = b.ID
		}
	}
	return s.deps.Store.ListBotItems(req)
}

// GetItem resolves an existing work item within the bot that owns it. Studio assignments require separate controls.
func (s *Service) GetItem(botID, itemID string) (protocol.BotItem, error) {
	item, ok, err := s.deps.Store.GetBotItem(strings.TrimSpace(itemID))
	if err != nil {
		return protocol.BotItem{}, err
	}
	if !ok || botID != "" && item.BotID != botID || item.Studio != nil {
		return protocol.BotItem{}, errors.New("bot item not found")
	}
	return item, nil
}

func (s *Service) UpsertItem(item protocol.BotItem) (protocol.BotItem, error) {
	// Serialize sign-off with revision requests from other clients. Only the decision comes from the client, never its cached copy of the report.
	if item.Studio != nil && item.Status != protocol.BotItemClosed {
		return protocol.BotItem{}, errors.New("use studio controls to change assignments")
	}
	var old protocol.BotItem
	if item.ID != "" && item.Studio == nil {
		var ok bool
		var err error
		if old, ok, err = s.deps.Store.GetBotItem(item.ID); err != nil {
			return protocol.BotItem{}, err
		}
		if ok && old.Studio != nil {
			return protocol.BotItem{}, errors.New("cannot overwrite a studio assignment")
		}
	}
	// An item that an earlier version stored with an unknown status can still be edited.
	if item.Status != "" && item.Status != old.Status {
		if err := protocol.CheckChoice("status", item.Status, protocol.BotItemStatuses); err != nil {
			return protocol.BotItem{}, err
		}
	}
	if item.Studio != nil && item.Status == protocol.BotItemClosed {
		s.studioMu.Lock()
		defer s.studioMu.Unlock()
		current, ok, err := s.deps.Store.GetBotItem(item.ID)
		if err != nil {
			return protocol.BotItem{}, err
		}
		if !ok || current.Studio == nil || current.BotID != item.BotID || current.Studio.Phase == "returned" || current.Studio.Phase != item.Studio.Phase || !current.UpdatedAt.Equal(item.UpdatedAt) {
			return protocol.BotItem{}, errors.New("delivery changed, refresh before signing off")
		}
		if err := s.validateDelivery(current); err != nil {
			return protocol.BotItem{}, err
		}
		item = current
		item.Status = protocol.BotItemClosed
	}
	return s.saveItem(item)
}

func (s *Service) saveItem(item protocol.BotItem) (protocol.BotItem, error) {
	b, err := s.GetBot(item.BotID)
	if err != nil {
		return protocol.BotItem{}, err
	}
	item.BotID = b.ID
	if item.ID == "" {
		item.ID = "item-" + uuid.NewString()[:8]
	}
	if item.Status == "" {
		item.Status = protocol.BotItemPlanned
	}
	if item.AssigneeType == "" {
		item.AssigneeType = "bot"
		item.AssigneeID = b.ID
	}
	saved, err := s.deps.Store.SaveBotItem(item)
	if err != nil {
		return protocol.BotItem{}, err
	}
	s.emitItem(saved)
	return saved, nil
}

func (s *Service) emitItem(saved protocol.BotItem) {
	if s.deps.OnItemChanged != nil {
		s.deps.OnItemChanged(saved)
	}
	if saved.Studio != nil && saved.Status != protocol.BotItemInProgress {
		s.wakeQueue()
	}
	if saved.Studio != nil && saved.Status == protocol.BotItemClosed {
		s.closeStudioSessions(saved.ID)
	}
	if refreshed, err := s.GetBot(saved.BotID); err == nil {
		s.emitBot(&refreshed, refreshed.ID, false)
	}
}

// ReplyItem records the owner's reply (from a suggested reply chip or free text) and wakes the bot when requested.
func (s *Service) ReplyItem(ctx context.Context, req protocol.BotItemReplyRequest) (protocol.BotItem, error) {
	item, ok, err := s.deps.Store.GetBotItem(req.ItemID)
	if err != nil {
		return protocol.BotItem{}, err
	}
	if !ok {
		return protocol.BotItem{}, fmt.Errorf("bot item %q not found", req.ItemID)
	}
	if item.Studio != nil {
		return protocol.BotItem{}, errors.New("use studio controls to change assignments")
	}
	reply := strings.TrimSpace(req.Reply)
	if reply == "" {
		return protocol.BotItem{}, errors.New("reply text is required")
	}
	if item.Status == protocol.BotItemNeedsYou && item.WaitReason != "" {
		item.Comments = append(item.Comments, protocol.BotItemComment{
			ID: "cmt-" + uuid.NewString()[:8], AuthorType: "bot", Body: item.WaitReason, CreatedAt: item.UpdatedAt,
		})
	}
	item.Comments = append(item.Comments, protocol.BotItemComment{
		ID:         "cmt-" + uuid.NewString()[:8],
		AuthorType: "owner",
		AuthorName: "Owner",
		Body:       reply,
		CreatedAt:  time.Now().UTC(),
	})
	if item.Status == protocol.BotItemNeedsYou && item.AssigneeType == "owner" && item.AssigneeID == "" {
		// Older bot_ask_owner items used a temporary owner assignment. Manual handoffs explicitly set the owner ID.
		item.AssigneeType, item.AssigneeID = "bot", item.BotID
	}
	if item.Status == protocol.BotItemNeedsYou || item.Status == protocol.BotItemWaiting {
		item.Status = protocol.BotItemInProgress
		item.WaitReason = ""
		item.SuggestedReplies = nil
	}
	saved, err := s.deps.Store.SaveBotItem(item)
	if err != nil {
		return protocol.BotItem{}, err
	}

	wake := true
	if req.WakeBot != nil {
		wake = *req.WakeBot
	}
	if s.deps.OnItemChanged != nil {
		s.deps.OnItemChanged(saved)
	}
	if refreshed, err := s.GetBot(saved.BotID); err == nil {
		s.emitBot(&refreshed, refreshed.ID, false)
	}
	if wake && saved.AssigneeType == "bot" && saved.Status != protocol.BotItemClosed && s.deps.Sessions != nil {
		prompt := fmt.Sprintf("Owner reply on item #%d. Continue within the approved scope, verify the result and update this same item using bot_update_item. Owner reply: %s", saved.Number, reply)
		return s.resumeItem(ctx, saved, prompt)
	}
	return saved, nil
}

func (s *Service) resumeItem(ctx context.Context, item protocol.BotItem, prompt string) (protocol.BotItem, error) {
	_, err := s.Chat(ctx, protocol.BotChatRequest{BotID: item.BotID, Prompt: prompt, ItemID: item.ID})
	if err == nil {
		return item, nil
	}
	// The decision has already been persisted. Keep it visible and recoverable without claiming the bot started.
	item.Status = protocol.BotItemWaiting
	item.WaitReason = "Could not resume bot: " + err.Error()
	return s.UpsertItem(item)
}

// ReassignItem transfers an open item to the owner (no wakeup) or another bot on the same host (wakes target bot with handoff).
func (s *Service) ReassignItem(ctx context.Context, req protocol.BotItemReassignRequest) (protocol.BotItem, error) {
	item, ok, err := s.deps.Store.GetBotItem(req.ItemID)
	if err != nil {
		return protocol.BotItem{}, err
	}
	if !ok {
		return protocol.BotItem{}, fmt.Errorf("bot item %q not found", req.ItemID)
	}
	if item.Studio != nil {
		return protocol.BotItem{}, errors.New("use studio controls to change assignments")
	}
	prevBotID := item.BotID
	item.SessionID = ""

	switch req.AssigneeType {
	case "owner":
		item.AssigneeType = "owner"
		item.AssigneeID = "owner"
		item.Comments = append(item.Comments, protocol.BotItemComment{
			ID:         "cmt-" + uuid.NewString()[:8],
			AuthorType: "system",
			AuthorName: "Kaji",
			Body:       formatReassignBody("Assigned to owner", req.Note),
			CreatedAt:  time.Now().UTC(),
		})
	case "bot":
		targetBot, err := s.GetBot(req.AssigneeID)
		if err != nil {
			return protocol.BotItem{}, err
		}
		item.BotID = targetBot.ID
		item.AssigneeType = "bot"
		item.AssigneeID = targetBot.ID
		item.Comments = append(item.Comments, protocol.BotItemComment{
			ID:         "cmt-" + uuid.NewString()[:8],
			AuthorType: "system",
			AuthorName: "Kaji",
			Body:       formatReassignBody(fmt.Sprintf("Reassigned to @%s", targetBot.Handle), req.Note),
			CreatedAt:  time.Now().UTC(),
		})
	default:
		return protocol.BotItem{}, fmt.Errorf("invalid assigneeType %q (expected owner or bot)", req.AssigneeType)
	}

	saved, err := s.deps.Store.SaveBotItem(item)
	if err != nil {
		return protocol.BotItem{}, err
	}

	// Reassigning to a bot wakes it with the handoff; assigning to yourself does not wake a bot.
	if saved.AssigneeType == "bot" && s.deps.Sessions != nil {
		handoff := fmt.Sprintf("Handoff: item #%d (%s) was assigned to you. Summary: %s. %s", saved.Number, saved.Title, saved.Summary, strings.TrimSpace(req.Note))
		if saved, err = s.resumeItem(ctx, saved, handoff); err != nil {
			return protocol.BotItem{}, err
		}
	}

	if s.deps.OnItemChanged != nil {
		s.deps.OnItemChanged(saved)
	}
	for _, bid := range []string{prevBotID, saved.BotID} {
		if bid != "" {
			if refreshed, err := s.GetBot(bid); err == nil {
				s.emitBot(&refreshed, refreshed.ID, false)
			}
		}
	}
	return saved, nil
}

func (s *Service) DeleteItem(id string) error {
	s.studioMu.Lock()
	defer s.studioMu.Unlock()
	item, ok, err := s.deps.Store.GetBotItem(id)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("bot item %q not found", id)
	}
	if item.Studio != nil && item.Status == protocol.BotItemInProgress {
		return errors.New("stop the assignment before deleting it")
	}
	if err := s.deps.Store.DeleteBotItem(id); err != nil {
		return err
	}
	if refreshed, err := s.GetBot(item.BotID); err == nil {
		s.emitBot(&refreshed, refreshed.ID, false)
	}
	return nil
}

// --- Read-Only Look Around & Suggestions ---

// RunLookAround performs a strictly read-only inspection of workspaces, open items, and recent activity to generate Suggestions.
// AddSuggestion records a read-only Look Around suggestion, deduplicating by
// case-insensitive title against existing suggestions on the bot.
func (s *Service) AddSuggestion(sug protocol.BotSuggestion) (protocol.BotSuggestion, bool, error) {
	b, err := s.GetBot(sug.BotID)
	if err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	title := strings.TrimSpace(sug.Title)
	if title == "" {
		return protocol.BotSuggestion{}, false, errors.New("suggestion title is required")
	}
	existing, _ := s.deps.Store.ListBotSuggestions(b.ID, true)
	for _, ex := range existing {
		if strings.EqualFold(strings.TrimSpace(ex.Title), title) {
			return ex, false, nil
		}
	}
	now := time.Now().UTC()
	if sug.ID == "" {
		sug.ID = "sug-" + uuid.NewString()[:8]
	}
	sug.BotID = b.ID
	sug.Title = title
	sug.Reason = strings.TrimSpace(sug.Reason)
	sug.ActionPrompt = strings.TrimSpace(sug.ActionPrompt)
	if sug.ActionPrompt == "" {
		sug.ActionPrompt = title
	}
	sug.Status = protocol.BotSuggestionOpen
	if sug.CreatedAt.IsZero() {
		sug.CreatedAt = now
	}
	saved, err := s.deps.Store.SaveBotSuggestion(sug)
	if err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	if s.deps.OnSuggestion != nil {
		s.deps.OnSuggestion(saved)
	}
	return saved, true, nil
}

// addSuggestionDedup records a suggestion using a pre-loaded set of lowercased existing titles
// to avoid repeating GetBot + ListBotSuggestions SQLite scans inside Look Around loops.
func (s *Service) addSuggestionDedup(botID string, sug protocol.BotSuggestion, seenTitles map[string]struct{}, now time.Time) (protocol.BotSuggestion, bool, error) {
	title := strings.TrimSpace(sug.Title)
	if title == "" {
		return protocol.BotSuggestion{}, false, errors.New("suggestion title is required")
	}
	key := strings.ToLower(title)
	if _, exists := seenTitles[key]; exists {
		return protocol.BotSuggestion{}, false, nil
	}
	if sug.ID == "" {
		sug.ID = "sug-" + uuid.NewString()[:8]
	}
	sug.BotID = botID
	sug.Title = title
	sug.Reason = strings.TrimSpace(sug.Reason)
	sug.ActionPrompt = strings.TrimSpace(sug.ActionPrompt)
	if sug.ActionPrompt == "" {
		sug.ActionPrompt = title
	}
	sug.Status = protocol.BotSuggestionOpen
	if sug.CreatedAt.IsZero() {
		sug.CreatedAt = now
	}
	saved, err := s.deps.Store.SaveBotSuggestion(sug)
	if err != nil {
		return protocol.BotSuggestion{}, false, err
	}
	seenTitles[key] = struct{}{}
	if s.deps.OnSuggestion != nil {
		s.deps.OnSuggestion(saved)
	}
	return saved, true, nil
}

// RunLookAround performs a read-only inspection pass combining fast workspace/item
// checks with an ephemeral read-only (plan mode, kaji.bot_role=look_around) LLM scan.
func (s *Service) RunLookAround(ctx context.Context, idOrHandle string) (protocol.BotLookAroundResult, error) {
	return s.runLookAround(ctx, idOrHandle, time.Now().UTC(), "")
}

// appendLowerASCII appends s lowercased into dst if s is pure ASCII; otherwise returns (nil, false).
func appendLowerASCII(dst []byte, s string) ([]byte, bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return nil, false
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst = append(dst, c)
	}
	return dst, true
}

func hasSeenPrefixedNumberTitle(seen map[string]struct{}, lowerPrefix string, num int, title string) bool {
	trimmed := strings.TrimSpace(title)
	var buf [256]byte
	if len(lowerPrefix)+20+len(trimmed) <= len(buf) {
		p := append(buf[:0], lowerPrefix...)
		p = strconv.AppendInt(p, int64(num), 10)
		p = append(p, ':', ' ')
		if p, ok := appendLowerASCII(p, trimmed); ok {
			_, exists := seen[string(p)]
			return exists
		}
	}
	key := lowerPrefix + strconv.Itoa(num) + ": " + strings.ToLower(trimmed)
	_, exists := seen[key]
	return exists
}

func (s *Service) runLookAround(ctx context.Context, idOrHandle string, now time.Time, automation string) (protocol.BotLookAroundResult, error) {
	if !s.botsEnabled() {
		return protocol.BotLookAroundResult{}, errors.New("bots are disabled")
	}
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return protocol.BotLookAroundResult{}, err
	}
	allExisting, _ := s.deps.Store.ListBotSuggestions(b.ID, true)
	seenTitles := make(map[string]struct{}, len(allExisting))
	needBeforeIDs := s.deps.Sessions != nil && !b.Paused
	var beforeIDs map[string]bool
	if needBeforeIDs {
		beforeIDs = make(map[string]bool, len(allExisting))
	}
	openSugs := make([]protocol.BotSuggestion, 0, len(allExisting))
	if len(allExisting) > 0 {
		// Arena-allocate all lowercased existing titles in a single backing string.
		totalLen := 0
		for i := range allExisting {
			totalLen += len(allExisting[i].Title)
		}
		var titleArena strings.Builder
		titleArena.Grow(totalLen)
		var spanBuf [128][2]int
		var spans [][2]int
		if len(allExisting) <= len(spanBuf) {
			spans = spanBuf[:0]
		} else {
			spans = make([][2]int, 0, len(allExisting))
		}
		for i := range allExisting {
			ex := &allExisting[i]
			t := strings.TrimSpace(ex.Title)
			start := titleArena.Len()
			allASCII := true
			for j := 0; j < len(t); j++ {
				if t[j] >= utf8.RuneSelf {
					allASCII = false
					break
				}
			}
			if allASCII {
				for j := 0; j < len(t); j++ {
					c := t[j]
					if c >= 'A' && c <= 'Z' {
						c += 'a' - 'A'
					}
					titleArena.WriteByte(c)
				}
			} else {
				titleArena.WriteString(strings.ToLower(t))
			}
			spans = append(spans, [2]int{start, titleArena.Len()})
			if ex.Status == protocol.BotSuggestionOpen {
				if needBeforeIDs {
					beforeIDs[ex.ID] = true
				}
				openSugs = append(openSugs, *ex)
			}
		}
		buf := titleArena.String()
		for _, sp := range spans {
			seenTitles[buf[sp[0]:sp[1]]] = struct{}{}
		}
	}
	addedLocalCount := 0

	// 1. Fast read-only scan of sessions waiting for attention.
	if s.deps.Sessions != nil {
		sessions := s.deps.Sessions.List("", false)
		for _, ag := range sessions {
			if ag.Archived || ag.Labels["kaji.bot_id"] == b.ID {
				continue
			}
			if ag.AttentionRequired {
				label := firstNonEmpty(ag.Title, ag.ID)
				var kbuf [256]byte
				if len("follow up on ")+len(label) <= len(kbuf) {
					p := append(kbuf[:0], "follow up on "...)
					if p, ok := appendLowerASCII(p, strings.TrimSpace(label)); ok {
						if _, exists := seenTitles[string(p)]; exists {
							continue
						}
					}
				}
				title := "Follow up on " + label
				if saved, added, err := s.addSuggestionDedup(b.ID, protocol.BotSuggestion{
					BotID:        b.ID,
					Title:        title,
					Reason:       firstNonEmpty(ag.AttentionReason, "Session is waiting on owner attention"),
					ActionPrompt: fmt.Sprintf("Review session %s (%s) and prepare a concise recommendation.", ag.ID, ag.Title),
					CreatedAt:    now,
				}, seenTitles, now); err == nil && added {
					openSugs = append(openSugs, saved)
					addedLocalCount++
				}
			}
		}
	}

	// Offer a follow-up after a full check interval. Only the owner can start it.
	open, err := s.deps.Store.ListBotItems(protocol.BotItemListRequest{BotID: b.ID})
	if err != nil {
		return protocol.BotLookAroundResult{}, err
	}
	for i := range open {
		item := &open[i]
		if item.AssigneeType != "bot" || item.Studio != nil || item.GroupID != "" || item.SessionID != "" {
			continue
		}
		if item.Status == protocol.BotItemWaiting && b.IsPrimary && now.Sub(item.UpdatedAt) >= time.Duration(max(1, b.LookAroundHours))*time.Hour {
			if hasSeenPrefixedNumberTitle(seenTitles, "check blocker on #", item.Number, item.Title) {
				continue
			}
			if saved, added, err := s.addSuggestionDedup(b.ID, protocol.BotSuggestion{
				BotID: b.ID, ItemID: item.ID, CreatedAt: now,
				Title:        fmt.Sprintf("Check blocker on #%d: %s", item.Number, item.Title),
				Reason:       firstNonEmpty(item.WaitReason, "Waiting for an update"),
				ActionPrompt: "Check whether the blocker has cleared using read-only evidence. Update the same item with the result and next step. If still blocked, keep it waiting with a reason. Ask before any external action.",
			}, seenTitles, now); err == nil && added {
				openSugs = append(openSugs, saved)
				addedLocalCount++
			}
			continue
		}
		if item.Status != protocol.BotItemPlanned {
			continue
		}
		if hasSeenPrefixedNumberTitle(seenTitles, "start planned item #", item.Number, item.Title) {
			continue
		}
		title := fmt.Sprintf("Start planned item #%d: %s", item.Number, item.Title)
		if saved, added, err := s.addSuggestionDedup(b.ID, protocol.BotSuggestion{
			BotID:        b.ID,
			Title:        title,
			Reason:       "Planned item has no active worker yet",
			ActionPrompt: "Begin the attached planned work within the approved scope and record progress on this same item.",
			ItemID:       item.ID,
			CreatedAt:    now,
		}, seenTitles, now); err == nil && added {
			openSugs = append(openSugs, saved)
			addedLocalCount++
		}
	}

	// The read-only plan session is archived automatically once its inspection turn finishes.
	var scanSessionID string
	ranLLM := false
	if needBeforeIDs {
		scanSessionID = s.runLLMLookAround(ctx, b, automation)
		ranLLM = true
	}

	saved, err := s.updateBot(b.ID, func(b *protocol.Bot) { b.LastLookAroundAt = &now })
	if err != nil {
		return protocol.BotLookAroundResult{}, err
	}
	s.emitBot(&saved, saved.ID, false)

	allOpen := openSugs
	newCount := addedLocalCount
	if ranLLM {
		allOpen, _ = s.deps.Store.ListBotSuggestions(b.ID, false)
		newCount = 0
		for _, sug := range allOpen {
			if !beforeIDs[sug.ID] {
				newCount++
			}
		}
	} else if addedLocalCount > 0 {
		allOpen, _ = s.deps.Store.ListBotSuggestions(b.ID, false)
	}
	var sumBuf [128]byte
	sp := append(sumBuf[:0], "Look Around checked repositories, workspaces, and items in read-only mode ("...)
	sp = strconv.AppendInt(sp, int64(newCount), 10)
	sp = append(sp, " new suggestions, "...)
	sp = strconv.AppendInt(sp, int64(len(allOpen)), 10)
	sp = append(sp, " open)."...)
	summary := string(sp)
	return protocol.BotLookAroundResult{
		BotID:          b.ID,
		SessionID:      scanSessionID,
		Summary:        summary,
		NewSuggestions: newCount,
		Suggestions:    allOpen,
		RanAt:          now,
	}, nil
}

func (s *Service) runLLMLookAround(ctx context.Context, b protocol.Bot, automation string) string {
	snap, err := ReadMemorySnapshot(b.ID, b.Dir)
	if err != nil {
		return ""
	}
	projects, _ := s.deps.Store.ListProjects()
	workspaces, _ := s.deps.Store.ListWorkspaces(false)
	openItems, _ := s.deps.Store.ListBotItems(protocol.BotItemListRequest{BotID: b.ID})
	existingSugs, _ := s.deps.Store.ListBotSuggestions(b.ID, true)

	cwd := b.Dir
	for _, p := range projects {
		if strings.TrimSpace(p.Path) != "" {
			if st, statErr := os.Stat(p.Path); statErr == nil && st.IsDir() {
				cwd = p.Path
				break
			}
		}
	}
	if cwd == b.Dir {
		for _, ws := range workspaces {
			if strings.TrimSpace(ws.Cwd) != "" {
				if st, statErr := os.Stat(ws.Cwd); statErr == nil && st.IsDir() {
					cwd = ws.Cwd
					break
				}
			}
		}
	}

	var pb strings.Builder
	pb.WriteString("Perform a concise READ-ONLY Look Around scan for your owner.\n")
	pb.WriteString("Rules:\n")
	pb.WriteString("- STRICTLY READ-ONLY: do not edit files, do not commit, do not create items directly, do not run mutating commands.\n")
	pb.WriteString("- Inspect the repository/workspaces below and identify up to 3 concrete, high-signal next steps matching your SOUL.md scope.\n")
	pb.WriteString("- For each suggestion, call `bot_suggest` (title, reason, actionPrompt). If no MCP tool is available, reply with a JSON array of objects `[{\"title\":..., \"reason\":..., \"actionPrompt\":...}]`, or `[]` if nothing needs attention.\n\n")

	if len(projects) > 0 {
		pb.WriteString("## Registered Projects\n")
		for i, p := range projects {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&pb, "- %s (%s)\n", firstNonEmpty(p.Name, p.ID), p.Path)
		}
		pb.WriteString("\n")
	}
	if len(workspaces) > 0 {
		pb.WriteString("## Active Workspaces\n")
		for i, ws := range workspaces {
			if i >= 10 {
				break
			}
			dirty := ""
			if ws.CheckoutStatus != nil && ws.CheckoutStatus.Dirty {
				dirty = " [dirty]"
			}
			fmt.Fprintf(&pb, "- %s (%s, branch=%s%s)\n", firstNonEmpty(ws.Title, ws.ID), ws.Cwd, ws.Branch, dirty)
		}
		pb.WriteString("\n")
	}
	if len(openItems) > 0 {
		pb.WriteString("## Current Open Bot Items\n")
		for i, it := range openItems {
			if i >= 10 {
				break
			}
			fmt.Fprintf(&pb, "- #%d (%s) [%s] %q, blocked on %q\n", it.Number, it.ID, it.Status, truncateExcerpt(it.Title, 120), truncateExcerpt(it.WaitReason, 180))
		}
		pb.WriteString("\n")
	}
	if len(existingSugs) > 0 {
		pb.WriteString("## Already Suggested (do not repeat)\n")
		for i, ex := range existingSugs {
			if i >= 15 {
				break
			}
			fmt.Fprintf(&pb, "- [%s] %s\n", ex.Status, ex.Title)
		}
		pb.WriteString("\n")
	}

	ag, err := s.deps.Sessions.Create(protocol.CreateSessionRequest{
		Cwd: cwd,
		Config: protocol.SessionConfig{
			Provider:        b.Provider,
			Model:           b.Model,
			Mode:            "plan",
			Title:           fmt.Sprintf("[Look Around] %s", b.Name),
			TitleSource:     protocol.TitleSourceUser,
			SystemPrompt:    s.systemPrompt(b, snap),
			InjectKajiTools: true,
			Labels: map[string]string{
				"kaji.bot_id":     b.ID,
				"kaji.bot_handle": b.Handle,
				"kaji.bot_role":   "look_around",

				protocol.LabelAutomation: automation,
			},
		},
		Prompt: pb.String(),
	})
	if err != nil {
		return ""
	}
	defer func() {
		_, _ = s.deps.Sessions.Archive(ag.ID, true)
	}()

	scanCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	waitRes, waitErr := s.deps.Sessions.WaitForFinish(scanCtx, ag.ID)
	if waitErr != nil {
		return ag.ID
	}
	for _, parsed := range parseLookAroundJSON(waitRes.LastMessage) {
		parsed.BotID = b.ID
		_, _, _ = s.AddSuggestion(parsed)
	}
	return ag.ID
}

// parseLookAroundJSON extracts optional JSON suggestion proposals from a Look Around
// session's reply when the provider did not invoke bot_suggest directly.
func parseLookAroundJSON(text string) []protocol.BotSuggestion {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	start := strings.IndexByte(text, '[')
	end := strings.LastIndexByte(text, ']')
	if start < 0 || end <= start {
		return nil
	}
	var raw []struct {
		Title        string `json:"title"`
		Reason       string `json:"reason"`
		ActionPrompt string `json:"actionPrompt"`
		Action       string `json:"action"`
		ItemID       string `json:"itemId"`
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &raw); err != nil {
		return nil
	}
	var out []protocol.BotSuggestion
	for _, item := range raw {
		title := strings.TrimSpace(item.Title)
		if title == "" {
			continue
		}
		out = append(out, protocol.BotSuggestion{
			Title:        title,
			Reason:       strings.TrimSpace(item.Reason),
			ActionPrompt: firstNonEmpty(strings.TrimSpace(item.ActionPrompt), strings.TrimSpace(item.Action), title),
			ItemID:       strings.TrimSpace(item.ItemID),
		})
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func (s *Service) ListSuggestions(idOrHandle string, includeResolved bool) ([]protocol.BotSuggestion, error) {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return nil, err
	}
	return s.deps.Store.ListBotSuggestions(b.ID, includeResolved)
}

func (s *Service) AcceptSuggestion(ctx context.Context, suggestionID string) (protocol.BotItem, error) {
	s.suggestionMu.Lock()
	defer s.suggestionMu.Unlock()
	sug, ok, err := s.deps.Store.GetBotSuggestion(suggestionID)
	if err != nil {
		return protocol.BotItem{}, err
	}
	if !ok {
		return protocol.BotItem{}, fmt.Errorf("suggestion %q not found", suggestionID)
	}
	if sug.Status != protocol.BotSuggestionOpen {
		return protocol.BotItem{}, errors.New("suggestion already resolved")
	}
	item := protocol.BotItem{BotID: sug.BotID, Title: sug.Title, Summary: sug.Reason}
	if sug.ItemID != "" {
		item, err = s.GetItem(sug.BotID, sug.ItemID)
		if err != nil {
			return protocol.BotItem{}, err
		}
		if item.UpdatedAt.After(sug.CreatedAt) || item.Status == protocol.BotItemClosed || item.Status == protocol.BotItemNeedsYou || item.AssigneeType != "bot" || item.GroupID != "" || item.SessionID != "" {
			return protocol.BotItem{}, errors.New("suggestion no longer applies to this item")
		}
		if item.WaitReason != "" {
			item.Comments = append(item.Comments, protocol.BotItemComment{
				ID: "cmt-" + uuid.NewString()[:8], AuthorType: "system", Body: item.WaitReason, CreatedAt: item.UpdatedAt,
			})
		}
	}
	item.Status = protocol.BotItemInProgress
	item.WaitReason = ""
	item, err = s.UpsertItem(item)
	if err != nil {
		return protocol.BotItem{}, err
	}
	sug.Status, sug.ItemID = protocol.BotSuggestionAccepted, item.ID
	sug, err = s.deps.Store.SaveBotSuggestion(sug)
	if err != nil {
		return item, err
	}
	if s.deps.OnSuggestion != nil {
		s.deps.OnSuggestion(sug)
	}
	if s.deps.Sessions != nil {
		return s.resumeItem(ctx, item, sug.ActionPrompt)
	}
	return item, nil
}

func (s *Service) DismissSuggestion(suggestionID string) (protocol.BotSuggestion, error) {
	s.suggestionMu.Lock()
	defer s.suggestionMu.Unlock()
	sug, ok, err := s.deps.Store.GetBotSuggestion(suggestionID)
	if err != nil {
		return protocol.BotSuggestion{}, err
	}
	if !ok {
		return protocol.BotSuggestion{}, fmt.Errorf("suggestion %q not found", suggestionID)
	}
	if sug.Status != protocol.BotSuggestionOpen {
		return protocol.BotSuggestion{}, errors.New("suggestion already resolved")
	}
	sug.Status = protocol.BotSuggestionDismissed
	saved, err := s.deps.Store.SaveBotSuggestion(sug)
	if err != nil {
		return protocol.BotSuggestion{}, err
	}
	if s.deps.OnSuggestion != nil {
		s.deps.OnSuggestion(saved)
	}
	if refreshed, err := s.GetBot(saved.BotID); err == nil {
		s.emitBot(&refreshed, refreshed.ID, false)
	}
	return saved, nil
}

// Bot Group orchestration methods live in groups.go.

// --- Who Can Ask (Access Control) & Connectors ---

func (s *Service) ListAccessRules(idOrHandle string) ([]protocol.BotAccessRule, error) {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return nil, err
	}
	return s.deps.Store.ListBotAccessRules(b.ID)
}

func (s *Service) AddAccessRule(rule protocol.BotAccessRule) (protocol.BotAccessRule, error) {
	b, err := s.GetBot(rule.BotID)
	if err != nil {
		return protocol.BotAccessRule{}, err
	}
	rule.BotID = b.ID
	rule.Principal = strings.TrimSpace(rule.Principal)
	if rule.Principal == "" {
		return protocol.BotAccessRule{}, errors.New("principal is required")
	}
	if rule.Source == "" {
		rule.Source = protocol.BotConnectorSlack
	}
	if err := protocol.CheckChoice("source", rule.Source, protocol.BotConnectorKinds); err != nil {
		// A rule that an earlier version stored can still be edited.
		rules, listErr := s.deps.Store.ListBotAccessRules(b.ID)
		if listErr != nil {
			return protocol.BotAccessRule{}, listErr
		}
		if !slices.ContainsFunc(rules, func(r protocol.BotAccessRule) bool { return r.ID == rule.ID && r.Source == rule.Source }) {
			return protocol.BotAccessRule{}, err
		}
	}
	if rule.Source == protocol.BotConnectorPlugin {
		if _, chat, ok := protocol.CutPluginChat(rule.Principal); !ok || chat == "*" {
			return protocol.BotAccessRule{}, errors.New("name one chat of a plugin as <plugin ID>:<chat ID>")
		}
	}
	if rule.ID == "" {
		rule.ID = "acc-" + uuid.NewString()[:8]
	}
	if rule.DisplayName == "" {
		rule.DisplayName = rule.Principal
	}
	if rule.MayDecide && !rule.NamesPerson() {
		return protocol.BotAccessRule{}, errors.New("only a person named by the ID that the chat service gave them can decide in chats")
	}
	if err := s.settleReach(&rule); err != nil {
		return protocol.BotAccessRule{}, err
	}
	saved, err := s.deps.Store.SaveBotAccessRule(rule)
	if err == nil {
		s.forgetRefused(saved)
	}
	return saved, err
}

func (s *Service) RemoveAccessRule(id string) error {
	return s.deps.Store.DeleteBotAccessRule(id)
}

// KeepOnlyMe revokes every external Who Can Ask rule on a bot immediately.
func (s *Service) KeepOnlyMe(idOrHandle string) error {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return err
	}
	return s.deps.Store.ClearBotAccessRules(b.ID)
}

// CheckCallerAllowed enforces Who Can Ask: owner is always allowed; external principals must appear in the bot's allowlist.
func (s *Service) CheckCallerAllowed(botID string, source protocol.BotConnectorKind, principal string, isOwner bool) (bool, error) {
	if isOwner {
		return true, nil
	}
	rules, err := s.ListAccessRules(botID)
	if err != nil {
		return false, err
	}
	needle := strings.ToLower(strings.TrimSpace(principal))
	for _, r := range rules {
		if r.Source != source {
			continue
		}
		p := strings.ToLower(strings.TrimSpace(r.Principal))
		if p == "*" || (needle != "" && p == needle) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) ListConnectors(idOrHandle string) ([]protocol.BotConnector, error) {
	b, err := s.GetBot(idOrHandle)
	if err != nil {
		return nil, err
	}
	conns, err := s.deps.Store.ListBotConnectors(b.ID)
	if err != nil {
		return nil, err
	}
	for i := range conns {
		if err := s.withProject(&conns[i]); err != nil {
			return nil, err
		}
	}
	return s.withChatState(conns), nil
}

func (s *Service) UpsertConnector(conn protocol.BotConnector) (protocol.BotConnector, error) {
	b, err := s.GetBot(conn.BotID)
	if err != nil {
		return protocol.BotConnector{}, err
	}
	conn.BotID = b.ID
	conn.Problem, conn.Refused, conn.OpenURL = "", nil, ""
	// Whoever may edit a connector may not let outsiders into a project.
	conn.ProjectID, conn.Prompt, conn.DefaultProjectID = "", "", ""
	if err := protocol.CheckChoice("kind", conn.Kind, protocol.BotConnectorKinds); err != nil {
		// A connector that an earlier version stored can still be edited.
		old, _, ok, getErr := s.deps.Store.GetBotConnector(conn.ID)
		if getErr != nil {
			return protocol.BotConnector{}, getErr
		}
		if !ok || old.Kind != conn.Kind {
			return protocol.BotConnector{}, err
		}
	}
	if conn.ID == "" {
		conn.ID = "conn-" + uuid.NewString()[:8]
	} else {
		existing, _, ok, getErr := s.deps.Store.GetBotConnector(conn.ID)
		if getErr != nil {
			return protocol.BotConnector{}, getErr
		}
		if ok && existing.BotID != conn.BotID {
			return protocol.BotConnector{}, errors.New("connector belongs to another bot")
		}
	}
	if conn.HowToAsk == "" {
		conn.HowToAsk = protocol.FormatBotHowToAsk(conn.Kind, b.Handle, conn.ChannelOrRepo)
	}
	var secret string
	if connectorUsesInboundWebhook(conn.Kind) {
		customSecret := strings.TrimSpace(conn.SigningSecret)
		conn.SigningSecret = ""
		existing, prevSecret, ok, err := s.connector(conn.ID)
		switch {
		case customSecret != "":
			secret = customSecret
			conn.WebhookKeyHint = maskSecret(secret)
		case err != nil:
			return protocol.BotConnector{}, err
		case ok && existing.Kind == conn.Kind && prevSecret != "":
			secret = prevSecret
			conn.WebhookKeyHint = existing.WebhookKeyHint
		default:
			secret = generateWebhookSecret()
			conn.WebhookKeyHint = maskSecret(secret)
		}
		conn.SigningEnabled = true
		conn.WebhookURL = s.webhookURL(b.ID, conn.ID)
	} else if conn.Kind == protocol.BotConnectorPlugin {
		if err := s.checkPluginConnector(&conn); err != nil {
			return protocol.BotConnector{}, err
		}
	} else if conn.Kind.ChatService() {
		secret = strings.TrimSpace(conn.SigningSecret)
		conn.SigningSecret = ""
		conn.AppID = strings.TrimSpace(conn.AppID)
		if secret == "" || conn.AppID == "" {
			saved, token, ok, err := s.connector(conn.ID)
			if err != nil && (secret == "" || !errors.Is(err, secrets.ErrUnreadable)) {
				return protocol.BotConnector{}, err
			}
			if ok && connectorKindsShareSecret(saved.Kind, conn.Kind) {
				secret, conn.AppID = firstNonEmpty(secret, token), firstNonEmpty(conn.AppID, saved.AppID)
			}
		}
		if conn.Kind.NeedsApp() && (secret == "" || conn.AppID == "") {
			return protocol.BotConnector{}, fmt.Errorf("a %s connector needs the ID and the secret of an app", connectorService(conn.Kind))
		}
		if secret == "" {
			return protocol.BotConnector{}, fmt.Errorf("a %s connector needs the token of a bot", connectorService(conn.Kind))
		}
		conn.WebhookKeyHint = maskSecret(secret)
	} else {
		conn.SigningSecret = ""
	}
	saved, err := s.saveConnector(conn, secret)
	if err == nil && conn.Kind.ChatService() {
		s.syncChats()
	}
	if err == nil {
		err = s.withProject(&saved)
	}
	return saved, err
}

func connectorKindsShareSecret(a, b protocol.BotConnectorKind) bool {
	if a == b {
		return true
	}
	feishuFamily := func(k protocol.BotConnectorKind) bool {
		return k == protocol.BotConnectorFeishu || k == protocol.BotConnectorLark
	}
	return feishuFamily(a) && feishuFamily(b)
}

func (s *Service) RotateConnectorKey(connectorID string) (protocol.BotConnectorRotateKeyResponse, error) {
	conn, _, ok, err := s.deps.Store.GetBotConnector(connectorID)
	if err != nil {
		return protocol.BotConnectorRotateKeyResponse{}, err
	}
	if !ok {
		return protocol.BotConnectorRotateKeyResponse{}, fmt.Errorf("connector %q not found", connectorID)
	}
	if conn.Kind == protocol.BotConnectorPlugin {
		return protocol.BotConnectorRotateKeyResponse{}, errors.New("the chats of a plugin have no key")
	}
	if conn.Kind.ChatService() {
		return protocol.BotConnectorRotateKeyResponse{}, fmt.Errorf("the token of a %s bot comes from %s: make a new one there and save it here", connectorService(conn.Kind), connectorService(conn.Kind))
	}
	secret := generateWebhookSecret()
	conn.WebhookKeyHint = maskSecret(secret)
	conn.SigningEnabled = true
	conn.WebhookURL = s.webhookURL(conn.BotID, conn.ID)
	saved, err := s.saveConnector(conn, secret)
	if err == nil {
		err = s.withProject(&saved)
	}
	if err != nil {
		return protocol.BotConnectorRotateKeyResponse{}, err
	}
	return protocol.BotConnectorRotateKeyResponse{
		Connector:     saved,
		WebhookSecret: secret,
	}, nil
}

func (s *Service) DeleteConnector(id string) error {
	conn, _, found, err := s.deps.Store.GetBotConnector(id)
	if err != nil {
		return err
	}
	err = s.deps.Store.DeleteBotConnector(id)
	s.syncChats()
	if err == nil && found {
		err = s.SettleHeld(conn.BotID, id)
	}
	return err
}

// VerifyWebhook validates the connector, paused state, and HMAC-SHA256 signature without invoking the bot.
func (s *Service) VerifyWebhook(botID, connectorID, signatureHeader string, body []byte) error {
	conn, secret, ok, err := s.connector(connectorID)
	if err != nil || !ok || conn.BotID != botID {
		return errors.New("webhook connector not found")
	}
	if !conn.Enabled {
		return errors.New("webhook connector is paused")
	}
	if !conn.SigningEnabled || secret == "" {
		return errors.New("webhook signing key is not configured")
	}
	if !verifyHMACSHA256(secret, body, signatureHeader) {
		return errors.New("invalid webhook signature")
	}
	return nil
}

// HandleWebhook verifies HMAC-SHA256 signature and invokes the bot with untrusted data framing.
func (s *Service) HandleWebhook(ctx context.Context, botID, connectorID, signatureHeader string, body []byte) (protocol.BotChatResponse, error) {
	if err := s.VerifyWebhook(botID, connectorID, signatureHeader, body); err != nil {
		return protocol.BotChatResponse{}, err
	}
	return s.chat(ctx, protocol.BotChatRequest{
		BotID:          botID,
		Prompt:         string(body),
		Source:         "webhook:" + connectorID,
		UntrustedInput: true,
	}, nil, &inboundEvent{connector: connectorID, source: "Webhook"})
}

// --- Safe Import from Another Bot App / Folder ---

func (s *Service) ScanImport(req protocol.BotImportScanRequest) (protocol.BotImportPlan, error) {
	return ScanImportDir(req)
}

func (s *Service) ApplyImport(req protocol.BotImportApplyRequest) (protocol.BotImportApplyResponse, error) {
	plan, err := ScanImportDir(protocol.BotImportScanRequest{
		SourceDir:   req.SourceDir,
		PastedReply: req.PastedReply,
	})
	if err != nil {
		return protocol.BotImportApplyResponse{}, err
	}
	excluded := make(map[string]bool, len(req.Exclude))
	for _, ex := range req.Exclude {
		excluded[strings.ToLower(strings.TrimSpace(ex))] = true
	}

	name := firstNonEmpty(strings.TrimSpace(req.Name), plan.SuggestedName)
	handle := protocol.NormalizeBotHandle(req.Handle)
	if handle == "" {
		if strings.TrimSpace(req.Name) != "" {
			handle = protocol.NormalizeBotHandle(req.Name)
		} else {
			handle = plan.SuggestedHandle
		}
	}
	bot, err := s.CreateBot(protocol.BotCreateRequest{
		Name:     name,
		Handle:   handle,
		Provider: req.Provider,
		Model:    req.Model,
	})
	if err != nil {
		return protocol.BotImportApplyResponse{}, err
	}

	var soulParts, memParts []string
	pausedSchedules := 0
	topics, abilities := map[string]bool{}, map[string]bool{}
	for _, entry := range plan.ComesOver {
		if excluded[strings.ToLower(entry.Source)] || excluded[strings.ToLower(entry.Label)] {
			continue
		}
		switch entry.Kind {
		case "soul":
			soulParts = append(soulParts, entry.Content)
		case "memory":
			memParts = append(memParts, entry.Content)
		case "topic":
			if _, err := WriteMemoryTopic(bot.Dir, importSlug(topics, entry.Label, "note"), entry.Content); err != nil {
				return protocol.BotImportApplyResponse{}, fmt.Errorf("import %s: %w", entry.Source, err)
			}
		case "skill":
			if _, err := WriteSkill(bot.Dir, importSlug(abilities, entry.Label, "ability"), entry.Content); err != nil {
				return protocol.BotImportApplyResponse{}, fmt.Errorf("import %s: %w", entry.Source, err)
			}
		case "schedule":
			if s.deps.CreateSchedule != nil {
				_, scErr := s.deps.CreateSchedule(protocol.Schedule{
					ID:       "sched-bot-" + uuid.NewString()[:8],
					Name:     fmt.Sprintf("[%s] Imported schedule", bot.Name),
					Cron:     entry.Label,
					BotID:    bot.ID,
					Cwd:      bot.Dir,
					Provider: bot.Provider,
					Model:    bot.Model,
					Mode:     mapBotPermToSessionMode(bot.PermissionMode),
					Prompt:   entry.Content,
					Paused:   true, // Imported schedules always start paused.
				})
				if scErr == nil {
					pausedSchedules++
				}
			}
		}
	}

	if len(soulParts) > 0 {
		if err := WriteSoul(bot.Dir, strings.Join(soulParts, "\n\n---\n\n")); err != nil {
			return protocol.BotImportApplyResponse{}, err
		}
	}
	if len(memParts) > 0 {
		if _, err := WriteMemory(bot.Dir, strings.Join(memParts, "\n\n"), false); err != nil {
			return protocol.BotImportApplyResponse{}, err
		}
	}

	memSnap, err := ReadMemorySnapshot(bot.ID, bot.Dir)
	if err != nil {
		return protocol.BotImportApplyResponse{}, err
	}
	return protocol.BotImportApplyResponse{
		Bot:             bot,
		Plan:            plan,
		Memory:          memSnap,
		PausedSchedules: pausedSchedules,
	}, nil
}

func (s *Service) webhookURL(botID, connectorID string) string {
	base := "http://127.0.0.1:6767"
	if s.deps.BaseURL != nil {
		if b := strings.TrimRight(strings.TrimSpace(s.deps.BaseURL()), "/"); b != "" {
			base = b
		}
	}
	return fmt.Sprintf("%s/hooks/bots/%s/%s", base, botID, connectorID)
}

// usesModelOf reports whether a session runs on a provider and model, or did until another provider took over because of a limit or a lost connection.
func usesModelOf(a protocol.SessionSnapshot, provider, model string) bool {
	if a.Provider == provider && a.Model == model {
		return true
	}
	from := a.Labels[protocol.LabelProviderFallbackFrom]
	return from != "" && from == provider && a.Labels[protocol.LabelProviderFallbackModel] == model
}

func mapBotPermToSessionMode(perm protocol.BotPermissionMode) string {
	switch perm {
	case protocol.BotPermAsk, protocol.BotPermAcceptEdits:
		return "default"
	case protocol.BotPermAuto:
		return "auto"
	case protocol.BotPermFull:
		return "full-access"
	default:
		return "default"
	}
}

func generateWebhookSecret() string {
	var buf [24]byte
	_, _ = rand.Read(buf[:])
	return "kaji_wh_" + hex.EncodeToString(buf[:])
}

func maskSecret(secret string) string {
	if len(secret) <= 8 {
		return "****"
	}
	return secret[:6] + "…" + secret[len(secret)-4:]
}

func verifyHMACSHA256(secret string, body []byte, sigHeader string) bool {
	sig := strings.TrimSpace(sigHeader)
	sig = strings.TrimPrefix(sig, "sha256=")
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

func formatReassignBody(prefix, note string) string {
	n := strings.TrimSpace(note)
	if n == "" {
		return prefix
	}
	return prefix + ": " + n
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

// ResolveImportPath helper for callers checking bot folder presence.
func ResolveImportPath(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}
