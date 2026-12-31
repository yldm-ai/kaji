package state

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BotTab identifies the active tab inside a bot's workspace screen.
type BotTab string

const (
	// BotTabMessages is the bot's conversation. BotTabHome remains a legacy
	// value so older deep links and callers can still render the former view.
	BotTabMessages BotTab = "messages"
	BotTabHome     BotTab = "home"
	BotTabActivity BotTab = "activity"
	BotTabItems    BotTab = "items"
	BotTabMemory   BotTab = "memory"
	BotTabAccess   BotTab = "access"
)

// BotGroupTab identifies the active tab inside a multi-bot group workspace screen.
type BotGroupTab string

const (
	BotGroupTabChat     BotGroupTab = "chat"
	BotGroupTabWork     BotGroupTab = "work"
	BotGroupTabMemory   BotGroupTab = "memory"
	BotGroupTabSettings BotGroupTab = "settings"
)

// BotsState holds the reactive UI state for Orca Bots: bots, multi-bot groups, templates,
// work items, Look Around suggestions, Soul/Memory files, connectors, Who Can Ask rules,
// and modal/import state.
type BotsState struct {
	SessionRecipient *core.Signal[string]
	recipientProject *core.Signal[string]
	teamHost         string
	StudioItems      *core.Signal[[]protocol.BotItem]

	app *AppState

	Bots      *core.Signal[[]protocol.Bot]
	Groups    *core.Signal[[]protocol.BotGroup]
	Templates *core.Signal[[]protocol.BotTemplate]

	SelectedBotID   *core.Signal[string]
	SelectedGroupID *core.Signal[string]
	ActiveTab       *core.Signal[BotTab]
	ActiveGroupTab  *core.Signal[BotGroupTab]

	Items       *core.Signal[[]protocol.BotItem]
	Suggestions *core.Signal[[]protocol.BotSuggestion]
	Memory      *core.Signal[*protocol.BotMemorySnapshot]
	AccessRules *core.Signal[[]protocol.BotAccessRule]
	Connectors  *core.Signal[[]protocol.BotConnector]
	// Chats are the chats that the bots may write to, as LoadChats found them.
	Chats         *core.Signal[[]protocol.BotChat]
	GroupMessages *core.Signal[[]protocol.BotGroupMessage]
	GroupItems    *core.Signal[[]protocol.BotItem]
	GroupMemory   *core.Signal[*protocol.BotGroupMemorySnapshot]

	NewBotOpen           *core.Signal[bool]
	NewBotTab            *core.Signal[string]   // "scratch" | "templates" | "import"
	newBotGroup          string                 // the group a bot of the New Bot dialog joins (OpenNewGroupBot)
	groupEdits           map[string]*groupEdits // the edits under way, by group (UpdateGroup)
	NewBotGroupOpen      *core.Signal[bool]
	ImportPlan           *core.Signal[*protocol.BotImportPlan]
	RotatedWebhookSecret *core.Signal[string]
	// unseenSecrets are the rotated secrets that arrived while another bot was open, by bot. The host gives a secret once, so each waits for its bot to open again. UI goroutine only.
	unseenSecrets map[string]string
	Busy          *core.Signal[bool]
	// LookAroundBotIDs lists the bots whose Look Around pass is still running, so one bot's scan does not mark another bot's button busy.
	LookAroundBotIDs *core.Signal[[]string]
	UpkeepBusy       *core.Signal[bool]
	WorkerBusy       *core.Signal[bool]
	// Ordering is set while a new order by hand is on its way to the host.
	Ordering *core.Signal[bool]

	// refreshSeq and detailsSeq number the Refresh and LoadBotDetails loads, so a slow older load never lands over a newer one: its lists were read before the change that started the newer load, such as a deleted item, and would bring that back.
	refreshSeq atomic.Uint64
	detailsSeq atomic.Uint64
	// order is the last order by hand that was made here or announced by the host, and orderAt its number among writes, for a Refresh that started before. Only touched on the graph goroutine.
	order   []string
	orderAt uint64
	// writes numbers the changes applied from the daemon's answers and pushes. A bot or group load notes the number when it starts and, when it lands, reapplies the changes of items and bots that came after (itemLog, botLog) and leaves the memory alone if the same bot's memory was saved after (memoryAt), so a slow load does not drop a new item, bring back a deleted one, or undo a save.
	writes atomic.Uint64
	// itemLog, memoryAt and memoryBot are only touched on the graph goroutine.
	itemLog   []botItemWrite
	memoryAt  uint64
	memoryBot string
	// botLog holds the last changes of bots, for a Refresh that listed them before. Only touched on the graph goroutine.
	botLog []botWrite
	// groupLog holds the last group messages, groupClears when each group was cleared and groupMemoryAt when its shared memory was saved, for group loads that started before. Only touched on the graph goroutine.
	groupLog      []botGroupMessageWrite
	groupClears   map[string]uint64
	groupMemoryAt map[string]uint64
	// detailsBot is the bot the items, suggestions, memory, rules and connectors were last loaded for.
	detailsBot string

	botsIdx     *core.Memo[botsLookup]
	groupsIdx   *core.Memo[groupsLookup]
	sessionsIdx *core.Memo[botSessionsIndex]
}

type botsLookup struct {
	raw        []protocol.Bot
	sorted     []protocol.Bot
	byID       map[string]int
	primaryIdx int
}

type groupsLookup struct {
	raw       []protocol.BotGroup
	byID      map[string]int
	byProject map[string]int
}

type groupBotKey struct {
	groupID string
	botID   string
}

type botSessionsIndex struct {
	workersByBot   map[string][]protocol.SessionSnapshot
	groupActive    map[string][]protocol.SessionSnapshot
	groupCanStop   map[string]bool
	groupBotActive map[groupBotKey]bool
}

func sessionIsActivePtr(a *protocol.SessionSnapshot) bool {
	if a.Archived || a.Status == protocol.SessionStatusClosed {
		return false
	}
	return sessionNeedsInputPtr(a) ||
		(a.UsageLimit.WaitingForReset() && a.Status == protocol.SessionStatusError) ||
		sessionWorkingPtr(a)
}

// botWrite is one change of a bot applied after a Refresh may have listed them.
type botWrite struct {
	at uint64
	ev protocol.BotChangedEvent
}

// noteBot records a change of a bot for a Refresh that started before it.
func (b *BotsState) noteBot(ev protocol.BotChangedEvent) {
	b.botLog = append(b.botLog, botWrite{at: b.writes.Add(1), ev: ev})
	if len(b.botLog) > 256 {
		b.botLog = append([]botWrite(nil), b.botLog[len(b.botLog)-128:]...)
	}
}

// botsAfter applies to a loaded list the changes of bots made after since.
func (b *BotsState) botsAfter(list []protocol.Bot, since uint64) []protocol.Bot {
	for _, w := range b.botLog {
		if w.at > since {
			list = withBotChanged(list, w.ev)
		}
	}
	return list
}

// withBotChanged is list after ev, which removes a bot, replaces the one it holds, or adds it.
func withBotChanged(list []protocol.Bot, ev protocol.BotChangedEvent) []protocol.Bot {
	list = slices.Clone(list)
	if ev.Deleted {
		return slices.DeleteFunc(list, func(x protocol.Bot) bool { return x.ID == ev.BotID })
	}
	if ev.Bot.IsPrimary {
		for i := range list {
			if list[i].ID != ev.Bot.ID {
				list[i].IsPrimary = false
			}
		}
	}
	if i := slices.IndexFunc(list, func(x protocol.Bot) bool { return x.ID == ev.Bot.ID }); i >= 0 {
		list[i] = *ev.Bot
		return list
	}
	return append(list, *ev.Bot)
}

// botItemWrite is one item change applied after a load may have started.
type botItemWrite struct {
	at      uint64
	item    protocol.BotItem
	deleted bool
}

// noteItem records an item change for loads that started before it.
func (b *BotsState) noteItem(item protocol.BotItem, deleted bool) {
	b.itemLog = append(b.itemLog, botItemWrite{at: b.writes.Add(1), item: item, deleted: deleted})
	// Loads finish within seconds; the last changes are all one can still need.
	if len(b.itemLog) > 256 {
		b.itemLog = append([]botItemWrite(nil), b.itemLog[len(b.itemLog)-128:]...)
	}
}

// itemsAfter applies to a loaded list the item changes made after since, for the items the list holds (keep).
func (b *BotsState) itemsAfter(list []protocol.BotItem, since uint64, keep func(protocol.BotItem) bool) []protocol.BotItem {
	for _, w := range b.itemLog {
		if w.at <= since {
			continue
		}
		list = slices.DeleteFunc(list, func(x protocol.BotItem) bool { return x.ID == w.item.ID })
		if !w.deleted && keep(w.item) {
			list = append([]protocol.BotItem{w.item}, list...)
		}
	}
	return list
}

// botGroupMessageWrite is one group message that arrived after a load may have started.
type botGroupMessageWrite struct {
	at  uint64
	msg protocol.BotGroupMessage
}

