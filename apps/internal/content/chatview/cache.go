package chatview

import (
	"hash/maphash"
	"math/bits"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	minCachedChatRows = 64
	projCacheSlots    = 16
)

var (
	projCacheMu   sync.RWMutex
	projCache     [projCacheSlots]*projCacheEntry
	projCacheNext int

	phoneCacheMu   sync.RWMutex
	phoneCache     [projCacheSlots]*phoneCacheEntry
	phoneCacheNext int

	openProjCacheMu   sync.RWMutex
	openProjCache     [projCacheSlots]*openProjCacheEntry
	openProjCacheNext int

	openPhoneCacheMu   sync.RWMutex
	openPhoneCache     [projCacheSlots]*openPhoneCacheEntry
	openPhoneCacheNext int

	entryTailPool = sync.Pool{
		New: func() any {
			s := make([]Entry, 0, 32)
			return &s
		},
	}
	phoneTailPool = sync.Pool{
		New: func() any {
			return &phoneTailScratch{
				tail: make([]PhoneEntry, 0, 32),
				rest: make([]PhoneEntry, 0, 16),
			}
		},
	}
)

type phoneTailScratch struct {
	tail []PhoneEntry
	rest []PhoneEntry
}

type cachedTurnCheck struct {
	hostSeq       int64
	lastSeq       int64
	expanded      bool
	held          bool
	checkExpanded bool
}

type cachedPinnedCheck struct {
	key string
	val bool
}

// projTailSnapshot is immutable once published via atomic.Pointer.
type projTailSnapshot struct {
	fullLen         int
	fullOpen        bool
	fullTailRawHash uint64
	fullTailDetHash uint64
	fullTailTurns   []cachedTurnCheck
	fullTailPinned  []cachedPinnedCheck
	fullEntries     []Entry
}

// projCacheEntry keeps settled prefix state immutable and updates tail snapshots lock-free.
type projCacheEntry struct {
	ptr            *protocol.TimelineRow
	display        Display
	settledLen     int
	firstSeq       int64
	settledLastSeq int64
	settledRawHash uint64
	settledDetHash uint64
	hasPinned      bool
	hasHeld        bool
	turns          []cachedTurnCheck
	pinned         []cachedPinnedCheck
	settledEntries []Entry

	tail atomic.Pointer[projTailSnapshot]
}

type phoneTurnCheck struct {
	turn     int64
	unfolded bool
}

// phoneTailSnapshot is immutable once published via atomic.Pointer.
type phoneTailSnapshot struct {
	fullLen         int
	fullOpen        bool
	fullWorking     bool
	fullTailRawHash uint64
	fullTailDetHash uint64
	fullTailTurns   []phoneTurnCheck
	fullEntries     []PhoneEntry
}

// phoneCacheEntry keeps settled prefix state immutable and updates tail snapshots lock-free.
type phoneCacheEntry struct {
	ptr            *protocol.TimelineRow
	settledLen     int
	firstSeq       int64
	settledLastSeq int64
	settledRawHash uint64
	settledDetHash uint64
	lastTime       time.Time
	turns          []phoneTurnCheck
	settledEntries []PhoneEntry

	tail atomic.Pointer[phoneTailSnapshot]
}

var rowHashSeed = maphash.MakeSeed()

func strSig(s string) uint64 {
	if s == "" {
		return 0
	}
	return maphash.String(rowHashSeed, s)
}

func ptrSig[T any](p *T) uint64 {
	if p == nil {
		return 0
	}
	return maphash.Comparable(rowHashSeed, p)
}

func timeSig(t *time.Time) uint64 {
	if t.IsZero() {
		return 0
	}
	return uint64(t.Unix()) ^ (uint64(t.Nanosecond()) << 34)
}

func toolStatusTag(s protocol.ToolCallStatus) uint64 {
	switch s {
	case protocol.ToolCallCompleted:
		return 1
	case protocol.ToolCallRunning:
		return 2
	case protocol.ToolCallFailed:
		return 3
	case protocol.ToolCallWaiting:
		return 4
	default:
		return strSig(string(s))
	}
}

func toolDetailTypeTag(t protocol.ToolCallDetailType) uint64 {
	switch t {
	case protocol.ToolDetailRead:
		return 1
	case protocol.ToolDetailEdit:
		return 2
	case protocol.ToolDetailWrite:
		return 3
	case protocol.ToolDetailShell:
		return 4
	case protocol.ToolDetailSearch:
		return 5
	case protocol.ToolDetailUnknown:
		return 6
	case protocol.ToolDetailPlan:
		return 7
	case protocol.ToolDetailFetch:
		return 8
	default:
		return strSig(string(t))
	}
}

func hashRowLanes(r *protocol.TimelineRow, turnHash uint64) (uint64, uint64) {
	it := &r.Item
	typ := string(it.Type)
	x := uint64(r.Sequence) ^ (uint64(r.Epoch) << 48) ^ timeSig(&r.Timestamp)
	if r.Retired {
		x ^= 0x100000001
	}

	var y uint64
	// Dispatch on length + first byte to avoid full string compares and redundant maphash calls on enum types.
	if len(typ) == 9 {
		if typ[0] == 't' && typ == string(protocol.TimelineToolCall) {
			x ^= 1
			x = (x * 0x9e3779b97f4a7c15) ^ turnHash
			if it.Text != "" {
				x = (x * 0xbf58476d1ce4e5b9) ^ strSig(it.Text)
			}
			y = strSig(it.ToolName) ^ (toolStatusTag(it.ToolStatus) * 0x94d049bb133111eb)
			if d := it.Detail; d != nil {
				// An update of a running call replaces the detail and nothing else of the row, so what the detail holds is told apart by its pointer, as sameRow does.
				y ^= ptrSig(d) ^ (toolDetailTypeTag(d.Type) * 0x517cc1b727220a95) ^ strSig(d.FilePath) ^ 0x10001
				if d.ExitCode != nil {
					y ^= uint64(*d.ExitCode+1) * 0x2545f4914f6cdd1d
				}
			}
			if it.TurnDurationMs != 0 {
				y ^= uint64(it.TurnDurationMs)
			}
			if td := it.TurnDiff; td != nil {
				y ^= 0x20003 ^ (uint64(td.Files) << 16) ^ (uint64(td.Additions) << 32) ^ (uint64(td.Deletions) << 48)
			}
			return x, y
		}
		if typ[0] == 'r' && typ == string(protocol.TimelineReasoning) {
			x ^= 2
			x = (x * 0x9e3779b97f4a7c15) ^ turnHash
			if it.Text != "" {
				x = (x * 0xbf58476d1ce4e5b9) ^ strSig(it.Text)
			}
			if it.Streaming {
				y = 1
			}
			if it.TurnDurationMs != 0 {
				y ^= uint64(it.TurnDurationMs)
			}
			if td := it.TurnDiff; td != nil {
				y ^= 0x20003 ^ (uint64(td.Files) << 16) ^ (uint64(td.Additions) << 32) ^ (uint64(td.Deletions) << 48)
			}
			return x, y
		}
	} else if len(typ) == 12 && typ == string(protocol.TimelineUserMessage) {
		x ^= 3
		x = (x * 0x9e3779b97f4a7c15) ^ turnHash
		x = (x * 0xbf58476d1ce4e5b9) ^ strSig(it.Text)
		y = uint64(it.TurnDurationMs) ^ (uint64(len(it.Attachments)) << 32)
		if it.Streaming {
			y ^= 1
		}
		if it.ProviderMessageID != "" {
			y ^= strSig(it.ProviderMessageID) * 0x9e3779b97f4a7c15
		}
		if td := it.TurnDiff; td != nil {
			y ^= 0x20003 ^ (uint64(td.Files) << 16) ^ (uint64(td.Additions) << 32) ^ (uint64(td.Deletions) << 48)
		}
		return x, y
	} else if len(typ) == 17 && typ == string(protocol.TimelineAssistantMessage) {
		x ^= 4
		x = (x * 0x9e3779b97f4a7c15) ^ turnHash
		x = (x * 0xbf58476d1ce4e5b9) ^ strSig(it.Text)
		y = uint64(it.TurnDurationMs) ^ (uint64(len(it.Attachments)) << 32)
		if it.Streaming {
			y ^= 1
		}
		if it.ProviderMessageID != "" {
			y ^= strSig(it.ProviderMessageID) * 0x9e3779b97f4a7c15
		}
		if td := it.TurnDiff; td != nil {
			y ^= 0x20003 ^ (uint64(td.Files) << 16) ^ (uint64(td.Additions) << 32) ^ (uint64(td.Deletions) << 48)
		}
		return x, y
	}
	x ^= strSig(typ)
	x = (x * 0x9e3779b97f4a7c15) ^ turnHash
	x = (x * 0xbf58476d1ce4e5b9) ^ strSig(it.Text)
	y = uint64(it.TurnDurationMs) ^ (uint64(len(it.Attachments)) << 32) ^ (uint64(len(it.Todos)) << 48)
	if it.Streaming {
		y ^= 1
	}
	y ^= strSig(it.ProviderMessageID) * 0x9e3779b97f4a7c15
	if td := it.TurnDiff; td != nil {
		y ^= 0x20003 ^ (uint64(td.Files) << 16) ^ (uint64(td.Additions) << 32) ^ (uint64(td.Deletions) << 48)
	}
	if it.Title != "" || it.VisualID != "" || it.ErrorCode != "" || it.Interrupted != "" ||
		it.Goal != nil || it.Compaction != nil || it.Restack != nil ||
		it.Handover != nil || it.Retry != nil || it.Limit != nil || it.Repeat != nil ||
		it.Asked != nil || it.SubagentStop() != nil || it.ChatAnswer != nil {
		y ^= strSig(it.Title) ^ (strSig(it.VisualID) << 5) ^ (strSig(it.ErrorCode) << 17) ^ (strSig(it.Interrupted) << 29)
		y ^= ptrSig(it.Goal) ^ ptrSig(it.Compaction) ^ ptrSig(it.Restack)
		y ^= ptrSig(it.Handover) ^ ptrSig(it.Retry) ^ ptrSig(it.Limit) ^ ptrSig(it.Repeat) ^ ptrSig(it.Asked) ^ ptrSig(it.SubagentStop()) ^ ptrSig(it.ChatAnswer)
	}
	return x, y
}

