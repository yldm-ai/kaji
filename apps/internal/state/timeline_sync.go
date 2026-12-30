package state

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TimelineSyncStatus is the history state a chat shows (Paseo timeline/sync-status.tsx).
type TimelineSyncStatus string

const (
	// TimelineSynced shows nothing.
	TimelineSynced TimelineSyncStatus = ""
	// TimelineUpdating means the chat is behind the daemon and a catch-up is running.
	TimelineUpdating TimelineSyncStatus = "updating"
	// TimelineSyncFailed means the last catch-up failed; it retries on its own with backoff.
	TimelineSyncFailed TimelineSyncStatus = "error"
)

const (
	// timelineCatchUpPage bounds one forward catch-up page.
	timelineCatchUpPage = 200
	// timelineCatchUpMaxPages stops a runaway catch-up; the next live row or reconnect resumes it.
	timelineCatchUpMaxPages = 100
	timelineRetryMin        = time.Second
	timelineRetryMax        = 30 * time.Second
	timelineRequestTimeout  = 15 * time.Second
)

// TimelineView is the per-session history window state a chat renders beside its rows.
type TimelineView struct {
	HasOlder     *core.Signal[bool]
	LoadingOlder *core.Signal[bool]
	// Loaded says that the latest turns were read once, so a chat without rows is empty and not just unread.
	Loaded  *core.Signal[bool]
	Status  *core.Signal[TimelineSyncStatus]
	Prompts *core.Signal[[]protocol.TimelinePrompt]
	// NotInOlder is the text that Find looked for in the turns before the chat's first row and that no message there holds.
	NotInOlder *core.Signal[string]
	// RevealSeq asks the chat to scroll the row with this sequence into view; the chat sets it back to 0.
	RevealSeq *core.Signal[int64]
	// jumpTo is the sequence that older pages are read back to until RevealSeq can ask for it, 0 when there is none. Only the UI thread uses it.
	jumpTo int64
}

// timelineWindow is the authoritative range a chat holds. endSeq is the coverage end confirmed by a fetch or by contiguous live rows; unsettledFrom is the first row that may still change in place (a streaming message or a running tool), 0 when none.
type timelineWindow struct {
	epoch         int
	endSeq        int64
	unsettledFrom int64
}

// timelineSync owns which chats this session opened, their history windows, the daemon subscription that streams them, and catch-up scheduling (Paseo viewed-timeline-sync.ts). Chats enter the opened set the first time they are shown and leave when their session is deleted; reconnects keep the demand.
type timelineSync struct {
	mu     sync.Mutex
	opened map[string]bool
	// elsewhere are the chats opened on the other hosts, by host ID, for when the app returns to them.
	elsewhere  map[string]map[string]bool
	windows    map[string]*timelineWindow
	views      map[string]*TimelineView
	busy       map[string]bool
	again      map[string]bool
	retryDelay map[string]time.Duration
	// subMu serializes subscription replacement so a newer membership is never released by an older one.
	subMu     sync.Mutex
	sub       *client.Subscription
	subClient *client.Client
	// detached is set, under subMu, while the last replacement failed: a chat opened since gets no live rows until one succeeds.
	detached bool
}

func newTimelineSync() *timelineSync {
	return &timelineSync{
		opened:     make(map[string]bool),
		elsewhere:  make(map[string]map[string]bool),
		windows:    make(map[string]*timelineWindow),
		views:      make(map[string]*TimelineView),
		busy:       make(map[string]bool),
		again:      make(map[string]bool),
		retryDelay: make(map[string]time.Duration),
	}
}

// TimelineView returns (creating if needed) the history window signals for a session's chat.
func (s *AppState) TimelineView(sessionID string) *TimelineView {
	t := s.tsync
	t.mu.Lock()
	defer t.mu.Unlock()
	if v, ok := t.views[sessionID]; ok {
		return v
	}
	v := &TimelineView{
		HasOlder:     core.NewSignal(s.Scope, false),
		LoadingOlder: core.NewSignal(s.Scope, false),
		Loaded:       core.NewSignal(s.Scope, false),
		Status:       core.NewSignal(s.Scope, TimelineSynced),
		Prompts:      core.NewSignalFunc(s.Scope, []protocol.TimelinePrompt(nil), nil),
		NotInOlder:   core.NewSignal(s.Scope, ""),
		RevealSeq:    core.NewSignal(s.Scope, int64(0)),
	}
	t.views[sessionID] = v
	return v
}