// noteGroupMessage records a message for loads that started before it.
func (b *BotsState) noteGroupMessage(msg protocol.BotGroupMessage) {
	b.groupLog = append(b.groupLog, botGroupMessageWrite{at: b.writes.Add(1), msg: msg})
	if len(b.groupLog) > 256 {
		b.groupLog = append([]botGroupMessageWrite(nil), b.groupLog[len(b.groupLog)-128:]...)
	}
}

// noteGroupClear records that groupID was cleared, for loads that read its messages before.
func (b *BotsState) noteGroupClear(groupID string) {
	b.groupClears[groupID] = b.writes.Add(1)
	b.groupLog = slices.DeleteFunc(b.groupLog, func(w botGroupMessageWrite) bool { return w.msg.GroupID == groupID })
}

// groupMessagesAfter applies to the messages loaded of groupID what happened after since: a clear, and the messages that arrived.
func (b *BotsState) groupMessagesAfter(list []protocol.BotGroupMessage, groupID string, since uint64) []protocol.BotGroupMessage {
	if b.groupClears[groupID] > since {
		list = nil
	}
	for _, w := range b.groupLog {
		if w.at > since && w.msg.GroupID == groupID && !slices.ContainsFunc(list, func(m protocol.BotGroupMessage) bool { return m.ID == w.msg.ID }) {
			list = append(list, w.msg)
		}
	}
	return list
}

// showGroupMemory shows what groupID's shared memory holds after a save, unless the user went to another group meanwhile.
func (b *BotsState) showGroupMemory(groupID string, snap protocol.BotGroupMemorySnapshot) {
	if b.SelectedGroupID.GetUntracked() != groupID {
		return
	}
	b.groupMemoryAt[groupID] = b.writes.Add(1)
	b.GroupMemory.Set(&snap)
}

// noteMemory records that botID's memory snapshot was set from a save.
func (b *BotsState) noteMemory(botID string) {
	b.memoryAt = b.writes.Add(1)
	b.memoryBot = botID
}

// MemoryOf is the soul, memory, topics and skills of botID, nil until they have been read (tracked).
func (b *BotsState) MemoryOf(botID string) *protocol.BotMemorySnapshot {
	if s := b.Memory.Get(); s != nil && s.BotID == botID {
		return s
	}
	return nil
}

// showMemory shows what botID's memory holds after a change, unless the user went to another bot meanwhile.
func (b *BotsState) showMemory(botID string, snap protocol.BotMemorySnapshot) {
	if b.SelectedBotID.GetUntracked() != botID {
		return
	}
	b.noteMemory(botID)
	b.Memory.Set(&snap)
}

// memoryShown reports whether botID's memory is loaded. Until it is, the editors can still hold the text of the bot before, which must not be saved as botID's, so it is asked for once more.
func (b *BotsState) memoryShown(botID string) bool {
	if snap := b.Memory.GetUntracked(); snap != nil && snap.BotID == botID {
		return true
	}
	b.LoadBotDetails(botID)
	return false
}

func newBotsState(cx *core.Scope, app *AppState) *BotsState {
	b := &BotsState{
		SessionRecipient:     core.NewSignal(cx, ""),
		recipientProject:     core.NewSignal(cx, ""),
		StudioItems:          core.NewSignalFunc(cx, []protocol.BotItem(nil), nil),
		app:                  app,
		groupClears:          map[string]uint64{},
		groupMemoryAt:        map[string]uint64{},
		Bots:                 core.NewSignalFunc(cx, []protocol.Bot(nil), nil),
		Groups:               core.NewSignalFunc(cx, []protocol.BotGroup(nil), nil),
		Templates:            core.NewSignalFunc(cx, []protocol.BotTemplate(nil), nil),
		SelectedBotID:        core.NewSignal(cx, ""),
		SelectedGroupID:      core.NewSignal(cx, ""),
		ActiveTab:            core.NewSignal(cx, BotTabMessages),
		ActiveGroupTab:       core.NewSignal(cx, BotGroupTabChat),
		Items:                core.NewSignalFunc(cx, []protocol.BotItem(nil), nil),
		Suggestions:          core.NewSignalFunc(cx, []protocol.BotSuggestion(nil), nil),
		Memory:               core.NewSignalFunc(cx, (*protocol.BotMemorySnapshot)(nil), nil),
		AccessRules:          core.NewSignalFunc(cx, []protocol.BotAccessRule(nil), nil),
		Connectors:           core.NewSignalFunc(cx, []protocol.BotConnector(nil), nil),
		Chats:                core.NewSignalFunc(cx, []protocol.BotChat(nil), nil),
		GroupMessages:        core.NewSignalFunc(cx, []protocol.BotGroupMessage(nil), nil),
		GroupItems:           core.NewSignalFunc(cx, []protocol.BotItem(nil), nil),
		GroupMemory:          core.NewSignalFunc(cx, (*protocol.BotGroupMemorySnapshot)(nil), nil),
		NewBotOpen:           core.NewSignal(cx, false),
		NewBotTab:            core.NewSignal(cx, "templates"),
		NewBotGroupOpen:      core.NewSignal(cx, false),
		ImportPlan:           core.NewSignalFunc(cx, (*protocol.BotImportPlan)(nil), nil),
		RotatedWebhookSecret: core.NewSignal(cx, ""),
		Busy:                 core.NewSignal(cx, false),
		LookAroundBotIDs:     core.NewSignalFunc(cx, []string(nil), nil),
		UpkeepBusy:           core.NewSignal(cx, false),
		WorkerBusy:           core.NewSignal(cx, false),
		Ordering:             core.NewSignal(cx, false),
	}
	b.botsIdx = core.NewMemoFunc(cx, func() botsLookup {
		list := b.Bots.Get()
		ix := botsLookup{raw: list, primaryIdx: -1}
		if len(list) == 0 {
			return ix
		}
		byID := make(map[string]int, len(list))
		for i := range list {
			bot := &list[i]
			if _, exists := byID[bot.ID]; !exists {
				byID[bot.ID] = i
			}
			if ix.primaryIdx < 0 && bot.IsPrimary {
				ix.primaryIdx = i
			}
		}
		ix.byID = byID
		if len(list) <= 1 {
			ix.sorted = list[:len(list):len(list)]
		} else {
			sorted := slices.Clone(list)
			protocol.SortBots(sorted)
			ix.sorted = sorted[:len(sorted):len(sorted)]
		}
		return ix
	}, nil)
	b.groupsIdx = core.NewMemoFunc(cx, func() groupsLookup {
		list := b.Groups.Get()
		ix := groupsLookup{raw: list}
		if len(list) == 0 {
			return ix
		}
		byID := make(map[string]int, len(list))
		byProject := make(map[string]int, len(list))
		for i := range list {
			g := &list[i]
			if _, exists := byID[g.ID]; !exists {
				byID[g.ID] = i
			}
			if pk := g.ProjectKey(); pk != "" {
				if _, exists := byProject[pk]; !exists {
					byProject[pk] = i
				}
			}
		}
		ix.byID = byID
		ix.byProject = byProject
		return ix
	}, nil)
	b.sessionsIdx = core.NewMemoFunc(cx, func() botSessionsIndex {
		sessions := app.Sessions.Get()
		var ix botSessionsIndex
		for i := range sessions {
			ag := &sessions[i]
			if ag.Archived || ag.Labels == nil {
				continue
			}
			switch ag.Labels["kaji.bot_role"] {
			case "worker":
				if botID := ag.Labels["kaji.bot_id"]; botID != "" {
					if ix.workersByBot == nil {
						ix.workersByBot = make(map[string][]protocol.SessionSnapshot, 8)
					}
					ix.workersByBot[botID] = append(ix.workersByBot[botID], *ag)
				}
			case "group":
				groupID := ag.Labels["kaji.bot_group_id"]
				if groupID == "" {
					continue
				}
				if ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing || len(ag.PendingPermissions) > 0 {
					if ix.groupActive == nil {
						ix.groupActive = make(map[string][]protocol.SessionSnapshot, 4)
					}
					ix.groupActive[groupID] = append(ix.groupActive[groupID], *ag)
					if botID := ag.Labels["kaji.bot_id"]; botID != "" {
						if ix.groupBotActive == nil {
							ix.groupBotActive = make(map[groupBotKey]bool, 8)
						}
						ix.groupBotActive[groupBotKey{groupID: groupID, botID: botID}] = true
					}
				}
				if !ix.groupCanStop[groupID] && sessionIsActivePtr(ag) {
					if ix.groupCanStop == nil {
						ix.groupCanStop = make(map[string]bool, 4)
					}
					ix.groupCanStop[groupID] = true
				}
			}
		}
		for k, v := range ix.workersByBot {
			ix.workersByBot[k] = v[:len(v):len(v)]
		}
		for k, v := range ix.groupActive {
			ix.groupActive[k] = v[:len(v):len(v)]
		}
		return ix
	}, nil)
	return b
}