// hashRowsSlice computes a fast 128-bit digest over all fields of rows (and dereferenced
// Detail / TurnDiff fields) using 4x unrolled independent lanes to hide cache latency.
func hashRowsSlice(rows []protocol.TimelineRow) (uint64, uint64) {
	n := len(rows)
	if n == 0 {
		return 0, 0
	}
	const (
		c1 = 0xbf58476d1ce4e5b9
		c2 = 0x94d049bb133111eb
	)
	h1a := uint64(0x517cc1b727220a95) ^ uint64(n)
	h2a := uint64(0x9e3779b97f4a7c15) ^ (uint64(n) << 32)
	h1b := uint64(0xa0761d6478bd642f) ^ uint64(n)
	h2b := uint64(0xe7037ed1a0b428db) ^ (uint64(n) << 32)
	h1c := uint64(0x8ebc6af09c88c6e3) ^ uint64(n)
	h2c := uint64(0x589965cc75374cc3) ^ (uint64(n) << 32)
	h1d := uint64(0x1d8e4e27c47d124f) ^ uint64(n)
	h2d := uint64(0xeb44accab455d165) ^ (uint64(n) << 32)

	var prevTurnID string
	var prevTurnHash uint64
	turnHashOf := func(id string) uint64 {
		if id == prevTurnID {
			return prevTurnHash
		}
		prevTurnID = id
		prevTurnHash = strSig(id)
		return prevTurnHash
	}

	i := 0
	for ; i+3 < n; i += 4 {
		xa, ya := hashRowLanes(&rows[i], turnHashOf(rows[i].Item.TurnID))
		xb, yb := hashRowLanes(&rows[i+1], turnHashOf(rows[i+1].Item.TurnID))
		xc, yc := hashRowLanes(&rows[i+2], turnHashOf(rows[i+2].Item.TurnID))
		xd, yd := hashRowLanes(&rows[i+3], turnHashOf(rows[i+3].Item.TurnID))
		h1a = (h1a ^ xa) * c1
		h2a = (h2a ^ ya) * c2
		h1b = (h1b ^ xb) * c1
		h2b = (h2b ^ yb) * c2
		h1c = (h1c ^ xc) * c1
		h2c = (h2c ^ yc) * c2
		h1d = (h1d ^ xd) * c1
		h2d = (h2d ^ yd) * c2
	}
	for ; i < n; i++ {
		xa, ya := hashRowLanes(&rows[i], turnHashOf(rows[i].Item.TurnID))
		h1a = (h1a ^ xa) * c1
		h2a = (h2a ^ ya) * c2
	}
	h1 := h1a ^ bits.RotateLeft64(h1b, 17) ^ bits.RotateLeft64(h1c, 33) ^ bits.RotateLeft64(h1d, 49)
	h2 := h2a ^ bits.RotateLeft64(h2b, 31) ^ bits.RotateLeft64(h2c, 47) ^ bits.RotateLeft64(h2d, 13)
	return h1, h2
}

func findLastTurnStart(rows []protocol.TimelineRow) int {
	for i := len(rows) - 1; i > 0; i-- {
		if isTurnBoundary(&rows[i-1], &rows[i]) {
			return i
		}
	}
	return 0
}

func findLastPhoneTurnStart(rows []protocol.TimelineRow) int {
	for i := len(rows) - 1; i > 0; i-- {
		if isTurnTriggerPtr(&rows[i]) || !continuesTurnPtr(&rows[i-1], &rows[i]) {
			return i
		}
	}
	return 0
}

func checksMatch(turns []cachedTurnCheck, pinnedChecks []cachedPinnedCheck, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) bool {
	for i := range turns {
		t := &turns[i]
		if held != nil && held(t.hostSeq, t.lastSeq) != t.held {
			return false
		}
		if t.checkExpanded {
			open := expanded != nil && expanded(t.hostSeq)
			if open != t.expanded {
				return false
			}
		}
	}
	if pinned != nil {
		for i := range pinnedChecks {
			if pinned(pinnedChecks[i].key) != pinnedChecks[i].val {
				return false
			}
		}
	}
	return true
}

func (c *projCacheEntry) matchesSettledCallbacks(expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) bool {
	if c.hasPinned != (pinned != nil) || c.hasHeld != (held != nil) {
		return false
	}
	return checksMatch(c.turns, c.pinned, expanded, pinned, held)
}