// openTimeline makes a session's chat current: the first open subscribes it and loads its latest turns; later opens run a cheap catch-up after the held range, which also notices a rewind's new epoch.
func (s *AppState) openTimeline(sessionID string) {
	t := s.tsync
	t.mu.Lock()
	first := !t.opened[sessionID]
	t.opened[sessionID] = true
	_, hasWindow := t.windows[sessionID]
	t.mu.Unlock()
	if !hasWindow {
		s.PhoneCopy.showChat(sessionID)
	}
	cl := s.Client()
	if cl == nil {
		// restoreTimelineSync loads it once the host connects.
		return
	}
	go func() {
		if first {
			// Attach before reading, so a row committed in between arrives live.
			if s.syncTimelineSubscription(cl) != nil {
				s.scheduleTimelineRetry(cl, sessionID)
			}
		}
		if hasWindow {
			s.catchUpTimeline(cl, sessionID, false, TimelineSynced)
		} else {
			s.loadTimelineTail(cl, sessionID)
		}
	}()
}

// forgetTimeline drops a deleted session's chat from the opened set and the subscription.
func (s *AppState) forgetTimeline(sessionID string) {
	t := s.tsync
	t.mu.Lock()
	wasOpen := t.opened[sessionID]
	delete(t.opened, sessionID)
	delete(t.windows, sessionID)
	delete(t.retryDelay, sessionID)
	view := t.views[sessionID]
	t.mu.Unlock()
	if view != nil {
		view.Loaded.Set(false)
	}
	if cl := s.Client(); cl != nil && wasOpen {
		go func() { _ = s.syncTimelineSubscription(cl) }()
	}
}

// syncTimelineSubscription replaces the daemon timeline subscription with one naming every opened chat, releasing the previous one only after the new one is attached.
func (s *AppState) syncTimelineSubscription(cl *client.Client) error {
	s.tsync.subMu.Lock()
	defer s.tsync.subMu.Unlock()
	return s.replaceTimelineSubscription(cl)
}

// repairTimelineSubscription is syncTimelineSubscription when the last replacement failed, and nothing otherwise.
func (s *AppState) repairTimelineSubscription(cl *client.Client) error {
	s.tsync.subMu.Lock()
	defer s.tsync.subMu.Unlock()
	if !s.tsync.detached {
		return nil
	}
	return s.replaceTimelineSubscription(cl)
}

// replaceTimelineSubscription is syncTimelineSubscription with subMu held.
func (s *AppState) replaceTimelineSubscription(cl *client.Client) error {
	t := s.tsync
	ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
	defer cancel()
	sub, _, err := cl.SubscribeTimelines(ctx, t.openedIDs(), nil)
	if t.detached = err != nil; err != nil {
		return err
	}
	if prev := t.replaceSubscription(cl, sub); prev != nil {
		_ = prev.Release(ctx)
	}
	return nil
}

// subscribeSessionEvents opts a fresh connection into every subscribable session event. It runs before the connect's initial lists, so an update committed between a list and the subscription is not lost.
func (s *AppState) subscribeSessionEvents(cl *client.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
	defer cancel()
	if _, err := cl.SubscribeSessionEvents(ctx, protocol.SubscribableSessionEvents); err != nil {
		s.Scope.Post(func() { s.NotifyError(err.Error()) })
	}
}

// restoreTimelineSync runs on every connect: it re-attaches the opened chats with their cursors and catches up only the chats the daemon reports behind.
func (s *AppState) restoreTimelineSync(cl *client.Client) {
	s.Scope.Post(s.reloadOpenSubagentTranscript)
	t := s.tsync
	ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
	defer cancel()
	t.subMu.Lock()
	ids := t.openedIDs()
	cursors := make(map[string]protocol.TimelineCursor, len(ids))
	t.mu.Lock()
	for _, id := range ids {
		if w := t.windows[id]; w != nil {
			cursors[id] = protocol.TimelineCursor{Epoch: w.epoch, Seq: w.settledSeq()}
		}
	}
	t.mu.Unlock()
	if len(ids) == 0 {
		t.replaceSubscription(cl, nil)
		t.detached = false
		t.subMu.Unlock()
		return
	}
	sub, resp, err := cl.SubscribeTimelines(ctx, ids, cursors)
	if t.detached = err != nil; err == nil {
		// The previous subscription died with its socket; nothing to release.
		t.replaceSubscription(cl, sub)
	}
	t.subMu.Unlock()
	if err != nil {
		for _, id := range ids {
			s.scheduleTimelineRetry(cl, id)
		}
		return
	}
	for _, id := range ids {
		if resp.Timelines[id] == protocol.TimelineCurrent {
			t.resetRetry(id)
			snap, known := resp.Sessions[id]
			s.Scope.Post(func() {
				if s.Client() != cl {
					return
				}
				if known {
					s.upsertSession(snap)
				}
				// A catch-up that the drop cut off has nothing left to read.
				s.TimelineView(id).Status.Set(TimelineSynced)
			})
			continue
		}
		if _, ok := cursors[id]; ok {
			go s.catchUpTimeline(cl, id, true, TimelineUpdating)
		} else {
			go s.loadTimelineTail(cl, id)
		}
	}
}

