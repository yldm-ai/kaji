//go:build !js

package store

import (
	"database/sql"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// wsTitleMeta stores the workspace fields needed by agent search title indexing.
type wsTitleMeta struct {
	title  string
	branch string
}

// agentIndexMeta stores the immutable/index-relevant fields of an agent so
// hot write paths (SaveAgent, indexTimelineRow) avoid redundant lookups.
type agentIndexMeta struct {
	workspaceID string
	cwd         string
	searchTitle string
	hasTitle    bool
}

// storeCache holds in-memory read caches and sequence watermarks for Store.
// Every mutating Store method updates or invalidates affected entries before
// releasing s.mu. Read paths acquire mu.RLock without blocking SQLite writers.
// A read path queries SQLite without s.mu, so a write can commit between its query and its fill. It takes the generation the getter returned on the miss and hands it to the fill, which drops a record read before the last write.
type storeCache struct {
	mu sync.RWMutex

	// Parsed project caches (deep-cloned on read via cloneProject; invalidated on save/delete).
	projectGen            uint64
	projectsByID          map[string]protocol.Project
	projectsByPath        map[string]protocol.Project
	projectNameByID       map[string]string
	projectListValid      bool
	projectList           []protocol.Project
	projectListUnreadable []UnreadableRow

	// Session PR refs cache keyed by sessionID (bounded; caches empty lists too; invalidated on Save/Delete).
	prRefsGen       uint64
	prRefsBySession map[string][]protocol.SessionPRRef

	// Stored rules cache (invalidated on SaveRule and DeleteProject).
	rulesGen   uint64
	rulesValid bool
	rules      []protocol.StoredRule

	// Knowledge entries caches (invalidated on SetKnowledge and DeleteKnowledge).
	knowledgeGen         uint64
	knowledgeActiveValid bool
	knowledgeActive      []cachedKnowledgeSummary
	knowledgeByID        map[string]protocol.KnowledgeEntry

	// Parsed workspace caches (deep-cloned on read via cloneWorkspace; invalidated on any workspace write/delete).
	workspacesParsed       map[string]protocol.Workspace
	wsProjectID            map[string]string
	wsListGen              uint64
	wsListActiveValid      bool
	wsListActive           []protocol.Workspace
	wsListActiveUnreadable []UnreadableRow
	wsActiveDirs           map[string]struct{}  // lazily built from wsListActive on first lookup
	wsActiveBaseByCwd      map[string]string    // lazily built from wsListActive on first lookup
	wsActiveBases          []workspaceBaseEntry // lazily built from wsListActive on first lookup
	wsActiveBasesBuilt     bool
	wsListAllValid         bool
	wsListAll              []protocol.Workspace
	wsListAllUnreadable    []UnreadableRow

	// Parsed session caches (deep-cloned on read when flat; raw JSON fallback for complex fields).
	agentsByID        map[string]cachedAgent
	agentListGen      uint64
	agentLists        map[agentListKey]cachedAgentList
	sessionUsageGen   uint64
	sessionUsageValid bool
	sessionUsage      map[string]SessionUsageSummary

	// Lightweight metadata caches for indexing fast paths.
	wsMeta    map[string]wsTitleMeta
	agentMeta map[string]agentIndexMeta

	// Per-agent timeline sequence watermarks.
	timelineMaxSeq  map[string]int64 // MAX(seq) including retired
	timelineHeadSeq map[string]int64 // MAX(seq) where retired = 0

	// Bounded per-agent decoded timeline page & prompt caches (invalidated on any timeline mutation for agentID).
	timelineGen         map[string]uint64
	timelinePages       map[timelinePageKey]cachedTimelinePage
	timelineCachedRow   int
	timelinePrompts     map[string][]protocol.TimelineRow
	timelineRetiredSeqs map[retiredSeqsKey][]int64
	timelineRowMeta     map[timelineRowKey]timelineRowMeta

	// Bounded SearchText query cache (invalidated on any session_search_text mutation).
	searchGen   uint64
	searchCache map[uint64]cachedSearchResult

	// Bounded SessionFiles query cache (invalidated on any session_files mutation).
	sessionFilesGen   uint64
	sessionFilesCache map[uint64]cachedSessionFilesResult

	// Per-(parent, subagent) max sequence watermark.
	subagentMaxSeq map[[2]string]int64
	subagentGen    uint64

	// Per-bot max bot_items.number watermark.
	botItemMaxNum map[string]int

	// Authenticated principal cache keyed by raw credential string (bounded), plus ID and list caches.
	credPrincipals     map[string]protocol.AccessPrincipal
	principalsByID     map[string]protocol.AccessPrincipal
	principalListValid bool
	principalList      []protocol.AccessPrincipal
	credGen            uint64

	// Schedules cache (parsed, deep-cloned on read; invalidated on SaveSchedule/DeleteSchedule).
	scheduleGen       uint64
	schedulesParsed   map[string]protocol.Schedule
	scheduleListValid bool
	scheduleList      []protocol.Schedule

	// Workflows cache (parsed when linear, raw JSON for state-machine specs; invalidated on SaveWorkflow/DeleteWorkflow).
	workflowGen       uint64
	workflowsByID     map[string]cachedWorkflow
	workflowListValid bool
	workflowList      []cachedWorkflow

	// Boards & board cards parsed caches (invalidated on board/card writes and deletes).
	boardGen            uint64
	boardsByID          map[string]protocol.Board
	boardLists          map[string][]protocol.Board
	boardCardGen        uint64
	boardCardsByID      map[string]protocol.BoardCard
	boardCardsByBoard   map[string][]protocol.BoardCard
	boardCardsBySession map[string][]protocol.BoardCard

	// Bots, bot counts, bot items, and bot suggestions caches.
	botGen        uint64
	botCountGen   uint64
	botsByID      map[string]protocol.Bot
	botIDByHandle map[string]string
	botCountsByID map[string]botCounts
	botListValid  bool
	botList       []protocol.Bot
	botItemGen    uint64
	botItemsByID  map[string]cachedBotItem
	botItemLists  map[protocol.BotItemListRequest][]cachedBotItem
	botSugGen     uint64
	botSugByID    map[string]protocol.BotSuggestion
	botSugLists   map[botSugListKey][]protocol.BotSuggestion
	botAccessGen  uint64
	botAccessList map[string][]protocol.BotAccessRule
	botConnGen    uint64
	botConnsByID  map[string]cachedBotConnector
	botConnsByBot map[string][]protocol.BotConnector
	botChatGen    uint64
	botChatsByID  map[string]cachedBotChat
	botChatsList  map[botChatListKey][]BotChat

	// Plugins raw JSON cache (invalidated on SavePlugin/DeletePlugin).
	pluginGen       uint64
	pluginsByID     map[string][]byte
	pluginListValid bool
	pluginListRaw   [][]byte

	// Usage records caches (invalidated/updated on SaveUsageRecord).
	usageGen          uint64
	usageMinValid     bool
	usageMinHasRow    bool
	usageMinEnded     int64
	usageTokensValid  bool
	usageTokens       map[string]protocol.SessionUsage
	usageHistoryCache map[uint64]cachedUsageHistory
	usageLogValid     bool
	usageLogOverflow  bool
	usageLog          []compactUsageRec
	usageIntern       []string
	usageInternMap    map[string]uint32

	// Secrets cache keyed by (scope, scopeID); invalidated on UpsertSecret/DeleteSecret and DeleteProject/DeleteWorkspace.
	secretsGen     uint64
	secretsByScope map[secretScopeKey][]SecretRow

	// Shared MCP servers cache keyed by (scope, scopeID); invalidated on Save/Delete and DeleteProject.
	mcpServersGen     uint64
	mcpServersByScope map[mcpScopeKey][]protocol.SharedMcpServer

	// Settled rules cache keyed by (scopeID, rule); invalidated by scope on project/workspace/session delete.
	settledRulesGen uint64
	settledRules    map[settledRuleKey]bool

	// Cloud nodes parsed cache (invalidated on SaveCloudNode/DeleteCloudNode).
	cloudNodesGen   uint64
	cloudNodesValid bool
	cloudNodes      []CloudNodeRecord

	// Control tasks cache (invalidated on SaveControlTask/DeleteControlTask).
	controlTasksGen   uint64
	controlTasksValid bool
	controlTasks      []cachedControlTask

	// Saved prompts cache (cloned on read; invalidated on SaveSavedPrompt/DeleteSavedPrompt).
	savedPromptsGen   uint64
	savedPromptsValid bool
	savedPrompts      []protocol.SavedPrompt

	// Review notes cache (invalidated on SaveReviewNote/DeleteReviewNotes/DeleteWorkspace).
	reviewNotesGen  uint64
	reviewNotesByID map[string]protocol.ReviewNote
	reviewNotesByWS map[string][]protocol.ReviewNote

	// Session launch config cache (deep-cloned on read; invalidated on Save/DeleteSessionLaunchConfig).
	launchCfgGen        uint64
	launchCfgsBySession map[string]cachedLaunchConfig

	// Workspace labels cache (cloned on read; invalidated on SaveLabel/DeleteLabel).
	labelsGen   uint64
	labelsValid bool
	labels      []protocol.WorkspaceLabel

	// Session profiles cache (cloned on read when ProviderOptions is empty, raw JSON fallback otherwise).
	profilesGen   uint64
	profilesValid bool
	profiles      []cachedProfile

	// Plugin settings cache keyed by pluginID (stores raw JSON bytes for full map[string]any isolation).
	pluginSettingsGen  uint64
	pluginSettingsByID map[string][]byte

	// Fleet members cache (maps.Clone on read; invalidated on Merge/Join/SetControl/Leave).
	fleetMembersGen   uint64
	fleetMembersValid bool
	fleetMembers      map[string]protocol.FleetMember

	// Connected hosts cache (cloned on read; invalidated on Save/Update/Delete).
	connectedHostsGen   uint64
	connectedHostsValid bool
	connectedHosts      []protocol.ConnectedHost

	// Incremental task records cache keyed by serverID -> taskID.
	taskRecordsGen      uint64
	taskRecordsValid    bool
	taskRecordsByServer map[string]map[string]cachedTaskRecord
	taskRecordsMaxRev   map[string]int64
}

type cachedTaskRecord struct {
	rec protocol.TaskRecord
	rev int64
}

type cachedProfile struct {
	p      protocol.SessionProfile
	raw    []byte
	hasRaw bool
}

type cachedLaunchConfig struct {
	cfg   SessionLaunchConfig
	found bool
}

type retiredSeqsKey struct {
	sessionID string
	epoch     int
}

type cachedUsageHistory struct {
	queryKey string
	history  protocol.UsageHistory
}

type compactUsageRec struct {
	endedAt    int64
	inTok      int64
	cachedTok  int64
	outTok     int64
	costUSD    float64
	unknown    bool
	provID     uint16
	modelID    uint16
	projID     uint16
	projNameID uint16
	workdirID  uint16
}

type secretScopeKey struct {
	scope   string
	scopeID string
}

type mcpScopeKey struct {
	scope   protocol.SecretScope
	scopeID string
}

type settledRuleKey struct {
	scopeID string
	rule    string
}

type cachedControlTask struct {
	task   ControlTask
	raw    []byte
	hasRaw bool
}

type workspaceBaseEntry struct {
	cwd        string
	baseBranch string
}

type cachedWorkflow struct {
	wf     protocol.WorkflowSpec
	raw    []byte // set for state-machine workflows so callers get fresh JSON-unmarshaled copies
	hasRaw bool
}

type botCounts struct {
	needsYou        int
	openItems       int
	openSuggestions int
}

type cachedBotItem struct {
	item   protocol.BotItem
	raw    []byte // set when Studio != nil so callers get fresh JSON-unmarshaled copies
	hasRaw bool
}

type botSugListKey struct {
	botID           string
	includeResolved bool
}

type cachedBotConnector struct {
	conn   protocol.BotConnector
	secret string
	found  bool
}

type cachedBotChat struct {
	chat  BotChat
	found bool
}

type botChatListKey struct {
	connectorID string
	limit       int
}

func newStoreCache() *storeCache {
	return &storeCache{
		projectsByID:        make(map[string]protocol.Project),
		projectsByPath:      make(map[string]protocol.Project),
		projectNameByID:     make(map[string]string),
		prRefsBySession:     make(map[string][]protocol.SessionPRRef),
		workspacesParsed:    make(map[string]protocol.Workspace),
		wsProjectID:         make(map[string]string),
		agentsByID:          make(map[string]cachedAgent),
		agentLists:          make(map[agentListKey]cachedAgentList),
		wsMeta:              make(map[string]wsTitleMeta),
		agentMeta:           make(map[string]agentIndexMeta),
		timelineMaxSeq:      make(map[string]int64),
		timelineHeadSeq:     make(map[string]int64),
		timelineGen:         make(map[string]uint64),
		timelinePages:       make(map[timelinePageKey]cachedTimelinePage),
		timelinePrompts:     make(map[string][]protocol.TimelineRow),
		timelineRetiredSeqs: make(map[retiredSeqsKey][]int64),
		timelineRowMeta:     make(map[timelineRowKey]timelineRowMeta),
		searchCache:         make(map[uint64]cachedSearchResult),
		sessionFilesCache:   make(map[uint64]cachedSessionFilesResult),
		subagentMaxSeq:      make(map[[2]string]int64),
		botItemMaxNum:       make(map[string]int),
		credPrincipals:      make(map[string]protocol.AccessPrincipal),
		principalsByID:      make(map[string]protocol.AccessPrincipal),
		schedulesParsed:     make(map[string]protocol.Schedule),
		workflowsByID:       make(map[string]cachedWorkflow),
		boardsByID:          make(map[string]protocol.Board),
		boardLists:          make(map[string][]protocol.Board),
		boardCardsByID:      make(map[string]protocol.BoardCard),
		boardCardsByBoard:   make(map[string][]protocol.BoardCard),
		boardCardsBySession: make(map[string][]protocol.BoardCard),
		botsByID:            make(map[string]protocol.Bot),
		botIDByHandle:       make(map[string]string),
		botCountsByID:       make(map[string]botCounts),
		botItemsByID:        make(map[string]cachedBotItem),
		botItemLists:        make(map[protocol.BotItemListRequest][]cachedBotItem),
		botSugByID:          make(map[string]protocol.BotSuggestion),
		botSugLists:         make(map[botSugListKey][]protocol.BotSuggestion),
		botAccessList:       make(map[string][]protocol.BotAccessRule),
		botConnsByID:        make(map[string]cachedBotConnector),
		botConnsByBot:       make(map[string][]protocol.BotConnector),
		botChatsByID:        make(map[string]cachedBotChat),
		botChatsList:        make(map[botChatListKey][]BotChat),
		pluginsByID:         make(map[string][]byte),
		usageHistoryCache:   make(map[uint64]cachedUsageHistory),
		mcpServersByScope:   make(map[mcpScopeKey][]protocol.SharedMcpServer),
		settledRules:        make(map[settledRuleKey]bool),
		secretsByScope:      make(map[secretScopeKey][]SecretRow),
		reviewNotesByID:     make(map[string]protocol.ReviewNote),
		reviewNotesByWS:     make(map[string][]protocol.ReviewNote),
		launchCfgsBySession: make(map[string]cachedLaunchConfig),
		pluginSettingsByID:  make(map[string][]byte),
	}
}

type timelinePageKey struct {
	agentID  string
	cursor   int64
	limit    int
	flag     bool // includeRetired for FetchTimeline; wholeTurns for FetchTimelineBefore
	isBefore bool
}

type cachedTimelinePage struct {
	rows    []protocol.TimelineRow
	hasMore bool
}

type cachedSearchResult struct {
	queryKey string
	hits     []SearchHit
	hasMore  bool
}

type cachedSessionFilesResult struct {
	queryKey string
	files    []protocol.SessionFileTouch
}

type timelineRowKey struct {
	sessionID string
	seq       int64
}

type timelineRowMeta struct {
	ts          int64
	retired     bool
	itemType    string
	turnID      string
	itemID      string
	searchKind  string
	searchText  string
	hadToolFile bool
}

const (
	maxTimelineCachedPages = 64
	maxTimelineCachedRows  = 4096
	maxTimelineRowMeta     = 256
	maxSearchCacheEntries  = 64
	maxSessionFilesEntries = 64
)

func cloneAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return cloneAnyMap(t)
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = cloneAny(e)
		}
		return out
	default:
		return v
	}
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAny(v)
	}
	return out
}

func timelineRowsCacheable(rows []protocol.TimelineRow) bool {
	for i := range rows {
		if rows[i].Item.Restack != nil {
			return false
		}
	}
	return true
}

func cloneTimelineRows(src []protocol.TimelineRow) []protocol.TimelineRow {
	if src == nil {
		return nil
	}
	out := make([]protocol.TimelineRow, len(src))
	copy(out, src)
	nDetails := 0
	nExitCodes := 0
	for i := range out {
		if d := out[i].Item.Detail; d != nil {
			nDetails++
			if d.ExitCode != nil {
				nExitCodes++
			}
		}
	}
	var details []protocol.ToolCallDetail
	if nDetails > 0 {
		details = make([]protocol.ToolCallDetail, nDetails)
	}
	var exitCodes []int
	if nExitCodes > 0 {
		exitCodes = make([]int, nExitCodes)
	}
	di := 0
	ei := 0
	for i := range out {
		it := &out[i].Item
		if it.Detail != nil {
			details[di] = *it.Detail
			if details[di].ExitCode != nil {
				exitCodes[ei] = *details[di].ExitCode
				details[di].ExitCode = &exitCodes[ei]
				ei++
			}
			if details[di].RawInput != nil {
				details[di].RawInput = cloneAnyMap(details[di].RawInput)
			}
			details[di].Pictures = slices.Clone(details[di].Pictures)
			if w := details[di].Writing; w != nil {
				cp := *w
				details[di].Writing = &cp
			}
			it.Detail = &details[di]
			di++
		}
		if it.Attachments != nil {
			it.Attachments = slices.Clone(it.Attachments)
		}
		if it.Todos != nil {
			it.Todos = slices.Clone(it.Todos)
		}
		if it.Stall != nil {
			cp := *it.Stall
			if cp.InFlightTools != nil {
				cp.InFlightTools = slices.Clone(cp.InFlightTools)
			}
			it.Stall = &cp
		}
		if it.Repeat != nil {
			cp := *it.Repeat
			it.Repeat = &cp
		}
		if it.Retry != nil {
			cp := *it.Retry
			it.Retry = &cp
		}
		if it.Handover != nil {
			cp := *it.Handover
			it.Handover = &cp
		}
		if it.Asked != nil {
			cp := *it.Asked
			cp.Items = slices.Clone(cp.Items)
			for j := range cp.Items {
				cp.Items[j].Options = slices.Clone(cp.Items[j].Options)
			}
			it.Asked = &cp
		}
		if it.RemoteStop != nil {
			cp := *it.RemoteStop
			it.RemoteStop = &cp
		}
		if it.RemoteRuns != nil {
			cp := *it.RemoteRuns
			it.RemoteRuns = &cp
		}
		if it.ChatAnswer != nil {
			cp := *it.ChatAnswer
			it.ChatAnswer = &cp
		}
		if it.Limit != nil {
			cp := *it.Limit
			it.Limit = &cp
		}
		if it.TurnDiff != nil {
			cp := *it.TurnDiff
			it.TurnDiff = &cp
		}
		if it.TurnUsage != nil {
			cp := *it.TurnUsage
			it.TurnUsage = &cp
		}
		if it.PluginData != nil {
			it.PluginData = cloneAnyMap(it.PluginData)
		}
		if it.Goal != nil {
			cp := *it.Goal
			it.Goal = &cp
		}
		if it.AutoReview != nil {
			cp := *it.AutoReview
			it.AutoReview = &cp
		}
		if it.Compaction != nil {
			cp := *it.Compaction
			it.Compaction = &cp
		}
		if it.Cancel != nil {
			cp := *it.Cancel
			it.Cancel = &cp
		}
	}
	return out
}

func (c *storeCache) getTimelinePage(key timelinePageKey) ([]protocol.TimelineRow, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.timelineGen[key.agentID]
	entry, ok := c.timelinePages[key]
	if ok {
		rows := cloneTimelineRows(entry.rows)
		hasMore := entry.hasMore
		c.mu.RUnlock()
		return rows, hasMore, true, gen
	}
	c.mu.RUnlock()
	return nil, false, false, gen
}