// Enabled reports whether Orca Bots are enabled on the active daemon (tracked).
func (b *BotsState) Enabled() bool {
	return b.app.DaemonConfig.Get().Bots.EffectiveEnabled()
}

// BotSessions is negotiated with the host so an older daemon cannot drop the recipient of a task.
func (b *BotsState) BotSessions() bool {
	return b.app.ServerInfo.Get().Features.BotSessions && b.Enabled()
}

func (b *BotsState) ProjectTeam(id string) *protocol.BotGroup {
	if id == "" || !b.app.ServerInfo.Get().Features.ProjectTeams {
		return nil
	}
	if b.groupsIdx != nil {
		ix := b.groupsIdx.Get()
		if i, ok := ix.byProject[id]; ok {
			cp := ix.raw[i]
			return &cp
		}
		return nil
	}
	groups := b.Groups.Get()
	for i := range groups {
		if groups[i].ProjectKey() == id {
			cp := groups[i]
			return &cp
		}
	}
	return nil
}

func (b *BotsState) HomeProjectID() string {
	if p := b.app.Home.Project(); p != nil {
		return p.ID
	}
	return ""
}

func (b *BotsState) WorkspaceProjectID() string {
	if w := b.app.SelectedWorkspace(); w != nil {
		return w.ProjectID
	}
	return ""
}

func (b *BotsState) ChooseRecipient(projectID, id string) {
	b.app.Scope.Batch(func() {
		b.recipientProject.Set(projectID)
		b.SessionRecipient.Set(id)
	})
}

func (b *BotsState) ProjectBots(projectID string) []protocol.Bot {
	team := b.ProjectTeam(projectID)
	if team == nil {
		return b.SortedBots()
	}
	if len(team.MemberBotIDs) == 0 {
		return nil
	}
	sorted := b.SortedBots()
	var memberSet map[string]struct{}
	if len(team.MemberBotIDs) > 4 {
		memberSet = make(map[string]struct{}, len(team.MemberBotIDs))
		for _, id := range team.MemberBotIDs {
			memberSet[id] = struct{}{}
		}
	}
	list := make([]protocol.Bot, 0, min(len(sorted), len(team.MemberBotIDs)))
	leadID := team.ProjectLead()
	leadIdx := -1
	for i := range sorted {
		id := sorted[i].ID
		if memberSet != nil {
			if _, ok := memberSet[id]; !ok {
				continue
			}
		} else if !slices.Contains(team.MemberBotIDs, id) {
			continue
		}
		if leadIdx < 0 && id == leadID {
			leadIdx = len(list)
		}
		list = append(list, sorted[i])
	}
	if leadIdx > 0 {
		lead := list[leadIdx]
		copy(list[1:leadIdx+1], list[:leadIdx])
		list[0] = lead
	}
	return list
}

// A selection in one project must not change who handles the next project's work.
func (b *BotsState) sessionTarget(projectID string) string {
	if !b.BotSessions() {
		return ""
	}
	id := b.SessionRecipient.Get()
	if scope := b.recipientProject.Get(); scope != projectID {
		id = ""
	}
	if team := b.ProjectTeam(projectID); team != nil {
		if id != "" && slices.Contains(team.MemberBotIDs, id) {
			return id
		}
		if lead := team.ProjectLead(); lead != "" {
			return lead
		}
		return protocol.PrimaryBotTarget
	}
	if id != "" {
		return id
	}
	if bot := b.PrimaryBot(); bot != nil {
		return bot.ID
	}
	return protocol.PrimaryBotTarget
}

func (b *BotsState) ProjectBot(projectID string) *protocol.Bot {
	id := b.sessionTarget(projectID)
	if id == "" {
		return nil
	}
	if b.botsIdx != nil {
		ix := b.botsIdx.Get()
		if i, ok := ix.byID[id]; ok {
			cp := ix.raw[i]
			return &cp
		}
		return nil
	}
	bots := b.Bots.Get()
	for i := range bots {
		if bots[i].ID == id {
			cp := bots[i]
			return &cp
		}
	}
	return nil
}

func (b *BotsState) SessionBot() *protocol.Bot {
	if !b.BotSessions() {
		return nil
	}
	return b.ProjectBot(b.HomeProjectID())
}

// PrimaryBot returns the global primary (chief-of-staff) bot, or nil (tracked).
func (b *BotsState) PrimaryBot() *protocol.Bot {
	if b.botsIdx != nil {
		ix := b.botsIdx.Get()
		if ix.primaryIdx >= 0 {
			cp := ix.raw[ix.primaryIdx]
			return &cp
		}
		return nil
	}
	bots := b.Bots.Get()
	for i := range bots {
		if bots[i].IsPrimary {
			cp := bots[i]
			return &cp
		}
	}
	return nil
}

// Alone reports whether nobody but the primary bot is on the team yet (tracked).
func (b *BotsState) Alone() bool {
	return len(b.Groups.Get()) == 0 && !slices.ContainsFunc(b.Bots.Get(), func(bot protocol.Bot) bool { return !bot.IsPrimary })
}

// AddStarterTeam makes the bots of members and then group with them in it, led by the primary bot, without which it does nothing. They run on its agent and do not look around by themselves. Bots made before a failure stay.
func (b *BotsState) AddStarterTeam(members []protocol.BotCreateRequest, group protocol.BotGroup) {
	cl := b.app.askedClient()
	p := b.PrimaryBot()
	if cl == nil || p == nil || b.Busy.GetUntracked() {
		return
	}
	for i := range members {
		members[i].Provider, members[i].Model = p.Provider, p.Model
	}
	group.MemberBotIDs, group.LeadBotID, group.RoutingMode = []string{p.ID}, p.ID, protocol.BotGroupRoutingLead
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		var made []protocol.Bot
		var err error
		for _, req := range members {
			off := false
			req.LookAroundEnabled = &off
			var bot protocol.Bot
			if bot, err = cl.CreateBot(ctx, req); err != nil {
				break
			}
			made = append(made, bot)
			group.MemberBotIDs = append(group.MemberBotIDs, bot.ID)
		}
		if err == nil {
			group, err = cl.UpsertBotGroup(ctx, group)
		}
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if b.app.Client() != cl {
				return
			}
			b.app.Scope.Batch(func() {
				for _, bot := range made {
					b.ApplyBotChanged(protocol.BotChangedEvent{BotID: bot.ID, Bot: &bot})
				}
				if err != nil {
					b.app.NotifyError(err.Error())
					return
				}
				b.ApplyGroupChanged(protocol.BotGroupChangedEvent{GroupID: group.ID, Group: &group})
			})
		})
	}()
}

// HostBot pairs a bot with the host that owns it (empty HostID for the active host).
type HostBot struct {
	HostID   string
	HostName string
	Bot      protocol.Bot
}

// ClusterSortedBots returns the active host's bots followed by every reachable remote host's bots, each host sorted in user/creation order (tracked).
func (b *BotsState) ClusterSortedBots() []HostBot {
	local := b.SortedBots()
	remotes := b.app.RemoteHosts()
	out := make([]HostBot, 0, len(local)+len(remotes)*2)
	for _, bot := range local {
		out = append(out, HostBot{Bot: bot})
	}
	for i := range remotes {
		h := &remotes[i]
		if h.Status == RemoteOffline || len(h.Bots) == 0 {
			continue
		}
		list := slices.Clone(h.Bots)
		if len(list) > 1 {
			protocol.SortBots(list)
		}
		for _, bot := range list {
			out = append(out, HostBot{HostID: h.ID, HostName: h.Name, Bot: bot})
		}
	}
	return out
}

// OpenHostBot opens botID on hostID ("" for the active host), switching computers first when needed.
func (b *BotsState) OpenHostBot(hostID, botID string) {
	if hostID == "" {
		b.SelectBot(botID)
		return
	}
	h, ok := b.app.RemoteSessions.GetUntracked()[hostID]
	if !ok {
		return
	}
	entry, ok := b.app.remoteHostEntry(h)
	if !ok {
		return
	}
	b.app.switchHost(entry, func() bool {
		if b.app.ActiveHostID.GetUntracked() != entry.ID || b.app.ConnStatus.GetUntracked() != "connected" {
			return false
		}
		if !slices.ContainsFunc(b.Bots.GetUntracked(), func(x protocol.Bot) bool { return x.ID == botID }) {
			return false
		}
		b.SelectBot(botID)
		return true
	})
}

// SortedBots returns all bots in the order the user gave them by hand, without one the primary bot first and the rest in creation order (tracked). The daemon lists bots most recently updated first and live events keep positions, so without a stable order a row would jump whenever its bot is paused, renamed or scanned.
func (b *BotsState) SortedBots() []protocol.Bot {
	if b.botsIdx != nil {
		return b.botsIdx.Get().sorted
	}
	list := b.Bots.Get()
	if len(list) <= 1 {
		return list
	}
	list = slices.Clone(list)
	protocol.SortBots(list)
	return list
}