// loadTimelineTail installs the session's latest whole turns as its window.
func (s *AppState) loadTimelineTail(cl *client.Client, sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
	defer cancel()
	resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{
		SessionID:  sessionID,
		Direction:  protocol.TimelineDirectionTail,
		Limit:      protocol.DefaultTimelinePageSize,
		WholeTurns: true,
	})
	if err != nil {
		s.scheduleTimelineRetry(cl, sessionID)
		return
	}
	t := s.tsync
	t.resetRetry(sessionID)
	s.Scope.Post(func() {
		t.mu.Lock()
		_, hasWindow := t.windows[sessionID]
		t.mu.Unlock()
		if hasWindow {
			// The chat was asked for twice, and the other answer came first. What it has read since, such as the history back to a match of the search, stays.
			go s.catchUpTimeline(cl, sessionID, false, TimelineSynced)
			return
		}
		s.installTimelineTail(cl, sessionID, resp)
	})
}

// catchUpTimeline pages forward from the held range until the daemon reports nothing newer. settled starts at the first row that may have changed in place while the client was away. One catch-up runs per session; a request during it runs again afterwards.
func (s *AppState) catchUpTimeline(cl *client.Client, sessionID string, settled bool, status TimelineSyncStatus) {
	t := s.tsync
	t.mu.Lock()
	if t.busy[sessionID] {
		t.again[sessionID] = true
		t.mu.Unlock()
		return
	}
	w := t.windows[sessionID]
	if w == nil {
		t.mu.Unlock()
		s.loadTimelineTail(cl, sessionID)
		return
	}
	t.busy[sessionID] = true
	cursor := protocol.TimelineCursor{Epoch: w.epoch, Seq: w.endSeq}
	if settled {
		cursor.Seq = w.settledSeq()
	}
	t.mu.Unlock()
	// TimelineView may create the view's signals, which belongs on the graph goroutine; these run on connection goroutines.
	if status != TimelineSynced {
		s.Scope.Post(func() { s.TimelineView(sessionID).Status.Set(status) })
	}
	err := s.runCatchUp(cl, sessionID, cursor)
	t.mu.Lock()
	delete(t.busy, sessionID)
	rerun := t.again[sessionID]
	delete(t.again, sessionID)
	t.mu.Unlock()
	if err != nil {
		s.scheduleTimelineRetry(cl, sessionID)
		return
	}
	t.resetRetry(sessionID)
	s.Scope.Post(func() { s.TimelineView(sessionID).Status.Set(TimelineSynced) })
	if rerun {
		s.catchUpTimeline(cl, sessionID, false, TimelineSynced)
	}
}

func (s *AppState) runCatchUp(cl *client.Client, sessionID string, cursor protocol.TimelineCursor) error {
	for range timelineCatchUpMaxPages {
		ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
		resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{
			SessionID:  sessionID,
			Direction:  protocol.TimelineDirectionAfter,
			Cursor:     &cursor,
			Limit:      timelineCatchUpPage,
			WholeTurns: true,
		})
		cancel()
		if err != nil {
			return err
		}
		done := make(chan struct{})
		s.Scope.Post(func() {
			defer close(done)
			if resp.Reset {
				s.installTimelineTail(cl, sessionID, resp)
			} else {
				s.applyTimelinePage(sessionID, resp)
			}
		})
		select {
		case <-done:
		case <-time.After(timelineRequestTimeout):
			return errors.New("timeline page was not applied")
		}
		if resp.Reset || !resp.HasNewer || resp.EndCursor == nil {
			return nil
		}
		cursor = *resp.EndCursor
	}
	return nil
}

// scheduleTimelineRetry reports a failed load and retries it, doubling from 1s to 30s while the chat stays opened on the same connection.
func (s *AppState) scheduleTimelineRetry(cl *client.Client, sessionID string) {
	t := s.tsync
	t.mu.Lock()
	delay := t.retryDelay[sessionID]
	if delay == 0 {
		delay = timelineRetryMin
	}
	t.retryDelay[sessionID] = min(delay*2, timelineRetryMax)
	t.mu.Unlock()
	s.Scope.Post(func() {
		// A failure of a connection that was replaced says nothing about the chat, which the new one brings up to date.
		if s.Client() == cl {
			s.TimelineView(sessionID).Status.Set(TimelineSyncFailed)
		}
	})
	time.AfterFunc(delay, func() {
		t.mu.Lock()
		opened := t.opened[sessionID]
		t.mu.Unlock()
		if !opened || s.Client() != cl || !cl.Connected() {
			return
		}
		s.retryTimeline(cl, sessionID, TimelineSynced)
	})
}