func (c *storeCache) setTimelinePage(key timelinePageKey, gen uint64, rows []protocol.TimelineRow, hasMore bool) {
	if len(rows) > maxTimelineCachedRows/2 || !timelineRowsCacheable(rows) {
		return
	}
	cloned := cloneTimelineRows(rows)
	c.mu.Lock()
	if c.timelineGen[key.agentID] == gen {
		if prev, existed := c.timelinePages[key]; existed {
			c.timelineCachedRow -= len(prev.rows)
		}
		if len(c.timelinePages) >= maxTimelineCachedPages || c.timelineCachedRow+len(cloned) > maxTimelineCachedRows {
			clear(c.timelinePages)
			c.timelineCachedRow = 0
		}
		c.timelinePages[key] = cachedTimelinePage{rows: cloned, hasMore: hasMore}
		c.timelineCachedRow += len(cloned)
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateTimeline(agentID string) {
	c.mu.Lock()
	c.timelineGen[agentID]++
	for k, v := range c.timelinePages {
		if k.agentID == agentID {
			c.timelineCachedRow -= len(v.rows)
			delete(c.timelinePages, k)
		}
	}
	delete(c.timelinePrompts, agentID)
	for k := range c.timelineRetiredSeqs {
		if k.sessionID == agentID {
			delete(c.timelineRetiredSeqs, k)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getTimelineRetiredSeqs(sessionID string, epoch int) ([]int64, bool, uint64) {
	c.mu.RLock()
	gen := c.timelineGen[sessionID]
	seqs, ok := c.timelineRetiredSeqs[retiredSeqsKey{sessionID: sessionID, epoch: epoch}]
	if ok {
		cloned := slices.Clone(seqs)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setTimelineRetiredSeqs(sessionID string, epoch int, gen uint64, seqs []int64) {
	cloned := slices.Clone(seqs)
	c.mu.Lock()
	if c.timelineGen[sessionID] == gen {
		if len(c.timelineRetiredSeqs) >= maxTimelineCachedPages {
			clear(c.timelineRetiredSeqs)
		}
		c.timelineRetiredSeqs[retiredSeqsKey{sessionID: sessionID, epoch: epoch}] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getTimelinePrompts(agentID string) ([]protocol.TimelineRow, bool, uint64) {
	c.mu.RLock()
	gen := c.timelineGen[agentID]
	rows, ok := c.timelinePrompts[agentID]
	if ok {
		cloned := cloneTimelineRows(rows)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setTimelinePrompts(agentID string, gen uint64, rows []protocol.TimelineRow) {
	if len(rows) > maxTimelineCachedRows/2 || !timelineRowsCacheable(rows) {
		return
	}
	cloned := cloneTimelineRows(rows)
	c.mu.Lock()
	if c.timelineGen[agentID] == gen {
		if len(c.timelinePrompts) >= maxTimelineCachedPages {
			clear(c.timelinePrompts)
		}
		c.timelinePrompts[agentID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getTimelineRowMeta(sessionID string, seq int64) (timelineRowMeta, bool) {
	c.mu.RLock()
	m, ok := c.timelineRowMeta[timelineRowKey{sessionID: sessionID, seq: seq}]
	c.mu.RUnlock()
	return m, ok
}

func (c *storeCache) setTimelineRowMeta(sessionID string, seq int64, m timelineRowMeta) {
	c.mu.Lock()
	if len(c.timelineRowMeta) >= maxTimelineRowMeta {
		clear(c.timelineRowMeta)
	}
	c.timelineRowMeta[timelineRowKey{sessionID: sessionID, seq: seq}] = m
	c.mu.Unlock()
}

func (c *storeCache) invalidateTimelineRowMetaForSession(sessionID string) {
	c.mu.Lock()
	for k := range c.timelineRowMeta {
		if k.sessionID == sessionID {
			delete(c.timelineRowMeta, k)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) clearTimelineRowMeta() {
	c.mu.Lock()
	clear(c.timelineRowMeta)
	c.mu.Unlock()
}

const (
	fnv64Offset = uint64(14695981039346656037)
	fnv64Prime  = uint64(1099511628211)
)

func fnv64aBytes(b []byte) uint64 {
	h := fnv64Offset
	for _, c := range b {
		h ^= uint64(c)
		h *= fnv64Prime
	}
	return h
}

func appendSessionFilesCacheKey(dst []byte, q SessionFilesQuery) (uint64, []byte) {
	b := dst[:0]
	if !q.After.IsZero() {
		b = strconv.AppendInt(b, q.After.UnixNano(), 10)
	}
	b = append(b, '|')
	if !q.Before.IsZero() {
		b = strconv.AppendInt(b, q.Before.UnixNano(), 10)
	}
	b = append(b, '|')
	for _, id := range q.SessionIDs {
		b = append(b, id...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, p := range q.Patterns {
		b = append(b, p...)
		b = append(b, 0)
	}
	return fnv64aBytes(b), b
}

func (c *storeCache) getSessionFilesResult(hash uint64, keyBytes []byte) ([]protocol.SessionFileTouch, bool, uint64) {
	c.mu.RLock()
	gen := c.sessionFilesGen
	entry, ok := c.sessionFilesCache[hash]
	if ok && entry.queryKey == string(keyBytes) {
		files := slices.Clone(entry.files)
		c.mu.RUnlock()
		return files, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSessionFilesResult(hash uint64, keyBytes []byte, gen uint64, files []protocol.SessionFileTouch) {
	cloned := slices.Clone(files)
	keyStr := string(keyBytes)
	c.mu.Lock()
	if c.sessionFilesGen == gen {
		if len(c.sessionFilesCache) >= maxSessionFilesEntries {
			clear(c.sessionFilesCache)
		}
		c.sessionFilesCache[hash] = cachedSessionFilesResult{
			queryKey: keyStr,
			files:    cloned,
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSessionFiles() {
	c.mu.Lock()
	c.sessionFilesGen++
	clear(c.sessionFilesCache)
	c.mu.Unlock()
}

func appendSearchCacheKey(dst []byte, q SearchTextQuery, limit int) (uint64, []byte) {
	b := dst[:0]
	b = strconv.AppendInt(b, int64(limit), 10)
	b = append(b, '|')
	b = strconv.AppendInt(b, int64(max(q.Offset, 0)), 10)
	b = append(b, '|')
	if !q.After.IsZero() {
		b = strconv.AppendInt(b, q.After.UnixNano(), 10)
	}
	b = append(b, '|')
	if !q.Before.IsZero() {
		b = strconv.AppendInt(b, q.Before.UnixNano(), 10)
	}
	b = append(b, '|')
	for _, id := range q.SessionIDs {
		b = append(b, id...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, t := range q.Terms {
		b = append(b, t...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, t := range q.Exclude {
		b = append(b, t...)
		b = append(b, 0)
	}
	b = append(b, 1)
	for _, k := range q.Kinds {
		b = append(b, k...)
		b = append(b, 0)
	}
	return fnv64aBytes(b), b
}

func (c *storeCache) getSearchResult(hash uint64, keyBytes []byte) ([]SearchHit, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.searchGen
	entry, ok := c.searchCache[hash]
	if ok && entry.queryKey == string(keyBytes) {
		hits := slices.Clone(entry.hits)
		hasMore := entry.hasMore
		c.mu.RUnlock()
		return hits, hasMore, true, gen
	}
	c.mu.RUnlock()
	return nil, false, false, gen
}

func (c *storeCache) setSearchResult(hash uint64, keyBytes []byte, gen uint64, hits []SearchHit, hasMore bool) {
	cloned := slices.Clone(hits)
	keyStr := string(keyBytes)
	c.mu.Lock()
	if c.searchGen == gen {
		if len(c.searchCache) >= maxSearchCacheEntries {
			clear(c.searchCache)
		}
		c.searchCache[hash] = cachedSearchResult{
			queryKey: keyStr,
			hits:     cloned,
			hasMore:  hasMore,
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSearch() {
	c.mu.Lock()
	c.searchGen++
	clear(c.searchCache)
	c.mu.Unlock()
}

type agentListKey struct {
	workspaceID     string
	includeArchived bool
}

type cachedAgent struct {
	snap   protocol.SessionSnapshot
	raw    []byte // set when complex nested fields are present so callers get fresh JSON-unmarshaled copies
	hasRaw bool
}

type cachedAgentList struct {
	entries    []cachedAgent
	unreadable []UnreadableRow
}

func sessionCacheable(a *protocol.SessionSnapshot) bool {
	return len(a.PendingPermissions) == 0 &&
		len(a.PendingQuestions) == 0 &&
		len(a.QueuedMessages) == 0 &&
		len(a.BackgroundWork) == 0 &&
		len(a.EndedWork) == 0 &&
		len(a.ProviderSubagents) == 0
}

func cloneIntPtr(p *int) *int {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneFloat64Ptr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func cloneSessionProgress(p *protocol.SessionProgress) *protocol.SessionProgress {
	if p == nil {
		return nil
	}
	cp := *p
	if cp.Percent != nil {
		cp.Percent = cloneIntPtr(cp.Percent)
	}
	if cp.Needs != nil {
		cp.Needs = slices.Clone(cp.Needs)
	}
	if cp.Tests != nil {
		t := *cp.Tests
		cp.Tests = &t
	}
	if cp.ReportedAt != nil {
		cp.ReportedAt = cloneTimePtr(cp.ReportedAt)
	}
	if cp.Todo != nil {
		td := *cp.Todo
		cp.Todo = &td
	}
	if cp.Recheck != nil {
		r := *cp.Recheck
		cp.Recheck = &r
	}
	return &cp
}

func cloneSessionLimits(l *protocol.SessionLimits) *protocol.SessionLimits {
	if l == nil {
		return nil
	}
	cp := *l
	if cp.TurnMaxMinutes != nil {
		cp.TurnMaxMinutes = cloneIntPtr(cp.TurnMaxMinutes)
	}
	if cp.TurnMaxCostUSD != nil {
		cp.TurnMaxCostUSD = cloneFloat64Ptr(cp.TurnMaxCostUSD)
	}
	if cp.MaxCostUSD != nil {
		cp.MaxCostUSD = cloneFloat64Ptr(cp.MaxCostUSD)
	}
	if cp.Budget != nil {
		b := *cp.Budget
		cp.Budget = &b
	}
	if cp.Stop != nil {
		s := *cp.Stop
		cp.Stop = &s
	}
	return &cp
}

func cloneSessionSnapshot(a protocol.SessionSnapshot) protocol.SessionSnapshot {
	if a.Rules != nil {
		a.Rules = slices.Clone(a.Rules)
	}
	if a.AttentionTimestamp != nil {
		a.AttentionTimestamp = cloneTimePtr(a.AttentionTimestamp)
	}
	if a.Persistence != nil {
		cp := *a.Persistence
		if cp.Metadata != nil {
			cp.Metadata = cloneAnyMap(cp.Metadata)
		}
		a.Persistence = &cp
	}
	if a.Usage != nil {
		cp := *a.Usage
		a.Usage = &cp
	}
	if a.Metrics != nil {
		a.Metrics = slices.Clone(a.Metrics)
	}
	if a.Labels != nil {
		a.Labels = maps.Clone(a.Labels)
	}
	a.FilesBeforeRewind = slices.Clone(a.FilesBeforeRewind)
	if a.TurnStallMinutes != nil {
		a.TurnStallMinutes = new(*a.TurnStallMinutes)
	}
	if a.ProviderOptions != nil {
		a.ProviderOptions = cloneAnyMap(a.ProviderOptions)
	}
	if a.TurnStartedAt != nil {
		a.TurnStartedAt = cloneTimePtr(a.TurnStartedAt)
	}
	if a.CostBeforeTurn != nil {
		a.CostBeforeTurn = new(*a.CostBeforeTurn)
	}
	if a.QuietSince != nil {
		a.QuietSince = cloneTimePtr(a.QuietSince)
	}
	if a.WaitingOn != nil {
		cp := *a.WaitingOn
		if cp.SessionIDs != nil {
			cp.SessionIDs = slices.Clone(cp.SessionIDs)
		}
		a.WaitingOn = &cp
	}
	if a.UsageLimit != nil {
		cp := *a.UsageLimit
		cp.ResetAt = cloneTimePtr(cp.ResetAt)
		a.UsageLimit = &cp
	}
	if a.Goal != nil {
		cp := *a.Goal
		cp.ResetAt = cloneTimePtr(cp.ResetAt)
		a.Goal = &cp
	}
	if a.Progress != nil {
		a.Progress = cloneSessionProgress(a.Progress)
	}
	if a.Limits != nil {
		a.Limits = cloneSessionLimits(a.Limits)
	}
	a.Work = a.Work.Clone()
	if a.Recap != nil {
		cp := *a.Recap
		a.Recap = &cp
	}
	if a.Finish != nil {
		cp := *a.Finish
		if cp.Kept != nil {
			kept := *cp.Kept
			cp.Kept = &kept
		}
		a.Finish = &cp
	}
	if a.MoveProposal != nil {
		cp := *a.MoveProposal
		a.MoveProposal = &cp
	}
	if a.SkillProposal != nil {
		cp := *a.SkillProposal
		a.SkillProposal = &cp
	}
	if a.RuleProposals != nil {
		a.RuleProposals = slices.Clone(a.RuleProposals)
	}
	if a.AutoCompact != nil {
		cp := *a.AutoCompact
		a.AutoCompact = &cp
	}
	if a.PermissionRules != nil {
		a.PermissionRules = slices.Clone(a.PermissionRules)
	}
	if a.LaterMessages != nil {
		lms := make([]protocol.LaterMessage, len(a.LaterMessages))
		copy(lms, a.LaterMessages)
		for i := range lms {
			if lms[i].Attachments != nil {
				lms[i].Attachments = slices.Clone(lms[i].Attachments)
			}
		}
		a.LaterMessages = lms
	}
	if a.MutedUntil != nil {
		a.MutedUntil = cloneTimePtr(a.MutedUntil)
	}
	return a
}

func makeCachedAgent(a protocol.SessionSnapshot, raw []byte) cachedAgent {
	if sessionCacheable(&a) {
		return cachedAgent{snap: cloneSessionSnapshot(a)}
	}
	return cachedAgent{raw: slices.Clone(raw), hasRaw: true}
}

func makeCachedAgentString(a protocol.SessionSnapshot, raw string) cachedAgent {
	if sessionCacheable(&a) {
		return cachedAgent{snap: cloneSessionSnapshot(a)}
	}
	return cachedAgent{raw: []byte(raw), hasRaw: true}
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

func cloneWorkspace(w protocol.Workspace) protocol.Workspace {
	if w.LabelIDs != nil {
		w.LabelIDs = slices.Clone(w.LabelIDs)
	}
	if w.Env != nil {
		w.Env = maps.Clone(w.Env)
	}
	if w.ActiveSessionIDs != nil {
		w.ActiveSessionIDs = slices.Clone(w.ActiveSessionIDs)
	}
	if w.RepositoryWorktrees != nil {
		w.RepositoryWorktrees = slices.Clone(w.RepositoryWorktrees)
	}
	if w.ExtraDirs != nil {
		w.ExtraDirs = slices.Clone(w.ExtraDirs)
	}
	if w.ArchivedSessionIDs != nil {
		w.ArchivedSessionIDs = slices.Clone(w.ArchivedSessionIDs)
	}
	if w.ArchivedAt != nil {
		w.ArchivedAt = cloneTimePtr(w.ArchivedAt)
	}
	if w.SnoozedUntil != nil {
		w.SnoozedUntil = cloneTimePtr(w.SnoozedUntil)
	}
	if w.CommentUpdatedAt != nil {
		w.CommentUpdatedAt = cloneTimePtr(w.CommentUpdatedAt)
	}
	if w.MutedUntil != nil {
		w.MutedUntil = cloneTimePtr(w.MutedUntil)
	}
	if w.WorktreeRemovalError != nil {
		cp := *w.WorktreeRemovalError
		w.WorktreeRemovalError = &cp
	}
	if w.UntrustedSource != nil {
		cp := *w.UntrustedSource
		w.UntrustedSource = &cp
	}
	if w.Issue != nil {
		cp := *w.Issue
		w.Issue = &cp
	}
	if w.ArenaCheck != nil {
		cp := *w.ArenaCheck
		cp.FinishedAt = cloneTimePtr(cp.FinishedAt)
		w.ArenaCheck = &cp
	}
	if w.CheckoutStatus != nil {
		cs := *w.CheckoutStatus
		if cs.ConflictFiles != nil {
			cs.ConflictFiles = slices.Clone(cs.ConflictFiles)
		}
		if cs.Forge != nil {
			f := *cs.Forge
			f.SignedIn = cloneBoolPtr(f.SignedIn)
			cs.Forge = &f
		}
		if cs.PullRequest != nil {
			pr := *cs.PullRequest
			pr.Mergeable = cloneBoolPtr(pr.Mergeable)
			if pr.Checks != nil {
				checks := make([]protocol.CICheck, len(pr.Checks))
				for i, ch := range pr.Checks {
					if ch.Traits != nil {
						ch.Traits = slices.Clone(ch.Traits)
					}
					checks[i] = ch
				}
				pr.Checks = checks
			}
			cs.PullRequest = &pr
		}
		w.CheckoutStatus = &cs
	}
	return w
}

func cloneWorkspaces(src []protocol.Workspace) []protocol.Workspace {
	if src == nil {
		return nil
	}
	out := make([]protocol.Workspace, len(src))
	for i := range src {
		out[i] = cloneWorkspace(src[i])
	}
	return out
}

func (c *storeCache) clearAll() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.projectGen++
	clear(c.projectsByID)
	clear(c.projectsByPath)
	clear(c.projectNameByID)
	c.projectListValid = false
	c.projectList = nil
	c.projectListUnreadable = nil
	c.prRefsGen++
	clear(c.prRefsBySession)
	c.rulesGen++
	c.rulesValid = false
	c.rules = nil
	c.knowledgeGen++
	c.knowledgeActiveValid = false
	c.knowledgeActive = nil
	clear(c.knowledgeByID)
	clear(c.workspacesParsed)
	clear(c.wsProjectID)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	clear(c.agentsByID)
	c.agentListGen++
	clear(c.agentLists)
	c.sessionUsageValid = false
	c.sessionUsage = nil
	clear(c.wsMeta)
	clear(c.agentMeta)
	clear(c.timelineMaxSeq)
	clear(c.timelineHeadSeq)
	clear(c.timelineGen)
	clear(c.timelinePages)
	c.timelineCachedRow = 0
	clear(c.timelinePrompts)
	clear(c.timelineRetiredSeqs)
	clear(c.timelineRowMeta)
	c.searchGen++
	clear(c.searchCache)
	c.sessionFilesGen++
	clear(c.sessionFilesCache)
	c.subagentGen++
	clear(c.subagentMaxSeq)
	clear(c.botItemMaxNum)
	c.credGen++
	clear(c.credPrincipals)
	c.scheduleGen++
	clear(c.schedulesParsed)
	c.scheduleListValid = false
	c.scheduleList = nil
	c.workflowGen++
	clear(c.workflowsByID)
	c.workflowListValid = false
	c.workflowList = nil
	c.boardGen++
	clear(c.boardsByID)
	clear(c.boardLists)
	c.boardCardGen++
	clear(c.boardCardsByID)
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.botGen++
	c.botCountGen++
	clear(c.botsByID)
	clear(c.botIDByHandle)
	clear(c.botCountsByID)
	c.botListValid = false
	c.botList = nil
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botSugGen++
	clear(c.botSugByID)
	clear(c.botSugLists)
	c.pluginGen++
	clear(c.pluginsByID)
	c.pluginListValid = false
	c.pluginListRaw = nil
	c.usageGen++
	c.usageMinValid = false
	c.usageMinHasRow = false
	c.usageMinEnded = 0
	c.usageTokensValid = false
	c.usageTokens = nil
	clear(c.usageHistoryCache)
	c.usageLogValid = false
	c.usageLogOverflow = false
	c.usageLog = nil
	c.usageIntern = nil
	c.usageInternMap = nil
	c.secretsGen++
	clear(c.secretsByScope)
	c.fleetMembersGen++
	c.fleetMembersValid = false
	c.fleetMembers = nil
	c.connectedHostsGen++
	c.connectedHostsValid = false
	c.connectedHosts = nil
	c.taskRecordsGen++
	c.taskRecordsValid = false
	c.taskRecordsByServer = nil
	c.taskRecordsMaxRev = nil
}

func cloneProject(p protocol.Project) protocol.Project {
	if p.Scripts != nil {
		scripts := make([]protocol.ScriptConfig, len(p.Scripts))
		copy(scripts, p.Scripts)
		for i := range scripts {
			if scripts[i].Env != nil {
				scripts[i].Env = maps.Clone(scripts[i].Env)
			}
		}
		p.Scripts = scripts
	}
	if p.AllowedSetupHashes != nil {
		p.AllowedSetupHashes = slices.Clone(p.AllowedSetupHashes)
	}
	if p.SharedPaths != nil {
		p.SharedPaths = slices.Clone(p.SharedPaths)
	}
	if p.Cleanup != nil {
		cp := *p.Cleanup
		if cp.Rules != nil {
			r := *cp.Rules
			cp.Rules = &r
		}
		p.Cleanup = &cp
	}
	return p
}

func cloneProjects(src []protocol.Project) []protocol.Project {
	if src == nil {
		return nil
	}
	out := make([]protocol.Project, len(src))
	for i := range src {
		out[i] = cloneProject(src[i])
	}
	return out
}

func (c *storeCache) getProjectParsed(id string) (protocol.Project, bool, uint64) {
	c.mu.RLock()
	p, ok := c.projectsByID[id]
	gen := c.projectGen
	c.mu.RUnlock()
	if !ok {
		return protocol.Project{}, false, gen
	}
	return cloneProject(p), true, gen
}

func (c *storeCache) getProjectName(id string) (string, bool) {
	c.mu.RLock()
	name, ok := c.projectNameByID[id]
	c.mu.RUnlock()
	return name, ok
}

func (c *storeCache) getWorkspaceProjectID(id string) (string, bool) {
	c.mu.RLock()
	pid, ok := c.wsProjectID[id]
	c.mu.RUnlock()
	return pid, ok
}

func (c *storeCache) getProjectByPathParsed(path string) (protocol.Project, bool, uint64) {
	c.mu.RLock()
	p, ok := c.projectsByPath[path]
	gen := c.projectGen
	c.mu.RUnlock()
	if !ok {
		return protocol.Project{}, false, gen
	}
	return cloneProject(p), true, gen
}

func (c *storeCache) getProjectList() ([]protocol.Project, []UnreadableRow, bool, uint64) {
	c.mu.RLock()
	gen := c.projectGen
	if c.projectListValid {
		list := cloneProjects(c.projectList)
		unreadable := slices.Clone(c.projectListUnreadable)
		c.mu.RUnlock()
		return list, unreadable, true, gen
	}
	c.mu.RUnlock()
	return nil, nil, false, gen
}

func (c *storeCache) setProjectList(gen uint64, list []protocol.Project, unreadable []UnreadableRow) {
	clonedList := cloneProjects(list)
	clonedUnreadable := slices.Clone(unreadable)
	c.mu.Lock()
	if c.projectGen == gen {
		c.projectList = clonedList
		c.projectListUnreadable = clonedUnreadable
		c.projectListValid = true
		for i := range clonedList {
			p := clonedList[i]
			c.projectsByID[p.ID] = p
			c.projectNameByID[p.ID] = p.Name
			if p.Path != "" {
				c.projectsByPath[p.Path] = p
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setProjectParsed(p protocol.Project) {
	cp := cloneProject(p)
	c.mu.Lock()
	c.projectGen++
	c.projectListValid = false
	c.projectList = nil
	c.projectListUnreadable = nil
	c.storeProjectParsedLocked(cp)
	c.mu.Unlock()
}

func (c *storeCache) cacheProjectReadParsed(gen uint64, p protocol.Project) {
	cp := cloneProject(p)
	c.mu.Lock()
	if c.projectGen == gen {
		c.storeProjectParsedLocked(cp)
	}
	c.mu.Unlock()
}

func (c *storeCache) storeProjectParsedLocked(cp protocol.Project) {
	if prev, existed := c.projectsByID[cp.ID]; existed && prev.Path != cp.Path {
		delete(c.projectsByPath, prev.Path)
	}
	c.projectsByID[cp.ID] = cp
	c.projectNameByID[cp.ID] = cp.Name
	if cp.Path != "" {
		c.projectsByPath[cp.Path] = cp
	}
}

func (c *storeCache) deleteProject(id string) {
	c.mu.Lock()
	c.projectGen++
	c.projectListValid = false
	c.projectList = nil
	c.projectListUnreadable = nil
	if prev, ok := c.projectsByID[id]; ok && prev.Path != "" {
		delete(c.projectsByPath, prev.Path)
	}
	delete(c.projectsByID, id)
	delete(c.projectNameByID, id)
	c.rulesGen++
	c.rulesValid = false
	c.rules = nil
	c.knowledgeGen++
	c.knowledgeActiveValid = false
	c.knowledgeActive = nil
	clear(c.knowledgeByID)
	c.mcpServersGen++
	delete(c.mcpServersByScope, mcpScopeKey{scope: protocol.SecretScopeProject, scopeID: id})
	c.secretsGen++
	delete(c.secretsByScope, secretScopeKey{scope: string(protocol.SecretScopeProject), scopeID: id})
	c.invalidateSettledRulesScopeLocked(id)
	c.mu.Unlock()
}

const maxPRRefsCacheEntries = 2048

func cloneSessionPRRefs(src []protocol.SessionPRRef) []protocol.SessionPRRef {
	if len(src) == 0 {
		return nil
	}
	out := make([]protocol.SessionPRRef, len(src))
	copy(out, src)
	for i := range out {
		if out[i].CheckedAt != nil {
			out[i].CheckedAt = cloneTimePtr(out[i].CheckedAt)
		}
		if out[i].Status != nil {
			st := *out[i].Status
			if st.Checks != nil {
				st.Checks = slices.Clone(st.Checks)
			}
			if st.Mergeable != nil {
				st.Mergeable = cloneBoolPtr(st.Mergeable)
			}
			out[i].Status = &st
		}
	}
	return out
}

func (c *storeCache) getSessionPRRefs(sessionID string) ([]protocol.SessionPRRef, bool, uint64) {
	c.mu.RLock()
	gen := c.prRefsGen
	refs, ok := c.prRefsBySession[sessionID]
	if ok {
		cloned := cloneSessionPRRefs(refs)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSessionPRRefs(sessionID string, gen uint64, refs []protocol.SessionPRRef) {
	cloned := cloneSessionPRRefs(refs)
	c.mu.Lock()
	if c.prRefsGen == gen {
		if len(c.prRefsBySession) >= maxPRRefsCacheEntries {
			clear(c.prRefsBySession)
		}
		c.prRefsBySession[sessionID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSessionPRRefs(sessionID string) {
	c.mu.Lock()
	c.prRefsGen++
	delete(c.prRefsBySession, sessionID)
	c.mu.Unlock()
}

func (c *storeCache) getRules() ([]protocol.StoredRule, bool, uint64) {
	c.mu.RLock()
	gen := c.rulesGen
	if c.rulesValid {
		cloned := slices.Clone(c.rules)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setRules(gen uint64, rules []protocol.StoredRule) {
	cloned := slices.Clone(rules)
	c.mu.Lock()
	if c.rulesGen == gen {
		c.rules = cloned
		c.rulesValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateRules() {
	c.mu.Lock()
	c.rulesGen++
	c.rulesValid = false
	c.rules = nil
	c.knowledgeGen++
	c.knowledgeActiveValid = false
	c.knowledgeActive = nil
	clear(c.knowledgeByID)
	c.mu.Unlock()
}

func (c *storeCache) getWorkspaceParsed(id string) (protocol.Workspace, bool, uint64) {
	c.mu.RLock()
	w, ok := c.workspacesParsed[id]
	gen := c.wsListGen
	c.mu.RUnlock()
	if !ok {
		return protocol.Workspace{}, false, gen
	}
	return cloneWorkspace(w), true, gen
}

func (c *storeCache) getWorkspaceList(includeArchived bool) ([]protocol.Workspace, []UnreadableRow, bool, uint64) {
	c.mu.RLock()
	gen := c.wsListGen
	if includeArchived {
		if c.wsListAllValid {
			list := cloneWorkspaces(c.wsListAll)
			unreadable := slices.Clone(c.wsListAllUnreadable)
			c.mu.RUnlock()
			return list, unreadable, true, gen
		}
	} else {
		if c.wsListActiveValid {
			list := cloneWorkspaces(c.wsListActive)
			unreadable := slices.Clone(c.wsListActiveUnreadable)
			c.mu.RUnlock()
			return list, unreadable, true, gen
		}
	}
	c.mu.RUnlock()
	return nil, nil, false, gen
}

func (c *storeCache) setWorkspaceList(includeArchived bool, gen uint64, list []protocol.Workspace, unreadable []UnreadableRow) {
	clonedList := cloneWorkspaces(list)
	clonedUnreadable := slices.Clone(unreadable)
	c.mu.Lock()
	if c.wsListGen == gen {
		if includeArchived {
			c.wsListAll = clonedList
			c.wsListAllUnreadable = clonedUnreadable
			c.wsListAllValid = true
		} else {
			c.wsListActive = clonedList
			c.wsListActiveUnreadable = clonedUnreadable
			c.wsActiveDirs = nil
			c.wsActiveBaseByCwd = nil
			c.wsActiveBases = nil
			c.wsActiveBasesBuilt = false
			c.wsListActiveValid = true
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) buildActiveWorkspaceIndexesLocked() {
	if c.wsActiveBasesBuilt {
		return
	}
	activeDirs := make(map[string]struct{}, len(c.wsListActive)*2)
	activeBaseByCwd := make(map[string]string, len(c.wsListActive))
	var activeBases []workspaceBaseEntry
	for i := range c.wsListActive {
		w := &c.wsListActive[i]
		if w.Cwd != "" {
			activeDirs[w.Cwd] = struct{}{}
		}
		if w.OriginalWorkDir != "" {
			activeDirs[w.OriginalWorkDir] = struct{}{}
		}
		if base := strings.TrimSpace(w.BaseBranch); base != "" && w.Cwd != "" {
			if _, exists := activeBaseByCwd[w.Cwd]; !exists {
				activeBaseByCwd[w.Cwd] = base
			}
			activeBases = append(activeBases, workspaceBaseEntry{cwd: w.Cwd, baseBranch: base})
		}
	}
	c.wsActiveDirs = activeDirs
	c.wsActiveBaseByCwd = activeBaseByCwd
	c.wsActiveBases = activeBases
	c.wsActiveBasesBuilt = true
}

func (c *storeCache) exactActiveWorkspaceBase(cwd string) (base string, found bool, cacheValid bool) {
	c.mu.RLock()
	if !c.wsListActiveValid {
		c.mu.RUnlock()
		return "", false, false
	}
	if c.wsActiveBasesBuilt {
		base, found = c.wsActiveBaseByCwd[cwd]
		c.mu.RUnlock()
		return base, found, true
	}
	c.mu.RUnlock()
	c.mu.Lock()
	if !c.wsListActiveValid {
		c.mu.Unlock()
		return "", false, false
	}
	c.buildActiveWorkspaceIndexesLocked()
	base, found = c.wsActiveBaseByCwd[cwd]
	c.mu.Unlock()
	return base, found, true
}

func (c *storeCache) isActiveWorkspaceDir(dir string) (matched bool, cacheValid bool) {
	c.mu.RLock()
	if !c.wsListActiveValid {
		c.mu.RUnlock()
		return false, false
	}
	if c.wsActiveBasesBuilt {
		_, matched = c.wsActiveDirs[dir]
		c.mu.RUnlock()
		return matched, true
	}
	c.mu.RUnlock()
	c.mu.Lock()
	if !c.wsListActiveValid {
		c.mu.Unlock()
		return false, false
	}
	c.buildActiveWorkspaceIndexesLocked()
	_, matched = c.wsActiveDirs[dir]
	c.mu.Unlock()
	return matched, true
}

func (c *storeCache) visitActiveWorkspaceBases(fn func(cwd, baseBranch string) bool) (cacheValid bool) {
	c.mu.RLock()
	if !c.wsListActiveValid {
		c.mu.RUnlock()
		return false
	}
	if !c.wsActiveBasesBuilt {
		c.mu.RUnlock()
		c.mu.Lock()
		if !c.wsListActiveValid {
			c.mu.Unlock()
			return false
		}
		c.buildActiveWorkspaceIndexesLocked()
		c.mu.Unlock()
		c.mu.RLock()
		if !c.wsListActiveValid {
			c.mu.RUnlock()
			return false
		}
	}
	for i := range c.wsActiveBases {
		if !fn(c.wsActiveBases[i].cwd, c.wsActiveBases[i].baseBranch) {
			break
		}
	}
	c.mu.RUnlock()
	return true
}

func (c *storeCache) setWorkspace(w protocol.Workspace) (metaChanged bool) {
	cw := cloneWorkspace(w)
	next := wsTitleMeta{title: w.Title, branch: w.Branch}
	c.mu.Lock()
	prev, hadMeta := c.wsMeta[w.ID]
	c.workspacesParsed[w.ID] = cw
	c.wsProjectID[w.ID] = w.ProjectID
	c.wsMeta[w.ID] = next
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	if !hadMeta || prev != next {
		metaChanged = true
		// Workspace title/branch changed; invalidate cached searchTitle for agents in this workspace.
		for aid, am := range c.agentMeta {
			if am.workspaceID == w.ID {
				am.hasTitle = false
				c.agentMeta[aid] = am
			}
		}
	}
	c.mu.Unlock()
	return metaChanged
}

func (c *storeCache) cacheWorkspaceRead(gen uint64, w protocol.Workspace) {
	cw := cloneWorkspace(w)
	c.mu.Lock()
	if c.wsListGen == gen {
		c.workspacesParsed[w.ID] = cw
		c.wsProjectID[w.ID] = w.ProjectID
		c.wsMeta[w.ID] = wsTitleMeta{title: w.Title, branch: w.Branch}
	}
	c.mu.Unlock()
}

func (c *storeCache) deleteWorkspace(id string) {
	c.mu.Lock()
	delete(c.workspacesParsed, id)
	delete(c.wsProjectID, id)
	delete(c.wsMeta, id)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	for aid, am := range c.agentMeta {
		if am.workspaceID == id {
			am.hasTitle = false
			c.agentMeta[aid] = am
		}
	}
	c.secretsGen++
	delete(c.secretsByScope, secretScopeKey{scope: string(protocol.SecretScopeWorkspace), scopeID: id})
	c.invalidateSettledRulesScopeLocked(id)
	c.invalidateReviewNotesWSLocked(id)
	c.mu.Unlock()
}

func (c *storeCache) getWorkspaceMeta(id string) (wsTitleMeta, bool) {
	c.mu.RLock()
	m, ok := c.wsMeta[id]
	c.mu.RUnlock()
	return m, ok
}

func (c *storeCache) setWorkspaceMeta(id string, m wsTitleMeta) {
	c.mu.Lock()
	c.wsMeta[id] = m
	c.mu.Unlock()
}

func (c *storeCache) getAgent(id string) (cachedAgent, bool, uint64) {
	c.mu.RLock()
	entry, ok := c.agentsByID[id]
	gen := c.agentListGen
	c.mu.RUnlock()
	if !ok {
		return cachedAgent{}, false, gen
	}
	if !entry.hasRaw {
		entry.snap = cloneSessionSnapshot(entry.snap)
	}
	return entry, true, gen
}

func (c *storeCache) getAgentCloneMeta(id string) (workspaceID string, epoch int, ok bool) {
	c.mu.RLock()
	entry, found := c.agentsByID[id]
	c.mu.RUnlock()
	if !found || entry.hasRaw {
		return "", 0, false
	}
	return entry.snap.WorkspaceID, entry.snap.Epoch, true
}

func (c *storeCache) getAgentList(workspaceID string, includeArchived bool) ([]protocol.SessionSnapshot, [][]byte, []UnreadableRow, bool, uint64) {
	key := agentListKey{workspaceID: workspaceID, includeArchived: includeArchived}
	c.mu.RLock()
	gen := c.agentListGen
	entry, ok := c.agentLists[key]
	if !ok {
		c.mu.RUnlock()
		return nil, nil, nil, false, gen
	}
	var out []protocol.SessionSnapshot
	var rawByIdx [][]byte
	if n := len(entry.entries); n > 0 {
		out = make([]protocol.SessionSnapshot, n)
		for i := range entry.entries {
			if entry.entries[i].hasRaw {
				if rawByIdx == nil {
					rawByIdx = make([][]byte, n)
				}
				rawByIdx[i] = entry.entries[i].raw
			} else {
				out[i] = cloneSessionSnapshot(entry.entries[i].snap)
			}
		}
	}
	var unreadable []UnreadableRow
	if len(entry.unreadable) > 0 {
		unreadable = slices.Clone(entry.unreadable)
	}
	c.mu.RUnlock()
	return out, rawByIdx, unreadable, true, gen
}

func (c *storeCache) setAgentList(workspaceID string, includeArchived bool, gen uint64, entries []cachedAgent, unreadable []UnreadableRow) {
	key := agentListKey{workspaceID: workspaceID, includeArchived: includeArchived}
	entry := cachedAgentList{
		entries:    entries,
		unreadable: slices.Clone(unreadable),
	}
	c.mu.Lock()
	if c.agentListGen == gen {
		if len(c.agentLists) >= 128 {
			clear(c.agentLists)
		}
		c.agentLists[key] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) getSessionUsageSummary() (map[string]SessionUsageSummary, bool, uint64) {
	c.mu.RLock()
	gen := c.agentListGen
	if c.sessionUsageValid && c.sessionUsageGen == gen {
		out := maps.Clone(c.sessionUsage)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSessionUsageSummary(gen uint64, summary map[string]SessionUsageSummary) {
	cloned := maps.Clone(summary)
	c.mu.Lock()
	if c.agentListGen == gen {
		c.sessionUsage = cloned
		c.sessionUsageGen = gen
		c.sessionUsageValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) setAgent(a protocol.SessionSnapshot, raw []byte) {
	entry := makeCachedAgent(a, raw)
	c.mu.Lock()
	c.storeAgentLocked(a, entry)
	c.agentListGen++
	clear(c.agentLists)
	c.mu.Unlock()
}

func (c *storeCache) cacheAgentReadString(gen uint64, a protocol.SessionSnapshot, raw string) {
	entry := makeCachedAgentString(a, raw)
	c.mu.Lock()
	if c.agentListGen == gen {
		c.storeAgentLocked(a, entry)
	}
	c.mu.Unlock()
}

func (c *storeCache) storeAgentLocked(a protocol.SessionSnapshot, entry cachedAgent) {
	c.agentsByID[a.ID] = entry
	am := c.agentMeta[a.ID]
	if am.workspaceID != a.WorkspaceID {
		am.hasTitle = false
	}
	am.workspaceID = a.WorkspaceID
	am.cwd = a.Cwd
	c.agentMeta[a.ID] = am
}

func (c *storeCache) getAgentMeta(id string) (agentIndexMeta, bool) {
	c.mu.RLock()
	m, ok := c.agentMeta[id]
	c.mu.RUnlock()
	return m, ok
}

func (c *storeCache) setAgentSearchTitle(id, workspaceID, cwd, searchTitle string) {
	c.mu.Lock()
	am := c.agentMeta[id]
	am.workspaceID = workspaceID
	am.cwd = cwd
	am.searchTitle = searchTitle
	am.hasTitle = true
	c.agentMeta[id] = am
	c.mu.Unlock()
}

func (c *storeCache) invalidateSearchTitles() {
	c.mu.Lock()
	for id, am := range c.agentMeta {
		am.hasTitle = false
		c.agentMeta[id] = am
	}
	c.mu.Unlock()
}

func (c *storeCache) deleteAgent(id string) {
	c.mu.Lock()
	delete(c.agentsByID, id)
	delete(c.agentMeta, id)
	delete(c.timelineMaxSeq, id)
	delete(c.timelineHeadSeq, id)
	c.timelineGen[id]++
	for k, v := range c.timelinePages {
		if k.agentID == id {
			c.timelineCachedRow -= len(v.rows)
			delete(c.timelinePages, k)
		}
	}
	delete(c.timelinePrompts, id)
	for k := range c.timelineRetiredSeqs {
		if k.sessionID == id {
			delete(c.timelineRetiredSeqs, k)
		}
	}
	for k := range c.timelineRowMeta {
		if k.sessionID == id {
			delete(c.timelineRowMeta, k)
		}
	}
	c.invalidateSettledRulesScopeLocked(id)
	c.searchGen++
	clear(c.searchCache)
	c.sessionFilesGen++
	clear(c.sessionFilesCache)
	c.agentListGen++
	clear(c.agentLists)
	c.mu.Unlock()
}

func (c *storeCache) invalidateAgentsAndWorkspaces() {
	c.mu.Lock()
	clear(c.agentsByID)
	clear(c.workspacesParsed)
	clear(c.wsProjectID)
	c.wsListGen++
	c.wsListActiveValid = false
	c.wsListActive = nil
	c.wsListActiveUnreadable = nil
	c.wsActiveDirs = nil
	c.wsActiveBaseByCwd = nil
	c.wsActiveBases = nil
	c.wsActiveBasesBuilt = false
	c.wsListAllValid = false
	c.wsListAll = nil
	c.wsListAllUnreadable = nil
	c.agentListGen++
	clear(c.agentLists)
	clear(c.wsMeta)
	clear(c.agentMeta)
	c.mu.Unlock()
}

func (c *storeCache) getTimelineMaxSeq(agentID string) (int64, bool, uint64) {
	c.mu.RLock()
	v, ok := c.timelineMaxSeq[agentID]
	gen := c.timelineGen[agentID]
	c.mu.RUnlock()
	return v, ok, gen
}

func (c *storeCache) cacheTimelineMaxSeqRead(gen uint64, agentID string, seq int64) {
	c.mu.Lock()
	// A writer sets the watermark before it bumps the generation, so one that is there is never older than seq.
	if _, ok := c.timelineMaxSeq[agentID]; !ok && c.timelineGen[agentID] == gen {
		c.timelineMaxSeq[agentID] = seq
	}
	c.mu.Unlock()
}

func (c *storeCache) setTimelineMaxSeq(agentID string, seq int64) {
	c.mu.Lock()
	c.timelineMaxSeq[agentID] = seq
	c.mu.Unlock()
}

func (c *storeCache) getTimelineHeadSeq(agentID string) (int64, bool, uint64) {
	c.mu.RLock()
	v, ok := c.timelineHeadSeq[agentID]
	gen := c.timelineGen[agentID]
	c.mu.RUnlock()
	return v, ok, gen
}

func (c *storeCache) cacheTimelineHeadSeqRead(gen uint64, agentID string, seq int64) {
	c.mu.Lock()
	// A writer sets the watermark before it bumps the generation, so one that is there is never older than seq.
	if _, ok := c.timelineHeadSeq[agentID]; !ok && c.timelineGen[agentID] == gen {
		c.timelineHeadSeq[agentID] = seq
	}
	c.mu.Unlock()
}

func (c *storeCache) setTimelineHeadSeq(agentID string, seq int64) {
	c.mu.Lock()
	c.timelineHeadSeq[agentID] = seq
	c.mu.Unlock()
}

func (c *storeCache) invalidateTimelineHeadSeq(agentID string) {
	c.mu.Lock()
	c.timelineGen[agentID]++
	delete(c.timelineHeadSeq, agentID)
	c.mu.Unlock()
}

func (c *storeCache) getSubagentMaxSeq(parentID, subagentID string) (int64, bool, uint64) {
	c.mu.RLock()
	v, ok := c.subagentMaxSeq[[2]string{parentID, subagentID}]
	gen := c.subagentGen
	c.mu.RUnlock()
	return v, ok, gen
}

func (c *storeCache) cacheSubagentMaxSeqRead(gen uint64, parentID, subagentID string, seq int64) {
	c.mu.Lock()
	if c.subagentGen == gen {
		c.subagentMaxSeq[[2]string{parentID, subagentID}] = seq
	}
	c.mu.Unlock()
}

func (c *storeCache) setSubagentMaxSeq(parentID, subagentID string, seq int64) {
	c.mu.Lock()
	c.subagentGen++
	c.subagentMaxSeq[[2]string{parentID, subagentID}] = seq
	c.mu.Unlock()
}

func (c *storeCache) deleteSubagentParent(parentID string) {
	c.mu.Lock()
	c.subagentGen++
	for k := range c.subagentMaxSeq {
		if k[0] == parentID {
			delete(c.subagentMaxSeq, k)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotItemMaxNum(botID string) (int, bool) {
	c.mu.RLock()
	v, ok := c.botItemMaxNum[botID]
	c.mu.RUnlock()
	return v, ok
}

func (c *storeCache) setBotItemMaxNum(botID string, n int) {
	c.mu.Lock()
	if cur, ok := c.botItemMaxNum[botID]; !ok || n > cur {
		c.botItemMaxNum[botID] = n
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotItemMaxNum(botID string) {
	c.mu.Lock()
	if botID == "" {
		clear(c.botItemMaxNum)
	} else {
		delete(c.botItemMaxNum, botID)
	}
	c.mu.Unlock()
}

func cloneAccessPrincipal(p protocol.AccessPrincipal) protocol.AccessPrincipal {
	if p.Permissions != nil {
		p.Permissions = slices.Clone(p.Permissions)
	}
	if p.LastSeenAt != nil {
		t := *p.LastSeenAt
		p.LastSeenAt = &t
	}
	if p.ExpiresAt != nil {
		t := *p.ExpiresAt
		p.ExpiresAt = &t
	}
	return p
}

func (c *storeCache) getPrincipalForCred(cred string) (protocol.AccessPrincipal, bool, uint64) {
	c.mu.RLock()
	p, ok := c.credPrincipals[cred]
	gen := c.credGen
	c.mu.RUnlock()
	if !ok {
		return protocol.AccessPrincipal{}, false, gen
	}
	return cloneAccessPrincipal(p), true, gen
}

func (c *storeCache) cachePrincipalRead(gen uint64, cred string, p protocol.AccessPrincipal) {
	cp := cloneAccessPrincipal(p)
	c.mu.Lock()
	if c.credGen == gen {
		c.storePrincipalLocked(cred, cp)
	}
	c.mu.Unlock()
}

func (c *storeCache) setPrincipalForCred(cred string, p protocol.AccessPrincipal) {
	cp := cloneAccessPrincipal(p)
	c.mu.Lock()
	c.credGen++
	c.storePrincipalLocked(cred, cp)
	if len(c.principalsByID) >= 256 {
		clear(c.principalsByID)
	}
	c.principalsByID[cp.ID] = cp
	c.principalListValid = false
	c.principalList = nil
	c.mu.Unlock()
}

func (c *storeCache) storePrincipalLocked(cred string, cp protocol.AccessPrincipal) {
	if len(c.credPrincipals) >= 256 {
		clear(c.credPrincipals)
	}
	c.credPrincipals[cred] = cp
}

func (c *storeCache) clearCredPrincipals() {
	c.mu.Lock()
	c.credGen++
	clear(c.credPrincipals)
	clear(c.principalsByID)
	c.principalListValid = false
	c.principalList = nil
	c.mu.Unlock()
}

func (c *storeCache) getPrincipalByID(id string) (protocol.AccessPrincipal, bool, uint64) {
	c.mu.RLock()
	p, ok := c.principalsByID[id]
	gen := c.credGen
	c.mu.RUnlock()
	if !ok {
		return protocol.AccessPrincipal{}, false, gen
	}
	return cloneAccessPrincipal(p), true, gen
}

func (c *storeCache) cachePrincipalByID(gen uint64, p protocol.AccessPrincipal) {
	cp := cloneAccessPrincipal(p)
	c.mu.Lock()
	if c.credGen == gen {
		if len(c.principalsByID) >= 256 {
			clear(c.principalsByID)
		}
		c.principalsByID[cp.ID] = cp
	}
	c.mu.Unlock()
}

func cloneAccessPrincipals(src []protocol.AccessPrincipal) []protocol.AccessPrincipal {
	out := make([]protocol.AccessPrincipal, len(src))
	for i := range src {
		out[i] = cloneAccessPrincipal(src[i])
	}
	return out
}

func (c *storeCache) getPrincipalList() ([]protocol.AccessPrincipal, bool, uint64) {
	c.mu.RLock()
	gen := c.credGen
	if c.principalListValid {
		out := cloneAccessPrincipals(c.principalList)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setPrincipalList(gen uint64, list []protocol.AccessPrincipal) {
	cloned := cloneAccessPrincipals(list)
	c.mu.Lock()
	if c.credGen == gen {
		c.principalList = cloned
		c.principalListValid = true
		if len(c.principalsByID)+len(cloned) <= 256 {
			for i := range cloned {
				c.principalsByID[cloned[i].ID] = cloned[i]
			}
		}
	}
	c.mu.Unlock()
}

// --- Schedule cache ---

func cloneSchedule(sc protocol.Schedule) protocol.Schedule {
	if sc.LastRunAt != nil {
		sc.LastRunAt = cloneTimePtr(sc.LastRunAt)
	}
	if sc.NextRunAt != nil {
		sc.NextRunAt = cloneTimePtr(sc.NextRunAt)
	}
	if sc.ExpiresAt != nil {
		sc.ExpiresAt = cloneTimePtr(sc.ExpiresAt)
	}
	if sc.PreRun != nil {
		cp := *sc.PreRun
		sc.PreRun = &cp
	}
	if sc.Deferred != nil {
		cp := *sc.Deferred
		sc.Deferred = &cp
	}
	if sc.Webhook != nil {
		cp := *sc.Webhook
		if cp.Events != nil {
			cp.Events = slices.Clone(cp.Events)
		}
		sc.Webhook = &cp
	}
	if sc.PRTrigger != nil {
		cp := *sc.PRTrigger
		sc.PRTrigger = &cp
	}
	if sc.Trouble != nil {
		cp := *sc.Trouble
		sc.Trouble = &cp
	}
	return sc
}

func cloneSchedules(src []protocol.Schedule) []protocol.Schedule {
	if src == nil {
		return nil
	}
	out := make([]protocol.Schedule, len(src))
	copy(out, src)
	var nTimes, nPreRun, nDeferred, nWebhook, nWebhookEvents, nPRTrigger, nTrouble int
	for i := range out {
		sc := &out[i]
		if sc.LastRunAt != nil {
			nTimes++
		}
		if sc.NextRunAt != nil {
			nTimes++
		}
		if sc.ExpiresAt != nil {
			nTimes++
		}
		if sc.PreRun != nil {
			nPreRun++
		}
		if sc.Deferred != nil {
			nDeferred++
		}
		if sc.Webhook != nil {
			nWebhook++
			nWebhookEvents += len(sc.Webhook.Events)
		}
		if sc.PRTrigger != nil {
			nPRTrigger++
		}
		if sc.Trouble != nil {
			nTrouble++
		}
	}
	var times []time.Time
	if nTimes > 0 {
		times = make([]time.Time, nTimes)
	}
	var preRuns []protocol.ScheduleHook
	if nPreRun > 0 {
		preRuns = make([]protocol.ScheduleHook, nPreRun)
	}
	var deferreds []protocol.ScheduleDeferral
	if nDeferred > 0 {
		deferreds = make([]protocol.ScheduleDeferral, nDeferred)
	}
	var webhooks []protocol.ScheduleWebhookTrigger
	if nWebhook > 0 {
		webhooks = make([]protocol.ScheduleWebhookTrigger, nWebhook)
	}
	var events []string
	if nWebhookEvents > 0 {
		events = make([]string, nWebhookEvents)
	}
	var prTriggers []protocol.SchedulePRTrigger
	if nPRTrigger > 0 {
		prTriggers = make([]protocol.SchedulePRTrigger, nPRTrigger)
	}
	var troubles []protocol.ScheduleTrouble
	if nTrouble > 0 {
		troubles = make([]protocol.ScheduleTrouble, nTrouble)
	}
	ti, pi, di, wi, ei, ri, tri := 0, 0, 0, 0, 0, 0, 0
	for i := range out {
		sc := &out[i]
		if sc.LastRunAt != nil {
			times[ti] = *sc.LastRunAt
			sc.LastRunAt = &times[ti]
			ti++
		}
		if sc.NextRunAt != nil {
			times[ti] = *sc.NextRunAt
			sc.NextRunAt = &times[ti]
			ti++
		}
		if sc.ExpiresAt != nil {
			times[ti] = *sc.ExpiresAt
			sc.ExpiresAt = &times[ti]
			ti++
		}
		if sc.PreRun != nil {
			preRuns[pi] = *sc.PreRun
			sc.PreRun = &preRuns[pi]
			pi++
		}
		if sc.Deferred != nil {
			deferreds[di] = *sc.Deferred
			sc.Deferred = &deferreds[di]
			di++
		}
		if sc.Webhook != nil {
			webhooks[wi] = *sc.Webhook
			if ev := webhooks[wi].Events; ev != nil {
				if len(ev) == 0 {
					webhooks[wi].Events = []string{}
				} else {
					copy(events[ei:], ev)
					webhooks[wi].Events = events[ei : ei+len(ev) : ei+len(ev)]
					ei += len(ev)
				}
			}
			sc.Webhook = &webhooks[wi]
			wi++
		}
		if sc.PRTrigger != nil {
			prTriggers[ri] = *sc.PRTrigger
			sc.PRTrigger = &prTriggers[ri]
			ri++
		}
		if sc.Trouble != nil {
			troubles[tri] = *sc.Trouble
			sc.Trouble = &troubles[tri]
			tri++
		}
	}
	return out
}

func (c *storeCache) getSchedule(id string) (protocol.Schedule, bool, uint64) {
	c.mu.RLock()
	gen := c.scheduleGen
	sc, ok := c.schedulesParsed[id]
	c.mu.RUnlock()
	if !ok {
		return protocol.Schedule{}, false, gen
	}
	return cloneSchedule(sc), true, gen
}

func (c *storeCache) cacheScheduleRead(gen uint64, sc protocol.Schedule) {
	cloned := cloneSchedule(sc)
	c.mu.Lock()
	if c.scheduleGen == gen {
		c.schedulesParsed[sc.ID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getScheduleList() ([]protocol.Schedule, bool, uint64) {
	c.mu.RLock()
	gen := c.scheduleGen
	if c.scheduleListValid {
		out := cloneSchedules(c.scheduleList)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setScheduleList(gen uint64, list []protocol.Schedule) {
	cloned := cloneSchedules(list)
	c.mu.Lock()
	if c.scheduleGen == gen {
		c.scheduleList = cloned
		c.scheduleListValid = true
		for i := range cloned {
			c.schedulesParsed[cloned[i].ID] = cloned[i]
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setSchedule(sc protocol.Schedule) {
	cloned := cloneSchedule(sc)
	c.mu.Lock()
	c.scheduleGen++
	c.schedulesParsed[sc.ID] = cloned
	c.scheduleListValid = false
	c.scheduleList = nil
	c.mu.Unlock()
}

func (c *storeCache) deleteSchedule(id string) {
	c.mu.Lock()
	c.scheduleGen++
	delete(c.schedulesParsed, id)
	c.scheduleListValid = false
	c.scheduleList = nil
	c.mu.Unlock()
}

// --- Workflow cache (parsed for linear specs, raw JSON for state-machine specs) ---

func workflowStepsCacheable(steps []protocol.WorkflowStep) bool {
	for i := range steps {
		st := &steps[i]
		if len(st.On) > 0 || st.Target != nil {
			return false
		}
		if len(st.Then) > 0 && !workflowStepsCacheable(st.Then) {
			return false
		}
		if len(st.Else) > 0 && !workflowStepsCacheable(st.Else) {
			return false
		}
		if len(st.Branches) > 0 && !workflowStepsCacheable(st.Branches) {
			return false
		}
	}
	return true
}

func workflowCacheable(wf protocol.WorkflowSpec) bool {
	return len(wf.States) == 0 && len(wf.Inputs) == 0 && wf.Subject == nil && workflowStepsCacheable(wf.Steps)
}

func cloneWorkflowSteps(src []protocol.WorkflowStep) []protocol.WorkflowStep {
	if src == nil {
		return nil
	}
	out := make([]protocol.WorkflowStep, len(src))
	copy(out, src)
	for i := range out {
		st := &out[i]
		if st.Choices != nil {
			st.Choices = slices.Clone(st.Choices)
		}
		if st.Then != nil {
			st.Then = cloneWorkflowSteps(st.Then)
		}
		if st.Else != nil {
			st.Else = cloneWorkflowSteps(st.Else)
		}
		if st.Branches != nil {
			st.Branches = cloneWorkflowSteps(st.Branches)
		}
		if st.Env != nil {
			st.Env = maps.Clone(st.Env)
		}
		if st.Outputs != nil {
			st.Outputs = slices.Clone(st.Outputs)
		}
	}
	return out
}

func cloneLinearWorkflow(wf protocol.WorkflowSpec) protocol.WorkflowSpec {
	if wf.Variables != nil {
		wf.Variables = maps.Clone(wf.Variables)
	}
	if wf.Values != nil {
		wf.Values = maps.Clone(wf.Values)
	}
	if wf.Steps != nil {
		wf.Steps = cloneWorkflowSteps(wf.Steps)
	}
	return wf
}

func makeCachedWorkflow(wf protocol.WorkflowSpec, raw []byte) cachedWorkflow {
	if workflowCacheable(wf) {
		return cachedWorkflow{wf: cloneLinearWorkflow(wf)}
	}
	return cachedWorkflow{raw: slices.Clone(raw), hasRaw: true}
}

func makeCachedWorkflowString(wf protocol.WorkflowSpec, raw string) cachedWorkflow {
	if workflowCacheable(wf) {
		return cachedWorkflow{wf: cloneLinearWorkflow(wf)}
	}
	return cachedWorkflow{raw: []byte(raw), hasRaw: true}
}

func (c *storeCache) getWorkflow(id string) (cachedWorkflow, bool, uint64) {
	c.mu.RLock()
	gen := c.workflowGen
	entry, ok := c.workflowsByID[id]
	c.mu.RUnlock()
	if !ok {
		return cachedWorkflow{}, false, gen
	}
	if !entry.hasRaw {
		entry.wf = cloneLinearWorkflow(entry.wf)
	}
	return entry, true, gen
}

func (c *storeCache) cacheWorkflowReadString(gen uint64, wf protocol.WorkflowSpec, raw string) {
	entry := makeCachedWorkflowString(wf, raw)
	c.mu.Lock()
	if c.workflowGen == gen {
		c.workflowsByID[wf.ID] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) getWorkflowList() ([]protocol.WorkflowSpec, [][]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.workflowGen
	if !c.workflowListValid {
		c.mu.RUnlock()
		return nil, nil, false, gen
	}
	n := len(c.workflowList)
	if n == 0 {
		c.mu.RUnlock()
		return nil, nil, true, gen
	}
	out := make([]protocol.WorkflowSpec, n)
	var rawByIdx [][]byte
	totalSteps := 0
	for i := range c.workflowList {
		if !c.workflowList[i].hasRaw {
			totalSteps += len(c.workflowList[i].wf.Steps)
		}
	}
	var stepSlab []protocol.WorkflowStep
	if totalSteps > 0 {
		stepSlab = make([]protocol.WorkflowStep, totalSteps)
	}
	stepOff := 0
	for i := range c.workflowList {
		if c.workflowList[i].hasRaw {
			if rawByIdx == nil {
				rawByIdx = make([][]byte, n)
			}
			rawByIdx[i] = c.workflowList[i].raw
		} else {
			wf := c.workflowList[i].wf
			if wf.Variables != nil {
				wf.Variables = maps.Clone(wf.Variables)
			}
			if wf.Values != nil {
				wf.Values = maps.Clone(wf.Values)
			}
			if wf.Steps != nil {
				if len(wf.Steps) == 0 {
					wf.Steps = []protocol.WorkflowStep{}
				} else {
					dst := stepSlab[stepOff : stepOff+len(wf.Steps) : stepOff+len(wf.Steps)]
					stepOff += len(wf.Steps)
					copy(dst, wf.Steps)
					for j := range dst {
						st := &dst[j]
						if st.Choices != nil {
							st.Choices = slices.Clone(st.Choices)
						}
						if st.Then != nil {
							st.Then = cloneWorkflowSteps(st.Then)
						}
						if st.Else != nil {
							st.Else = cloneWorkflowSteps(st.Else)
						}
						if st.Branches != nil {
							st.Branches = cloneWorkflowSteps(st.Branches)
						}
						if st.Env != nil {
							st.Env = maps.Clone(st.Env)
						}
						if st.Outputs != nil {
							st.Outputs = slices.Clone(st.Outputs)
						}
					}
					wf.Steps = dst
				}
			}
			out[i] = wf
		}
	}
	c.mu.RUnlock()
	return out, rawByIdx, true, gen
}

func (c *storeCache) setWorkflowList(gen uint64, ids []string, entries []cachedWorkflow) {
	c.mu.Lock()
	if c.workflowGen == gen {
		c.workflowList = entries
		c.workflowListValid = true
		for i := range ids {
			if i < len(entries) && ids[i] != "" {
				c.workflowsByID[ids[i]] = entries[i]
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setWorkflow(wf protocol.WorkflowSpec, raw []byte) {
	entry := makeCachedWorkflow(wf, raw)
	c.mu.Lock()
	c.workflowGen++
	c.workflowsByID[wf.ID] = entry
	c.workflowListValid = false
	c.workflowList = nil
	c.mu.Unlock()
}

func (c *storeCache) deleteWorkflow(id string) {
	c.mu.Lock()
	c.workflowGen++
	delete(c.workflowsByID, id)
	c.workflowListValid = false
	c.workflowList = nil
	c.mu.Unlock()
}

// --- Boards & Board Cards cache ---

func cloneBoardCard(c protocol.BoardCard) protocol.BoardCard {
	if c.Publication != nil {
		plan := *c.Publication
		c.Publication = &plan
	}
	if c.Attachments != nil {
		c.Attachments = slices.Clone(c.Attachments)
	}
	if c.StartedAt != nil {
		c.StartedAt = cloneTimePtr(c.StartedAt)
	}
	if c.FinishedAt != nil {
		c.FinishedAt = cloneTimePtr(c.FinishedAt)
	}
	if c.Issue != nil {
		iss := *c.Issue
		if iss.ClosingSince != nil {
			iss.ClosingSince = cloneTimePtr(iss.ClosingSince)
		}
		c.Issue = &iss
	}
	return c
}

func cloneBoardCards(src []protocol.BoardCard) []protocol.BoardCard {
	if src == nil {
		return nil
	}
	out := make([]protocol.BoardCard, len(src))
	copy(out, src)
	var nTimes, nIssues, nAtts, nPlans int
	for i := range out {
		c := &out[i]
		if c.StartedAt != nil {
			nTimes++
		}
		if c.FinishedAt != nil {
			nTimes++
		}
		if c.Issue != nil {
			nIssues++
			if c.Issue.ClosingSince != nil {
				nTimes++
			}
		}
		nAtts += len(c.Attachments)
		if c.Publication != nil {
			nPlans++
		}
	}
	var timeSlab []time.Time
	if nTimes > 0 {
		timeSlab = make([]time.Time, nTimes)
	}
	var issueSlab []protocol.BoardCardIssue
	if nIssues > 0 {
		issueSlab = make([]protocol.BoardCardIssue, nIssues)
	}
	var attSlab []protocol.SessionAttachment
	if nAtts > 0 {
		attSlab = make([]protocol.SessionAttachment, nAtts)
	}
	plans := make([]protocol.BoardPublication, nPlans)
	ti, ii, ai := 0, 0, 0
	for i := range out {
		c := &out[i]
		if c.Publication != nil {
			plans[0] = *c.Publication
			c.Publication = &plans[0]
			plans = plans[1:]
		}
		if c.Attachments != nil {
			if len(c.Attachments) == 0 {
				c.Attachments = []protocol.SessionAttachment{}
			} else {
				dst := attSlab[ai : ai+len(c.Attachments) : ai+len(c.Attachments)]
				copy(dst, c.Attachments)
				c.Attachments = dst
				ai += len(c.Attachments)
			}
		}
		if c.StartedAt != nil {
			timeSlab[ti] = *c.StartedAt
			c.StartedAt = &timeSlab[ti]
			ti++
		}
		if c.FinishedAt != nil {
			timeSlab[ti] = *c.FinishedAt
			c.FinishedAt = &timeSlab[ti]
			ti++
		}
		if c.Issue != nil {
			issueSlab[ii] = *c.Issue
			if issueSlab[ii].ClosingSince != nil {
				timeSlab[ti] = *issueSlab[ii].ClosingSince
				issueSlab[ii].ClosingSince = &timeSlab[ti]
				ti++
			}
			c.Issue = &issueSlab[ii]
			ii++
		}
	}
	return out
}

func (c *storeCache) getBoard(id string) (protocol.Board, bool, uint64) {
	c.mu.RLock()
	gen := c.boardGen
	b, ok := c.boardsByID[id]
	c.mu.RUnlock()
	return b, ok, gen
}

func (c *storeCache) cacheBoardRead(gen uint64, b protocol.Board) {
	c.mu.Lock()
	if c.boardGen == gen {
		c.boardsByID[b.ID] = b
	}
	c.mu.Unlock()
}

func (c *storeCache) getBoardList(projectID string) ([]protocol.Board, bool, uint64) {
	c.mu.RLock()
	gen := c.boardGen
	list, ok := c.boardLists[projectID]
	if ok {
		out := slices.Clone(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBoardList(projectID string, gen uint64, list []protocol.Board) {
	cp := slices.Clone(list)
	c.mu.Lock()
	if c.boardGen == gen {
		if len(c.boardLists) >= 128 {
			clear(c.boardLists)
		}
		c.boardLists[projectID] = cp
		for _, b := range cp {
			c.boardsByID[b.ID] = b
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBoard(b protocol.Board) {
	c.mu.Lock()
	c.boardGen++
	c.boardsByID[b.ID] = b
	clear(c.boardLists)
	c.mu.Unlock()
}

func (c *storeCache) deleteBoard(id string) {
	c.mu.Lock()
	c.boardGen++
	delete(c.boardsByID, id)
	clear(c.boardLists)
	c.boardCardGen++
	clear(c.boardCardsByID)
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.mu.Unlock()
}

func (c *storeCache) getBoardCard(id string) (protocol.BoardCard, bool, uint64) {
	c.mu.RLock()
	gen := c.boardCardGen
	card, ok := c.boardCardsByID[id]
	c.mu.RUnlock()
	if !ok {
		return protocol.BoardCard{}, false, gen
	}
	return cloneBoardCard(card), true, gen
}

func (c *storeCache) cacheBoardCardRead(gen uint64, card protocol.BoardCard) {
	cloned := cloneBoardCard(card)
	c.mu.Lock()
	if c.boardCardGen == gen {
		c.boardCardsByID[card.ID] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) getBoardCardsByBoard(boardID string) ([]protocol.BoardCard, bool, uint64) {
	c.mu.RLock()
	gen := c.boardCardGen
	list, ok := c.boardCardsByBoard[boardID]
	if ok {
		out := cloneBoardCards(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBoardCardsByBoard(boardID string, gen uint64, list []protocol.BoardCard) {
	cloned := cloneBoardCards(list)
	c.mu.Lock()
	if c.boardCardGen == gen {
		if len(c.boardCardsByBoard) >= 128 {
			clear(c.boardCardsByBoard)
		}
		c.boardCardsByBoard[boardID] = cloned
		for i := range cloned {
			c.boardCardsByID[cloned[i].ID] = cloned[i]
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) getBoardCardsBySession(sessionID string) ([]protocol.BoardCard, bool, uint64) {
	c.mu.RLock()
	gen := c.boardCardGen
	list, ok := c.boardCardsBySession[sessionID]
	if ok {
		out := cloneBoardCards(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBoardCardsBySession(sessionID string, gen uint64, list []protocol.BoardCard) {
	cloned := cloneBoardCards(list)
	c.mu.Lock()
	if c.boardCardGen == gen {
		if len(c.boardCardsBySession) >= 128 {
			clear(c.boardCardsBySession)
		}
		c.boardCardsBySession[sessionID] = cloned
		for i := range cloned {
			c.boardCardsByID[cloned[i].ID] = cloned[i]
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBoardCard(card protocol.BoardCard) {
	cloned := cloneBoardCard(card)
	c.mu.Lock()
	c.boardCardGen++
	c.boardCardsByID[card.ID] = cloned
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.mu.Unlock()
}

func (c *storeCache) deleteBoardCard(id string) {
	c.mu.Lock()
	c.boardCardGen++
	delete(c.boardCardsByID, id)
	clear(c.boardCardsByBoard)
	clear(c.boardCardsBySession)
	c.mu.Unlock()
}

// --- Bots, BotItems, BotSuggestions caches ---

func cloneBot(b protocol.Bot) protocol.Bot {
	if b.LastLookAroundAt != nil {
		b.LastLookAroundAt = cloneTimePtr(b.LastLookAroundAt)
	}
	if b.LastMemoryUpkeepAt != nil {
		b.LastMemoryUpkeepAt = cloneTimePtr(b.LastMemoryUpkeepAt)
	}
	return b
}

func cloneBots(src []protocol.Bot) []protocol.Bot {
	if src == nil {
		return nil
	}
	out := make([]protocol.Bot, len(src))
	for i := range src {
		out[i] = cloneBot(src[i])
	}
	return out
}

func cloneBotItemFlat(it protocol.BotItem) protocol.BotItem {
	if it.SuggestedReplies != nil {
		it.SuggestedReplies = slices.Clone(it.SuggestedReplies)
	}
	if it.Links != nil {
		it.Links = slices.Clone(it.Links)
	}
	if it.Comments != nil {
		it.Comments = slices.Clone(it.Comments)
	}
	if it.Help != nil {
		help := *it.Help
		it.Help = &help
	}
	return it
}

func makeCachedBotItem(it protocol.BotItem, raw []byte) cachedBotItem {
	if it.Studio == nil {
		return cachedBotItem{item: cloneBotItemFlat(it)}
	}
	return cachedBotItem{raw: slices.Clone(raw), hasRaw: true}
}

func (c *storeCache) getBot(idOrHandle string) (b protocol.Bot, hasBot bool, hasCounts bool, botGen uint64, countGen uint64) {
	q := strings.TrimSpace(idOrHandle)
	c.mu.RLock()
	botGen = c.botGen
	countGen = c.botCountGen
	found, ok := c.botsByID[q]
	if !ok {
		if norm := protocol.NormalizeBotHandle(q); norm != "" {
			if id, okH := c.botIDByHandle[norm]; okH {
				found, ok = c.botsByID[id]
			}
		}
	}
	if ok {
		b = cloneBot(found)
		hasBot = true
		if cnt, okC := c.botCountsByID[found.ID]; okC {
			b.NeedsYouCount = cnt.needsYou
			b.OpenItemsCount = cnt.openItems
			b.OpenSuggestions = cnt.openSuggestions
			hasCounts = true
		}
	}
	c.mu.RUnlock()
	return b, hasBot, hasCounts, botGen, countGen
}

func (c *storeCache) cacheBotRead(botGen, countGen uint64, b protocol.Bot, counts botCounts) {
	cloned := cloneBot(b)
	norm := protocol.NormalizeBotHandle(b.Handle)
	c.mu.Lock()
	if c.botGen == botGen {
		c.botsByID[b.ID] = cloned
		if norm != "" {
			c.botIDByHandle[norm] = b.ID
		}
	}
	if c.botCountGen == countGen {
		c.botCountsByID[b.ID] = counts
	}
	c.mu.Unlock()
}

func (c *storeCache) cacheBotCounts(countGen uint64, botID string, counts botCounts) {
	c.mu.Lock()
	if c.botCountGen == countGen {
		c.botCountsByID[botID] = counts
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotList() ([]protocol.Bot, bool, uint64, uint64) {
	c.mu.RLock()
	botGen := c.botGen
	countGen := c.botCountGen
	if c.botListValid {
		out := cloneBots(c.botList)
		c.mu.RUnlock()
		return out, true, botGen, countGen
	}
	c.mu.RUnlock()
	return nil, false, botGen, countGen
}

func (c *storeCache) setBotList(botGen, countGen uint64, list []protocol.Bot) {
	cloned := cloneBots(list)
	if cloned == nil {
		cloned = []protocol.Bot{}
	}
	c.mu.Lock()
	if c.botGen == botGen && c.botCountGen == countGen {
		c.botList = cloned
		c.botListValid = true
		for i := range cloned {
			b := cloned[i]
			c.botsByID[b.ID] = b
			if norm := protocol.NormalizeBotHandle(b.Handle); norm != "" {
				c.botIDByHandle[norm] = b.ID
			}
			c.botCountsByID[b.ID] = botCounts{
				needsYou:        b.NeedsYouCount,
				openItems:       b.OpenItemsCount,
				openSuggestions: b.OpenSuggestions,
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBot(b protocol.Bot) {
	cloned := cloneBot(b)
	norm := protocol.NormalizeBotHandle(b.Handle)
	c.mu.Lock()
	c.botGen++
	if prev, existed := c.botsByID[b.ID]; existed {
		prevNorm := protocol.NormalizeBotHandle(prev.Handle)
		if prevNorm != "" && prevNorm != norm {
			delete(c.botIDByHandle, prevNorm)
		}
	}
	c.botsByID[b.ID] = cloned
	if norm != "" {
		c.botIDByHandle[norm] = b.ID
	}
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

func (c *storeCache) deleteBot(id string) {
	c.mu.Lock()
	c.botGen++
	c.botCountGen++
	if prev, ok := c.botsByID[id]; ok {
		if norm := protocol.NormalizeBotHandle(prev.Handle); norm != "" {
			delete(c.botIDByHandle, norm)
		}
		delete(c.botsByID, id)
	} else {
		clear(c.botIDByHandle)
	}
	delete(c.botCountsByID, id)
	c.botListValid = false
	c.botList = nil
	delete(c.botItemMaxNum, id)
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botSugGen++
	clear(c.botSugByID)
	clear(c.botSugLists)
	c.botAccessGen++
	delete(c.botAccessList, id)
	c.botConnGen++
	clear(c.botConnsByID)
	delete(c.botConnsByBot, id)
	c.botChatGen++
	clear(c.botChatsByID)
	clear(c.botChatsList)
	c.mu.Unlock()
}

func (c *storeCache) getBotItem(id string) (cachedBotItem, bool, uint64) {
	c.mu.RLock()
	gen := c.botItemGen
	entry, ok := c.botItemsByID[id]
	c.mu.RUnlock()
	if !ok {
		return cachedBotItem{}, false, gen
	}
	if !entry.hasRaw {
		entry.item = cloneBotItemFlat(entry.item)
	}
	return entry, true, gen
}

func (c *storeCache) cacheBotItemRead(gen uint64, it protocol.BotItem, raw []byte) {
	entry := makeCachedBotItem(it, raw)
	c.mu.Lock()
	if c.botItemGen == gen {
		c.botItemsByID[it.ID] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotItemList(req protocol.BotItemListRequest) ([]protocol.BotItem, [][]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.botItemGen
	entries, ok := c.botItemLists[req]
	if !ok {
		c.mu.RUnlock()
		return nil, nil, false, gen
	}
	out := make([]protocol.BotItem, len(entries))
	var rawByIdx [][]byte
	for i := range entries {
		if entries[i].hasRaw {
			if rawByIdx == nil {
				rawByIdx = make([][]byte, len(entries))
			}
			rawByIdx[i] = entries[i].raw
		} else {
			out[i] = cloneBotItemFlat(entries[i].item)
		}
	}
	c.mu.RUnlock()
	return out, rawByIdx, true, gen
}

func (c *storeCache) setBotItemList(req protocol.BotItemListRequest, gen uint64, entries []cachedBotItem) {
	c.mu.Lock()
	if c.botItemGen == gen {
		if len(c.botItemLists) >= 128 {
			clear(c.botItemLists)
		}
		c.botItemLists[req] = entries
	}
	c.mu.Unlock()
}

func (c *storeCache) afterSaveBotItem(botID string, num int) {
	c.mu.Lock()
	if cur, ok := c.botItemMaxNum[botID]; !ok || num > cur {
		c.botItemMaxNum[botID] = num
	}
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botCountGen++
	clear(c.botCountsByID)
	c.botGen++
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotItems() {
	c.mu.Lock()
	c.botItemGen++
	clear(c.botItemsByID)
	clear(c.botItemLists)
	c.botCountGen++
	clear(c.botCountsByID)
	c.botGen++
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

func (c *storeCache) getBotSuggestion(id string) (protocol.BotSuggestion, bool, uint64) {
	c.mu.RLock()
	gen := c.botSugGen
	sug, ok := c.botSugByID[id]
	c.mu.RUnlock()
	return sug, ok, gen
}

func (c *storeCache) cacheBotSuggestionRead(gen uint64, sug protocol.BotSuggestion) {
	c.mu.Lock()
	if c.botSugGen == gen {
		c.botSugByID[sug.ID] = sug
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotSuggestionList(botID string, includeResolved bool) ([]protocol.BotSuggestion, bool, uint64) {
	key := botSugListKey{botID: botID, includeResolved: includeResolved}
	c.mu.RLock()
	gen := c.botSugGen
	list, ok := c.botSugLists[key]
	if ok {
		out := make([]protocol.BotSuggestion, len(list))
		copy(out, list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBotSuggestionList(botID string, includeResolved bool, gen uint64, list []protocol.BotSuggestion) {
	key := botSugListKey{botID: botID, includeResolved: includeResolved}
	cp := make([]protocol.BotSuggestion, len(list))
	copy(cp, list)
	c.mu.Lock()
	if c.botSugGen == gen {
		if len(c.botSugLists) >= 128 {
			clear(c.botSugLists)
		}
		c.botSugLists[key] = cp
		for _, sug := range cp {
			c.botSugByID[sug.ID] = sug
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setBotSuggestion(sug protocol.BotSuggestion) {
	c.mu.Lock()
	c.botSugGen++
	c.botSugByID[sug.ID] = sug
	clear(c.botSugLists)
	c.botCountGen++
	clear(c.botCountsByID)
	c.botGen++
	c.botListValid = false
	c.botList = nil
	c.mu.Unlock()
}

// --- Bot Access Rules, Connectors, and Chats caches ---

func cloneBotConnector(conn protocol.BotConnector) protocol.BotConnector {
	if len(conn.Config) > 0 {
		conn.Config = maps.Clone(conn.Config)
	}
	if len(conn.Refused) > 0 {
		conn.Refused = slices.Clone(conn.Refused)
	}
	return conn
}

func cloneBotConnectors(src []protocol.BotConnector) []protocol.BotConnector {
	out := make([]protocol.BotConnector, len(src))
	for i := range src {
		out[i] = cloneBotConnector(src[i])
	}
	return out
}

func (c *storeCache) getBotAccessRules(botID string) ([]protocol.BotAccessRule, bool, uint64) {
	c.mu.RLock()
	gen := c.botAccessGen
	list, ok := c.botAccessList[botID]
	if ok {
		out := make([]protocol.BotAccessRule, len(list))
		copy(out, list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBotAccessRules(botID string, gen uint64, list []protocol.BotAccessRule) {
	cp := make([]protocol.BotAccessRule, len(list))
	copy(cp, list)
	c.mu.Lock()
	if c.botAccessGen == gen {
		if len(c.botAccessList) >= 256 {
			clear(c.botAccessList)
		}
		c.botAccessList[botID] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotAccessRules(botID string) {
	c.mu.Lock()
	c.botAccessGen++
	if botID == "" {
		clear(c.botAccessList)
	} else {
		delete(c.botAccessList, botID)
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotConnector(id string) (protocol.BotConnector, string, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.botConnGen
	entry, ok := c.botConnsByID[id]
	c.mu.RUnlock()
	if !ok {
		return protocol.BotConnector{}, "", false, false, gen
	}
	if !entry.found {
		return protocol.BotConnector{}, "", false, true, gen
	}
	return cloneBotConnector(entry.conn), entry.secret, true, true, gen
}

func (c *storeCache) cacheBotConnectorRead(gen uint64, id string, conn protocol.BotConnector, secret string, found bool) {
	entry := cachedBotConnector{found: found}
	if found {
		entry.conn = cloneBotConnector(conn)
		entry.secret = secret
	}
	c.mu.Lock()
	if c.botConnGen == gen {
		if len(c.botConnsByID) >= 512 {
			clear(c.botConnsByID)
		}
		c.botConnsByID[id] = entry
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotConnectorList(botID string) ([]protocol.BotConnector, bool, uint64) {
	c.mu.RLock()
	gen := c.botConnGen
	list, ok := c.botConnsByBot[botID]
	if ok {
		out := cloneBotConnectors(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBotConnectorList(botID string, gen uint64, list []protocol.BotConnector) {
	cp := cloneBotConnectors(list)
	c.mu.Lock()
	if c.botConnGen == gen {
		if len(c.botConnsByBot) >= 256 {
			clear(c.botConnsByBot)
		}
		c.botConnsByBot[botID] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotConnectors(id, botID string) {
	c.mu.Lock()
	c.botConnGen++
	if id != "" {
		delete(c.botConnsByID, id)
	} else {
		clear(c.botConnsByID)
	}
	if botID != "" {
		delete(c.botConnsByBot, botID)
	} else {
		clear(c.botConnsByBot)
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotChat(address string) (BotChat, bool, bool, uint64) {
	c.mu.RLock()
	gen := c.botChatGen
	entry, ok := c.botChatsByID[address]
	c.mu.RUnlock()
	if !ok {
		return BotChat{}, false, false, gen
	}
	return entry.chat, entry.found, true, gen
}

func (c *storeCache) cacheBotChatRead(gen uint64, address string, chat BotChat, found bool) {
	c.mu.Lock()
	if c.botChatGen == gen {
		if len(c.botChatsByID) >= 1024 {
			clear(c.botChatsByID)
		}
		c.botChatsByID[address] = cachedBotChat{chat: chat, found: found}
	}
	c.mu.Unlock()
}

func (c *storeCache) getBotChatList(connectorID string, limit int) ([]BotChat, bool, uint64) {
	key := botChatListKey{connectorID: connectorID, limit: limit}
	c.mu.RLock()
	gen := c.botChatGen
	list, ok := c.botChatsList[key]
	if ok {
		var out []BotChat
		if len(list) > 0 {
			out = make([]BotChat, len(list))
			copy(out, list)
		}
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setBotChatList(connectorID string, limit int, gen uint64, list []BotChat) {
	key := botChatListKey{connectorID: connectorID, limit: limit}
	var cp []BotChat
	if len(list) > 0 {
		cp = make([]BotChat, len(list))
		copy(cp, list)
	}
	c.mu.Lock()
	if c.botChatGen == gen {
		if len(c.botChatsList) >= 256 {
			clear(c.botChatsList)
		}
		c.botChatsList[key] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) setBotChat(chat BotChat) {
	c.mu.Lock()
	c.botChatGen++
	if len(c.botChatsByID) >= 1024 {
		clear(c.botChatsByID)
	}
	c.botChatsByID[chat.Address] = cachedBotChat{chat: chat, found: true}
	clear(c.botChatsList)
	c.mu.Unlock()
}

func (c *storeCache) invalidateBotChats() {
	c.mu.Lock()
	c.botChatGen++
	clear(c.botChatsByID)
	clear(c.botChatsList)
	c.mu.Unlock()
}

// --- Plugins cache (raw JSON) ---

func (c *storeCache) getPlugin(id string) ([]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.pluginGen
	raw, ok := c.pluginsByID[id]
	c.mu.RUnlock()
	return raw, ok, gen
}

func (c *storeCache) cachePluginRead(gen uint64, id string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	if c.pluginGen == gen {
		c.pluginsByID[id] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) getPluginList() ([][]byte, bool, uint64) {
	c.mu.RLock()
	gen := c.pluginGen
	if c.pluginListValid {
		raws := c.pluginListRaw
		c.mu.RUnlock()
		return raws, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setPluginList(gen uint64, ids []string, raws [][]byte) {
	c.mu.Lock()
	if c.pluginGen == gen {
		c.pluginListRaw = raws
		c.pluginListValid = true
		for i := range ids {
			if i < len(raws) && ids[i] != "" {
				c.pluginsByID[ids[i]] = raws[i]
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setPlugin(id string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	c.pluginGen++
	c.pluginsByID[id] = cp
	c.pluginListValid = false
	c.pluginListRaw = nil
	c.mu.Unlock()
}

func (c *storeCache) deletePlugin(id string) {
	c.mu.Lock()
	c.pluginGen++
	delete(c.pluginsByID, id)
	c.pluginListValid = false
	c.pluginListRaw = nil
	c.mu.Unlock()
}

// preparedStmts caches compiled *sql.Stmt instances for hot read and write queries,
// avoiding repeated SQLite SQL parsing and VDBE compilation in modernc.org/sqlite.
type preparedStmts struct {
	// Writer statements (on s.db, executed under s.mu)
	beginTx                     *sql.Stmt
	commitTx                    *sql.Stmt
	rollbackTx                  *sql.Stmt
	insertTimeline              *sql.Stmt
	insertTimelineBatch64       *sql.Stmt
	updateTimelineStreaming     *sql.Stmt
	updateTimelineFull          *sql.Stmt
	selectTimelineMeta          *sql.Stmt
	selectTimelineMetaAndSearch *sql.Stmt
	upsertAgent                 *sql.Stmt
	upsertWorkspace             *sql.Stmt
	upsertProject               *sql.Stmt
	upsertSchedule              *sql.Stmt
	upsertWorkflow              *sql.Stmt
	upsertBoard                 *sql.Stmt
	upsertBoardCard             *sql.Stmt
	upsertBot                   *sql.Stmt
	upsertBotItem               *sql.Stmt
	upsertBotSuggestion         *sql.Stmt
	upsertBotAccessRule         *sql.Stmt
	upsertBotConnectorSecret    *sql.Stmt
	upsertBotConnectorNoSecret  *sql.Stmt
	upsertBotChat               *sql.Stmt
	upsertPlugin                *sql.Stmt
	insertUsageRecord           *sql.Stmt
	upsertMcpServer             *sql.Stmt
	deleteMcpServer             *sql.Stmt
	upsertCloudNode             *sql.Stmt
	deleteCloudNode             *sql.Stmt
	insertSettledRule           *sql.Stmt
	upsertControlTask           *sql.Stmt
	deleteControlTask           *sql.Stmt
	upsertSessionPRRef          *sql.Stmt
	deleteSessionPRRefs         *sql.Stmt
	upsertRule                  *sql.Stmt
	saveTaskRecord              *sql.Stmt
	replaceTaskCopy             *sql.Stmt
	selectTaskData              *sql.Stmt
	selectTaskAcceptBatch64     *sql.Stmt
	upsertTaskCopy              *sql.Stmt
	upsertTaskCopyBatch64       *sql.Stmt
	mergeFleetMember            *sql.Stmt
	getConnectedHostWrite       *sql.Stmt
	upsertConnectedHost         *sql.Stmt
	deleteConnectedHost         *sql.Stmt
	saveArenaResult             *sql.Stmt
	maxBotItemNum               *sql.Stmt
	selectSearchText            *sql.Stmt
	updateSearchText            *sql.Stmt
	deleteSearchText            *sql.Stmt
	insertSearchText            *sql.Stmt
	insertSearchTextBatch64     *sql.Stmt
	deleteAgentFileTool         *sql.Stmt
	insertAgentFile             *sql.Stmt
	insertAgentFileBatch64      *sql.Stmt
	cloneSrcMeta                *sql.Stmt
	cloneSrcMetaMax             *sql.Stmt
	cloneTimelineFull           *sql.Stmt
	cloneTimelineMax            *sql.Stmt
	cloneSearchFull             *sql.Stmt
	cloneSearchMax              *sql.Stmt
	cloneFilesFull              *sql.Stmt
	cloneFilesMax               *sql.Stmt
	getSavedPromptID            *sql.Stmt
	upsertSavedPrompt           *sql.Stmt
	deleteSavedPrompt           *sql.Stmt
	upsertReviewNote            *sql.Stmt
	deleteReviewNotesWS         *sql.Stmt
	upsertLaunchConfig          *sql.Stmt
	deleteLaunchConfig          *sql.Stmt
	updatePrincipal             *sql.Stmt
	upsertLabel                 *sql.Stmt
	upsertProfile               *sql.Stmt
	deleteProfile               *sql.Stmt
	upsertPluginSettings        *sql.Stmt
	upsertReviewRun             *sql.Stmt
	upsertRestack               *sql.Stmt
	upsertSessionMove           *sql.Stmt
	upsertSessionImport         *sql.Stmt
	upsertMirror                *sql.Stmt
	upsertParkedSession         *sql.Stmt
	upsertKnowledge             *sql.Stmt

	// Reader statements (on s.roDB(), safe for concurrent use)
	getProject              *sql.Stmt
	findProjectByPath       *sql.Stmt
	getWorkspace            *sql.Stmt
	getAgent                *sql.Stmt
	fetchTimelineActive     *sql.Stmt
	fetchTimelineAll        *sql.Stmt
	timelineMaxSeq          *sql.Stmt
	timelineHeadSeq         *sql.Stmt
	hasTimelineRowsAfter    *sql.Stmt
	hasTimelineRowsBefore   *sql.Stmt
	activeRowsBefore        *sql.Stmt
	activeRowsRange         *sql.Stmt
	prevDiffTurnSeq         *sql.Stmt
	prevLegacyTurnStop      *sql.Stmt
	listTimelinePrompts     *sql.Stmt
	turnRows                *sql.Stmt
	findTimelineByItemID    *sql.Stmt
	firstUserItem           *sql.Stmt
	firstExchangeReplies    *sql.Stmt
	listAgentsByWSActive    *sql.Stmt
	listAgentsByWSAll       *sql.Stmt
	listAgentsActive        *sql.Stmt
	listAgentsAll           *sql.Stmt
	listWorkspacesActive    *sql.Stmt
	listWorkspacesAll       *sql.Stmt
	principalForCredential  *sql.Stmt
	listBotItemCounts       *sql.Stmt
	listBotSuggestionCounts *sql.Stmt
	searchTextFTSSingleTerm *sql.Stmt
	selectTimelineItemJSON  *sql.Stmt
	sessionFilesByPrefix    *sql.Stmt
	sessionFilesBySession   *sql.Stmt
	getSchedule             *sql.Stmt
	listSchedules           *sql.Stmt
	getWorkflow             *sql.Stmt
	listWorkflows           *sql.Stmt
	getBoard                *sql.Stmt
	listBoardsAll           *sql.Stmt
	listBoardsByProject     *sql.Stmt
	getBoardCard            *sql.Stmt
	listBoardCards          *sql.Stmt
	boardCardsForSession    *sql.Stmt
	getBot                  *sql.Stmt
	listBots                *sql.Stmt
	botItemCountsByBot      *sql.Stmt
	botSugCountByBot        *sql.Stmt
	getBotItem              *sql.Stmt
	listBotItemsByBotOpen   *sql.Stmt
	getBotSuggestion        *sql.Stmt
	listBotSugsAll          *sql.Stmt
	listBotSugsOpen         *sql.Stmt
	listBotAccessRules      *sql.Stmt
	getBotConnector         *sql.Stmt
	listBotConnectors       *sql.Stmt
	getBotChat              *sql.Stmt
	listBotChats            *sql.Stmt
	getPlugin               *sql.Stmt
	listPlugins             *sql.Stmt
	usageMinEnded           *sql.Stmt
	usageRecordsSince       *sql.Stmt
	usageRecordsAll         *sql.Stmt
	usageHistoryUniform     *sql.Stmt
	usageTokens             *sql.Stmt
	listMcpServers          *sql.Stmt
	listCloudNodes          *sql.Stmt
	isRuleSettled           *sql.Stmt
	listControlTasks        *sql.Stmt
	retiredTimelineSeqs     *sql.Stmt
	listSecrets             *sql.Stmt
	getSecret               *sql.Stmt
	listProjects            *sql.Stmt
	listSessionPRRefsBySess *sql.Stmt
	listSessionPRRefsAll    *sql.Stmt
	listSessionPRRefsByURL  *sql.Stmt
	listRules               *sql.Stmt
	taskRevision            *sql.Stmt
	taskRecordsAfter        *sql.Stmt
	taskRecordsAll          *sql.Stmt
	ownTaskRecords          *sql.Stmt
	taskRecordByID          *sql.Stmt
	taskRecordOfSession     *sql.Stmt
	arenaResultsAll         *sql.Stmt
	arenaResultsByProject   *sql.Stmt
	listSavedPrompts        *sql.Stmt
	getReviewNote           *sql.Stmt
	listReviewNotes         *sql.Stmt
	getLaunchConfig         *sql.Stmt
	getPrincipal            *sql.Stmt
	listPrincipals          *sql.Stmt
	listLabels              *sql.Stmt
	listProfiles            *sql.Stmt
	getPluginSettings       *sql.Stmt
	listFleetMembers        *sql.Stmt
	listConnectedHosts      *sql.Stmt
	getReviewRunByID        *sql.Stmt
	getReviewRunByReviewer  *sql.Stmt
	getRestack              *sql.Stmt
	listPendingRestacks     *sql.Stmt
	listSessionMoves        *sql.Stmt
	getSessionImport        *sql.Stmt
	getStoreMeta            *sql.Stmt
	getScheduleRun          *sql.Stmt
	listMirrors             *sql.Stmt
	listPromptUses          *sql.Stmt
	listKnowledgeActive     *sql.Stmt
	getKnowledgeByIDActive  *sql.Stmt
}

func (s *Store) prepareHotStmts() error {
	w := s.db
	r := s.roDB()
	ps := &preparedStmts{}
	var err error
	prep := func(db *sql.DB, dst **sql.Stmt, q string) {
		if err != nil {
			return
		}
		*dst, err = db.Prepare(q)
	}

	// Writer statements
	if s.readDB != s.db {
		prep(w, &ps.beginTx, `BEGIN IMMEDIATE`)
		prep(w, &ps.commitTx, `COMMIT`)
		prep(w, &ps.rollbackTx, `ROLLBACK`)
	}
	prep(w, &ps.insertTimeline, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES (?, ?, ?, 0, ?, ?, ?, ?, ?)`)
	prep(w, &ps.insertTimelineBatch64, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, 0, ?, ?, ?, ?, ?),`, 64), `,`))
	prep(w, &ps.updateTimelineStreaming, `UPDATE timeline_rows SET item_json = ? WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.updateTimelineFull, `UPDATE timeline_rows SET item_json = ?, item_type = ?, turn_id = ?, item_id = ? WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.selectTimelineMeta, `SELECT ts, retired, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND seq = ?`)
	prep(w, &ps.selectTimelineMetaAndSearch, `SELECT t.ts, t.retired, t.item_type, t.turn_id, t.item_id, s.kind, s.text FROM timeline_rows t LEFT JOIN session_search_text s ON s.session_id = t.session_id AND s.seq = t.seq AND s.kind != ? WHERE t.session_id = ? AND t.seq = ?`)
	prep(w, &ps.upsertAgent, `INSERT INTO sessions(id, workspace_id, cwd, archived, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertWorkspace, `INSERT INTO workspaces(id, project_id, cwd, archived, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, cwd=excluded.cwd, archived=excluded.archived, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertProject, `INSERT INTO projects(id, path, name, data, seq, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET path=excluded.path, name=excluded.name, data=excluded.data, seq=excluded.seq, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertSchedule, `INSERT INTO schedules(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertWorkflow, `INSERT INTO workflows(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBoard, `INSERT INTO boards(id, project_id, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data`)
	prep(w, &ps.upsertBoardCard, `INSERT INTO board_cards(id, board_id, session_id, data, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET board_id=excluded.board_id, session_id=excluded.session_id, data=excluded.data`)
	prep(w, &ps.upsertBot, `INSERT INTO bots(id, handle, data, updated_at) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET handle=excluded.handle, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotItem, `INSERT INTO bot_items(id, bot_id, group_id, number, status, data, updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET bot_id=excluded.bot_id, group_id=excluded.group_id, number=excluded.number, status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotSuggestion, `INSERT INTO bot_suggestions(id, bot_id, status, data, updated_at) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotAccessRule, `INSERT INTO bot_access_rules(id, bot_id, source, principal, data, added_at) VALUES(?,?,?,?,?,?) ON CONFLICT(bot_id, source, principal) DO UPDATE SET id=excluded.id, data=excluded.data, added_at=excluded.added_at`)
	prep(w, &ps.upsertBotConnectorSecret, `INSERT INTO bot_connectors(id, bot_id, kind, webhook_secret, data, updated_at) VALUES(?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, webhook_secret=excluded.webhook_secret, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotConnectorNoSecret, `INSERT INTO bot_connectors(id, bot_id, kind, webhook_secret, data, updated_at) VALUES(?,?,?,'',?,?) ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertBotChat, `INSERT INTO bot_chats(address, connector_id, data, updated_at) VALUES(?,?,?,?) ON CONFLICT(address) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertPlugin, `INSERT INTO plugins(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.insertUsageRecord, `INSERT INTO usage_records(turn_id, session_id, project_id, project, workdir, provider, model, ended_at, input_tokens, cached_input_tokens, output_tokens, cost_usd, cost_unknown) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(turn_id) DO NOTHING`)
	prep(w, &ps.upsertMcpServer, `INSERT INTO mcp_servers(scope, scope_id, name, disabled, config, updated_at) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(scope, scope_id, name) DO UPDATE SET disabled=excluded.disabled, config=excluded.config, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteMcpServer, `DELETE FROM mcp_servers WHERE scope = ? AND scope_id = ? AND name = ?`)
	prep(w, &ps.upsertCloudNode, `INSERT INTO cloud_nodes(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteCloudNode, `DELETE FROM cloud_nodes WHERE id = ?`)
	prep(w, &ps.insertSettledRule, `INSERT INTO settled_rules(scope_id, rule, settled_at) VALUES (?, ?, ?) ON CONFLICT(scope_id, rule) DO NOTHING`)
	prep(w, &ps.upsertControlTask, `INSERT INTO control_tasks(key, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(key) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteControlTask, `DELETE FROM control_tasks WHERE key = ?`)
	prep(w, &ps.upsertSessionPRRef, `INSERT INTO session_pr_refs(session_id, url, data, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(session_id, url) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteSessionPRRefs, `DELETE FROM session_pr_refs WHERE session_id = ?`)
	prep(w, &ps.upsertRule, `INSERT INTO rules(id, project_id, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET project_id=excluded.project_id, data=excluded.data`)
	prep(w, &ps.saveTaskRecord, `INSERT INTO task_records(server_id, id, session_id, rev, data) VALUES (?1, ?2, ?3, max(?4, (SELECT coalesce(max(rev), 0) + 1 FROM task_records WHERE server_id = ?1)), ?5) ON CONFLICT(server_id, id) DO UPDATE SET session_id=excluded.session_id, rev=excluded.rev, data=excluded.data RETURNING rev`)
	prep(w, &ps.replaceTaskCopy, `UPDATE task_records SET data = ? WHERE server_id = ? AND id = ?`)
	prep(w, &ps.selectTaskData, `SELECT data FROM task_records WHERE server_id = ? AND id = ?`)
	prep(w, &ps.selectTaskAcceptBatch64, `SELECT id, data FROM task_records WHERE server_id = ? AND id IN (`+strings.TrimSuffix(strings.Repeat(`?,`, 64), `,`)+`) AND (instr(data, '"acceptance"') > 0 OR instr(data, '"editedAt"') > 0)`)
	prep(w, &ps.upsertTaskCopy, `INSERT OR REPLACE INTO task_records(server_id, id, session_id, rev, data) VALUES (?, ?, ?, ?, ?)`)
	prep(w, &ps.upsertTaskCopyBatch64, `INSERT OR REPLACE INTO task_records(server_id, id, session_id, rev, data) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?),`, 64), `,`))
	prep(w, &ps.mergeFleetMember, `INSERT INTO fleet_members(server_id, name, joined_at, removed_at, control_at, entry_addresses, entry_key, entry_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(server_id) DO UPDATE SET name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE name END, joined_at = max(joined_at, excluded.joined_at), removed_at = max(removed_at, excluded.removed_at), control_at = max(control_at, excluded.control_at), entry_addresses = CASE WHEN excluded.entry_at > entry_at THEN excluded.entry_addresses ELSE entry_addresses END, entry_key = CASE WHEN excluded.entry_at > entry_at THEN excluded.entry_key ELSE entry_key END, entry_at = max(entry_at, excluded.entry_at)`)
	prep(w, &ps.getConnectedHostWrite, `SELECT data FROM connected_hosts WHERE id = ?`)
	prep(w, &ps.upsertConnectedHost, `INSERT INTO connected_hosts(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteConnectedHost, `DELETE FROM connected_hosts WHERE id = ?`)
	prep(w, &ps.saveArenaResult, `INSERT INTO arena_results(group_id, project_id, decided_at, data) VALUES (?, ?, ?, ?) ON CONFLICT(group_id) DO UPDATE SET decided_at = excluded.decided_at, data = excluded.data`)
	prep(w, &ps.maxBotItemNum, `SELECT COALESCE(MAX(number), 0) FROM bot_items WHERE bot_id = ?`)
	prep(w, &ps.selectSearchText, `SELECT kind, text FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`)
	prep(w, &ps.updateSearchText, `UPDATE session_search_text SET text = ?, ts = ? WHERE session_id = ? AND seq = ? AND kind = ?`)
	prep(w, &ps.deleteSearchText, `DELETE FROM session_search_text WHERE session_id = ? AND seq = ? AND kind != ?`)
	prep(w, &ps.insertSearchText, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES (?, ?, ?, ?, ?)`)
	prep(w, &ps.insertSearchTextBatch64, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?),`, 64), `,`))
	prep(w, &ps.deleteAgentFileTool, `DELETE FROM session_files WHERE session_id = ? AND turn_seq = ? AND source = ?`)
	prep(w, &ps.insertAgentFile, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.insertAgentFileBatch64, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) VALUES `+strings.TrimSuffix(strings.Repeat(`(?, ?, ?, ?, ?, ?),`, 64), `,`)+` ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.cloneSrcMeta, `SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0`)
	prep(w, &ps.cloneSrcMetaMax, `SELECT COUNT(*), COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq <= ?`)
	prep(w, &ps.cloneTimelineFull, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND retired = 0 ORDER BY seq ASC`)
	prep(w, &ps.cloneTimelineMax, `INSERT INTO timeline_rows(session_id, epoch, seq, retired, ts, item_json, item_type, turn_id, item_id) SELECT ?, ?, seq, 0, ?, item_json, item_type, turn_id, item_id FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq <= ? ORDER BY seq ASC`)
	prep(w, &ps.cloneSearchFull, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) SELECT ?, seq, kind, text, ? FROM session_search_text WHERE session_id = ? AND kind != ? AND text != ''`)
	prep(w, &ps.cloneSearchMax, `INSERT INTO session_search_text(session_id, seq, kind, text, ts) SELECT ?, seq, kind, text, ? FROM session_search_text WHERE session_id = ? AND kind != ? AND seq <= ? AND text != ''`)
	prep(w, &ps.cloneFilesFull, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) SELECT ?, ?, path, turn_seq, ?, source FROM session_files WHERE session_id = ? AND source = ? ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.cloneFilesMax, `INSERT INTO session_files(session_id, workspace_id, path, turn_seq, ts, source) SELECT ?, ?, path, turn_seq, ?, source FROM session_files WHERE session_id = ? AND source = ? AND turn_seq <= ? ON CONFLICT(session_id, path, turn_seq) DO NOTHING`)
	prep(w, &ps.getSavedPromptID, `SELECT id FROM saved_prompts WHERE name = ?`)
	prep(w, &ps.upsertSavedPrompt, `INSERT INTO saved_prompts(id, name, data, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name=excluded.name, data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteSavedPrompt, `DELETE FROM saved_prompts WHERE name = ?`)
	prep(w, &ps.upsertReviewNote, `INSERT INTO review_notes(id, workspace_id, data, created_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, data=excluded.data`)
	prep(w, &ps.deleteReviewNotesWS, `DELETE FROM review_notes WHERE workspace_id = ?`)
	prep(w, &ps.upsertLaunchConfig, `INSERT INTO session_launch_configs(session_id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(session_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteLaunchConfig, `DELETE FROM session_launch_configs WHERE session_id = ?`)
	prep(w, &ps.updatePrincipal, `UPDATE access_principals SET data = ? WHERE id = ?`)
	prep(w, &ps.upsertLabel, `INSERT INTO workspace_labels(id, name, color, seq) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET name=excluded.name, color=excluded.color, seq=excluded.seq`)
	prep(w, &ps.upsertProfile, `INSERT INTO session_profiles(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.deleteProfile, `DELETE FROM session_profiles WHERE id = ?`)
	prep(w, &ps.upsertPluginSettings, `INSERT INTO plugin_settings(plugin_id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(plugin_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertReviewRun, `INSERT INTO review_runs(id, workspace_id, session_id, reviewer_session_id, status, data, created_at) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, session_id=excluded.session_id, reviewer_session_id=excluded.reviewer_session_id, status=excluded.status, data=excluded.data`)
	prep(w, &ps.upsertRestack, `INSERT INTO restacks(id, workspace_id, status, data, created_at) VALUES (?, ?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET workspace_id=excluded.workspace_id, status=excluded.status, data=excluded.data`)
	prep(w, &ps.upsertSessionMove, `INSERT INTO session_moves(id, session_id, data, updated_at) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertSessionImport, `INSERT INTO session_imports(copy_id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(copy_id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertMirror, `INSERT INTO mirrors(id, data, updated_at) VALUES (?, ?, ?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`)
	prep(w, &ps.upsertParkedSession, `INSERT INTO session_parked_sessions(session_id, provider, parked_seq, parked_at, persistence_json) VALUES (?, ?, ?, ?, ?) ON CONFLICT(session_id, provider) DO UPDATE SET parked_seq=excluded.parked_seq, parked_at=excluded.parked_at, persistence_json=excluded.persistence_json`)
	prep(w, &ps.upsertKnowledge, `INSERT INTO knowledge_entries(id, kind, scope, project_id, key, title, summary, body, tags_json, version, author_id, author, created_at, updated_at, deleted) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0) ON CONFLICT(id) DO UPDATE SET kind=excluded.kind, scope=excluded.scope, project_id=excluded.project_id, key=excluded.key, title=excluded.title, summary=excluded.summary, body=excluded.body, tags_json=excluded.tags_json, version=excluded.version, author_id=excluded.author_id, author=excluded.author, created_at=excluded.created_at, updated_at=excluded.updated_at, deleted=0`)

	// Reader statements
	prep(r, &ps.getProject, `SELECT data FROM projects WHERE id = ?`)
	prep(r, &ps.findProjectByPath, `SELECT data FROM projects WHERE path = ?`)
	prep(r, &ps.getWorkspace, `SELECT data FROM workspaces WHERE id = ?`)
	prep(r, &ps.getAgent, `SELECT data FROM sessions WHERE id = ?`)
	prep(r, &ps.fetchTimelineActive, `SELECT epoch, seq, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? ORDER BY seq ASC LIMIT ?`)
	prep(r, &ps.fetchTimelineAll, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND seq > ? ORDER BY seq ASC LIMIT ?`)
	prep(r, &ps.timelineMaxSeq, `SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ?`)
	prep(r, &ps.timelineHeadSeq, `SELECT COALESCE(MAX(seq), 0) FROM timeline_rows WHERE session_id = ? AND retired = 0`)
	prep(r, &ps.hasTimelineRowsAfter, `SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ?)`)
	prep(r, &ps.hasTimelineRowsBefore, `SELECT EXISTS(SELECT 1 FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ?)`)
	prep(r, &ps.activeRowsBefore, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? ORDER BY seq DESC LIMIT ?`)
	prep(r, &ps.activeRowsRange, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq > ? AND seq < ? ORDER BY seq ASC`)
	prep(r, &ps.prevDiffTurnSeq, `SELECT seq FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? AND turn_id != ? ORDER BY seq DESC LIMIT 1`)
	prep(r, &ps.prevLegacyTurnStop, `SELECT seq, turn_id, item_type FROM timeline_rows WHERE session_id = ? AND retired = 0 AND seq < ? AND (turn_id != '' OR item_type = 'user_message') ORDER BY seq DESC LIMIT 1`)
	prep(r, &ps.listTimelinePrompts, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND retired = 0 AND item_type = 'user_message' ORDER BY seq ASC`)
	prep(r, &ps.turnRows, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND +retired = 0 ORDER BY seq ASC`)
	prep(r, &ps.findTimelineByItemID, `SELECT epoch, seq, retired, ts, item_json FROM timeline_rows WHERE session_id = ? AND item_id != '' AND item_id = ? AND retired = 0 ORDER BY seq DESC LIMIT 1`)
	prep(r, &ps.firstUserItem, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND item_type = 'user_message' ORDER BY seq ASC LIMIT 1`)
	prep(r, &ps.firstExchangeReplies, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND turn_id != '' AND turn_id = ? AND item_type = 'assistant_message' ORDER BY seq ASC`)
	prep(r, &ps.listAgentsByWSActive, `SELECT rowid, data FROM sessions WHERE workspace_id = ? AND archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsByWSAll, `SELECT rowid, data FROM sessions WHERE workspace_id = ? ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsActive, `SELECT rowid, data FROM sessions WHERE archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listAgentsAll, `SELECT rowid, data FROM sessions ORDER BY updated_at DESC`)
	prep(r, &ps.listWorkspacesActive, `SELECT rowid, data FROM workspaces WHERE archived = 0 ORDER BY updated_at DESC`)
	prep(r, &ps.listWorkspacesAll, `SELECT rowid, data FROM workspaces ORDER BY updated_at DESC`)
	prep(r, &ps.principalForCredential, `SELECT p.data FROM access_credentials c JOIN access_principals p ON p.id = c.principal_id WHERE c.token_hash = ?`)
	prep(r, &ps.listBotItemCounts, `SELECT bot_id, SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), COUNT(*) FROM bot_items WHERE status != 'closed' GROUP BY bot_id`)
	prep(r, &ps.listBotSuggestionCounts, `SELECT bot_id, COUNT(*) FROM bot_suggestions WHERE status = 'open' GROUP BY bot_id`)
	prep(r, &ps.selectTimelineItemJSON, `SELECT item_json FROM timeline_rows WHERE session_id = ? AND seq = ?`)
	prep(r, &ps.sessionFilesByPrefix, `SELECT session_id, workspace_id, path, turn_seq, ts, source FROM session_files WHERE path >= ? AND path < ? ORDER BY ts DESC, turn_seq DESC`)
	prep(r, &ps.sessionFilesBySession, `SELECT session_id, workspace_id, path, turn_seq, ts, source FROM session_files WHERE session_id = ? ORDER BY ts DESC, turn_seq DESC`)
	prep(r, &ps.getSchedule, `SELECT data FROM schedules WHERE id = ?`)
	prep(r, &ps.listSchedules, `SELECT id, data FROM schedules ORDER BY updated_at DESC`)
	prep(r, &ps.getWorkflow, `SELECT data FROM workflows WHERE id = ?`)
	prep(r, &ps.listWorkflows, `SELECT id, data FROM workflows ORDER BY updated_at DESC`)
	prep(r, &ps.getBoard, `SELECT data FROM boards WHERE id = ?`)
	prep(r, &ps.listBoardsAll, `SELECT id, data FROM boards ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.listBoardsByProject, `SELECT id, data FROM boards WHERE project_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.getBoardCard, `SELECT data FROM board_cards WHERE id = ?`)
	prep(r, &ps.listBoardCards, `SELECT id, data FROM board_cards WHERE board_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.boardCardsForSession, `SELECT id, data FROM board_cards WHERE session_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.getBot, `SELECT data FROM bots WHERE id = ? OR handle = ? LIMIT 1`)
	prep(r, &ps.listBots, `SELECT id, data FROM bots ORDER BY updated_at DESC`)
	prep(r, &ps.botItemCountsByBot, `SELECT COALESCE(SUM(CASE WHEN status = 'needs_you' THEN 1 ELSE 0 END), 0), COUNT(*) FROM bot_items WHERE bot_id = ? AND status != 'closed'`)
	prep(r, &ps.botSugCountByBot, `SELECT COUNT(*) FROM bot_suggestions WHERE bot_id = ? AND status = 'open'`)
	prep(r, &ps.getBotItem, `SELECT data FROM bot_items WHERE id = ?`)
	prep(r, &ps.listBotItemsByBotOpen, `SELECT id, data FROM bot_items WHERE bot_id = ? AND status != 'closed' ORDER BY CASE status WHEN 'needs_you' THEN 0 WHEN 'in_progress' THEN 1 WHEN 'waiting' THEN 2 WHEN 'planned' THEN 3 ELSE 4 END, updated_at DESC`)
	prep(r, &ps.getBotSuggestion, `SELECT data FROM bot_suggestions WHERE id = ?`)
	prep(r, &ps.listBotSugsAll, `SELECT id, data FROM bot_suggestions WHERE bot_id = ? ORDER BY updated_at DESC`)
	prep(r, &ps.listBotSugsOpen, `SELECT id, data FROM bot_suggestions WHERE bot_id = ? AND status = 'open' ORDER BY updated_at DESC`)
	prep(r, &ps.listBotAccessRules, `SELECT id, data FROM bot_access_rules WHERE bot_id = ? ORDER BY added_at ASC`)
	prep(r, &ps.getBotConnector, `SELECT data, webhook_secret FROM bot_connectors WHERE id = ?`)
	prep(r, &ps.listBotConnectors, `SELECT id, data FROM bot_connectors WHERE bot_id = ? ORDER BY updated_at DESC`)
	prep(r, &ps.getBotChat, `SELECT data FROM bot_chats WHERE address = ?`)
	prep(r, &ps.listBotChats, `SELECT address, data FROM bot_chats WHERE connector_id = ? ORDER BY updated_at DESC LIMIT ?`)
	prep(r, &ps.getPlugin, `SELECT data FROM plugins WHERE id = ?`)
	prep(r, &ps.listPlugins, `SELECT id, data FROM plugins ORDER BY id ASC`)
	prep(r, &ps.usageMinEnded, `SELECT MIN(ended_at) FROM usage_records`)
	prep(r, &ps.usageRecordsSince, `SELECT ended_at, provider, model, project_id, project, workdir, input_tokens, cached_input_tokens, output_tokens, cost_usd, cost_unknown FROM usage_records WHERE ended_at >= ? AND ended_at < ? ORDER BY ended_at ASC`)
	prep(r, &ps.usageRecordsAll, `SELECT ended_at, provider, model, project_id, project, workdir, input_tokens, cached_input_tokens, output_tokens, cost_usd, cost_unknown FROM usage_records ORDER BY ended_at ASC LIMIT 65537`)
	prep(r, &ps.usageHistoryUniform, `SELECT MIN((ended_at - ?) / ?, ?) AS pidx, provider, model, project_id, MAX(project), workdir, COUNT(*), SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens), SUM(cost_usd), MAX(cost_unknown) FROM usage_records WHERE ended_at >= ? AND ended_at < ? GROUP BY pidx, provider, model, project_id, workdir ORDER BY pidx ASC`)
	prep(r, &ps.usageTokens, `SELECT provider, SUM(input_tokens), SUM(cached_input_tokens), SUM(output_tokens) FROM usage_records GROUP BY provider`)
	prep(r, &ps.listMcpServers, `SELECT name, disabled, config, updated_at FROM mcp_servers WHERE scope = ? AND scope_id = ? ORDER BY name ASC`)
	prep(r, &ps.listCloudNodes, `SELECT id, data FROM cloud_nodes ORDER BY rowid`)
	prep(r, &ps.isRuleSettled, `SELECT EXISTS(SELECT 1 FROM settled_rules WHERE scope_id = ? AND rule = ?)`)
	prep(r, &ps.listControlTasks, `SELECT key, data FROM control_tasks`)
	prep(r, &ps.retiredTimelineSeqs, `SELECT seq FROM timeline_rows WHERE session_id = ? AND retired = 1 AND epoch = ? ORDER BY seq ASC`)
	prep(r, &ps.listSecrets, `SELECT id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at FROM secrets WHERE scope = ? AND scope_id = ? ORDER BY name ASC`)
	prep(r, &ps.getSecret, `SELECT id, scope, scope_id, name, nonce, ciphertext, created_at, updated_at FROM secrets WHERE scope = ? AND scope_id = ? AND name = ?`)
	prep(r, &ps.listProjects, `SELECT id, '', path, data FROM projects ORDER BY name ASC`)
	prep(r, &ps.listSessionPRRefsBySess, `SELECT session_id, url, data FROM session_pr_refs WHERE session_id = ? ORDER BY rowid ASC`)
	prep(r, &ps.listSessionPRRefsAll, `SELECT session_id, url, data FROM session_pr_refs ORDER BY rowid ASC`)
	prep(r, &ps.listSessionPRRefsByURL, `SELECT session_id, url, data FROM session_pr_refs WHERE url = ? ORDER BY rowid ASC`)
	prep(r, &ps.listRules, `SELECT id, project_id, '', data FROM rules ORDER BY created_at, id`)
	prep(r, &ps.taskRevision, `SELECT coalesce(max(rev), 0) FROM task_records WHERE server_id = ?`)
	prep(r, &ps.taskRecordsAfter, `SELECT data, rev, id FROM task_records WHERE server_id = ? AND rev > ? ORDER BY rev LIMIT ?`)
	prep(r, &ps.taskRecordsAll, `SELECT data, rev, id FROM task_records`)
	prep(r, &ps.ownTaskRecords, `SELECT data, rev, id FROM task_records WHERE server_id = ?`)
	prep(r, &ps.taskRecordByID, `SELECT data FROM task_records WHERE server_id = ? AND id = ?`)
	prep(r, &ps.taskRecordOfSession, `SELECT data FROM task_records WHERE server_id = ? AND session_id = ? ORDER BY rev DESC LIMIT 1`)
	prep(r, &ps.arenaResultsAll, `SELECT group_id, data FROM arena_results ORDER BY decided_at DESC LIMIT ?`)
	prep(r, &ps.arenaResultsByProject, `SELECT group_id, data FROM arena_results WHERE project_id = ? ORDER BY decided_at DESC LIMIT ?`)
	prep(r, &ps.listSavedPrompts, `SELECT name, data FROM saved_prompts ORDER BY name ASC`)
	prep(r, &ps.getReviewNote, `SELECT data FROM review_notes WHERE id = ?`)
	prep(r, &ps.listReviewNotes, `SELECT id, data FROM review_notes WHERE workspace_id = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.getLaunchConfig, `SELECT data FROM session_launch_configs WHERE session_id = ?`)
	prep(r, &ps.getPrincipal, `SELECT data FROM access_principals WHERE id = ?`)
	prep(r, &ps.listPrincipals, `SELECT id, data FROM access_principals ORDER BY created_at ASC`)
	prep(r, &ps.listLabels, `SELECT id, name, color, seq FROM workspace_labels ORDER BY name ASC`)
	prep(r, &ps.listProfiles, `SELECT id, data FROM session_profiles ORDER BY updated_at DESC`)
	prep(r, &ps.getPluginSettings, `SELECT data FROM plugin_settings WHERE plugin_id = ?`)
	prep(r, &ps.listFleetMembers, `SELECT server_id, name, joined_at, removed_at, control_at, entry_addresses, entry_key, entry_at FROM fleet_members`)
	prep(r, &ps.listConnectedHosts, `SELECT id, data FROM connected_hosts ORDER BY updated_at DESC`)
	prep(r, &ps.getReviewRunByID, `SELECT data FROM review_runs WHERE id = ? ORDER BY created_at DESC LIMIT 1`)
	prep(r, &ps.getReviewRunByReviewer, `SELECT data FROM review_runs WHERE reviewer_session_id = ? ORDER BY created_at DESC LIMIT 1`)
	prep(r, &ps.getRestack, `SELECT data FROM restacks WHERE id = ?`)
	prep(r, &ps.listPendingRestacks, `SELECT id, data FROM restacks WHERE status = ? ORDER BY created_at ASC, rowid ASC`)
	prep(r, &ps.listSessionMoves, `SELECT id, data FROM session_moves ORDER BY updated_at DESC LIMIT ?`)
	prep(r, &ps.getSessionImport, `SELECT data FROM session_imports WHERE copy_id = ?`)
	prep(r, &ps.getStoreMeta, `SELECT value FROM store_meta WHERE key = ?`)
	prep(r, &ps.getScheduleRun, `SELECT data FROM schedule_runs WHERE id = ?`)
	prep(r, &ps.listMirrors, `SELECT id, data FROM mirrors ORDER BY rowid`)
	prep(r, &ps.listPromptUses, `SELECT id, data FROM prompt_uses WHERE prompt = ?1 AND (?2 = '' OR scope = '' OR (scope = ?2 AND repository = ?3)) ORDER BY at DESC, rowid DESC`)
	prep(r, &ps.listKnowledgeActive, `SELECT id, kind, scope, project_id, key, title, summary, tags_json, version, author_id, author, updated_at, deleted FROM knowledge_entries WHERE deleted = 0 ORDER BY updated_at DESC, id ASC`)
	prep(r, &ps.getKnowledgeByIDActive, `SELECT id, kind, scope, project_id, key, title, summary, body, tags_json, version, author_id, author, created_at, updated_at, deleted FROM knowledge_entries WHERE id = ? AND deleted = 0`)
	if s.searchFTS {
		prep(r, &ps.searchTextFTSSingleTerm, `
			SELECT s.session_id, s.seq, s.kind, s.ts
			FROM session_search_fts f CROSS JOIN session_search_text s ON s.rowid = f.rowid
			WHERE session_search_fts MATCH ? AND instr(s.text, ?) > 0
		`)
	}

	if err != nil {
		ps.closeAll()
		return err
	}
	s.stmts = ps
	return nil
}

func (ps *preparedStmts) closeReadStmts() {
	if ps == nil {
		return
	}
	for _, st := range []*sql.Stmt{
		ps.getProject, ps.findProjectByPath, ps.getWorkspace, ps.getAgent,
		ps.fetchTimelineActive, ps.fetchTimelineAll, ps.timelineMaxSeq, ps.timelineHeadSeq,
		ps.hasTimelineRowsAfter, ps.hasTimelineRowsBefore, ps.activeRowsBefore, ps.activeRowsRange,
		ps.prevDiffTurnSeq, ps.prevLegacyTurnStop, ps.listTimelinePrompts, ps.turnRows,
		ps.findTimelineByItemID, ps.firstUserItem, ps.firstExchangeReplies,
		ps.listAgentsByWSActive, ps.listAgentsByWSAll, ps.listAgentsActive, ps.listAgentsAll,
		ps.listWorkspacesActive, ps.listWorkspacesAll, ps.principalForCredential,
		ps.listBotItemCounts, ps.listBotSuggestionCounts, ps.searchTextFTSSingleTerm, ps.selectTimelineItemJSON,
		ps.sessionFilesByPrefix, ps.sessionFilesBySession,
		ps.getSchedule, ps.listSchedules, ps.getWorkflow, ps.listWorkflows,
		ps.getBoard, ps.listBoardsAll, ps.listBoardsByProject,
		ps.getBoardCard, ps.listBoardCards, ps.boardCardsForSession,
		ps.getBot, ps.listBots, ps.botItemCountsByBot, ps.botSugCountByBot,
		ps.getBotItem, ps.listBotItemsByBotOpen, ps.getBotSuggestion, ps.listBotSugsAll, ps.listBotSugsOpen,
		ps.listBotAccessRules, ps.getBotConnector, ps.listBotConnectors, ps.getBotChat, ps.listBotChats,
		ps.getPlugin, ps.listPlugins,
		ps.usageMinEnded, ps.usageRecordsSince, ps.usageRecordsAll, ps.usageHistoryUniform, ps.usageTokens,
		ps.listMcpServers, ps.listCloudNodes, ps.isRuleSettled, ps.listControlTasks, ps.retiredTimelineSeqs,
		ps.listSecrets, ps.getSecret,
		ps.listProjects, ps.listSessionPRRefsBySess, ps.listSessionPRRefsAll, ps.listSessionPRRefsByURL,
		ps.listRules, ps.taskRevision, ps.taskRecordsAfter, ps.taskRecordsAll, ps.ownTaskRecords,
		ps.taskRecordByID, ps.taskRecordOfSession, ps.arenaResultsAll, ps.arenaResultsByProject,
		ps.listSavedPrompts, ps.getReviewNote, ps.listReviewNotes, ps.getLaunchConfig, ps.getPrincipal, ps.listPrincipals,
		ps.listLabels, ps.listProfiles, ps.getPluginSettings, ps.listFleetMembers, ps.listConnectedHosts,
		ps.getReviewRunByID, ps.getReviewRunByReviewer, ps.getRestack, ps.listPendingRestacks,
		ps.listSessionMoves, ps.getSessionImport, ps.getStoreMeta, ps.getScheduleRun, ps.listMirrors, ps.listPromptUses,
		ps.listKnowledgeActive, ps.getKnowledgeByIDActive,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
}

func (ps *preparedStmts) closeWriteStmts() {
	if ps == nil {
		return
	}
	for _, st := range []*sql.Stmt{
		ps.beginTx, ps.commitTx, ps.rollbackTx,
		ps.insertTimeline, ps.insertTimelineBatch64, ps.updateTimelineStreaming, ps.updateTimelineFull, ps.selectTimelineMeta, ps.selectTimelineMetaAndSearch,
		ps.upsertAgent, ps.upsertWorkspace, ps.upsertProject,
		ps.upsertSchedule, ps.upsertWorkflow, ps.upsertBoard, ps.upsertBoardCard,
		ps.upsertBot, ps.upsertBotItem, ps.upsertBotSuggestion,
		ps.upsertBotAccessRule, ps.upsertBotConnectorSecret, ps.upsertBotConnectorNoSecret, ps.upsertBotChat,
		ps.upsertPlugin,
		ps.insertUsageRecord, ps.upsertMcpServer, ps.deleteMcpServer,
		ps.upsertCloudNode, ps.deleteCloudNode, ps.insertSettledRule,
		ps.upsertControlTask, ps.deleteControlTask, ps.upsertSessionPRRef, ps.deleteSessionPRRefs,
		ps.upsertRule, ps.saveTaskRecord, ps.replaceTaskCopy, ps.selectTaskData, ps.selectTaskAcceptBatch64,
		ps.upsertTaskCopy, ps.upsertTaskCopyBatch64, ps.mergeFleetMember, ps.getConnectedHostWrite,
		ps.upsertConnectedHost, ps.deleteConnectedHost, ps.saveArenaResult, ps.maxBotItemNum,
		ps.selectSearchText, ps.updateSearchText, ps.deleteSearchText, ps.insertSearchText, ps.insertSearchTextBatch64,
		ps.deleteAgentFileTool, ps.insertAgentFile, ps.insertAgentFileBatch64,
		ps.cloneSrcMeta, ps.cloneSrcMetaMax, ps.cloneTimelineFull, ps.cloneTimelineMax,
		ps.cloneSearchFull, ps.cloneSearchMax, ps.cloneFilesFull, ps.cloneFilesMax,
		ps.getSavedPromptID, ps.upsertSavedPrompt, ps.deleteSavedPrompt,
		ps.upsertReviewNote, ps.deleteReviewNotesWS, ps.upsertLaunchConfig, ps.deleteLaunchConfig, ps.updatePrincipal,
		ps.upsertLabel, ps.upsertProfile, ps.deleteProfile, ps.upsertPluginSettings,
		ps.upsertReviewRun, ps.upsertRestack, ps.upsertSessionMove, ps.upsertSessionImport, ps.upsertMirror, ps.upsertParkedSession,
		ps.upsertKnowledge,
	} {
		if st != nil {
			_ = st.Close()
		}
	}
}

func (ps *preparedStmts) closeAll() {
	ps.closeReadStmts()
	ps.closeWriteStmts()
}

// --- Pass 6 read/write cache helpers (usage, mcp_servers, settled_rules, cloud_nodes, control_tasks) ---

const (
	maxUsageHistoryCacheEntries = 16
	maxUsageLogEntries          = 65536
	maxUsageInternStrings       = 65000
	maxSettledRulesCacheEntries = 2048
)

func (c *storeCache) internUsageLocked(s string) (uint16, bool) {
	if c.usageInternMap == nil {
		c.usageInternMap = make(map[string]uint32, 32)
	}
	if id, ok := c.usageInternMap[s]; ok {
		return uint16(id), true
	}
	if len(c.usageIntern) >= maxUsageInternStrings {
		return 0, false
	}
	id := uint32(len(c.usageIntern))
	c.usageIntern = append(c.usageIntern, s)
	c.usageInternMap[s] = id
	return uint16(id), true
}

func (c *storeCache) noteUsageRecordSaved(endedAt int64, provider, model, projectID, project, workdir string, inTok, cachedTok, outTok int64, costUSD float64, costUnknown, inserted bool) {
	c.mu.Lock()
	c.usageGen++
	c.usageTokensValid = false
	c.usageTokens = nil
	clear(c.usageHistoryCache)
	if inserted {
		if c.usageMinValid {
			if !c.usageMinHasRow || endedAt < c.usageMinEnded {
				c.usageMinHasRow = true
				c.usageMinEnded = endedAt
			}
		}
		if c.usageLogValid {
			if len(c.usageLog) >= maxUsageLogEntries {
				c.usageLogValid = false
				c.usageLogOverflow = true
				c.usageLog = nil
				c.usageIntern = nil
				c.usageInternMap = nil
			} else {
				provID, ok1 := c.internUsageLocked(provider)
				modelID, ok2 := c.internUsageLocked(model)
				projID, ok3 := c.internUsageLocked(projectID)
				projNameID, ok4 := c.internUsageLocked(project)
				workdirID, ok5 := c.internUsageLocked(workdir)
				if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
					c.usageLogValid = false
					c.usageLogOverflow = true
					c.usageLog = nil
					c.usageIntern = nil
					c.usageInternMap = nil
				} else {
					rec := compactUsageRec{
						endedAt:    endedAt,
						inTok:      inTok,
						cachedTok:  cachedTok,
						outTok:     outTok,
						costUSD:    costUSD,
						unknown:    costUnknown,
						provID:     provID,
						modelID:    modelID,
						projID:     projID,
						projNameID: projNameID,
						workdirID:  workdirID,
					}
					n := len(c.usageLog)
					if n == 0 || endedAt >= c.usageLog[n-1].endedAt {
						c.usageLog = append(c.usageLog, rec)
					} else {
						// Binary search for upper_bound of endedAt to preserve insertion order for equal timestamps.
						lo, hi := 0, n
						for lo < hi {
							mid := int(uint(lo+hi) >> 1)
							if c.usageLog[mid].endedAt <= endedAt {
								lo = mid + 1
							} else {
								hi = mid
							}
						}
						c.usageLog = slices.Insert(c.usageLog, lo, rec)
					}
				}
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setUsageLog(gen uint64, recs []compactUsageRec, intern []string, internMap map[string]uint32, overflow bool) {
	c.mu.Lock()
	if c.usageGen == gen {
		if overflow {
			c.usageLogValid = false
			c.usageLogOverflow = true
			c.usageLog = nil
			c.usageIntern = nil
			c.usageInternMap = nil
		} else {
			c.usageLog = recs
			c.usageIntern = intern
			c.usageInternMap = internMap
			c.usageLogValid = true
			c.usageLogOverflow = false
			c.usageMinValid = true
			if len(recs) > 0 {
				c.usageMinHasRow = true
				c.usageMinEnded = recs[0].endedAt
			} else {
				c.usageMinHasRow = false
				c.usageMinEnded = 0
			}
		}
	}
	c.mu.Unlock()
}

func cloneSecretRows(src []SecretRow) []SecretRow {
	if src == nil {
		return nil
	}
	out := make([]SecretRow, len(src))
	copy(out, src)
	for i := range out {
		if out[i].Nonce != nil {
			out[i].Nonce = slices.Clone(out[i].Nonce)
		}
		if out[i].Ciphertext != nil {
			out[i].Ciphertext = slices.Clone(out[i].Ciphertext)
		}
	}
	return out
}

func (c *storeCache) getSecrets(scope, scopeID string) ([]SecretRow, bool, uint64) {
	c.mu.RLock()
	gen := c.secretsGen
	list, ok := c.secretsByScope[secretScopeKey{scope: scope, scopeID: scopeID}]
	if ok {
		cloned := cloneSecretRows(list)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSecrets(scope, scopeID string, gen uint64, list []SecretRow) {
	cloned := cloneSecretRows(list)
	c.mu.Lock()
	if c.secretsGen == gen {
		c.secretsByScope[secretScopeKey{scope: scope, scopeID: scopeID}] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSecretsScope(scope, scopeID string) {
	c.mu.Lock()
	c.secretsGen++
	delete(c.secretsByScope, secretScopeKey{scope: scope, scopeID: scopeID})
	c.mu.Unlock()
}

func appendUsageHistoryCacheKey(dst []byte, starts []time.Time) (uint64, []byte) {
	b := dst[:0]
	for _, t := range starts {
		b = strconv.AppendInt(b, t.Unix(), 10)
		b = append(b, ',')
	}
	return fnv64aBytes(b), b
}

func cloneUsageHistory(h protocol.UsageHistory) protocol.UsageHistory {
	if h.Rows == nil {
		h.Rows = []protocol.UsageHistoryRow{}
	} else {
		h.Rows = slices.Clone(h.Rows)
	}
	h.Since = cloneTimePtr(h.Since)
	return h
}

func (c *storeCache) getUsageMin() (minEnded int64, hasRow, hit bool, gen uint64) {
	c.mu.RLock()
	gen = c.usageGen
	if c.usageMinValid {
		minEnded, hasRow, hit = c.usageMinEnded, c.usageMinHasRow, true
	}
	c.mu.RUnlock()
	return minEnded, hasRow, hit, gen
}

func (c *storeCache) setUsageMin(gen uint64, minEnded int64, hasRow bool) {
	c.mu.Lock()
	if c.usageGen == gen {
		c.usageMinValid = true
		c.usageMinHasRow = hasRow
		c.usageMinEnded = minEnded
	}
	c.mu.Unlock()
}

func (c *storeCache) getUsageHistory(hash uint64, keyBytes []byte) (protocol.UsageHistory, bool, uint64) {
	c.mu.RLock()
	gen := c.usageGen
	entry, ok := c.usageHistoryCache[hash]
	if ok && entry.queryKey == string(keyBytes) {
		out := cloneUsageHistory(entry.history)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return protocol.UsageHistory{}, false, gen
}

func (c *storeCache) setUsageHistory(hash uint64, keyBytes []byte, gen uint64, h protocol.UsageHistory) {
	cloned := cloneUsageHistory(h)
	keyStr := string(keyBytes)
	c.mu.Lock()
	if c.usageGen == gen {
		if len(c.usageHistoryCache) >= maxUsageHistoryCacheEntries {
			clear(c.usageHistoryCache)
		}
		c.usageHistoryCache[hash] = cachedUsageHistory{queryKey: keyStr, history: cloned}
	}
	c.mu.Unlock()
}

func (c *storeCache) getUsageTokens() (map[string]protocol.SessionUsage, bool, uint64) {
	c.mu.RLock()
	gen := c.usageGen
	if c.usageTokensValid {
		out := maps.Clone(c.usageTokens)
		if out == nil {
			out = map[string]protocol.SessionUsage{}
		}
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setUsageTokens(gen uint64, tokens map[string]protocol.SessionUsage) {
	cloned := maps.Clone(tokens)
	c.mu.Lock()
	if c.usageGen == gen {
		c.usageTokens = cloned
		c.usageTokensValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) getUsageLogStatus() (valid, overflow bool, gen uint64) {
	c.mu.RLock()
	valid, overflow, gen = c.usageLogValid, c.usageLogOverflow, c.usageGen
	c.mu.RUnlock()
	return valid, overflow, gen
}

func cloneSharedMcpServer(s protocol.SharedMcpServer) protocol.SharedMcpServer {
	if s.Config.Args != nil {
		s.Config.Args = slices.Clone(s.Config.Args)
	}
	if s.Config.Env != nil {
		s.Config.Env = maps.Clone(s.Config.Env)
	}
	if s.Config.Headers != nil {
		s.Config.Headers = maps.Clone(s.Config.Headers)
	}
	return s
}

func cloneSharedMcpServers(src []protocol.SharedMcpServer) []protocol.SharedMcpServer {
	out := make([]protocol.SharedMcpServer, len(src))
	for i := range src {
		out[i] = cloneSharedMcpServer(src[i])
	}
	return out
}

func (c *storeCache) getMcpServers(scope protocol.SecretScope, scopeID string) ([]protocol.SharedMcpServer, bool, uint64) {
	c.mu.RLock()
	gen := c.mcpServersGen
	list, ok := c.mcpServersByScope[mcpScopeKey{scope: scope, scopeID: scopeID}]
	if ok {
		cloned := cloneSharedMcpServers(list)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setMcpServers(scope protocol.SecretScope, scopeID string, gen uint64, list []protocol.SharedMcpServer) {
	cloned := cloneSharedMcpServers(list)
	c.mu.Lock()
	if c.mcpServersGen == gen {
		c.mcpServersByScope[mcpScopeKey{scope: scope, scopeID: scopeID}] = cloned
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateMcpServersScope(scope protocol.SecretScope, scopeID string) {
	c.mu.Lock()
	c.mcpServersGen++
	delete(c.mcpServersByScope, mcpScopeKey{scope: scope, scopeID: scopeID})
	c.mu.Unlock()
}

func (c *storeCache) getSettledRule(scopeID, rule string) (bool, bool, uint64) {
	c.mu.RLock()
	gen := c.settledRulesGen
	v, ok := c.settledRules[settledRuleKey{scopeID: scopeID, rule: rule}]
	c.mu.RUnlock()
	return v, ok, gen
}

func (c *storeCache) setSettledRule(scopeID, rule string, gen uint64, settled bool) {
	c.mu.Lock()
	if c.settledRulesGen == gen {
		if len(c.settledRules) >= maxSettledRulesCacheEntries {
			clear(c.settledRules)
		}
		c.settledRules[settledRuleKey{scopeID: scopeID, rule: rule}] = settled
	}
	c.mu.Unlock()
}

func (c *storeCache) putSettledRule(scopeID, rule string) {
	c.mu.Lock()
	c.settledRulesGen++
	if len(c.settledRules) >= maxSettledRulesCacheEntries {
		clear(c.settledRules)
	}
	c.settledRules[settledRuleKey{scopeID: scopeID, rule: rule}] = true
	c.mu.Unlock()
}

func (c *storeCache) invalidateSettledRulesScopeLocked(scopeID string) {
	c.settledRulesGen++
	for k := range c.settledRules {
		if k.scopeID == scopeID {
			delete(c.settledRules, k)
		}
	}
}

func cloneCloudNodeRecord(rec CloudNodeRecord) CloudNodeRecord {
	rec.Node.ReadyAt = cloneTimePtr(rec.Node.ReadyAt)
	rec.Node.IdleSince = cloneTimePtr(rec.Node.IdleSince)
	rec.Node.OverdueSince = cloneTimePtr(rec.Node.OverdueSince)
	rec.Node.WaitingSince = cloneTimePtr(rec.Node.WaitingSince)
	return rec
}

func cloneCloudNodeRecords(src []CloudNodeRecord) []CloudNodeRecord {
	if src == nil {
		return nil
	}
	out := make([]CloudNodeRecord, len(src))
	for i := range src {
		out[i] = cloneCloudNodeRecord(src[i])
	}
	return out
}

func (c *storeCache) getCloudNodes() ([]CloudNodeRecord, bool, uint64) {
	c.mu.RLock()
	gen := c.cloudNodesGen
	if c.cloudNodesValid {
		out := cloneCloudNodeRecords(c.cloudNodes)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setCloudNodes(gen uint64, list []CloudNodeRecord) {
	cloned := cloneCloudNodeRecords(list)
	c.mu.Lock()
	if c.cloudNodesGen == gen {
		c.cloudNodes = cloned
		c.cloudNodesValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateCloudNodes() {
	c.mu.Lock()
	c.cloudNodesGen++
	c.cloudNodesValid = false
	c.cloudNodes = nil
	c.mu.Unlock()
}

func cloneFlatControlTask(t ControlTask) ControlTask {
	t.ETA = cloneTimePtr(t.ETA)
	return t
}

func (c *storeCache) getControlTasks() ([]cachedControlTask, bool, uint64) {
	c.mu.RLock()
	gen := c.controlTasksGen
	if c.controlTasksValid {
		out := slices.Clone(c.controlTasks)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setControlTasks(gen uint64, list []cachedControlTask) {
	c.mu.Lock()
	if c.controlTasksGen == gen {
		c.controlTasks = list
		c.controlTasksValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateControlTasks() {
	c.mu.Lock()
	c.controlTasksGen++
	c.controlTasksValid = false
	c.controlTasks = nil
	c.mu.Unlock()
}

// Keep time import used by cloneAccessPrincipal.
var _ = time.Time{}

// --- Pass 12 caches (saved_prompts, review_notes, session_launch_configs) ---

func cloneSavedPrompts(src []protocol.SavedPrompt) []protocol.SavedPrompt {
	if src == nil {
		return nil
	}
	out := make([]protocol.SavedPrompt, len(src))
	copy(out, src)
	var nFields, nOpts, nShadows int
	for i := range out {
		p := &out[i]
		nFields += len(p.Fields)
		nShadows += len(p.Shadows)
		for j := range p.Fields {
			nOpts += len(p.Fields[j].Options)
		}
	}
	var fieldSlab []protocol.PromptField
	if nFields > 0 {
		fieldSlab = make([]protocol.PromptField, nFields)
	}
	var optSlab []string
	if nOpts > 0 {
		optSlab = make([]string, nOpts)
	}
	var shadowSlab []protocol.PromptScope
	if nShadows > 0 {
		shadowSlab = make([]protocol.PromptScope, nShadows)
	}
	fi, oi, si := 0, 0, 0
	for i := range out {
		p := &out[i]
		if p.Fields != nil {
			if len(p.Fields) == 0 {
				p.Fields = []protocol.PromptField{}
			} else {
				dst := fieldSlab[fi : fi+len(p.Fields) : fi+len(p.Fields)]
				fi += len(p.Fields)
				copy(dst, p.Fields)
				for j := range dst {
					if dst[j].Options != nil {
						if len(dst[j].Options) == 0 {
							dst[j].Options = []string{}
						} else {
							opts := optSlab[oi : oi+len(dst[j].Options) : oi+len(dst[j].Options)]
							copy(opts, dst[j].Options)
							dst[j].Options = opts
							oi += len(opts)
						}
					}
				}
				p.Fields = dst
			}
		}
		if p.Shadows != nil {
			if len(p.Shadows) == 0 {
				p.Shadows = []protocol.PromptScope{}
			} else {
				sh := shadowSlab[si : si+len(p.Shadows) : si+len(p.Shadows)]
				copy(sh, p.Shadows)
				p.Shadows = sh
				si += len(sh)
			}
		}
	}
	return out
}

func (c *storeCache) getSavedPrompts() ([]protocol.SavedPrompt, bool, uint64) {
	c.mu.RLock()
	gen := c.savedPromptsGen
	if c.savedPromptsValid {
		out := cloneSavedPrompts(c.savedPrompts)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setSavedPrompts(gen uint64, list []protocol.SavedPrompt) {
	cloned := cloneSavedPrompts(list)
	c.mu.Lock()
	if c.savedPromptsGen == gen {
		c.savedPrompts = cloned
		c.savedPromptsValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateSavedPrompts() {
	c.mu.Lock()
	c.savedPromptsGen++
	c.savedPromptsValid = false
	c.savedPrompts = nil
	c.mu.Unlock()
}

func (c *storeCache) getReviewNote(id string) (protocol.ReviewNote, bool, uint64) {
	c.mu.RLock()
	n, ok := c.reviewNotesByID[id]
	gen := c.reviewNotesGen
	c.mu.RUnlock()
	return n, ok, gen
}

func (c *storeCache) cacheReviewNoteRead(gen uint64, n protocol.ReviewNote) {
	c.mu.Lock()
	if c.reviewNotesGen == gen {
		if len(c.reviewNotesByID) >= 512 {
			clear(c.reviewNotesByID)
		}
		c.reviewNotesByID[n.ID] = n
	}
	c.mu.Unlock()
}

func (c *storeCache) getReviewNotesByWS(workspaceID string) ([]protocol.ReviewNote, bool, uint64) {
	c.mu.RLock()
	gen := c.reviewNotesGen
	list, ok := c.reviewNotesByWS[workspaceID]
	if ok {
		out := slices.Clone(list)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setReviewNotesByWS(workspaceID string, gen uint64, list []protocol.ReviewNote) {
	cloned := slices.Clone(list)
	c.mu.Lock()
	if c.reviewNotesGen == gen {
		if len(c.reviewNotesByWS) >= 128 {
			clear(c.reviewNotesByWS)
		}
		c.reviewNotesByWS[workspaceID] = cloned
		if len(c.reviewNotesByID)+len(cloned) <= 512 {
			for i := range cloned {
				c.reviewNotesByID[cloned[i].ID] = cloned[i]
			}
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) setReviewNote(n protocol.ReviewNote) {
	c.mu.Lock()
	c.reviewNotesGen++
	if old, ok := c.reviewNotesByID[n.ID]; ok && old.WorkspaceID != n.WorkspaceID {
		delete(c.reviewNotesByWS, old.WorkspaceID)
	}
	delete(c.reviewNotesByWS, n.WorkspaceID)
	if len(c.reviewNotesByID) >= 512 {
		clear(c.reviewNotesByID)
	}
	c.reviewNotesByID[n.ID] = n
	c.mu.Unlock()
}

func (c *storeCache) deleteReviewNotes(workspaceID string, ids []string) {
	c.mu.Lock()
	c.reviewNotesGen++
	delete(c.reviewNotesByWS, workspaceID)
	if len(ids) == 0 {
		for id, n := range c.reviewNotesByID {
			if n.WorkspaceID == workspaceID {
				delete(c.reviewNotesByID, id)
			}
		}
	} else {
		for _, id := range ids {
			delete(c.reviewNotesByID, id)
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateReviewNotesWSLocked(workspaceID string) {
	c.reviewNotesGen++
	delete(c.reviewNotesByWS, workspaceID)
	for id, n := range c.reviewNotesByID {
		if n.WorkspaceID == workspaceID {
			delete(c.reviewNotesByID, id)
		}
	}
}

func cloneSessionLaunchConfig(cfg SessionLaunchConfig) SessionLaunchConfig {
	if cfg.McpServers != nil {
		out := make(map[string]protocol.McpServerConfig, len(cfg.McpServers))
		for k, v := range cfg.McpServers {
			if v.Args != nil {
				v.Args = slices.Clone(v.Args)
			}
			if v.Env != nil {
				v.Env = maps.Clone(v.Env)
			}
			if v.Headers != nil {
				v.Headers = maps.Clone(v.Headers)
			}
			out[k] = v
		}
		cfg.McpServers = out
	}
	return cfg
}

func (c *storeCache) getLaunchConfig(sessionID string) (SessionLaunchConfig, bool, bool, uint64) {
	c.mu.RLock()
	entry, hit := c.launchCfgsBySession[sessionID]
	gen := c.launchCfgGen
	c.mu.RUnlock()
	if !hit {
		return SessionLaunchConfig{}, false, false, gen
	}
	if !entry.found {
		return SessionLaunchConfig{}, false, true, gen
	}
	return cloneSessionLaunchConfig(entry.cfg), true, true, gen
}

func (c *storeCache) cacheLaunchConfigRead(gen uint64, sessionID string, cfg SessionLaunchConfig, found bool) {
	var cloned SessionLaunchConfig
	if found {
		cloned = cloneSessionLaunchConfig(cfg)
	}
	c.mu.Lock()
	if c.launchCfgGen == gen {
		if len(c.launchCfgsBySession) >= 256 {
			clear(c.launchCfgsBySession)
		}
		c.launchCfgsBySession[sessionID] = cachedLaunchConfig{cfg: cloned, found: found}
	}
	c.mu.Unlock()
}

func (c *storeCache) setLaunchConfig(sessionID string, cfg SessionLaunchConfig) {
	cloned := cloneSessionLaunchConfig(cfg)
	c.mu.Lock()
	c.launchCfgGen++
	if len(c.launchCfgsBySession) >= 256 {
		clear(c.launchCfgsBySession)
	}
	c.launchCfgsBySession[sessionID] = cachedLaunchConfig{cfg: cloned, found: true}
	c.mu.Unlock()
}

func (c *storeCache) deleteLaunchConfig(sessionID string) {
	c.mu.Lock()
	c.launchCfgGen++
	delete(c.launchCfgsBySession, sessionID)
	c.mu.Unlock()
}

func (c *storeCache) getLabels() ([]protocol.WorkspaceLabel, bool, uint64) {
	c.mu.RLock()
	gen := c.labelsGen
	if c.labelsValid {
		out := slices.Clone(c.labels)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setLabels(gen uint64, list []protocol.WorkspaceLabel) {
	cloned := slices.Clone(list)
	c.mu.Lock()
	if c.labelsGen == gen {
		c.labels = cloned
		c.labelsValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateLabels() {
	c.mu.Lock()
	c.labelsGen++
	c.labelsValid = false
	c.labels = nil
	c.mu.Unlock()
}

func cloneSessionProfile(p protocol.SessionProfile) protocol.SessionProfile {
	if p.Skills != nil {
		p.Skills = slices.Clone(p.Skills)
	}
	if p.McpServers != nil {
		out := make(map[string]protocol.McpServerConfig, len(p.McpServers))
		for k, v := range p.McpServers {
			if v.Args != nil {
				v.Args = slices.Clone(v.Args)
			}
			if v.Env != nil {
				v.Env = maps.Clone(v.Env)
			}
			if v.Headers != nil {
				v.Headers = maps.Clone(v.Headers)
			}
			out[k] = v
		}
		p.McpServers = out
	}
	return p
}

func (c *storeCache) getProfiles() ([]cachedProfile, bool, uint64) {
	c.mu.RLock()
	gen := c.profilesGen
	if c.profilesValid {
		out := slices.Clone(c.profiles)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setProfiles(gen uint64, list []cachedProfile) {
	c.mu.Lock()
	if c.profilesGen == gen {
		c.profiles = list
		c.profilesValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateProfiles() {
	c.mu.Lock()
	c.profilesGen++
	c.profilesValid = false
	c.profiles = nil
	c.mu.Unlock()
}

func (c *storeCache) getPluginSettingsRaw(pluginID string) ([]byte, bool, uint64) {
	c.mu.RLock()
	raw, ok := c.pluginSettingsByID[pluginID]
	gen := c.pluginSettingsGen
	c.mu.RUnlock()
	return raw, ok, gen
}

func (c *storeCache) cachePluginSettingsRaw(gen uint64, pluginID string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	if c.pluginSettingsGen == gen {
		if len(c.pluginSettingsByID) >= 128 {
			clear(c.pluginSettingsByID)
		}
		c.pluginSettingsByID[pluginID] = cp
	}
	c.mu.Unlock()
}

func (c *storeCache) setPluginSettingsRaw(pluginID string, raw []byte) {
	cp := slices.Clone(raw)
	c.mu.Lock()
	c.pluginSettingsGen++
	if len(c.pluginSettingsByID) >= 128 {
		clear(c.pluginSettingsByID)
	}
	c.pluginSettingsByID[pluginID] = cp
	c.mu.Unlock()
}

// --- Fleet members & Connected hosts caches ---

func (c *storeCache) getFleetMembers() (map[string]protocol.FleetMember, bool, uint64) {
	c.mu.RLock()
	gen := c.fleetMembersGen
	if c.fleetMembersValid {
		out := maps.Clone(c.fleetMembers)
		if out == nil {
			out = map[string]protocol.FleetMember{}
		}
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

// getFleetMembersReadOnly returns the cached immutable map directly without cloning.
// Callers must never mutate the returned map.
func (c *storeCache) getFleetMembersReadOnly() (map[string]protocol.FleetMember, bool, uint64) {
	c.mu.RLock()
	gen := c.fleetMembersGen
	if c.fleetMembersValid {
		m := c.fleetMembers
		c.mu.RUnlock()
		return m, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setFleetMembers(gen uint64, m map[string]protocol.FleetMember) {
	cloned := maps.Clone(m)
	c.mu.Lock()
	if c.fleetMembersGen == gen {
		c.fleetMembers = cloned
		c.fleetMembersValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateFleetMembers() {
	c.mu.Lock()
	c.fleetMembersGen++
	c.fleetMembersValid = false
	c.fleetMembers = nil
	c.mu.Unlock()
}

func cloneConnectedHosts(src []protocol.ConnectedHost) []protocol.ConnectedHost {
	if src == nil {
		return nil
	}
	out := make([]protocol.ConnectedHost, len(src))
	copy(out, src)
	nTimes := 0
	for i := range out {
		if out[i].LastSeenAt != nil {
			nTimes++
		}
	}
	if nTimes > 0 {
		timeBuf := make([]time.Time, nTimes)
		ti := 0
		for i := range out {
			if out[i].LastSeenAt != nil {
				timeBuf[ti] = *out[i].LastSeenAt
				out[i].LastSeenAt = &timeBuf[ti]
				ti++
			}
		}
	}
	return out
}

func (c *storeCache) getConnectedHosts() ([]protocol.ConnectedHost, bool, uint64) {
	c.mu.RLock()
	gen := c.connectedHostsGen
	if c.connectedHostsValid {
		out := cloneConnectedHosts(c.connectedHosts)
		c.mu.RUnlock()
		return out, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setConnectedHosts(gen uint64, list []protocol.ConnectedHost) {
	cloned := cloneConnectedHosts(list)
	c.mu.Lock()
	if c.connectedHostsGen == gen {
		c.connectedHosts = cloned
		c.connectedHostsValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateConnectedHosts() {
	c.mu.Lock()
	c.connectedHostsGen++
	c.connectedHostsValid = false
	c.connectedHosts = nil
	c.mu.Unlock()
}

func cloneTaskRecord(r protocol.TaskRecord) protocol.TaskRecord {
	if r.Progress != nil {
		cp := *r.Progress
		r.Progress = &cp
	}
	if r.Needs != nil {
		r.Needs = slices.Clone(r.Needs)
	}
	if r.PullRequests != nil {
		prs := slices.Clone(r.PullRequests)
		for i := range prs {
			if prs[i].Rollout != nil {
				cp := *prs[i].Rollout
				prs[i].Rollout = &cp
			}
		}
		r.PullRequests = prs
	}
	if r.Acceptance != nil {
		cp := *r.Acceptance
		r.Acceptance = &cp
	}
	if r.FinishedAt != nil {
		r.FinishedAt = cloneTimePtr(r.FinishedAt)
	}
	// Card stays shared: it is replaced, never changed in place.
	if r.History != nil {
		r.History = slices.Clone(r.History)
	}
	return r
}

func (c *storeCache) getAllTaskRecords() ([]protocol.TaskRecord, bool, uint64) {
	c.mu.RLock()
	gen := c.taskRecordsGen
	if !c.taskRecordsValid {
		c.mu.RUnlock()
		return nil, false, gen
	}
	total := 0
	for _, byID := range c.taskRecordsByServer {
		total += len(byID)
	}
	out := make([]protocol.TaskRecord, 0, total)
	for _, byID := range c.taskRecordsByServer {
		for _, entry := range byID {
			out = append(out, cloneTaskRecord(entry.rec))
		}
	}
	c.mu.RUnlock()
	return out, true, gen
}

func (c *storeCache) getOwnTaskRecords(serverID string) ([]protocol.TaskRecord, bool) {
	c.mu.RLock()
	if !c.taskRecordsValid {
		c.mu.RUnlock()
		return nil, false
	}
	byID := c.taskRecordsByServer[serverID]
	out := make([]protocol.TaskRecord, 0, len(byID))
	for _, entry := range byID {
		out = append(out, cloneTaskRecord(entry.rec))
	}
	c.mu.RUnlock()
	return out, true
}

func (c *storeCache) getTaskRecord(serverID, id string) (protocol.TaskRecord, bool, bool) {
	c.mu.RLock()
	if !c.taskRecordsValid {
		c.mu.RUnlock()
		return protocol.TaskRecord{}, false, false
	}
	entry, ok := c.taskRecordsByServer[serverID][id]
	if !ok {
		c.mu.RUnlock()
		return protocol.TaskRecord{}, false, true
	}
	rec := cloneTaskRecord(entry.rec)
	c.mu.RUnlock()
	return rec, true, true
}

func (c *storeCache) getTaskRecordOfSession(serverID, sessionID string) (protocol.TaskRecord, bool, bool) {
	c.mu.RLock()
	if !c.taskRecordsValid {
		c.mu.RUnlock()
		return protocol.TaskRecord{}, false, false
	}
	var best cachedTaskRecord
	var found bool
	for _, entry := range c.taskRecordsByServer[serverID] {
		if entry.rec.SessionID == sessionID && (!found || entry.rev > best.rev) {
			best = entry
			found = true
		}
	}
	if !found {
		c.mu.RUnlock()
		return protocol.TaskRecord{}, false, true
	}
	rec := cloneTaskRecord(best.rec)
	c.mu.RUnlock()
	return rec, true, true
}

func (c *storeCache) getTaskRevision(serverID string) (int64, bool) {
	c.mu.RLock()
	if !c.taskRecordsValid {
		c.mu.RUnlock()
		return 0, false
	}
	rev := c.taskRecordsMaxRev[serverID]
	c.mu.RUnlock()
	return rev, true
}

func (c *storeCache) setAllTaskRecords(gen uint64, records []protocol.TaskRecord, revs []int64) {
	byServer := make(map[string]map[string]cachedTaskRecord)
	maxRev := make(map[string]int64)
	for i := range records {
		rec := cloneTaskRecord(records[i])
		rev := revs[i]
		m := byServer[rec.ServerID]
		if m == nil {
			m = make(map[string]cachedTaskRecord)
			byServer[rec.ServerID] = m
		}
		m[rec.ID] = cachedTaskRecord{rec: rec, rev: rev}
		if rev > maxRev[rec.ServerID] {
			maxRev[rec.ServerID] = rev
		}
	}
	c.mu.Lock()
	if c.taskRecordsGen == gen {
		c.taskRecordsByServer = byServer
		c.taskRecordsMaxRev = maxRev
		c.taskRecordsValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) upsertTaskRecord(serverID string, r protocol.TaskRecord, rev int64) {
	c.mu.Lock()
	c.taskRecordsGen++
	if c.taskRecordsValid {
		if c.taskRecordsByServer == nil {
			c.taskRecordsByServer = make(map[string]map[string]cachedTaskRecord)
		}
		m := c.taskRecordsByServer[serverID]
		if m == nil {
			m = make(map[string]cachedTaskRecord)
			c.taskRecordsByServer[serverID] = m
		}
		m[r.ID] = cachedTaskRecord{rec: cloneTaskRecord(r), rev: rev}
		if c.taskRecordsMaxRev == nil {
			c.taskRecordsMaxRev = make(map[string]int64)
		}
		if rev > c.taskRecordsMaxRev[serverID] {
			c.taskRecordsMaxRev[serverID] = rev
		}
	}
	c.mu.Unlock()
}

func (c *storeCache) upsertTaskRecords(serverID string, records []protocol.TaskRecord, revs []int64) {
	c.mu.Lock()
	c.taskRecordsGen++
	if c.taskRecordsValid {
		if c.taskRecordsByServer == nil {
			c.taskRecordsByServer = make(map[string]map[string]cachedTaskRecord)
		}
		m := c.taskRecordsByServer[serverID]
		if m == nil {
			m = make(map[string]cachedTaskRecord, len(records))
			c.taskRecordsByServer[serverID] = m
		}
		if c.taskRecordsMaxRev == nil {
			c.taskRecordsMaxRev = make(map[string]int64)
		}
		maxRev := c.taskRecordsMaxRev[serverID]
		for i := range records {
			m[records[i].ID] = cachedTaskRecord{rec: cloneTaskRecord(records[i]), rev: revs[i]}
			if revs[i] > maxRev {
				maxRev = revs[i]
			}
		}
		c.taskRecordsMaxRev[serverID] = maxRev
	}
	c.mu.Unlock()
}

func (c *storeCache) replaceTaskRecordCopy(serverID string, r protocol.TaskRecord) {
	c.mu.Lock()
	c.taskRecordsGen++
	if c.taskRecordsValid {
		if m := c.taskRecordsByServer[serverID]; m != nil {
			if existing, ok := m[r.ID]; ok {
				existing.rec = cloneTaskRecord(r)
				m[r.ID] = existing
			}
		}
	}
	c.mu.Unlock()
}

type cachedKnowledgeSummary struct {
	summary      protocol.KnowledgeSummary
	keyLower     string
	titleLower   string
	summaryLower string
}

const maxKnowledgeByIDCacheEntries = 512

func cloneKnowledgeSummary(src protocol.KnowledgeSummary) protocol.KnowledgeSummary {
	if len(src.Tags) > 0 {
		src.Tags = slices.Clone(src.Tags)
	}
	return src
}

func cloneKnowledgeEntry(src protocol.KnowledgeEntry) protocol.KnowledgeEntry {
	if len(src.Tags) > 0 {
		src.Tags = slices.Clone(src.Tags)
	}
	return src
}

func (c *storeCache) getKnowledgeActive() ([]cachedKnowledgeSummary, bool, uint64) {
	c.mu.RLock()
	gen := c.knowledgeGen
	if c.knowledgeActiveValid {
		list := c.knowledgeActive
		c.mu.RUnlock()
		return list, true, gen
	}
	c.mu.RUnlock()
	return nil, false, gen
}

func (c *storeCache) setKnowledgeActive(gen uint64, list []cachedKnowledgeSummary) {
	c.mu.Lock()
	if c.knowledgeGen == gen {
		c.knowledgeActive = list
		c.knowledgeActiveValid = true
	}
	c.mu.Unlock()
}

func (c *storeCache) getKnowledgeByID(id string) (protocol.KnowledgeEntry, bool, uint64) {
	c.mu.RLock()
	gen := c.knowledgeGen
	if entry, ok := c.knowledgeByID[id]; ok {
		cloned := cloneKnowledgeEntry(entry)
		c.mu.RUnlock()
		return cloned, true, gen
	}
	c.mu.RUnlock()
	return protocol.KnowledgeEntry{}, false, gen
}

func (c *storeCache) setKnowledgeByID(id string, gen uint64, entry protocol.KnowledgeEntry) {
	c.mu.Lock()
	if c.knowledgeGen == gen {
		if c.knowledgeByID == nil {
			c.knowledgeByID = make(map[string]protocol.KnowledgeEntry, 16)
		} else if len(c.knowledgeByID) >= maxKnowledgeByIDCacheEntries {
			clear(c.knowledgeByID)
		}
		c.knowledgeByID[id] = cloneKnowledgeEntry(entry)
	}
	c.mu.Unlock()
}

func (c *storeCache) invalidateKnowledge() {
	c.mu.Lock()
	c.knowledgeGen++
	c.knowledgeActiveValid = false
	c.knowledgeActive = nil
	clear(c.knowledgeByID)
	c.mu.Unlock()
}