func storeProjCache(entry *projCacheEntry) {
	projCacheMu.Lock()
	replaced := false
	for i, slot := range projCache {
		if slot != nil && slot.ptr == entry.ptr && slot.display == entry.display {
			projCache[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		projCache[projCacheNext] = entry
		projCacheNext = (projCacheNext + 1) % projCacheSlots
	}
	projCacheMu.Unlock()
}

func projectReadingCached(rows []protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, bool) {
	if len(rows) < minCachedChatRows || display == DisplayFull {
		return nil, false
	}
	ptr := &rows[0]

	var hit *projCacheEntry
	var fallback *projCacheEntry
	firstSeq := rows[0].Sequence
	projCacheMu.RLock()
	for _, slot := range projCache {
		if slot == nil || slot.display != display || slot.settledLen > len(rows) {
			continue
		}
		if latestTurnOpen && slot.settledLen == len(rows) {
			continue
		}
		if slot.ptr == ptr {
			hit = slot
			break
		}
		if fallback == nil && slot.firstSeq == firstSeq && rows[slot.settledLen-1].Sequence == slot.settledLastSeq {
			fallback = slot
		}
	}
	projCacheMu.RUnlock()

	if hit == nil && fallback != nil && fallback.matchesSettledCallbacks(expanded, pinned, held) {
		tailRows := rows[fallback.settledLen:]
		first := firstVisible(tailRows)
		boundaryOK := first == nil || isTurnBoundary(&rows[fallback.settledLen-1], first)
		if boundaryOK {
			h1, h2 := hashRowsSlice(rows[:fallback.settledLen])
			if h1 == fallback.settledRawHash && h2 == fallback.settledDetHash {
				th1, th2 := hashRowsSlice(tailRows)
				out, tailTurns, tailPinned := buildCombinedProj(fallback.settledEntries, keepVisible(tailRows), display, latestTurnOpen, expanded, pinned, held)
				cloned := &projCacheEntry{
					ptr:            ptr,
					display:        display,
					settledLen:     fallback.settledLen,
					firstSeq:       fallback.firstSeq,
					settledLastSeq: fallback.settledLastSeq,
					settledRawHash: fallback.settledRawHash,
					settledDetHash: fallback.settledDetHash,
					hasPinned:      fallback.hasPinned,
					hasHeld:        fallback.hasHeld,
					turns:          fallback.turns,
					pinned:         fallback.pinned,
					settledEntries: fallback.settledEntries,
				}
				cloned.tail.Store(&projTailSnapshot{
					fullLen:         len(rows),
					fullOpen:        latestTurnOpen,
					fullTailRawHash: th1,
					fullTailDetHash: th2,
					fullTailTurns:   tailTurns,
					fullTailPinned:  tailPinned,
					fullEntries:     out,
				})
				storeProjCache(cloned)
				return out[:len(out):len(out)], true
			}
		}
	}

	if hit != nil && hit.matchesSettledCallbacks(expanded, pinned, held) {
		snap := hit.tail.Load()
		// Check exact full hit first (same total len, same latestTurnOpen, same tail callbacks + tail digest).
		if snap != nil && snap.fullEntries != nil && snap.fullLen == len(rows) && snap.fullOpen == latestTurnOpen &&
			checksMatch(snap.fullTailTurns, snap.fullTailPinned, expanded, pinned, held) {
			h1, h2 := hashRowsSlice(rows[:hit.settledLen])
			if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
				if hit.settledLen == len(rows) {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				th1, th2 := hashRowsSlice(rows[hit.settledLen:])
				if th1 == snap.fullTailRawHash && th2 == snap.fullTailDetHash {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				// Settled prefix matched, only the tail changed (streaming token update!).
				tailRows := rows[hit.settledLen:]
				if first := firstVisible(tailRows); first == nil || isTurnBoundary(&rows[hit.settledLen-1], first) {
					return finishSettledHit(hit, rows, keepVisible(tailRows), th1, th2, display, latestTurnOpen, expanded, pinned, held), true
				}
			}
		} else {
			tailRows := rows[hit.settledLen:]
			first := firstVisible(tailRows)
			boundaryOK := first == nil || isTurnBoundary(&rows[hit.settledLen-1], first)
			if boundaryOK {
				h1, h2 := hashRowsSlice(rows[:hit.settledLen])
				if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
					th1, th2 := hashRowsSlice(tailRows)
					return finishSettledHit(hit, rows, keepVisible(tailRows), th1, th2, display, latestTurnOpen, expanded, pinned, held), true
				}
			}
		}
	}

	// Cache miss: build settled prefix snapshot.
	settledLen := len(rows)
	if latestTurnOpen {
		settledLen = findLastTurnStart(rows)
	}
	if settledLen < minCachedChatRows/2 {
		if latestTurnOpen && pinned == nil {
			return projectOpenTurnCached(rows, display, expanded, held)
		}
		return nil, false
	}
	settledRows := rows[:settledLen]
	for i := range settledRows {
		if hiddenByApprovalPtr(&settledRows[i]) {
			return nil, false
		}
	}

	var turnChecks []cachedTurnCheck
	var pinnedChecks []cachedPinnedCheck
	var recPinned func(string) bool
	if pinned != nil {
		recPinned = func(k string) bool {
			v := pinned(k)
			pinnedChecks = append(pinnedChecks, cachedPinnedCheck{key: k, val: v})
			return v
		}
	}

	var settledEntries []Entry
	if display == DisplayCollapseTurns {
		settledEntries, turnChecks = projectCollapseTurnsRecording(viewRows(settledRows), false, expanded, recPinned, held)
	} else {
		settledEntries = groupToolCalls(viewRows(settledRows), recPinned)
	}
	ownEntries(settledEntries)
	markReplies(settledEntries)

	h1, h2 := hashRowsSlice(settledRows)
	cachedSettled := make([]Entry, len(settledEntries))
	copy(cachedSettled, settledEntries)

	if settledLen == len(rows) {
		entry := &projCacheEntry{
			ptr:            ptr,
			display:        display,
			settledLen:     settledLen,
			firstSeq:       settledRows[0].Sequence,
			settledLastSeq: settledRows[settledLen-1].Sequence,
			settledRawHash: h1,
			settledDetHash: h2,
			hasPinned:      pinned != nil,
			hasHeld:        held != nil,
			turns:          turnChecks,
			pinned:         pinnedChecks,
			settledEntries: cachedSettled,
		}
		entry.tail.Store(&projTailSnapshot{
			fullLen:     len(rows),
			fullOpen:    latestTurnOpen,
			fullEntries: cachedSettled,
		})
		storeProjCache(entry)
		return cachedSettled[:len(cachedSettled):len(cachedSettled)], true
	}

	tailRows := rows[settledLen:]
	tailVisible := keepVisible(tailRows)
	th1, th2 := hashRowsSlice(tailRows)
	out, tailTurns, tailPinned := buildCombinedProj(cachedSettled, tailVisible, display, latestTurnOpen, expanded, pinned, held)

	entry := &projCacheEntry{
		ptr:            ptr,
		display:        display,
		settledLen:     settledLen,
		firstSeq:       settledRows[0].Sequence,
		settledLastSeq: settledRows[settledLen-1].Sequence,
		settledRawHash: h1,
		settledDetHash: h2,
		hasPinned:      pinned != nil,
		hasHeld:        held != nil,
		turns:          turnChecks,
		pinned:         pinnedChecks,
		settledEntries: cachedSettled,
	}
	entry.tail.Store(&projTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        latestTurnOpen,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullTailPinned:  tailPinned,
		fullEntries:     out,
	})
	storeProjCache(entry)
	return out[:len(out):len(out)], true
}

func buildCombinedProj(settled []Entry, tailVisible []*protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) ([]Entry, []cachedTurnCheck, []cachedPinnedCheck) {
	if len(tailVisible) == 0 {
		out := make([]Entry, len(settled))
		copy(out, settled)
		return out, nil, nil
	}
	bp := entryTailPool.Get().(*[]Entry)
	tailEntries, tailTurns, tailPinned := projectTailRecordingInto((*bp)[:0], tailVisible, display, latestTurnOpen, expanded, pinned, held)
	out := make([]Entry, len(settled)+len(tailEntries))
	copy(out, settled)
	copy(out[len(settled):], tailEntries)
	clear(tailEntries)
	if cap(tailEntries) <= 256 {
		*bp = tailEntries[:0]
		entryTailPool.Put(bp)
	}
	return out, tailTurns, tailPinned
}

func finishSettledHit(hit *projCacheEntry, rows []protocol.TimelineRow, tailVisible []*protocol.TimelineRow, th1, th2 uint64, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) []Entry {
	out, tailTurns, tailPinned := buildCombinedProj(hit.settledEntries, tailVisible, display, latestTurnOpen, expanded, pinned, held)
	hit.tail.Store(&projTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        latestTurnOpen,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullTailPinned:  tailPinned,
		fullEntries:     out,
	})
	return out[:len(out):len(out)]
}