// retryTimeline attaches the live rows again if that failed, and then reads what the chat missed.
func (s *AppState) retryTimeline(cl *client.Client, sessionID string, status TimelineSyncStatus) {
	if s.repairTimelineSubscription(cl) != nil {
		s.scheduleTimelineRetry(cl, sessionID)
		return
	}
	s.catchUpTimeline(cl, sessionID, true, status)
}

// RetryTimelineSync is the chat's manual retry after a failed catch-up.
func (s *AppState) RetryTimelineSync(sessionID string) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	s.tsync.resetRetry(sessionID)
	s.TimelineView(sessionID).Status.Set(TimelineUpdating)
	go s.retryTimeline(cl, sessionID, TimelineUpdating)
}

// installTimelineTail replaces the chat's rows with a tail page, keeping live rows newer than the page when the epoch is unchanged. Runs on the UI thread.
func (s *AppState) installTimelineTail(cl *client.Client, sessionID string, resp protocol.FetchTimelineResponse) {
	t := s.tsync
	sig := s.TimelineSignal(sessionID)
	var end int64
	if resp.EndCursor != nil {
		end = resp.EndCursor.Seq
	}
	rows := slices.Clone(resp.Rows)
	t.mu.Lock()
	prev := t.windows[sessionID]
	t.mu.Unlock()
	// Without a window the held rows can only be live rows that arrived while the tail was in flight (the subscription attaches first), so they are as current as the page, once those of a copy are gone.
	held := s.PhoneCopy.chatLanded(sessionID, sig.GetUntracked())
	if prev == nil || prev.epoch == resp.Epoch {
		rows = keepLiveTimelineRows(rows, held, resp.Epoch, end)
	}
	sig.Set(rows)
	w := &timelineWindow{epoch: resp.Epoch, endSeq: end}
	w.unsettledFrom = firstUnsettledSeq(rows)
	t.mu.Lock()
	t.windows[sessionID] = w
	t.mu.Unlock()
	view := s.TimelineView(sessionID)
	view.HasOlder.Set(resp.HasOlder)
	view.Loaded.Set(true)
	view.Status.Set(TimelineSynced)
	if prev != nil {
		s.Call.missed(sessionID, resp.Rows)
	} else {
		s.Call.known(sessionID, end)
	}
	// A jump to a message of a chat that was not read yet waits for its rows.
	s.continueJump(sessionID)
	if len(rows) > len(resp.Rows) {
		// Live rows beyond the page may hide a gap; a forward page settles it.
		go s.catchUpTimeline(cl, sessionID, false, TimelineSynced)
	}
}

// applyTimelinePage merges a forward page: rows the chat holds are replaced, newer ones inserted in sequence order, and rows the daemon took back removed. Runs on the UI thread.
func (s *AppState) applyTimelinePage(sessionID string, resp protocol.FetchTimelineResponse) {
	sig := s.TimelineSignal(sessionID)
	held := sig.GetUntracked()
	rows := mergeTimelineRows(held, resp.Rows)
	if len(resp.RetiredSequences) > 0 {
		rows = slices.DeleteFunc(slices.Clone(rows), func(r protocol.TimelineRow) bool { return slices.Contains(resp.RetiredSequences, r.Sequence) })
	}
	if len(resp.Rows) > 0 || len(rows) != len(held) {
		sig.Set(rows)
	}
	t := s.tsync
	t.mu.Lock()
	if w := t.windows[sessionID]; w != nil {
		if resp.EndCursor != nil && resp.EndCursor.Seq > w.endSeq {
			w.endSeq = resp.EndCursor.Seq
		}
		w.unsettledFrom = firstUnsettledSeq(rows)
	}
	t.mu.Unlock()
	s.Call.missed(sessionID, resp.Rows)
}

// timelineBehind reports whether rows before the live row seq are still missing, which the catch-up brings together with it.
func (s *AppState) timelineBehind(sessionID string, seq int64) bool {
	t := s.tsync
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	w := t.windows[sessionID]
	return w != nil && seq > w.endSeq
}

// noteLiveTimelineRow tracks coverage for a live row after it was applied, and schedules a catch-up when the row reveals a gap or an epoch this chat has not seen. Runs on the UI thread.
func (s *AppState) noteLiveTimelineRow(row protocol.TimelineRow) {
	rows := s.TimelineSignal(row.SessionID).GetUntracked()
	s.noteLiveTimelineRowDelta(&row, -1, rows)
}