// SelectedBot returns the currently selected bot, or nil (tracked).
func (b *BotsState) SelectedBot() *protocol.Bot {
	id := b.SelectedBotID.Get()
	if id == "" {
		return nil
	}
	if b.botsIdx != nil {
		ix := b.botsIdx.Get()
		if i, ok := ix.byID[id]; ok {
			cp := ix.raw[i]
			return &cp
		}
		return nil
	}
	bots := b.Bots.Get()
	for i := range bots {
		if bots[i].ID == id {
			cp := bots[i]
			return &cp
		}
	}
	return nil
}

// DetailOpen reports whether a bot or bot group is open rather than the list of them (tracked).
func (b *BotsState) DetailOpen() bool {
	return b.SelectedBot() != nil || b.SelectedGroup() != nil
}

// SelectedGroup returns the currently selected bot group, or nil (tracked).
func (b *BotsState) SelectedGroup() *protocol.BotGroup {
	id := b.SelectedGroupID.Get()
	if id == "" {
		return nil
	}
	if b.groupsIdx != nil {
		ix := b.groupsIdx.Get()
		if i, ok := ix.byID[id]; ok {
			cp := ix.raw[i]
			return &cp
		}
		return nil
	}
	groups := b.Groups.Get()
	for i := range groups {
		if groups[i].ID == id {
			cp := groups[i]
			return &cp
		}
	}
	return nil
}

// OpenNewBot opens the New Bot dialog on the requested tab ("scratch", "templates", or "import").
func (b *BotsState) OpenNewBot(tab string) {
	if tab == "" {
		tab = "templates"
	}
	b.newBotGroup = ""
	b.NewBotTab.Set(tab)
	b.ImportPlan.Set(nil)
	b.NewBotOpen.Set(true)
	if len(b.Templates.GetUntracked()) == 0 {
		b.Refresh()
	}
}

// OpenNewGroupBot opens the New Bot dialog for a bot that joins the group groupID once it is there.
func (b *BotsState) OpenNewGroupBot(groupID string) {
	b.OpenNewBot("templates")
	b.newBotGroup = groupID
}

// joinsGroup is the group that a bot made now joins: the one the New Bot dialog is open for, if any.
func (b *BotsState) joinsGroup() string {
	if !b.NewBotOpen.GetUntracked() {
		return ""
	}
	return b.newBotGroup
}

// showNewBot closes the New Bot dialog and opens bot, unless the user went elsewhere from where they asked for it. A bot that joins the group groupID is added to it instead, and the group stays open.
func (b *BotsState) showNewBot(bot protocol.Bot, groupID string, from UserPlace) {
	if !from.On(b.app) {
		b.app.offer(from, bot.Name, nil, nil)
		return
	}
	b.ApplyBotChanged(protocol.BotChangedEvent{BotID: bot.ID, Bot: &bot})
	b.NewBotOpen.Set(false)
	if !slices.ContainsFunc(b.Groups.GetUntracked(), func(g protocol.BotGroup) bool { return g.ID == groupID }) {
		b.app.Arrive(from, bot.Name, func() { b.SelectBot(bot.ID) }, nil)
		return
	}
	b.UpdateGroup(groupID, func(g *protocol.BotGroup) { g.MemberBotIDs = append(g.MemberBotIDs, bot.ID) })
}

// SelectBot navigates to a bot's workspace screen and loads its items, suggestions, memory, access rules, connectors, and home timeline.
func (b *BotsState) SelectBot(botID string) {
	if botID != "" && b.detailsBot != botID {
		b.detailsBot = botID
		b.app.Scope.Batch(func() {
			b.Items.Set(nil)
			b.Suggestions.Set(nil)
			b.Memory.Set(nil)
			b.AccessRules.Set(nil)
			b.Connectors.Set(nil)
		})
	}
	b.SelectedGroupID.Set("")
	b.SelectedBotID.Set(botID)
	b.RotatedWebhookSecret.Set(b.unseenSecrets[botID])
	delete(b.unseenSecrets, botID)
	b.app.ActiveNav.Set(NavBotHub)
	if botID != "" {
		b.LoadBotDetails(botID)
		for _, bot := range b.Bots.GetUntracked() {
			if bot.ID == botID && bot.HomeSessionID != "" {
				b.app.LoadTimeline(bot.HomeSessionID)
				break
			}
		}
	}
}

// BotHomeSession returns the live SessionSnapshot for a bot's home session, if present (tracked).
func (b *BotsState) BotHomeSession(bot protocol.Bot) *protocol.SessionSnapshot {
	if bot.HomeSessionID == "" {
		return nil
	}
	return b.app.Session(bot.HomeSessionID)
}

// StopSession aborts a running bot home or worker session turn.
func (b *BotsState) StopSession(sessionID string) { b.app.abortSession(sessionID) }

// BotWorkers returns all worker sessions linked to botID via the kaji.bot_id label (tracked).
func (b *BotsState) BotWorkers(botID string) []protocol.SessionSnapshot {
	if botID == "" {
		return nil
	}
	if b.sessionsIdx != nil {
		return b.sessionsIdx.Get().workersByBot[botID]
	}
	sessions := b.app.Sessions.Get()
	var out []protocol.SessionSnapshot
	for i := range sessions {
		ag := &sessions[i]
		if ag.Archived || ag.Labels == nil {
			continue
		}
		if ag.Labels["kaji.bot_id"] == botID && ag.Labels["kaji.bot_role"] == "worker" {
			out = append(out, *ag)
		}
	}
	return out
}

// SelectGroup navigates to a multi-bot group screen and loads its messages, work items, shared memory, and active timelines.
func (b *BotsState) SelectGroup(groupID string) {
	changed := b.SelectedGroupID.GetUntracked() != groupID
	if snap := b.GroupMemory.GetUntracked(); snap != nil && snap.GroupID != groupID {
		b.GroupMemory.Set(nil)
	}
	// The page shows what these hold, so the ones of the group before go at once and not when this group's arrive.
	if of := b.GroupMessages.GetUntracked(); len(of) > 0 && of[0].GroupID != groupID {
		b.GroupMessages.Set(nil)
	}
	if of := b.GroupItems.GetUntracked(); len(of) > 0 && of[0].GroupID != groupID {
		b.GroupItems.Set(nil)
	}
	b.SelectedBotID.Set("")
	b.SelectedGroupID.Set(groupID)
	if changed {
		b.ActiveGroupTab.Set(BotGroupTabChat)
	}
	b.app.ActiveNav.Set(NavBotHub)
	if groupID != "" {
		b.LoadGroupDetails(groupID)
		for _, g := range b.Groups.GetUntracked() {
			if g.ID == groupID {
				for _, agID := range g.MemberSessions {
					if agID != "" {
						b.app.LoadTimeline(agID)
					}
				}
				break
			}
		}
	}
}

// LoadGroupDetails loads messages, group work items, and shared memory/files for groupID.
func (b *BotsState) LoadGroupDetails(groupID string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	since := b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		msgs, msgErr := cl.ListBotGroupMessages(ctx, groupID, 150)
		items, itemErr := cl.ListBotItems(ctx, protocol.BotItemListRequest{GroupID: groupID, IncludeClosed: true})
		mem, memErr := cl.GetBotGroupMemory(ctx, groupID)
		b.app.Scope.Post(func() {
			if b.SelectedGroupID.GetUntracked() != groupID {
				return
			}
			if msgErr == nil {
				b.GroupMessages.Set(b.groupMessagesAfter(msgs, groupID, since))
			}
			if itemErr == nil {
				b.GroupItems.Set(b.itemsAfter(items, since, func(it protocol.BotItem) bool { return it.GroupID == groupID }))
			}
			if memErr == nil {
				if b.groupMemoryAt[groupID] <= since {
					cp := mem
					b.GroupMemory.Set(&cp)
				}
			} else if snap := b.GroupMemory.GetUntracked(); snap == nil || snap.GroupID != groupID {
				b.app.NotifyError(memErr.Error())
			}
		})
	}()
}

// GroupActiveSessions returns all currently running, initializing, or permission-waiting member sessions in groupID (tracked).
func (b *BotsState) GroupActiveSessions(groupID string) []protocol.SessionSnapshot {
	if groupID == "" {
		return nil
	}
	if b.sessionsIdx != nil {
		return b.sessionsIdx.Get().groupActive[groupID]
	}
	sessions := b.app.Sessions.Get()
	var out []protocol.SessionSnapshot
	for i := range sessions {
		ag := &sessions[i]
		if ag.Archived || ag.Labels == nil {
			continue
		}
		if ag.Labels["kaji.bot_role"] == "group" && ag.Labels["kaji.bot_group_id"] == groupID &&
			(ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing || len(ag.PendingPermissions) > 0) {
			out = append(out, *ag)
		}
	}
	return out
}