func projectTailRecordingInto(buf []Entry, tailVisible []*protocol.TimelineRow, display Display, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(int64, int64) bool) ([]Entry, []cachedTurnCheck, []cachedPinnedCheck) {
	var tailPinned []cachedPinnedCheck
	var recPinned func(string) bool
	if pinned != nil {
		recPinned = func(k string) bool {
			v := pinned(k)
			tailPinned = append(tailPinned, cachedPinnedCheck{key: k, val: v})
			return v
		}
	}
	var tailEntries []Entry
	var tailTurns []cachedTurnCheck
	if display == DisplayCollapseTurns {
		tailEntries, tailTurns = projectCollapseTurnsRecordingInto(buf, tailVisible, latestTurnOpen, expanded, recPinned, held)
	} else {
		tailEntries = groupToolCallsInto(buf, tailVisible, recPinned)
		if last := len(tailEntries) - 1; latestTurnOpen && last >= 0 && tailEntries[last].Kind == EntryToolGroup {
			tailEntries[last].Live = true
		}
	}
	markReplies(tailEntries)
	return tailEntries, tailTurns, tailPinned
}

func projectCollapseTurnsRecording(visible []*protocol.TimelineRow, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, []cachedTurnCheck) {
	initCap := len(visible) / 4
	if initCap < 16 {
		initCap = len(visible)
	}
	return projectCollapseTurnsRecordingInto(make([]Entry, 0, initCap), visible, latestTurnOpen, expanded, pinned, held)
}

func projectCollapseTurnsRecordingInto(out []Entry, visible []*protocol.TimelineRow, latestTurnOpen bool, expanded func(int64) bool, pinned func(string) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, []cachedTurnCheck) {
	var scratch []Entry
	var turns []cachedTurnCheck
	if !latestTurnOpen || len(visible) >= 32 {
		turns = make([]cachedTurnCheck, 0, max(4, len(visible)/16))
	}

	for start := 0; start < len(visible); {
		end := start + 1
		for end < len(visible) && !isTurnBoundary(visible[end-1], visible[end]) {
			end++
		}
		hasHost := start > 0 || isTurnTriggerPtr(visible[start])
		if !hasHost {
			out = groupToolCallsInto(out, visible[start:end], pinned)
			if latestTurnOpen && end == len(visible) && len(out) > 0 && out[len(out)-1].Kind == EntryToolGroup {
				out[len(out)-1].Live = true
			}
			start = end
			continue
		}
		host := visible[start]
		if isGroupablePtr(host) {
			scratch = groupToolCallsInto(scratch[:0], visible[start:end], pinned)
			if latestTurnOpen && end == len(visible) && len(scratch) > 0 && scratch[len(scratch)-1].Kind == EntryToolGroup {
				scratch[len(scratch)-1].Live = true
			}
			out = collapseTurnsInto(out, scratch, latestTurnOpen && end == len(visible), expanded, pinned, held)
			start = end
			continue
		}
		out = append(out, Entry{Kind: EntryRow, Key: rowKey(host.Sequence), Row: host})
		bodyStart := start + 1
		if bodyStart >= end {
			start = end
			continue
		}
		closed := end < len(visible) || !latestTurnOpen
		hostCanFold := host.Item.Type == protocol.TimelineUserMessage || host.Item.Type == protocol.TimelineToolCall
		reply := -1
		if hostCanFold && closed {
			reply = lastRowReplyIndex(visible, bodyStart, end)
		}
		if !hostCanFold || !closed || reply <= bodyStart {
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			if latestTurnOpen && end == len(visible) && len(out) > 0 && out[len(out)-1].Kind == EntryToolGroup {
				out[len(out)-1].Live = true
			}
			start = end
			continue
		}
		lastSeq := visible[end-1].Sequence
		isHeld := held != nil && held(host.Sequence, lastSeq)
		if isHeld {
			turns = append(turns, cachedTurnCheck{hostSeq: host.Sequence, lastSeq: lastSeq, held: true})
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			start = end
			continue
		}
		foldedRows := visible[bodyStart:reply]
		sum, hasReply := summarizeRowsAndReply(foldedRows)
		if !sum.HasWork() && !hasReply {
			if held != nil {
				turns = append(turns, cachedTurnCheck{hostSeq: host.Sequence, lastSeq: lastSeq, held: false})
			}
			out = groupToolCallsInto(out, visible[bodyStart:end], pinned)
			start = end
			continue
		}
		hostSeq := host.Sequence
		open := expanded != nil && expanded(hostSeq)
		turns = append(turns, cachedTurnCheck{
			hostSeq:       hostSeq,
			lastSeq:       lastSeq,
			expanded:      open,
			held:          false,
			checkExpanded: true,
		})
		out = append(out, Entry{Kind: EntryTurnSummary, Key: turnSummaryKey(hostSeq), HostSeq: hostSeq, Expanded: open, Summary: sum})
		if open {
			if pinned == nil {
				for _, r := range foldedRows {
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: r, Nested: true})
				}
			} else {
				scratch = groupToolCallsInto(scratch[:0], foldedRows, pinned)
				for i := range scratch {
					if pinned(scratch[i].Key) {
						out = append(out, scratch[i])
						continue
					}
					out = appendFlattenedEntry(out, &scratch[i], true)
				}
			}
		} else {
			for _, r := range foldedRows {
				if rowStaysVisibleWhenCollapsed(r) {
					out = append(out, Entry{Kind: EntryRow, Key: rowKey(r.Sequence), Row: r})
				}
			}
		}
		out = groupToolCallsInto(out, visible[reply:end], pinned)
		start = end
	}
	return out, turns
}

func phoneChecksMatch(turns []phoneTurnCheck, unfolded func(int64) bool) bool {
	for i := range turns {
		t := &turns[i]
		if (unfolded != nil && unfolded(t.turn)) != t.unfolded {
			return false
		}
	}
	return true
}