// noteLiveTimelineRowDelta updates coverage and unsettledFrom incrementally in O(1) on normal streaming updates instead of scanning the full timeline on every token.
func (s *AppState) noteLiveTimelineRowDelta(row *protocol.TimelineRow, idx int, rows []protocol.TimelineRow) {
	t := s.tsync
	t.mu.Lock()
	w := t.windows[row.SessionID]
	if w == nil {
		t.mu.Unlock()
		return
	}
	resync := false
	switch {
	case row.Epoch > w.epoch:
		resync = true
	case row.Sequence == w.endSeq+1:
		w.endSeq = row.Sequence
	case row.Sequence > w.endSeq+1:
		resync = true
	}
	switch {
	case idx < 0:
		w.unsettledFrom = firstUnsettledSeq(rows)
	case row.Retired:
		if w.unsettledFrom == row.Sequence {
			w.unsettledFrom = firstUnsettledSeqFrom(rows, idx)
		}
	case timelineRowUnsettledPtr(row):
		if w.unsettledFrom == 0 || row.Sequence < w.unsettledFrom {
			w.unsettledFrom = row.Sequence
		}
	default:
		if w.unsettledFrom == row.Sequence {
			w.unsettledFrom = firstUnsettledSeqFrom(rows, idx+1)
		}
	}
	t.mu.Unlock()
	if resync {
		if cl := s.Client(); cl != nil {
			go s.catchUpTimeline(cl, row.SessionID, false, TimelineSynced)
		}
	}
}

func firstUnsettledSeqFrom(rows []protocol.TimelineRow, start int) int64 {
	if start < 0 {
		start = 0
	}
	for i := start; i < len(rows); i++ {
		if timelineRowUnsettledPtr(&rows[i]) {
			return rows[i].Sequence
		}
	}
	return 0
}

// placeLiveTimelineRow inserts a live row the chat does not hold in sequence order. A row older than the loaded window belongs to history the chat has not paged in, such as a tool call from an earlier turn still reporting progress, so it is left for that page. Runs on the UI thread.
func (s *AppState) placeLiveTimelineRow(rows []protocol.TimelineRow, row protocol.TimelineRow) []protocol.TimelineRow {
	out, _ := s.placeLiveTimelineRowAt(rows, row)
	return out
}

func (s *AppState) placeLiveTimelineRowAt(rows []protocol.TimelineRow, row protocol.TimelineRow) ([]protocol.TimelineRow, int) {
	if len(rows) > 0 && row.Sequence < rows[0].Sequence {
		s.tsync.mu.Lock()
		_, windowed := s.tsync.windows[row.SessionID]
		s.tsync.mu.Unlock()
		if windowed && s.TimelineView(row.SessionID).HasOlder.GetUntracked() {
			return rows, -1
		}
	}
	if len(rows) == 0 || row.Sequence > rows[len(rows)-1].Sequence {
		return append(rows, row), len(rows)
	}
	i, _ := slices.BinarySearchFunc(rows, row.Sequence, func(r protocol.TimelineRow, seq int64) int {
		switch {
		case r.Sequence < seq:
			return -1
		case r.Sequence > seq:
			return 1
		}
		return 0
	})
	return slices.Insert(rows, i, row), i
}

// LoadOlderTimeline prepends one older page of whole turns; the chat keeps the reader's place.
func (s *AppState) LoadOlderTimeline(sessionID string) {
	s.loadOlderTimeline(sessionID, "")
}

// FindInOlderTurns reads the history before the chat's first row back to the latest message that holds text, as Find searches only the rows the chat holds. When there is none, NotInOlder names the text, so it is not asked for again. A host that is too old to look for the text sends one page after the other.
func (s *AppState) FindInOlderTurns(sessionID, text string) {
	s.loadOlderTimeline(sessionID, text)
}

// JumpToTimelinePrompt loads the history back to a prompt or another message and scrolls the chat to it, once the chat is read when it was not yet.
func (s *AppState) JumpToTimelinePrompt(sessionID string, seq int64) {
	view := s.TimelineView(sessionID)
	view.jumpTo = seq
	// The first page and an older one that are being read go on with the jump themselves.
	s.continueJump(sessionID)
}

// continueJump reveals the message the chat jumps to, reads the next older page when it does not reach back to it yet, or says that the message is gone. A page of a long history holds as many bytes as one message to the app may, so a jump can take several.
func (s *AppState) continueJump(sessionID string) {
	view := s.TimelineView(sessionID)
	seq := view.jumpTo
	rows := s.TimelineSignal(sessionID).GetUntracked()
	if seq == 0 || !view.Loaded.GetUntracked() || view.LoadingOlder.GetUntracked() {
		return
	}
	if len(rows) > 0 && rows[0].Sequence > seq && view.HasOlder.GetUntracked() {
		if !s.loadOlderTimeline(sessionID, "") {
			view.jumpTo = 0
		}
		return
	}
	view.jumpTo = 0
	switch {
	case slices.ContainsFunc(rows, func(r protocol.TimelineRow) bool { return r.Sequence == seq }):
		view.RevealSeq.Set(seq)
	case len(rows) > 0:
		s.NotifyInfo(locales.ChatMessageGone(s.Scope))
	}
}