// GroupCanStop reports whether a bot of the group is at work, or waits for what it started or for a usage limit to reset (tracked).
func (b *BotsState) GroupCanStop(groupID string) bool {
	if groupID == "" {
		return false
	}
	if b.sessionsIdx != nil {
		return b.sessionsIdx.Get().groupCanStop[groupID]
	}
	sessions := b.app.Sessions.Get()
	for i := range sessions {
		ag := &sessions[i]
		if ag.Archived || ag.Labels == nil {
			continue
		}
		if ag.Labels["kaji.bot_role"] == "group" && ag.Labels["kaji.bot_group_id"] == groupID && sessionIsActivePtr(ag) {
			return true
		}
	}
	return false
}

// IsGroupBotActive reports whether botID currently has a running or permission-waiting turn in groupID (tracked).
func (b *BotsState) IsGroupBotActive(groupID, botID string) bool {
	if groupID == "" || botID == "" {
		return false
	}
	if b.sessionsIdx != nil {
		return b.sessionsIdx.Get().groupBotActive[groupBotKey{groupID: groupID, botID: botID}]
	}
	sessions := b.app.Sessions.Get()
	for i := range sessions {
		ag := &sessions[i]
		if ag.Archived || ag.Labels == nil {
			continue
		}
		if ag.Labels["kaji.bot_id"] == botID &&
			ag.Labels["kaji.bot_role"] == "group" &&
			ag.Labels["kaji.bot_group_id"] == groupID &&
			(ag.Status == protocol.SessionStatusRunning || ag.Status == protocol.SessionStatusInitializing || len(ag.PendingPermissions) > 0) {
			return true
		}
	}
	return false
}

// LoadChats fetches the chats that the bots may write to.
func (b *BotsState) LoadChats() {
	cl := b.app.Client()
	if cl == nil || !cl.ServerInfo().Features.BotChats {
		b.Chats.Set(nil)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		chats, err := cl.ListBotChats(ctx, "")
		b.app.Scope.Post(func() {
			// Another host has other chats.
			if err == nil && b.app.Client() == cl {
				b.Chats.Set(chats)
			}
		})
	}()
}

// HasChatSettings reports whether a chat can have a project and instructions (tracked).
func (b *BotsState) HasChatSettings() bool { return b.app.ServerInfo.Get().Features.BotChatSettings }

// SetChat saves the project and the instructions of a chat or of an inbound connector.
func (b *BotsState) SetChat(req protocol.BotChatSetRequest, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		chat, err := cl.SetBotChat(ctx, req)
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.LoadChats()
			if chat.Kind.Inbound() {
				// Its settings come with the connector.
				b.LoadBotDetails(chat.BotID)
			}
		})
	}()
}

// Refresh fetches bots, groups, and built-in templates from the daemon.
func (b *BotsState) Refresh() {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	// Another daemon can answer for the same computer, as after its data folder was changed, and has bots of its own.
	team := b.app.ActiveHostID.GetUntracked() + "/" + b.app.ServerInfo.GetUntracked().ServerID
	ensure := core.Untracked(b.app.Scope, b.BotSessions) && b.teamHost != team
	// A device that may only read leaves making the primary bot to one that may write, or to itself once it may.
	create := ensure && b.app.ServerInfo.GetUntracked().Access.Allows(protocol.PermWorkspaceWrite)
	seq, since := b.refreshSeq.Add(1), b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		botsList, bErr := cl.ListBots(ctx)
		primary := func(bot protocol.Bot) bool { return bot.IsPrimary }
		var initErr error
		if create && bErr == nil && !slices.ContainsFunc(botsList, primary) {
			if _, initErr = cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true}); initErr == nil {
				botsList, bErr = cl.ListBots(ctx)
			}
		}
		groupsList, gErr := cl.ListBotGroups(ctx)
		tpls, tErr := cl.ListBotTemplates(ctx)
		b.app.Scope.Post(func() {
			if b.refreshSeq.Load() != seq || b.app.Client() != cl {
				return
			}
			b.app.Scope.Batch(func() {
				if initErr != nil {
					b.app.NotifyError(initErr.Error())
				}
				if bErr == nil {
					if ensure && slices.ContainsFunc(botsList, primary) {
						b.teamHost = team
					}
					botsList = b.botsAfter(botsList, since)
					if b.orderAt > since {
						placeBots(botsList, b.order)
					}
					b.Bots.Set(botsList)
				}
				if gErr == nil {
					b.Groups.Set(groupsList)
				}
				if tErr == nil {
					b.Templates.Set(tpls)
				}
				b.app.followStartAgent()
			})
			if id := b.SelectedBotID.GetUntracked(); id != "" {
				b.LoadBotDetails(id)
			} else if gid := b.SelectedGroupID.GetUntracked(); gid != "" {
				b.LoadGroupMessages(gid)
			}
		})
	}()
}

// LoadBotDetails loads items, suggestions, memory snapshot, access rules, and connectors for botID while it is the bot on screen: a change that ends after the user went on to another bot must not call off what is read for that one.
func (b *BotsState) LoadBotDetails(botID string) {
	cl := b.app.Client()
	if cl == nil || botID == "" || b.SelectedBotID.GetUntracked() != botID {
		return
	}
	seq := b.detailsSeq.Add(1)
	since := b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		items, iErr := cl.ListBotItems(ctx, protocol.BotItemListRequest{BotID: botID, IncludeClosed: true})
		sugs, sErr := cl.ListBotSuggestions(ctx, botID, false)
		mem, mErr := cl.GetBotMemory(ctx, botID)
		rules, rErr := cl.ListBotAccessRules(ctx, botID)
		conns, cErr := cl.ListBotConnectors(ctx, botID)
		b.app.Scope.Post(func() {
			if b.SelectedBotID.GetUntracked() != botID || b.detailsSeq.Load() != seq {
				return
			}
			b.app.Scope.Batch(func() {
				if iErr == nil {
					b.Items.Set(b.itemsAfter(items, since, func(it protocol.BotItem) bool { return it.BotID == botID }))
				}
				if sErr == nil {
					b.Suggestions.Set(sugs)
				}
				if mErr == nil && (b.memoryBot != botID || b.memoryAt <= since) {
					cp := mem
					b.Memory.Set(&cp)
				}
				// The editors stay closed until the memory is there, so a page without it says why.
				if snap := b.Memory.GetUntracked(); mErr != nil && (snap == nil || snap.BotID != botID) {
					b.app.NotifyError(mErr.Error())
				}
				if rErr == nil {
					b.AccessRules.Set(rules)
				}
				if cErr == nil {
					b.Connectors.Set(conns)
					if slices.ContainsFunc(conns, func(c protocol.BotConnector) bool { return c.Kind.ChatService() }) {
						b.LoadChats()
					}
				}
			})
		})
	}()
}

// LoadGroupMessages loads recent messages for a bot group.
func (b *BotsState) LoadGroupMessages(groupID string) {
	cl := b.app.Client()
	if cl == nil || groupID == "" {
		return
	}
	since := b.writes.Load()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		msgs, err := cl.ListBotGroupMessages(ctx, groupID, 100)
		b.app.Scope.Post(func() {
			if err == nil && b.SelectedGroupID.GetUntracked() == groupID {
				b.GroupMessages.Set(b.groupMessagesAfter(msgs, groupID, since))
			}
		})
	}()
}

// ApplyBotChanged handles real-time bot.changed broadcast events.
func (b *BotsState) ApplyBotChanged(ev protocol.BotChangedEvent) {
	if !ev.Deleted && ev.Bot == nil {
		return
	}
	b.noteBot(ev)
	list := withBotChanged(b.Bots.GetUntracked(), ev)
	if ev.Deleted {
		b.Bots.Set(list)
		b.app.followStartAgent()
		if b.SelectedBotID.GetUntracked() == ev.BotID {
			b.SelectedBotID.Set("")
		}
		return
	}
	if b.SelectedBotID.GetUntracked() == ev.BotID && b.HasChatServices() {
		// What a chat connector reports, as who was refused, comes with this event.
		b.loadConnectors(ev.BotID)
		b.LoadChats()
	}
	b.Bots.Set(list)
	b.app.followStartAgent()
}

// ApplyItemChanged handles real-time bot.item.changed broadcast events.
func (b *BotsState) ApplyItemChanged(item protocol.BotItem) {
	b.noteItem(item, false)
	if item.Studio != nil {
		b.notifyStudio(item)
		b.noteStudio(item)
	}
	if selGroup := b.SelectedGroupID.GetUntracked(); selGroup != "" && item.GroupID == selGroup {
		glist := append([]protocol.BotItem(nil), b.GroupItems.GetUntracked()...)
		replaced := false
		for i := range glist {
			if glist[i].ID == item.ID {
				glist[i] = item
				replaced = true
				break
			}
		}
		if !replaced {
			glist = append([]protocol.BotItem{item}, glist...)
		}
		b.GroupItems.Set(glist)
	}
	if b.SelectedBotID.GetUntracked() != item.BotID {
		cur := b.Items.GetUntracked()
		if slices.ContainsFunc(cur, func(x protocol.BotItem) bool { return x.ID == item.ID }) {
			list := slices.DeleteFunc(append([]protocol.BotItem(nil), cur...), func(x protocol.BotItem) bool { return x.ID == item.ID })
			b.Items.Set(list)
		}
		return
	}
	list := append([]protocol.BotItem(nil), b.Items.GetUntracked()...)
	replaced := false
	for i := range list {
		if list[i].ID == item.ID {
			list[i] = item
			replaced = true
			break
		}
	}
	if !replaced {
		list = append([]protocol.BotItem{item}, list...)
	}
	b.Items.Set(list)
}