func storePhoneCache(entry *phoneCacheEntry) {
	phoneCacheMu.Lock()
	replaced := false
	for i, slot := range phoneCache {
		if slot != nil && slot.ptr == entry.ptr {
			phoneCache[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		phoneCache[phoneCacheNext] = entry
		phoneCacheNext = (phoneCacheNext + 1) % projCacheSlots
	}
	phoneCacheMu.Unlock()
}

func phoneTurnsCached(rows []protocol.TimelineRow, open, working bool, unfolded func(turn int64) bool) ([]PhoneEntry, bool) {
	if len(rows) < minCachedChatRows {
		return nil, false
	}
	ptr := &rows[0]

	var hit *phoneCacheEntry
	var fallback *phoneCacheEntry
	firstSeq := rows[0].Sequence
	phoneCacheMu.RLock()
	for _, slot := range phoneCache {
		if slot == nil || slot.settledLen > len(rows) {
			continue
		}
		if open && slot.settledLen == len(rows) {
			continue
		}
		if slot.ptr == ptr {
			hit = slot
			break
		}
		if fallback == nil && slot.firstSeq == firstSeq && rows[slot.settledLen-1].Sequence == slot.settledLastSeq {
			fallback = slot
		}
	}
	phoneCacheMu.RUnlock()

	if hit == nil && fallback != nil && phoneChecksMatch(fallback.turns, unfolded) {
		tailRows := rows[fallback.settledLen:]
		first := firstVisible(tailRows)
		boundaryOK := first == nil || isTurnTriggerPtr(first) || !continuesTurnPtr(&rows[fallback.settledLen-1], first)
		if boundaryOK {
			h1, h2 := hashRowsSlice(rows[:fallback.settledLen])
			if h1 == fallback.settledRawHash && h2 == fallback.settledDetHash {
				th1, th2 := hashRowsSlice(tailRows)
				out, tailTurns := buildCombinedPhone(fallback.settledEntries, fallback.lastTime, keepVisible(tailRows), open, working, unfolded)
				cloned := &phoneCacheEntry{
					ptr:            ptr,
					settledLen:     fallback.settledLen,
					firstSeq:       fallback.firstSeq,
					settledLastSeq: fallback.settledLastSeq,
					settledRawHash: fallback.settledRawHash,
					settledDetHash: fallback.settledDetHash,
					lastTime:       fallback.lastTime,
					turns:          fallback.turns,
					settledEntries: fallback.settledEntries,
				}
				cloned.tail.Store(&phoneTailSnapshot{
					fullLen:         len(rows),
					fullOpen:        open,
					fullWorking:     working,
					fullTailRawHash: th1,
					fullTailDetHash: th2,
					fullTailTurns:   tailTurns,
					fullEntries:     out,
				})
				storePhoneCache(cloned)
				return out[:len(out):len(out)], true
			}
		}
	}

	if hit != nil && phoneChecksMatch(hit.turns, unfolded) {
		snap := hit.tail.Load()
		if snap != nil && snap.fullEntries != nil && snap.fullLen == len(rows) && snap.fullOpen == open && snap.fullWorking == working &&
			phoneChecksMatch(snap.fullTailTurns, unfolded) {
			h1, h2 := hashRowsSlice(rows[:hit.settledLen])
			if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
				if hit.settledLen == len(rows) {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				th1, th2 := hashRowsSlice(rows[hit.settledLen:])
				if th1 == snap.fullTailRawHash && th2 == snap.fullTailDetHash {
					return snap.fullEntries[:len(snap.fullEntries):len(snap.fullEntries)], true
				}
				tailRows := rows[hit.settledLen:]
				if first := firstVisible(tailRows); first == nil || isTurnTriggerPtr(first) || !continuesTurnPtr(&rows[hit.settledLen-1], first) {
					return finishPhoneSettledHit(hit, rows, keepVisible(tailRows), th1, th2, open, working, unfolded), true
				}
			}
		} else {
			tailRows := rows[hit.settledLen:]
			first := firstVisible(tailRows)
			boundaryOK := first == nil || isTurnTriggerPtr(first) || !continuesTurnPtr(&rows[hit.settledLen-1], first)
			if boundaryOK {
				h1, h2 := hashRowsSlice(rows[:hit.settledLen])
				if h1 == hit.settledRawHash && h2 == hit.settledDetHash {
					th1, th2 := hashRowsSlice(tailRows)
					return finishPhoneSettledHit(hit, rows, keepVisible(tailRows), th1, th2, open, working, unfolded), true
				}
			}
		}
	}

	settledLen := len(rows)
	if open {
		settledLen = findLastPhoneTurnStart(rows)
	}
	if settledLen < minCachedChatRows/2 {
		if open {
			return phoneOpenTurnCached(rows, working, unfolded)
		}
		return nil, false
	}
	settledRows := rows[:settledLen]
	for i := range settledRows {
		if hiddenByApprovalPtr(&settledRows[i]) {
			return nil, false
		}
	}

	initCap := len(settledRows) / 3
	if initCap < 8 {
		initCap = len(settledRows)
	}
	settledEntries := make([]PhoneEntry, 0, initCap)
	var restScratch []PhoneEntry
	var last time.Time
	turnChecks := make([]phoneTurnCheck, 0, max(8, len(settledRows)/16))
	recUnfolded := func(turn int64) bool {
		v := unfolded != nil && unfolded(turn)
		turnChecks = append(turnChecks, phoneTurnCheck{turn: turn, unfolded: v})
		return v
	}
	settledView := viewRows(settledRows)
	for start := 0; start < len(settledView); {
		end := start + 1
		for end < len(settledView) && !isTurnTriggerPtr(settledView[end]) && continuesTurnPtr(settledView[end-1], settledView[end]) {
			end++
		}
		turn := settledView[start:end]
		if first := turn[0]; !first.Timestamp.IsZero() && first.Timestamp.Sub(last) >= timeGap {
			settledEntries = append(settledEntries, PhoneEntry{Kind: PhoneTime, Key: atKey(first.Sequence), At: first.Timestamp})
		}
		settledEntries, restScratch = appendPhoneTurn(settledEntries, restScratch[:0], turn, false, false, recUnfolded)
		last = turn[len(turn)-1].Timestamp
		start = end
	}

	h1, h2 := hashRowsSlice(settledRows)
	ownPhoneEntries(settledEntries)
	cachedSettled := make([]PhoneEntry, len(settledEntries))
	copy(cachedSettled, settledEntries)

	if settledLen == len(rows) {
		entry := &phoneCacheEntry{
			ptr:            ptr,
			settledLen:     settledLen,
			firstSeq:       settledRows[0].Sequence,
			settledLastSeq: settledRows[settledLen-1].Sequence,
			settledRawHash: h1,
			settledDetHash: h2,
			lastTime:       last,
			turns:          turnChecks,
			settledEntries: cachedSettled,
		}
		entry.tail.Store(&phoneTailSnapshot{
			fullLen:     len(rows),
			fullOpen:    open,
			fullWorking: working,
			fullEntries: cachedSettled,
		})
		storePhoneCache(entry)
		return cachedSettled[:len(cachedSettled):len(cachedSettled)], true
	}

	tailRows := rows[settledLen:]
	tailVisible := keepVisible(tailRows)
	th1, th2 := hashRowsSlice(tailRows)
	out, tailTurns := buildCombinedPhone(cachedSettled, last, tailVisible, open, working, unfolded)

	entry := &phoneCacheEntry{
		ptr:            ptr,
		settledLen:     settledLen,
		firstSeq:       settledRows[0].Sequence,
		settledLastSeq: settledRows[settledLen-1].Sequence,
		settledRawHash: h1,
		settledDetHash: h2,
		lastTime:       last,
		turns:          turnChecks,
		settledEntries: cachedSettled,
	}
	entry.tail.Store(&phoneTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        open,
		fullWorking:     working,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullEntries:     out,
	})
	storePhoneCache(entry)
	return out[:len(out):len(out)], true
}

func buildCombinedPhone(settled []PhoneEntry, last time.Time, tailVisible []*protocol.TimelineRow, open, working bool, unfolded func(int64) bool) ([]PhoneEntry, []phoneTurnCheck) {
	if len(tailVisible) == 0 {
		out := make([]PhoneEntry, len(settled))
		copy(out, settled)
		return out, nil
	}
	sc := phoneTailPool.Get().(*phoneTailScratch)
	var tailTurns []phoneTurnCheck
	var recTailUnfolded func(int64) bool
	if unfolded != nil {
		recTailUnfolded = func(turn int64) bool {
			v := unfolded(turn)
			tailTurns = append(tailTurns, phoneTurnCheck{turn: turn, unfolded: v})
			return v
		}
	}
	tail := appendPhoneTurnsSlice(sc.tail[:0], sc.rest[:0], tailVisible, last, open, working, recTailUnfolded)
	out := make([]PhoneEntry, len(settled)+len(tail))
	copy(out, settled)
	copy(out[len(settled):], tail)
	clear(tail)
	clear(sc.rest[:cap(sc.rest)])
	if cap(tail) <= 256 && cap(sc.rest) <= 128 {
		sc.tail = tail[:0]
		sc.rest = sc.rest[:0]
		phoneTailPool.Put(sc)
	}
	return out, tailTurns
}

func finishPhoneSettledHit(hit *phoneCacheEntry, rows []protocol.TimelineRow, tailVisible []*protocol.TimelineRow, th1, th2 uint64, open, working bool, unfolded func(int64) bool) []PhoneEntry {
	out, tailTurns := buildCombinedPhone(hit.settledEntries, hit.lastTime, tailVisible, open, working, unfolded)
	hit.tail.Store(&phoneTailSnapshot{
		fullLen:         len(rows),
		fullOpen:        open,
		fullWorking:     working,
		fullTailRawHash: th1,
		fullTailDetHash: th2,
		fullTailTurns:   tailTurns,
		fullEntries:     out,
	})
	return out[:len(out):len(out)]
}

func appendPhoneTurnsSlice(out, restScratch []PhoneEntry, visible []*protocol.TimelineRow, last time.Time, open, working bool, unfolded func(int64) bool) []PhoneEntry {
	for start := 0; start < len(visible); {
		end := start + 1
		for end < len(visible) && !isTurnTriggerPtr(visible[end]) && continuesTurnPtr(visible[end-1], visible[end]) {
			end++
		}
		turn := visible[start:end]
		if first := turn[0]; !first.Timestamp.IsZero() && first.Timestamp.Sub(last) >= timeGap {
			out = append(out, PhoneEntry{Kind: PhoneTime, Key: atKey(first.Sequence), At: first.Timestamp})
		}
		latest := end == len(visible)
		out, restScratch = appendPhoneTurn(out, restScratch[:0], turn, latest && open, latest && working, unfolded)
		last = turn[len(turn)-1].Timestamp
		start = end
	}
	return out
}

type openProjTailSnapshot struct {
	rawHash uint64
	detHash uint64
	row     *protocol.TimelineRow
	out     []Entry
}

type openProjCacheEntry struct {
	ptr           *protocol.TimelineRow
	display       Display
	prefixLen     int
	firstSeq      int64
	prefixLastSeq int64
	prefixRawHash uint64
	prefixDetHash uint64
	hasHeld       bool
	turns         []cachedTurnCheck
	prefixEntries []Entry
	lastReplyIdx  int

	tail atomic.Pointer[openProjTailSnapshot]
}

func storeOpenProjCache(entry *openProjCacheEntry) {
	openProjCacheMu.Lock()
	replaced := false
	for i, slot := range openProjCache {
		if slot != nil && slot.ptr == entry.ptr && slot.display == entry.display {
			openProjCache[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		openProjCache[openProjCacheNext] = entry
		openProjCacheNext = (openProjCacheNext + 1) % projCacheSlots
	}
	openProjCacheMu.Unlock()
}

func combineOpenProjTail(e *openProjCacheEntry, rows []protocol.TimelineRow, th1, th2 uint64) ([]Entry, bool) {
	lastRow := &rows[e.prefixLen]
	prevRow := &rows[e.prefixLen-1]
	if hiddenByApprovalPtr(lastRow) || isTurnBoundary(prevRow, lastRow) {
		return nil, false
	}
	var tailPtr *protocol.TimelineRow
	if snap := e.tail.Load(); snap != nil && snap.row != nil && sameRow(snap.row, lastRow) {
		tailPtr = snap.row
	} else {
		cp := *lastRow
		tailPtr = &cp
	}

	var out []Entry
	if !isGroupablePtr(lastRow) {
		out = make([]Entry, len(e.prefixEntries)+1)
		copy(out, e.prefixEntries)
		out[len(e.prefixEntries)] = Entry{Kind: EntryRow, Key: rowKey(tailPtr.Sequence), Row: tailPtr}
		if isRowReply(tailPtr) {
			if e.lastReplyIdx < 0 {
				out[len(e.prefixEntries)].FirstReply = true
				out[len(e.prefixEntries)].LastReply = true
			} else {
				out[e.lastReplyIdx].LastReply = false
				out[len(e.prefixEntries)].LastReply = true
			}
		}
	} else {
		lastIdx := len(e.prefixEntries) - 1
		if lastIdx >= 0 && e.prefixEntries[lastIdx].Kind == EntryToolGroup {
			lastEntry := &e.prefixEntries[lastIdx]
			out = make([]Entry, len(e.prefixEntries))
			copy(out, e.prefixEntries)
			calls := make([]*protocol.TimelineRow, len(lastEntry.Calls)+1)
			copy(calls, lastEntry.Calls)
			calls[len(lastEntry.Calls)] = tailPtr
			sum := lastEntry.Summary
			needFullSum := false
			if tailPtr.Item.Type == protocol.TimelineReasoning {
				sum.Thoughts++
			} else if tailPtr.Item.Type == protocol.TimelineToolCall && !isTurnTriggerPtr(tailPtr) {
				if callFailed(&tailPtr.Item) {
					sum.Failed++
				}
				var kind protocol.ToolCallDetailType
				if tailPtr.Item.Detail != nil {
					kind = tailPtr.Item.Detail.Type
				}
				switch {
				case kind == protocol.ToolDetailEdit || kind == protocol.ToolDetailWrite || kind == protocol.ToolDetailRead:
					needFullSum = true
				case kind == protocol.ToolDetailShell:
					sum.Commands++
				case kind == protocol.ToolDetailSearch || isDirectSearchTool(tailPtr.Item.ToolName):
					sum.Searches++
				default:
					sum.OtherTools++
				}
			}
			if needFullSum {
				sum, _ = summarizeRowsAndReply(calls)
			}
			out[lastIdx].Calls = calls
			out[lastIdx].Summary = sum
			out[lastIdx].Live = true
		} else if lastIdx >= 0 && e.prefixEntries[lastIdx].Kind == EntryRow && isGroupablePtr(e.prefixEntries[lastIdx].Row) {
			out = make([]Entry, len(e.prefixEntries))
			copy(out, e.prefixEntries)
			calls := []*protocol.TimelineRow{e.prefixEntries[lastIdx].Row, tailPtr}
			sum, _ := summarizeRowsAndReply(calls)
			out[lastIdx] = Entry{Kind: EntryToolGroup, Key: groupKey(calls[0].Sequence), Calls: calls, Summary: sum, Live: true}
		} else {
			out = make([]Entry, len(e.prefixEntries)+1)
			copy(out, e.prefixEntries)
			out[len(e.prefixEntries)] = Entry{Kind: EntryRow, Key: rowKey(tailPtr.Sequence), Row: tailPtr}
		}
	}

	e.tail.Store(&openProjTailSnapshot{
		rawHash: th1,
		detHash: th2,
		row:     tailPtr,
		out:     out,
	})
	return out[:len(out):len(out)], true
}

func projectOpenTurnCached(rows []protocol.TimelineRow, display Display, expanded func(int64) bool, held func(hostSeq, lastSeq int64) bool) ([]Entry, bool) {
	if len(rows) < minCachedChatRows {
		return nil, false
	}
	prefixLen := len(rows) - 1
	lastRow := &rows[prefixLen]
	prevRow := &rows[prefixLen-1]
	if hiddenByApprovalPtr(lastRow) || isTurnBoundary(prevRow, lastRow) {
		return nil, false
	}
	ptr := &rows[0]
	firstSeq := rows[0].Sequence
	prefixLastSeq := prevRow.Sequence

	var hit *openProjCacheEntry
	var fallback *openProjCacheEntry
	openProjCacheMu.RLock()
	for _, slot := range openProjCache {
		if slot == nil || slot.display != display || slot.prefixLen != prefixLen {
			continue
		}
		if slot.ptr == ptr {
			hit = slot
			break
		}
		if fallback == nil && slot.firstSeq == firstSeq && slot.prefixLastSeq == prefixLastSeq {
			fallback = slot
		}
	}
	openProjCacheMu.RUnlock()

	matchesEntry := func(e *openProjCacheEntry) bool {
		return e.hasHeld == (held != nil) && checksMatch(e.turns, nil, expanded, nil, held)
	}

	if hit != nil && matchesEntry(hit) {
		h1, h2 := hashRowsSlice(rows[:prefixLen])
		if h1 == hit.prefixRawHash && h2 == hit.prefixDetHash {
			th1, th2 := hashRowsSlice(rows[prefixLen:])
			if snap := hit.tail.Load(); snap != nil && snap.out != nil && snap.rawHash == th1 && snap.detHash == th2 {
				return snap.out[:len(snap.out):len(snap.out)], true
			}
			return combineOpenProjTail(hit, rows, th1, th2)
		}
	}

	if hit == nil && fallback != nil && matchesEntry(fallback) {
		h1, h2 := hashRowsSlice(rows[:prefixLen])
		if h1 == fallback.prefixRawHash && h2 == fallback.prefixDetHash {
			th1, th2 := hashRowsSlice(rows[prefixLen:])
			cloned := &openProjCacheEntry{
				ptr:           ptr,
				display:       display,
				prefixLen:     prefixLen,
				firstSeq:      fallback.firstSeq,
				prefixLastSeq: fallback.prefixLastSeq,
				prefixRawHash: fallback.prefixRawHash,
				prefixDetHash: fallback.prefixDetHash,
				hasHeld:       fallback.hasHeld,
				turns:         fallback.turns,
				prefixEntries: fallback.prefixEntries,
				lastReplyIdx:  fallback.lastReplyIdx,
			}
			out, ok := combineOpenProjTail(cloned, rows, th1, th2)
			if ok {
				storeOpenProjCache(cloned)
				return out, true
			}
		}
	}

	prefixRows := rows[:prefixLen]
	for i := range prefixRows {
		if hiddenByApprovalPtr(&prefixRows[i]) {
			return nil, false
		}
	}
	var prefixEntries []Entry
	var turns []cachedTurnCheck
	if display == DisplayCollapseTurns {
		prefixEntries, turns = projectCollapseTurnsRecording(viewRows(prefixRows), true, expanded, nil, held)
	} else {
		prefixEntries = groupToolCalls(viewRows(prefixRows), nil)
	}
	if len(prefixEntries) > 0 && prefixEntries[len(prefixEntries)-1].Kind == EntryToolGroup {
		prefixEntries[len(prefixEntries)-1].Live = false
	}
	ownEntries(prefixEntries)
	markReplies(prefixEntries)

	lastReplyIdx := -1
	var prevRep *protocol.TimelineRow
	for i := range prefixEntries {
		row := prefixEntries[i].rep()
		if row == nil {
			continue
		}
		if isTurnBoundary(prevRep, row) {
			lastReplyIdx = -1
		}
		prevRep = row
		if isReplyPtr(&prefixEntries[i]) {
			lastReplyIdx = i
		}
	}

	h1, h2 := hashRowsSlice(prefixRows)
	th1, th2 := hashRowsSlice(rows[prefixLen:])
	cachedPrefix := make([]Entry, len(prefixEntries))
	copy(cachedPrefix, prefixEntries)
	entry := &openProjCacheEntry{
		ptr:           ptr,
		display:       display,
		prefixLen:     prefixLen,
		firstSeq:      firstSeq,
		prefixLastSeq: prefixLastSeq,
		prefixRawHash: h1,
		prefixDetHash: h2,
		hasHeld:       held != nil,
		turns:         turns,
		prefixEntries: cachedPrefix,
		lastReplyIdx:  lastReplyIdx,
	}
	out, ok := combineOpenProjTail(entry, rows, th1, th2)
	if !ok {
		return nil, false
	}
	storeOpenProjCache(entry)
	return out, true
}

type openPhoneTailSnapshot struct {
	working bool
	rawHash uint64
	detHash uint64
	row     *protocol.TimelineRow
	out     []PhoneEntry
}

type openPhoneCacheEntry struct {
	ptr             *protocol.TimelineRow
	prefixLen       int
	firstSeq        int64
	prefixLastSeq   int64
	prefixRawHash   uint64
	prefixDetHash   uint64
	turns           []phoneTurnCheck
	prefixEntries   []PhoneEntry
	turnStartTime   time.Time
	hasTurnDuration bool
	workIdx         int
	insertRestAt    int

	tail atomic.Pointer[openPhoneTailSnapshot]
}

func storeOpenPhoneCache(entry *openPhoneCacheEntry) {
	openPhoneCacheMu.Lock()
	replaced := false
	for i, slot := range openPhoneCache {
		if slot != nil && slot.ptr == entry.ptr {
			openPhoneCache[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		openPhoneCache[openPhoneCacheNext] = entry
		openPhoneCacheNext = (openPhoneCacheNext + 1) % projCacheSlots
	}
	openPhoneCacheMu.Unlock()
}

func combineOpenPhoneTail(e *openPhoneCacheEntry, rows []protocol.TimelineRow, th1, th2 uint64, working bool) ([]PhoneEntry, bool) {
	lastRow := &rows[e.prefixLen]
	prevRow := &rows[e.prefixLen-1]
	if hiddenByApprovalPtr(lastRow) || isTurnTriggerPtr(lastRow) || !continuesTurnPtr(prevRow, lastRow) {
		return nil, false
	}
	if lastRow.Item.TurnDurationMs > 0 || isAllowedPtr(lastRow) || e.workIdx < 0 {
		return nil, false
	}
	var tailPtr *protocol.TimelineRow
	if snap := e.tail.Load(); snap != nil && snap.row != nil && sameRow(snap.row, lastRow) {
		tailPtr = snap.row
	} else {
		cp := *lastRow
		tailPtr = &cp
	}

	var out []PhoneEntry
	if !isStepPtr(lastRow) {
		out = make([]PhoneEntry, len(e.prefixEntries)+1)
		copy(out, e.prefixEntries[:e.insertRestAt])
		out[e.insertRestAt] = PhoneEntry{Kind: PhoneRow, Key: rowKey(tailPtr.Sequence), Row: tailPtr}
		copy(out[e.insertRestAt+1:], e.prefixEntries[e.insertRestAt:])
		w := &out[e.workIdx+1]
		w.Live = working
		if !e.hasTurnDuration {
			w.Elapsed = tailPtr.Timestamp.Sub(e.turnStartTime)
		}
	} else {
		out = make([]PhoneEntry, len(e.prefixEntries))
		copy(out, e.prefixEntries)
		w := &out[e.workIdx]
		steps := make([]*protocol.TimelineRow, len(w.Steps)+1)
		copy(steps, w.Steps)
		steps[len(w.Steps)] = tailPtr
		w.Steps = steps
		w.Live = working
		if !e.hasTurnDuration {
			w.Elapsed = tailPtr.Timestamp.Sub(e.turnStartTime)
		}
	}

	e.tail.Store(&openPhoneTailSnapshot{
		working: working,
		rawHash: th1,
		detHash: th2,
		row:     tailPtr,
		out:     out,
	})
	return out[:len(out):len(out)], true
}

func phoneOpenTurnCached(rows []protocol.TimelineRow, working bool, unfolded func(turn int64) bool) ([]PhoneEntry, bool) {
	if len(rows) < minCachedChatRows {
		return nil, false
	}
	prefixLen := len(rows) - 1
	lastRow := &rows[prefixLen]
	prevRow := &rows[prefixLen-1]
	if hiddenByApprovalPtr(lastRow) || isTurnTriggerPtr(lastRow) || !continuesTurnPtr(prevRow, lastRow) {
		return nil, false
	}
	if lastRow.Item.TurnDurationMs > 0 || isAllowedPtr(lastRow) {
		return nil, false
	}
	ptr := &rows[0]
	firstSeq := rows[0].Sequence
	prefixLastSeq := prevRow.Sequence

	var hit *openPhoneCacheEntry
	var fallback *openPhoneCacheEntry
	openPhoneCacheMu.RLock()
	for _, slot := range openPhoneCache {
		if slot == nil || slot.prefixLen != prefixLen {
			continue
		}
		if slot.ptr == ptr {
			hit = slot
			break
		}
		if fallback == nil && slot.firstSeq == firstSeq && slot.prefixLastSeq == prefixLastSeq {
			fallback = slot
		}
	}
	openPhoneCacheMu.RUnlock()

	if hit != nil && phoneChecksMatch(hit.turns, unfolded) {
		h1, h2 := hashRowsSlice(rows[:prefixLen])
		if h1 == hit.prefixRawHash && h2 == hit.prefixDetHash {
			th1, th2 := hashRowsSlice(rows[prefixLen:])
			if snap := hit.tail.Load(); snap != nil && snap.out != nil && snap.working == working && snap.rawHash == th1 && snap.detHash == th2 {
				return snap.out[:len(snap.out):len(snap.out)], true
			}
			return combineOpenPhoneTail(hit, rows, th1, th2, working)
		}
	}

	if hit == nil && fallback != nil && phoneChecksMatch(fallback.turns, unfolded) {
		h1, h2 := hashRowsSlice(rows[:prefixLen])
		if h1 == fallback.prefixRawHash && h2 == fallback.prefixDetHash {
			th1, th2 := hashRowsSlice(rows[prefixLen:])
			cloned := &openPhoneCacheEntry{
				ptr:             ptr,
				prefixLen:       prefixLen,
				firstSeq:        fallback.firstSeq,
				prefixLastSeq:   fallback.prefixLastSeq,
				prefixRawHash:   fallback.prefixRawHash,
				prefixDetHash:   fallback.prefixDetHash,
				turns:           fallback.turns,
				prefixEntries:   fallback.prefixEntries,
				turnStartTime:   fallback.turnStartTime,
				hasTurnDuration: fallback.hasTurnDuration,
				workIdx:         fallback.workIdx,
				insertRestAt:    fallback.insertRestAt,
			}
			out, ok := combineOpenPhoneTail(cloned, rows, th1, th2, working)
			if ok {
				storeOpenPhoneCache(cloned)
				return out, true
			}
		}
	}

	prefixRows := rows[:prefixLen]
	for i := range prefixRows {
		if hiddenByApprovalPtr(&prefixRows[i]) {
			return nil, false
		}
	}
	initCap := len(prefixRows) / 3
	if initCap < 8 {
		initCap = len(prefixRows)
	}
	prefixEntries := make([]PhoneEntry, 0, initCap)
	var restScratch []PhoneEntry
	var last time.Time
	var turnChecks []phoneTurnCheck
	recUnfolded := func(turn int64) bool {
		v := unfolded != nil && unfolded(turn)
		turnChecks = append(turnChecks, phoneTurnCheck{turn: turn, unfolded: v})
		return v
	}
	prefixView := viewRows(prefixRows)
	var lastTurnStart int
	for start := 0; start < len(prefixView); {
		end := start + 1
		for end < len(prefixView) && !isTurnTriggerPtr(prefixView[end]) && continuesTurnPtr(prefixView[end-1], prefixView[end]) {
			end++
		}
		turn := prefixView[start:end]
		if first := turn[0]; !first.Timestamp.IsZero() && first.Timestamp.Sub(last) >= timeGap {
			prefixEntries = append(prefixEntries, PhoneEntry{Kind: PhoneTime, Key: atKey(first.Sequence), At: first.Timestamp})
		}
		latest := end == len(prefixView)
		if latest {
			lastTurnStart = start
		}
		prefixEntries, restScratch = appendPhoneTurn(prefixEntries, restScratch[:0], turn, latest, latest && working, recUnfolded)
		last = turn[len(turn)-1].Timestamp
		start = end
	}
	// Only cache when the open turn has a PhoneWork entry with >=1 steps (so shown is always true regardless of working).
	workIdx := -1
	if len(prefixEntries) > 0 && prefixEntries[len(prefixEntries)-1].Kind == PhoneWork && len(prefixEntries[len(prefixEntries)-1].Steps) > 0 {
		workIdx = len(prefixEntries) - 1
	} else {
		return nil, false
	}
	insertRestAt := workIdx
	if insertRestAt > 0 && prefixEntries[insertRestAt-1].Kind == PhoneAllowed {
		insertRestAt--
	}
	hasTurnDuration := false
	for i := lastTurnStart; i < len(prefixRows); i++ {
		if prefixRows[i].Item.TurnDurationMs > 0 {
			hasTurnDuration = true
			break
		}
	}
	turnStartTime := prefixRows[lastTurnStart].Timestamp

	ownPhoneEntries(prefixEntries)
	h1, h2 := hashRowsSlice(prefixRows)
	th1, th2 := hashRowsSlice(rows[prefixLen:])
	cachedPrefix := make([]PhoneEntry, len(prefixEntries))
	copy(cachedPrefix, prefixEntries)
	entry := &openPhoneCacheEntry{
		ptr:             ptr,
		prefixLen:       prefixLen,
		firstSeq:        firstSeq,
		prefixLastSeq:   prefixLastSeq,
		prefixRawHash:   h1,
		prefixDetHash:   h2,
		turns:           turnChecks,
		prefixEntries:   cachedPrefix,
		turnStartTime:   turnStartTime,
		hasTurnDuration: hasTurnDuration,
		workIdx:         workIdx,
		insertRestAt:    insertRestAt,
	}
	out, ok := combineOpenPhoneTail(entry, rows, th1, th2, working)
	if !ok {
		return nil, false
	}
	storeOpenPhoneCache(entry)
	return out, true
}