// loadOlderTimeline reads the page before the chat's first row, or as many rows as reach back to the message the chat jumps to or, with find, to the latest one that holds this text. It is false when nothing can be read now.
func (s *AppState) loadOlderTimeline(sessionID, find string) bool {
	cl := s.Client()
	view := s.TimelineView(sessionID)
	rows := s.TimelineSignal(sessionID).GetUntracked()
	if cl == nil || len(rows) == 0 || view.LoadingOlder.GetUntracked() || !view.HasOlder.GetUntracked() {
		return false
	}
	t := s.tsync
	t.mu.Lock()
	w := t.windows[sessionID]
	t.mu.Unlock()
	if w == nil {
		return false
	}
	first := rows[0].Sequence
	cursor := protocol.TimelineCursor{Epoch: w.epoch, Seq: first}
	limit := protocol.DefaultTimelinePageSize
	if target := view.jumpTo; target > 0 && target < first {
		limit = int(min(first-target, 1000-int64(protocol.DefaultTimelinePageSize))) + protocol.DefaultTimelinePageSize/2
	}
	view.LoadingOlder.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
		defer cancel()
		resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{
			SessionID:  sessionID,
			Direction:  protocol.TimelineDirectionBefore,
			Cursor:     &cursor,
			Limit:      limit,
			WholeTurns: true,
			Find:       find,
		})
		s.Scope.Post(func() {
			view.LoadingOlder.Set(false)
			if err != nil {
				view.jumpTo = 0
				if find != "" {
					view.NotInOlder.Set(find)
				}
				s.NotifyError(err.Error())
				return
			}
			defer s.continueJump(sessionID)
			if resp.Reset {
				s.installTimelineTail(cl, sessionID, resp)
				return
			}
			sig := s.TimelineSignal(sessionID)
			cur := sig.GetUntracked()
			// A page requested from a range the chat no longer starts at is stale.
			if len(cur) == 0 || cur[0].Sequence != first {
				return
			}
			if find != "" && resp.FoundSequence == 0 {
				// An older host does not look for the text and sends an ordinary page. Find goes on with the next one until the text is in it.
				matcher := newLowerQueryMatcher(strings.ToLower(find))
				if len(resp.Rows) == 0 || slices.ContainsFunc(resp.Rows, func(r protocol.TimelineRow) bool {
					return matcher.matches(r.Item.Text)
				}) {
					view.NotInOlder.Set(find)
				}
				if len(resp.Rows) == 0 {
					return
				}
			}
			older := make([]protocol.TimelineRow, 0, len(resp.Rows)+len(cur))
			for _, r := range resp.Rows {
				if r.Sequence < first {
					older = append(older, r)
				}
			}
			sig.Set(append(older, cur...))
			view.HasOlder.Set(resp.HasOlder && len(older) > 0)
		})
	}()
	return true
}

// CopyActiveConversation copies the selected session's whole conversation to the clipboard as Markdown, for the chat header's export button and the command center.
func (s *AppState) CopyActiveConversation() {
	s.ExportActiveConversation(func(md string) {
		if md == "" {
			s.NotifyError(locales.ChatNothingToExport(s.Scope))
			return
		}
		s.Scope.SetClipboard(md)
		s.NotifyInfo(locales.ChatExportedToast(s.Scope))
	})
}

// ConversationFile is what a saved conversation holds.
type ConversationFile uint8

const (
	// ConversationMessages is Markdown with the messages and the names of the tools that ran.
	ConversationMessages ConversationFile = iota
	// ConversationWhole is Markdown with the thinking and what tools were given and returned, too.
	ConversationWhole
	// ConversationJSON is every entry of the timeline as the daemon keeps it, as `kaji session export --json` prints it.
	ConversationJSON
	// ConversationPicture is a picture of the messages chosen in ChatPicture, on the devices that can make one.
	ConversationPicture
)

// ConversationFiles are the choices of every device in the order the app offers them.
var ConversationFiles = []ConversationFile{ConversationMessages, ConversationWhole, ConversationJSON}

// SaveActiveConversation asks what the file of the selected session's conversation is to hold.
func (s *AppState) SaveActiveConversation() {
	if s.SelectedSession() == nil {
		s.NotifyError(locales.ChatNothingToExport(s.Scope))
		return
	}
	s.Chat.SaveChoice.Set(true)
}

// SaveConversation saves the selected session's whole conversation at a place the user chooses.
func (s *AppState) SaveConversation(kind ConversationFile) {
	s.Chat.SaveChoice.Set(false)
	if kind == ConversationPicture {
		s.ChatPicture.Open()
		return
	}
	ag := s.SelectedSession()
	if ag == nil {
		s.NotifyError(locales.ChatNothingToExport(s.Scope))
		return
	}
	name := conversationFileName(ag.Title, kind)
	s.readActiveConversation(func(snap protocol.SessionSnapshot, rows []protocol.TimelineRow) {
		if len(rows) == 0 {
			s.NotifyError(locales.ChatNothingToExport(s.Scope))
			return
		}
		data, err := conversationFile(snap, rows, kind)
		if err != nil {
			s.NotifyError(err.Error())
			return
		}
		s.SaveHere(name, data)
	})
}