// ApplyGroupChanged handles real-time bot.group.changed broadcast events.
func (b *BotsState) ApplyGroupChanged(ev protocol.BotGroupChangedEvent) {
	if ev.Cleared {
		b.noteGroupClear(ev.GroupID)
	}
	cur := append([]protocol.BotGroup(nil), b.Groups.GetUntracked()...)
	if ev.Deleted {
		cur = slices.DeleteFunc(cur, func(x protocol.BotGroup) bool { return x.ID == ev.GroupID })
		b.Groups.Set(cur)
		if b.SelectedGroupID.GetUntracked() == ev.GroupID {
			b.SelectedGroupID.Set("")
			b.GroupMessages.Set(nil)
		}
		return
	}
	if ev.Group != nil {
		replaced := false
		for i := range cur {
			if cur[i].ID == ev.Group.ID {
				cur[i] = *ev.Group
				replaced = true
				break
			}
		}
		if !replaced {
			cur = append([]protocol.BotGroup{*ev.Group}, cur...)
		}
		b.Groups.Set(cur)
		if b.SelectedGroupID.GetUntracked() == ev.Group.ID {
			if ev.Cleared {
				b.GroupMessages.Set(nil)
			}
			for _, agID := range ev.Group.MemberSessions {
				if agID != "" {
					b.app.LoadTimeline(agID)
				}
			}
		}
	}
}

// ApplyGroupMessage handles real-time bot.group.message broadcast events.
func (b *BotsState) ApplyGroupMessage(msg protocol.BotGroupMessage) {
	b.noteGroupMessage(msg)
	if b.SelectedGroupID.GetUntracked() != msg.GroupID {
		return
	}
	list := append([]protocol.BotGroupMessage(nil), b.GroupMessages.GetUntracked()...)
	for _, existing := range list {
		if existing.ID == msg.ID {
			return
		}
	}
	list = append(list, msg)
	b.GroupMessages.Set(list)
}

// ApplySuggestionChanged handles real-time bot.suggestion.changed broadcast events.
func (b *BotsState) ApplySuggestionChanged(sug protocol.BotSuggestion) {
	if b.SelectedBotID.GetUntracked() != sug.BotID {
		return
	}
	list := append([]protocol.BotSuggestion(nil), b.Suggestions.GetUntracked()...)
	if sug.Status != protocol.BotSuggestionOpen {
		list = slices.DeleteFunc(list, func(x protocol.BotSuggestion) bool { return x.ID == sug.ID })
		b.Suggestions.Set(list)
		return
	}
	replaced := false
	for i := range list {
		if list[i].ID == sug.ID {
			list[i] = sug
			replaced = true
			break
		}
	}
	if !replaced {
		list = append([]protocol.BotSuggestion{sug}, list...)
	}
	b.Suggestions.Set(list)
}

// CreateBot creates a new bot (from scratch or template) and shows it (showNewBot).
func (b *BotsState) CreateBot(req protocol.BotCreateRequest, onDone func(protocol.Bot)) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	group, from := b.joinsGroup(), b.app.Place()
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		created, err := cl.CreateBot(ctx, req)
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showNewBot(created, group, from)
			if onDone != nil {
				onDone(created)
			}
		})
	}()
}

// HasChatServices reports whether the daemon can connect a bot to chat services (tracked).
func (b *BotsState) HasChatServices() bool { return b.app.ServerInfo.Get().Features.ChatBots }

// HasChatService reports whether the daemon can connect a bot to this chat service (tracked).
func (b *BotsState) HasChatService(kind protocol.BotConnectorKind) bool {
	f := b.app.ServerInfo.Get().Features
	return f.ChatBots && (f.ChatApps || !kind.NeedsApp()) && (f.PluginChats || kind != protocol.BotConnectorPlugin)
}

func (b *BotsState) loadConnectors(botID string) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		conns, err := cl.ListBotConnectors(ctx, botID)
		b.app.Scope.Post(func() {
			if err == nil && b.SelectedBotID.GetUntracked() == botID {
				b.Connectors.Set(conns)
			}
		})
	}()
}

// UpdateBot patches a bot's properties.
func (b *BotsState) UpdateBot(req protocol.BotUpdateRequest) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		updated, err := cl.UpdateBot(ctx, req)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: updated.ID, Bot: &updated})
		})
	}()
}

// SetPrimaryBot designates botID as the global primary bot, or clears it when botID is empty.
func (b *BotsState) SetPrimaryBot(botID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		bot, err := cl.SetPrimaryBot(ctx, botID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.app.Client() != cl {
				return
			}
			primaryID := ""
			if bot != nil {
				primaryID = bot.ID
			}
			b.app.mirrorDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.Bots.PrimaryBotID = primaryID })

			list := append([]protocol.Bot(nil), b.Bots.GetUntracked()...)
			for i := range list {
				list[i].IsPrimary = (primaryID != "" && list[i].ID == primaryID)
			}
			b.Bots.Set(list)
			b.app.followStartAgent()
		})
	}()
}

// DeleteBot deletes a bot and refreshes the list.
func (b *BotsState) DeleteBot(botID string, removeFiles bool) {
	cl := b.app.askedClient()
	if cl == nil || botID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBot(ctx, botID, removeFiles)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: botID, Deleted: true})
		})
	}()
}

// Chat sends a prompt to a bot's home session (or starts a fresh session when newChat is true).
func (b *BotsState) Chat(botID, prompt string) {
	b.ChatWithOptions(botID, prompt, false)
}

// ChatWithOptions sends a prompt to a bot's home session with optional fresh-chat reset.
func (b *BotsState) ChatWithOptions(botID, prompt string, newChat bool) {
	cl := b.app.Client()
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return
	}
	unsent := Unsent{Text: prompt, NewChat: newChat}
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		b.app.keepUnsent(UnsentToBot(botID), unsent)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.ChatBot(ctx, protocol.BotChatRequest{
			BotID:   botID,
			Prompt:  prompt,
			NewChat: newChat,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				b.app.keepUnsent(UnsentToBot(botID), unsent)
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			if res.Session.ID != "" {
				b.app.LoadTimeline(res.Session.ID)
				b.app.refreshAll(func() {})
			}
		})
	}()
}

// SpawnWorker delegates coding work from a bot to an isolated git worktree worker session. failed, when set, runs if that did not work.
func (b *BotsState) SpawnWorker(req protocol.BotWorkerSpawnRequest, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return
	}
	b.WorkerBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.SpawnBotWorker(ctx, req)
		b.app.Scope.Post(func() {
			b.WorkerBusy.Set(false)
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			if res.Item != nil {
				b.ApplyItemChanged(*res.Item)
			}
			b.app.refreshAll(func() {})
		})
	}()
}

// SaveSoul updates SOUL.md for the bot.
func (b *BotsState) SaveSoul(botID, content string) {
	cl := b.app.askedClient()
	if cl == nil || !b.memoryShown(botID) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotSoul(ctx, botID, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showMemory(botID, snap)
			b.app.NotifyInfo(locales.BotsSavedSoul(b.app.Scope))
		})
	}()
}

// SaveMemory updates MEMORY.md for the bot.
func (b *BotsState) SaveMemory(botID, content string) {
	cl := b.app.askedClient()
	if cl == nil || !b.memoryShown(botID) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotMemory(ctx, botID, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showMemory(botID, snap)
			b.app.NotifyInfo(locales.BotsSavedMemory(b.app.Scope))
		})
	}()
}

// SaveTopic updates or deletes a memory/<slug>.md file. failed, when set, runs if that did not work.
func (b *BotsState) SaveTopic(botID, slug, content string, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	if strings.TrimSpace(slug) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotMemoryTopic(ctx, botID, slug, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.showMemory(botID, snap)
		})
	}()
}

// SaveSkill updates or deletes a skills/<slug>/SKILL.md file. failed, when set, runs if that did not work.
func (b *BotsState) SaveSkill(botID, slug, content string, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	if strings.TrimSpace(slug) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotSkill(ctx, botID, slug, content)
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.showMemory(botID, snap)
		})
	}()
}

// RunMemoryUpkeep runs a no-tools memory tidy-up pass.
func (b *BotsState) RunMemoryUpkeep(botID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	b.UpkeepBusy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.RunBotMemoryUpkeep(ctx, botID)
		b.app.Scope.Post(func() {
			b.UpkeepBusy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showMemory(botID, res.Snapshot)
			// The daemon's summary is English or the model's diff, so the toast says what happened in the app's language.
			if res.Changed {
				b.app.NotifyInfo(locales.BotsMemoryUpkeepDone(b.app.Scope))
			} else {
				b.app.NotifyInfo(locales.BotsMemoryUpkeepTidy(b.app.Scope))
			}
		})
	}()
}