// conversationFile is rows as a file of kind, without the access keys that show by their shape.
func conversationFile(snap protocol.SessionSnapshot, rows []protocol.TimelineRow, kind ConversationFile) ([]byte, error) {
	var text string
	switch kind {
	case ConversationJSON:
		data, err := json.MarshalIndent(protocol.ExportedConversation{Session: snap, Rows: rows}, "", "  ")
		if err != nil {
			return nil, err
		}
		text = string(data)
	case ConversationWhole:
		text = protocol.ConversationMarkdownFull(snap, rows)
	default:
		text = protocol.ConversationMarkdown(snap, rows)
	}
	return []byte(protocol.MaskKeys(strings.TrimSpace(text)) + "\n"), nil
}

// conversationFileName is title as the name of a file of kind, without what a file system or a shell takes for something else.
func conversationFileName(title string, kind ConversationFile) string {
	name := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`\/:*?"<>|`, r) {
			return ' '
		}
		return r
	}, title)
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 80 {
		name = string(r[:80])
	}
	if name = strings.Trim(name, ". "); name == "" {
		name = "conversation"
	}
	switch kind {
	case ConversationJSON:
		return name + ".json"
	case ConversationPicture:
		return name + ".png"
	}
	return name + ".md"
}

// ExportActiveConversation formats the selected session's whole conversation into Markdown, without the access keys that show by their shape, and passes it to then on the UI thread.
func (s *AppState) ExportActiveConversation(then func(md string)) {
	s.readActiveConversation(func(snap protocol.SessionSnapshot, rows []protocol.TimelineRow) {
		then(protocol.MaskKeys(protocol.ConversationMarkdown(snap, rows)))
	})
}

// readActiveConversation passes the selected session with all rows of its conversation to then on the UI thread, none without a session. A chat holding only its latest turns, or none yet, reads what is missing first, without mounting it in the chat.
func (s *AppState) readActiveConversation(then func(protocol.SessionSnapshot, []protocol.TimelineRow)) {
	ag := s.SelectedSession()
	if ag == nil {
		then(protocol.SessionSnapshot{}, nil)
		return
	}
	snap := *ag
	rows := s.TimelineSignal(snap.ID).GetUntracked()
	view := s.TimelineView(snap.ID)
	s.tsync.mu.Lock()
	w := s.tsync.windows[snap.ID]
	s.tsync.mu.Unlock()
	cl := s.Client()
	req := protocol.FetchTimelineRequest{SessionID: snap.ID, Direction: protocol.TimelineDirectionTail, Limit: 1000}
	switch {
	case cl == nil || len(rows) > 0 && (w == nil || !view.HasOlder.GetUntracked()):
		then(snap, rows)
		return
	case len(rows) > 0:
		req.Direction, req.Cursor = protocol.TimelineDirectionBefore, &protocol.TimelineCursor{Epoch: w.epoch, Seq: rows[0].Sequence}
	}
	go func() {
		var older []protocol.TimelineRow
		var err error
		for {
			ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
			var resp protocol.FetchTimelineResponse
			resp, err = cl.FetchTimeline(ctx, req)
			cancel()
			if err == nil && resp.Reset && req.Cursor != nil {
				err = errors.New("the conversation was rewound while it was exported; export it again")
			}
			if err != nil {
				break
			}
			older = append(slices.Clone(resp.Rows), older...)
			if !resp.HasOlder || resp.StartCursor == nil {
				break
			}
			req.Direction, req.Cursor = protocol.TimelineDirectionBefore, resp.StartCursor
		}
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			then(snap, append(older, rows...))
		})
	}()
}

// LoadTimelinePrompts refreshes the session's prompt list for the jump menu.
func (s *AppState) LoadTimelinePrompts(sessionID string) {
	cl := s.Client()
	if cl == nil || sessionID == "" {
		return
	}
	view := s.TimelineView(sessionID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timelineRequestTimeout)
		defer cancel()
		resp, err := cl.ListTimelinePrompts(ctx, sessionID)
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() { view.Prompts.Set(resp.Prompts) })
	}()
}

// switchHost puts the chats opened on host from aside and takes up those opened on host to.
func (t *timelineSync) switchHost(from, to string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.elsewhere[from] = t.opened
	t.opened = t.elsewhere[to]
	delete(t.elsewhere, to)
	if t.opened == nil {
		t.opened = make(map[string]bool)
	}
}