// UndoMemory restores the previous MEMORY.md snapshot.
func (b *BotsState) UndoMemory(botID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.UndoBotMemory(ctx, botID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showMemory(botID, snap)
			b.app.NotifyInfo(locales.BotsRestoredMemory(b.app.Scope))
		})
	}()
}

// UpsertItem creates or updates a bot work item. failed, when set, runs if that did not work.
func (b *BotsState) UpsertItem(item protocol.BotItem, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	go func() {
		timeout := 10 * time.Second
		if item.Studio != nil {
			timeout = 40 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		saved, err := cl.UpsertBotItem(ctx, item)
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.ApplyItemChanged(saved)
			b.Refresh()
		})
	}()
}

// ReplyItem answers a Needs You item and wakes the bot.
func (b *BotsState) ReplyItem(itemID, reply string) {
	cl := b.app.Client()
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return
	}
	keep := func() {
		// A suggested reply is still there to press again.
		for _, list := range [][]protocol.BotItem{b.Items.GetUntracked(), b.GroupItems.GetUntracked(), b.StudioItems.GetUntracked()} {
			for _, it := range list {
				if it.ID == itemID && slices.Contains(it.SuggestedReplies, reply) {
					return
				}
			}
		}
		b.app.keepUnsent(UnsentToItem(itemID), Unsent{Text: reply})
	}
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		keep()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.ReplyBotItem(ctx, protocol.BotItemReplyRequest{ItemID: itemID, Reply: reply})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				keep()
				return
			}
			b.ApplyItemChanged(saved)
			b.Refresh()
		})
	}()
}

// ReassignItem hands an item to the owner or another bot.
func (b *BotsState) ReassignItem(itemID, assigneeType, assigneeID, note string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		saved, err := cl.ReassignBotItem(ctx, protocol.BotItemReassignRequest{
			ItemID:       itemID,
			AssigneeType: assigneeType,
			AssigneeID:   assigneeID,
			Note:         note,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyItemChanged(saved)
			b.Refresh()
		})
	}()
}

// DeleteItem deletes a work item.
func (b *BotsState) DeleteItem(itemID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBotItem(ctx, itemID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.noteItem(protocol.BotItem{ID: itemID}, true)
			for _, list := range []*core.Signal[[]protocol.BotItem]{b.Items, b.GroupItems, b.StudioItems} {
				list.Set(slices.DeleteFunc(slices.Clone(list.GetUntracked()), func(x protocol.BotItem) bool { return x.ID == itemID }))
			}
			b.Refresh()
		})
	}()
}

// LookAroundRunning reports whether botID's Look Around pass is still running (tracked).
func (b *BotsState) LookAroundRunning(botID string) bool {
	return botID != "" && slices.Contains(b.LookAroundBotIDs.Get(), botID)
}

// RunLookAround triggers a read-only Look Around pass.
func (b *BotsState) RunLookAround(botID string) {
	cl := b.app.askedClient()
	if cl == nil || slices.Contains(b.LookAroundBotIDs.GetUntracked(), botID) {
		return
	}
	b.LookAroundBotIDs.Set(append(slices.Clone(b.LookAroundBotIDs.GetUntracked()), botID))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		res, err := cl.RunBotLookAround(ctx, botID)
		b.app.Scope.Post(func() {
			b.LookAroundBotIDs.Set(slices.DeleteFunc(slices.Clone(b.LookAroundBotIDs.GetUntracked()), func(id string) bool { return id == botID }))
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(botID)
			b.app.NotifyInfo(locales.BotsLookAroundDone(b.app.Scope, strconv.Itoa(res.NewSuggestions), strconv.Itoa(len(res.Suggestions))))
		})
	}()
}

// AcceptSuggestion turns an open suggestion into an active work item.
func (b *BotsState) AcceptSuggestion(suggestionID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		item, err := cl.AcceptBotSuggestion(ctx, suggestionID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyItemChanged(item)
			if id := b.SelectedBotID.GetUntracked(); id != "" {
				b.LoadBotDetails(id)
			}
			b.Refresh()
		})
	}()
}

// DismissSuggestion dismisses a Look Around suggestion.
func (b *BotsState) DismissSuggestion(suggestionID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		sug, err := cl.DismissBotSuggestion(ctx, suggestionID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplySuggestionChanged(sug)
		})
	}()
}

// groupEdits are the edits of one group that wait for the one on its way to the host of client.
type groupEdits struct {
	client  *client.Client
	waiting []func(*protocol.BotGroup)
}

// UpdateGroup edits the settings or members of a group in place without resetting UI state. The host takes a whole group, so edits go to it one at a time, each on what the one before left: two quick ones would undo each other. An edit may run later, when another group shows.
func (b *BotsState) UpdateGroup(groupID string, edit func(*protocol.BotGroup)) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	if q := b.groupEdits[groupID]; q != nil && q.client == cl {
		q.waiting = append(q.waiting, edit)
		return
	}
	if b.groupEdits == nil {
		b.groupEdits = map[string]*groupEdits{}
	}
	b.groupEdits[groupID] = &groupEdits{client: cl, waiting: []func(*protocol.BotGroup){edit}}
	b.sendGroupEdit(groupID)
}

// sendGroupEdit sends the next edit of a group, and the one after it once the host has answered.
func (b *BotsState) sendGroupEdit(groupID string) {
	q, groups := b.groupEdits[groupID], b.Groups.GetUntracked()
	i := slices.IndexFunc(groups, func(g protocol.BotGroup) bool { return g.ID == groupID })
	if i < 0 || len(q.waiting) == 0 || b.app.Client() != q.client {
		delete(b.groupEdits, groupID)
		return
	}
	g := groups[i]
	g.MemberBotIDs = slices.Clone(g.MemberBotIDs)
	q.waiting[0](&g)
	q.waiting = q.waiting[1:]
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := q.client.UpsertBotGroup(ctx, g)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
			} else if b.app.Client() == q.client {
				b.ApplyGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Group: &saved})
			}
			if b.groupEdits[groupID] == q {
				b.sendGroupEdit(groupID)
			}
		})
	}()
}

// SaveGroupMemory replaces a group's shared SHARED_MEMORY.md and refreshes the snapshot.
func (b *BotsState) SaveGroupMemory(groupID, content string) {
	cl := b.app.askedClient()
	if cl == nil || groupID == "" {
		return
	}
	// As with a bot's memory, the editor holds nothing of the group until its memory is loaded.
	if snap := b.GroupMemory.GetUntracked(); snap == nil || snap.GroupID != groupID {
		b.LoadGroupDetails(groupID)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.SetBotGroupMemory(ctx, protocol.BotGroupMemoryUpdateRequest{
			GroupID: groupID,
			Content: content,
			Mode:    "replace",
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showGroupMemory(groupID, snap)
		})
	}()
}

// WriteGroupFile writes a shared document inside a group's workspace folder. failed, when set, runs if that did not work.
func (b *BotsState) WriteGroupFile(groupID, name, content string, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	if groupID == "" || strings.TrimSpace(name) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.WriteBotGroupFile(ctx, protocol.BotGroupFileWriteRequest{
			GroupID: groupID,
			Name:    name,
			Content: content,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.showGroupMemory(groupID, snap)
		})
	}()
}

// DeleteGroupFile removes a shared document from a group's workspace folder.
func (b *BotsState) DeleteGroupFile(groupID, name string) {
	cl := b.app.askedClient()
	if cl == nil || groupID == "" || strings.TrimSpace(name) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		snap, err := cl.DeleteBotGroupFile(ctx, protocol.BotGroupFileDeleteRequest{
			GroupID: groupID,
			Name:    name,
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.showGroupMemory(groupID, snap)
		})
	}()
}

// CreateGroup creates or updates a bot group and navigates to it. onDone runs once it is saved.
func (b *BotsState) CreateGroup(g protocol.BotGroup, onDone func()) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	from := b.app.Place()
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.UpsertBotGroup(ctx, g)
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if !from.On(b.app) {
				b.app.offer(from, saved.Name, nil, nil)
				return
			}
			list := append([]protocol.BotGroup(nil), b.Groups.GetUntracked()...)
			replaced := false
			for i := range list {
				if list[i].ID == saved.ID {
					list[i] = saved
					replaced = true
					break
				}
			}
			if !replaced {
				list = append(list, saved)
			}
			b.Groups.Set(list)
			b.NewBotGroupOpen.Set(false)
			b.app.Arrive(from, saved.Name, func() { b.SelectGroup(saved.ID) }, nil)
			onDone()
		})
	}()
}