// forget drops the sessions that were open on host.
func (t *timelineSync) forget(host string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.elsewhere, host)
}

// window is the range session sessionID's chat holds, ok false while its history was not read.
func (t *timelineSync) window(sessionID string) (w timelineWindow, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if held := t.windows[sessionID]; held != nil {
		return *held, true
	}
	return timelineWindow{}, false
}

func (t *timelineSync) openedIDs() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	ids := make([]string, 0, len(t.opened))
	for id := range t.opened {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// replaceSubscription records sub as the live subscription for cl and returns the previous one on the same connection, which the caller releases.
func (t *timelineSync) replaceSubscription(cl *client.Client, sub *client.Subscription) *client.Subscription {
	t.mu.Lock()
	defer t.mu.Unlock()
	prev := t.sub
	if t.subClient != cl {
		prev = nil
	}
	t.sub, t.subClient = sub, cl
	return prev
}

func (t *timelineSync) resetRetry(sessionID string) {
	t.mu.Lock()
	delete(t.retryDelay, sessionID)
	t.mu.Unlock()
}

// settledSeq is the cursor for a resume: rows from the first one that may have changed in place are fetched again.
func (w *timelineWindow) settledSeq() int64 {
	if w.unsettledFrom > 0 && w.unsettledFrom-1 < w.endSeq {
		return w.unsettledFrom - 1
	}
	return w.endSeq
}

// firstUnsettledSeq returns the first row that may still change in place, or 0.
func firstUnsettledSeq(rows []protocol.TimelineRow) int64 {
	for i := range rows {
		if timelineRowUnsettledPtr(&rows[i]) {
			return rows[i].Sequence
		}
	}
	return 0
}

// timelineRowUnsettled reports whether a row may still change in place: a streaming message or a running or waiting tool call.
func timelineRowUnsettled(r protocol.TimelineRow) bool {
	return timelineRowUnsettledPtr(&r)
}

func timelineRowUnsettledPtr(r *protocol.TimelineRow) bool {
	return r.Item.Streaming || r.Item.ToolStatus == protocol.ToolCallRunning || r.Item.ToolStatus == protocol.ToolCallWaiting
}

// keepLiveTimelineRows completes a tail page with the held live rows of the same epoch: rows newer than the page end are appended, and a held row that settled after the page read it replaces the page's unsettled copy. Held rows older than the page are dropped, since the tail replaces the window.
func keepLiveTimelineRows(page, held []protocol.TimelineRow, epoch int, end int64) []protocol.TimelineRow {
	bySeq := make(map[int64]int, len(page))
	for i := range page {
		bySeq[page[i].Sequence] = i
	}
	rows := slices.Clone(page)
	for i := range held {
		r := &held[i]
		if r.Epoch != epoch {
			continue
		}
		if r.Sequence > end {
			rows = append(rows, *r)
			continue
		}
		if idx, ok := bySeq[r.Sequence]; ok && timelineRowUnsettledPtr(&rows[idx]) && !timelineRowUnsettledPtr(r) {
			rows[idx] = *r
		}
	}
	return rows
}

// mergeTimelineRows upserts page rows into held rows by sequence, keeping sequence order.
func mergeTimelineRows(held, page []protocol.TimelineRow) []protocol.TimelineRow {
	if len(page) == 0 {
		return held
	}
	if len(held) == 0 {
		return slices.Clone(page)
	}
	// Fast path: page is strictly ascending and lies entirely after held's last sequence (common forward catch-up).
	if lastHeld := held[len(held)-1].Sequence; page[0].Sequence > lastHeld {
		strictlyAsc := true
		for i := 1; i < len(page); i++ {
			if page[i].Sequence <= page[i-1].Sequence {
				strictlyAsc = false
				break
			}
		}
		if strictlyAsc {
			out := make([]protocol.TimelineRow, len(held)+len(page))
			copy(out, held)
			copy(out[len(held):], page)
			return out
		}
	}
	bySeq := make(map[int64]int, len(held))
	out := make([]protocol.TimelineRow, len(held), len(held)+len(page))
	copy(out, held)
	for i := range out {
		bySeq[out[i].Sequence] = i
	}
	appended := false
	for i := range page {
		r := &page[i]
		if idx, ok := bySeq[r.Sequence]; ok {
			// A row only settles: a settled live row is newer than an unsettled copy from a page read before it settled.
			if !timelineRowUnsettledPtr(&out[idx]) && timelineRowUnsettledPtr(r) {
				continue
			}
			out[idx] = *r
			continue
		}
		out = append(out, *r)
		appended = true
	}
	if appended {
		slices.SortStableFunc(out, func(a, b protocol.TimelineRow) int {
			switch {
			case a.Sequence < b.Sequence:
				return -1
			case a.Sequence > b.Sequence:
				return 1
			}
			return 0
		})
	}
	return out
}