// DeleteGroup removes a bot group.
func (b *BotsState) DeleteGroup(groupID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBotGroup(ctx, groupID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			list := slices.DeleteFunc(append([]protocol.BotGroup(nil), b.Groups.GetUntracked()...), func(x protocol.BotGroup) bool { return x.ID == groupID })
			b.Groups.Set(list)
			if b.SelectedGroupID.GetUntracked() == groupID {
				b.SelectedGroupID.Set("")
			}
		})
	}()
}

// SendGroupMessage posts a message in a bot group and wakes targeted member bots.
func (b *BotsState) SendGroupMessage(groupID, content, replyToID string) {
	cl := b.app.Client()
	content = strings.TrimSpace(content)
	if content == "" {
		return
	}
	unsent := Unsent{Text: content, ReplyToID: replyToID}
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		b.app.keepUnsent(UnsentToGroup(groupID), unsent)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.SendBotGroupMessage(ctx, protocol.BotGroupSendRequest{
			GroupID:   groupID,
			Content:   content,
			ReplyToID: strings.TrimSpace(replyToID),
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				b.app.keepUnsent(UnsentToGroup(groupID), unsent)
				return
			}
			b.ApplyGroupMessage(res.Message)
			for _, agID := range res.SessionIDs {
				if agID != "" {
					b.app.LoadTimeline(agID)
				}
			}
		})
	}()
}

// StopGroup aborts all active member bot turns and pending handoffs in a group.
func (b *BotsState) StopGroup(groupID string) {
	cl := b.app.askedClient()
	if cl == nil || groupID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.StopBotGroup(ctx, groupID); err != nil {
			b.app.Scope.Post(func() { b.app.NotifyError(err.Error()) })
		}
	}()
}

// ClearGroup resets a bot group's shared transcript and member group sessions.
func (b *BotsState) ClearGroup(groupID string) {
	cl := b.app.askedClient()
	if cl == nil || groupID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		saved, err := cl.ClearBotGroupMessages(ctx, groupID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyGroupChanged(protocol.BotGroupChangedEvent{GroupID: saved.ID, Cleared: true, Group: &saved})
		})
	}()
}

// ContinueWithBot transfers recent group chat context into a 1-on-1 chat with one member bot and navigates there.
func (b *BotsState) ContinueWithBot(groupID, botID, prompt string) {
	cl := b.app.askedClient()
	if cl == nil || groupID == "" || botID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		res, err := cl.ContinueBotGroupWithBot(ctx, protocol.BotGroupContinueRequest{
			GroupID: groupID,
			BotID:   botID,
			Prompt:  strings.TrimSpace(prompt),
		})
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ApplyBotChanged(protocol.BotChangedEvent{BotID: res.Bot.ID, Bot: &res.Bot})
			b.ActiveTab.Set(BotTabMessages)
			b.SelectBot(res.Bot.ID)
			if res.Session.ID != "" {
				b.app.LoadTimeline(res.Session.ID)
			}
		})
	}()
}

// AddAccessRule adds a Who Can Ask allowlist rule. failed, when set, runs if that did not work.
func (b *BotsState) AddAccessRule(rule protocol.BotAccessRule, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.AddBotAccessRule(ctx, rule)
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.LoadBotDetails(rule.BotID)
		})
	}()
}

// RemoveAccessRule deletes one Who Can Ask rule.
func (b *BotsState) RemoveAccessRule(botID, ruleID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.RemoveBotAccessRule(ctx, ruleID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(botID)
		})
	}()
}

// KeepOnlyMe clears all external Who Can Ask rules for a bot.
func (b *BotsState) KeepOnlyMe(botID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.KeepBotOwnerOnly(ctx, botID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.SelectedBotID.GetUntracked() == botID {
				b.AccessRules.Set(nil)
				// A load that read the rules before would bring them back.
				b.LoadBotDetails(botID)
			}
		})
	}()
}

// refused says why the host did not do what it was asked, and runs failed when it is set.
func (b *BotsState) refused(why string, failed func()) {
	if failed != nil {
		failed()
	}
	b.app.NotifyError(why)
}

// UpsertConnector creates or updates a bot connector. failed, when set, runs on the graph goroutine if the daemon refused it.
func (b *BotsState) UpsertConnector(conn protocol.BotConnector, failed func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), failed)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.UpsertBotConnector(ctx, conn)
		b.app.Scope.Post(func() {
			if err != nil {
				b.refused(err.Error(), failed)
				return
			}
			b.LoadBotDetails(conn.BotID)
		})
	}()
}

// ScanConnector has Feishu make an app for the bot of conn. shown gets the page on which the user confirms it and for how many minutes, and over runs when it is decided, with whether the connector is there now. Both run on the graph goroutine, and neither after stop.
func (b *BotsState) ScanConnector(conn protocol.BotConnector, shown func(page string, minutes int), over func(added bool)) (stop func()) {
	cl := b.app.Client()
	if cl == nil {
		b.refused(locales.DaemonNotConnected(b.app.Scope), func() { over(false) })
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	post := func(do func()) {
		b.app.Scope.Post(func() {
			if ctx.Err() == nil {
				do()
			}
		})
	}
	go func() {
		starting, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		scan, err := cl.StartBotConnectorScan(starting, conn)
		if err != nil {
			post(func() { b.refused(err.Error(), func() { over(false) }) })
			return
		}
		post(func() { shown(scan.URL, scan.ExpiresIn/60) })
		waiting, done := context.WithTimeout(ctx, time.Duration(scan.ExpiresIn)*time.Second+30*time.Second)
		defer done()
		var res protocol.BotConnectorScanFinishResponse
		for {
			if res, err = cl.FinishBotConnectorScan(waiting, scan.ID, false); !errors.Is(err, client.ErrConnectionLost) {
				break
			}
			// A phone leaves Kaji to confirm in Feishu, and may lose its connection there. The host goes on without it.
			for cl = nil; cl == nil && waiting.Err() == nil; cl = b.app.Client() {
				select {
				case <-waiting.Done():
				case <-time.After(time.Second):
				}
			}
			if cl == nil {
				break
			}
		}
		if ctx.Err() != nil {
			if cl != nil {
				stopping, done := context.WithTimeout(context.Background(), 10*time.Second)
				defer done()
				_, _ = cl.FinishBotConnectorScan(stopping, scan.ID, true)
			}
			return
		}
		post(func() {
			why := ""
			switch {
			case err != nil:
				why = err.Error()
			case res.Problem == protocol.BotConnectorScanDenied:
				why = locales.BotsScanDenied(b.app.Scope)
			case res.Connector == nil:
				why = locales.BotsScanExpired(b.app.Scope)
			default:
				b.LoadBotDetails(conn.BotID)
				over(true)
				return
			}
			b.refused(why, func() { over(false) })
		})
	}()
	return cancel
}

// RotateConnectorKey rotates a webhook connector's signing key and surfaces the secret once, on the page of botID.
func (b *BotsState) RotateConnectorKey(botID, connectorID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.RotateBotConnectorKey(ctx, connectorID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			if b.SelectedBotID.GetUntracked() != botID {
				if b.unseenSecrets == nil {
					b.unseenSecrets = map[string]string{}
				}
				b.unseenSecrets[botID] = res.WebhookSecret
				return
			}
			b.RotatedWebhookSecret.Set(res.WebhookSecret)
			b.LoadBotDetails(botID)
		})
	}()
}

// DeleteConnector deletes a bot connector.
func (b *BotsState) DeleteConnector(botID, connectorID string) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteBotConnector(ctx, connectorID)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.LoadBotDetails(botID)
		})
	}()
}

// ScanImport inspects a local folder read-only and stores the plan preview.
func (b *BotsState) ScanImport(dir, reply string) {
	cl := b.app.askedClient()
	if cl == nil || strings.TrimSpace(dir) == "" {
		return
	}
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		plan, err := cl.ScanBotImport(ctx, protocol.BotImportScanRequest{SourceDir: strings.TrimSpace(dir), PastedReply: reply})
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			cp := plan
			b.ImportPlan.Set(&cp)
		})
	}()
}

// ApplyImport imports a scanned bot with all schedules paused and shows it (showNewBot).
func (b *BotsState) ApplyImport(req protocol.BotImportApplyRequest) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	group, from := b.joinsGroup(), b.app.Place()
	b.Busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		res, err := cl.ApplyBotImport(ctx, req)
		b.app.Scope.Post(func() {
			b.Busy.Set(false)
			if err != nil {
				b.app.NotifyError(err.Error())
				return
			}
			b.ImportPlan.Set(nil)
			b.showNewBot(res.Bot, group, from)
		})
	}()
}

// SaveBotsConfig persists daemon-wide Orca Bots settings.
func (b *BotsState) SaveBotsConfig(update func(*protocol.BotsConfig)) {
	cl := b.app.askedClient()
	if cl == nil {
		return
	}
	b.app.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { update(&cfg.Bots) }, func(saved protocol.DaemonConfig) {
		if saved.Bots.Disabled && b.app.ActiveNav.GetUntracked() == NavBotHub {
			b.app.ActiveNav.Set(NavHome)
		}
	})
}
