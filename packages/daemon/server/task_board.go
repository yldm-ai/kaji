//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The task board is a view of the task ledger: a record's card (protocol.TaskCard) says in which column it stands. What happens to a session moves the card with the record, and what people do goes through edit, to the daemon that has the record.
//
// Note: why the board has no tasks of its own, see .agents/notes/implemented/feature/2026-12-30-the-task-board-is-the-ledger.md.

// boardable reports whether a task enters the board by itself. Runs that a clock, an arena or the canary of a rollout starts by the dozen do not; they can be moved there. Neither does a conversation with a bot, which nobody accepts, until it opened a pull request.
func boardable(r *protocol.TaskRecord) bool {
	switch r.DispatchedBy.Kind {
	case string(protocol.ProvenanceSchedule), string(protocol.ProvenanceArena), protocol.TaskByCanary:
		return r.Key != ""
	case protocol.TaskByBot:
		return r.Key != "" || len(r.PullRequests) > 0
	case protocol.TaskByBrain:
		return false
	}
	return r.MergedInto == ""
}

// mergeCards gives w, the record of the daemon that has the task, what only r knows, the one of the daemon that it was written on. The one that was edited last has the word on what people wrote.
func mergeCards(w, r *protocol.TaskRecord) {
	if r.Card == nil {
		return
	}
	if w.Card == nil {
		// The host runs a version without a board.
		c := *r.Card
		c.Labels = slices.Clone(c.Labels)
		c.Issues = slices.Clone(c.Issues)
		c.Evidence = slices.Clone(c.Evidence)
		if c.DueAt != nil {
			u := c.DueAt.UTC()
			c.DueAt = &u
		}
		w.Card = &c
		w.FollowBoard(w.UpdatedAt)
	} else if e := r.Card.EditedAt; e != nil && (w.Card.EditedAt == nil || w.Card.EditedAt.Before(*e)) {
		c := *w.Card
		c.Title, c.Body, c.Host, c.Blocked, c.EditedAt = r.Card.Title, r.Card.Body, r.Card.Host, r.Card.Blocked, e
		c.Priority, c.Assignee, c.FailureReason = r.Card.Priority, r.Card.Assignee, r.Card.FailureReason
		c.Labels = slices.Clone(r.Card.Labels)
		c.Issues = slices.Clone(r.Card.Issues)
		if r.Card.DueAt != nil {
			u := r.Card.DueAt.UTC()
			c.DueAt = &u
		} else {
			c.DueAt = nil
		}
		c.Evidence = protocol.MergeTaskEvidence(w.Card.Evidence, r.Card.Evidence)
		w.Card = &c
	} else if len(r.Card.Evidence) > 0 {
		merged := protocol.MergeTaskEvidence(w.Card.Evidence, r.Card.Evidence)
		if len(merged) != len(w.Card.Evidence) {
			c := *w.Card
			c.Evidence = merged
			w.Card = &c
		}
	}
	if r.Card.RejectedAt.After(w.Card.RejectedAt) {
		c := *w.Card
		c.RejectedAt = r.Card.RejectedAt
		w.Card = &c
	}
	w.Title = cmp.Or(w.Card.Title, w.Title)
	for _, p := range r.PullRequests {
		if !slices.ContainsFunc(w.PullRequests, func(q protocol.TaskPullRequest) bool { return q.URL == p.URL }) {
			w.PullRequests = append(slices.Clip(w.PullRequests), p)
		}
	}
}

// board is the board of the fleet.
func (l *taskLedger) board(req protocol.TaskBoardRequest) (protocol.TaskBoard, error) {
	if err := req.Normalize(); err != nil {
		return protocol.TaskBoard{}, err
	}
	records, hosts, err := l.all()
	if err != nil {
		return protocol.TaskBoard{}, err
	}
	if len(req.Hosts) > 0 {
		servers, err := taskServers(req.Hosts, hosts, records)
		if err != nil {
			return protocol.TaskBoard{}, err
		}
		records = slices.DeleteFunc(records, func(r protocol.TaskRecord) bool { return !servers[taskServer(r)] })
	}
	now := time.Now()
	if req.Filters() {
		records = slices.DeleteFunc(records, func(r protocol.TaskRecord) bool { return !req.MatchesCard(&r, now) })
	}
	b := protocol.NewTaskBoardAt(records, now, req.Limits)
	b.Hosts = hosts
	return b, nil
}

// export is the board of the fleet for programs that keep a copy of it.
func (l *taskLedger) export() (protocol.TaskExport, error) {
	records, _, err := l.all()
	if err != nil {
		return protocol.TaskExport{}, err
	}
	return protocol.NewTaskExport(l.serverID, records, time.Now())
}

// pageExport is the export for those who may only read the pages. A daemon without the control has a part of the board, which a copy would take for the whole.
func (l *taskLedger) pageExport() (protocol.TaskExport, error) {
	if !l.d.control.on() {
		return protocol.TaskExport{}, l.d.errNotControl()
	}
	records, _, err := l.all()
	if err != nil {
		return protocol.TaskExport{}, err
	}
	for i := range records {
		// It stands in for a title that is missing.
		records[i].Prompt = ""
		// What a session wants to run stays off the network, as on the control page.
		for n := range records[i].Needs {
			if records[i].Needs[n].Kind == protocol.TaskNeedPermission {
				records[i].Needs[n].Text = "waiting for a permission"
			}
		}
	}
	e, err := protocol.NewTaskExport(l.serverID, records, time.Now())
	if err != nil {
		return e, err
	}
	red := l.d.secretRedactor("")
	return e, e.ForPages(func(text string) string { return redactDiagnostic(red.Redact(text)) })
}

// watchBoard has a client told of every change from now on. It is called before the board is read, so that none falls in between.
func (l *taskLedger) watchBoard(c *wsClient) {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	l.boardWatchers[c] = struct{}{}
}

func (l *taskLedger) unwatchBoard(c *wsClient) {
	if l == nil {
		return
	}
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	delete(l.boardWatchers, c)
}

// unwatch removes c from both board and sync task watchers (e.g. when its workspace.read grant is revoked).
func (l *taskLedger) unwatch(c *wsClient) {
	if l == nil {
		return
	}
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	delete(l.boardWatchers, c)
	delete(l.watchers, c)
}

// announceBoard tells the clients that show the board to read it again.
func (l *taskLedger) announceBoard() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	tellTasksChanged(l.boardWatchers)
}

func tellTasksChanged(watchers map[*wsClient]struct{}) {
	if len(watchers) == 0 {
		return
	}
	msg, err := marshalSessionEvent(protocol.MsgTasksChangedEvent, struct{}{})
	if err != nil {
		return
	}
	for c := range watchers {
		c.mu.Lock()
		gone := c.closed
		c.mu.Unlock()
		if gone || !c.permissions().allowsOutbound(protocol.MsgTasksChangedEvent) {
			delete(watchers, c)
			continue
		}
		c.enqueue(websocket.MessageText, msg)
	}
}

// create puts a task on the board that no session works on yet.
func (l *taskLedger) create(req protocol.TaskCreateRequest) (protocol.TaskRecord, error) {
	if err := req.Normalize(); err != nil {
		return protocol.TaskRecord{}, err
	}
	l.createMu.Lock()
	defer l.createMu.Unlock()
	if req.Key != "" {
		records, _, err := l.all()
		if err != nil {
			return protocol.TaskRecord{}, err
		}
		for _, r := range records {
			if r.Key == req.Key && r.OnBoard() {
				return r, nil
			}
		}
	}
	now := time.Now().UTC()
	r := protocol.TaskRecord{
		ID: "tk-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16], Key: req.Key, Title: req.Title, Prompt: protocol.TaskSummary(req.Body),
		ServerID: l.serverID, HostName: l.d.ownName(), Provider: req.Provider, Model: req.Model, CreatedAt: now, UpdatedAt: now,
	}
	r.SetStatus(protocol.TaskPlanned, protocol.TaskEventCreated, by(req.By), now)
	r.PutOnBoard(now)
	r.Card.Column, r.Card.Title, r.Card.Body, r.Card.Host, r.Card.Issues, r.Card.EditedAt = req.Column, req.Title, req.Body, req.Host, req.Issues, &now
	r.Card.Priority, r.Card.Labels, r.Card.Assignee, r.Card.DueAt, r.Card.FailureReason = req.Priority, req.Labels, req.Assignee, req.DueAt, req.FailureReason
	r.AddPullRequests(req.PullRequests)
	l.mu.Lock()
	defer l.mu.Unlock()
	return r, l.save(r)
}

func by(who string) string {
	if who == "" {
		return ""
	}
	return "by " + who
}

// changeTask edits or moves a task with the daemon that has its record.
func (l *taskLedger) changeTask(ctx context.Context, req protocol.TaskUpdateRequest) (protocol.TaskRecord, error) {
	if err := req.Normalize(); err != nil {
		return protocol.TaskRecord{}, err
	}
	asked := req
	if req.ServerID == "" {
		r, err := l.get(req.ID)
		if err != nil {
			return r, err
		}
		// What a newer record of the task has goes along, because the edited one counts from now on. Without one, the fields stay as its host has them: the copy of them here can be behind.
		own, known, err := l.d.store.TaskRecord(r.ServerID, r.ID)
		if err != nil {
			return r, err
		}
		if c := r.Card; c != nil && !(known && own.Card != nil && sameTime(own.Card.EditedAt, c.EditedAt)) {
			if req.Title == nil && c.Title != "" {
				req.Title = &c.Title
			}
			if req.Body == nil {
				req.Body = &c.Body
			}
			if req.Priority == nil {
				req.Priority = &c.Priority
			}
			if req.Labels == nil {
				labels := append([]string{}, c.Labels...) // not nil, which another daemon reads as no change
				req.Labels = &labels
			}
			if req.Assignee == nil {
				req.Assignee = &c.Assignee
			}
			if req.DueAt == nil && !req.ClearDueAt {
				req.DueAt, req.ClearDueAt = c.DueAt, c.DueAt == nil
			}
			// An empty text takes away what the session reported too, so it goes along only when it is the news.
			if req.Blocked == nil && (own.Card != nil && own.Card.Blocked != "" || c.Blocked != "") {
				req.Blocked = &c.Blocked
			}
			if req.FailureReason == nil {
				req.FailureReason = &c.FailureReason
			}
			if req.Issues == nil {
				issues := append([]string{}, c.Issues...)
				req.Issues = &issues
			}
		}
	}
	r, err := l.edit(ctx, req.ID, req.ServerID, protocol.MsgTaskUpdateReq, func(id, serverID string) any {
		req.ID, req.ServerID = id, serverID
		return req
	}, func(r *protocol.TaskRecord, now time.Time) error {
		if r.MergedInto != "" {
			return fmt.Errorf("the task goes on as %s", r.MergedInto)
		}
		return r.Apply(req, now)
	})
	if err != nil {
		return r, err
	}
	return r, asked.CheckKept(r.Card)
}

// link has a session work on a task of the board. The record of the session takes over the ID and the card of the task, and what it was before only leads there.
func (l *taskLedger) link(ctx context.Context, req protocol.TaskLinkRequest) (protocol.TaskRecord, error) {
	req.ID, req.SessionID = strings.TrimSpace(req.ID), strings.TrimSpace(req.SessionID)
	if req.ID == "" || req.SessionID == "" {
		return protocol.TaskRecord{}, errors.New("a task ID and a session ID are required")
	}
	if req.ServerID != "" {
		if req.ServerID != l.serverID || req.Task == nil {
			return protocol.TaskRecord{}, errors.New("the session belongs to another daemon")
		}
		return l.linkHere(*req.Task, req.SessionID, req.By)
	}
	task, err := l.get(req.ID)
	if err != nil {
		return task, err
	}
	session, err := l.get(req.SessionID)
	if err != nil {
		return session, fmt.Errorf("the session is not known, or was not given any work yet: %w", err)
	}
	server := taskServer(session)
	switch {
	case session.ID == task.ID:
		return task, nil
	case task.SessionID != "" && !protocol.TaskStatusEnded(task.Status):
		return task, fmt.Errorf("the session %s still works on the task", task.SessionID)
	case session.Card != nil && session.Card.EditedAt != nil:
		return task, fmt.Errorf("the session %s already works on the task %s", session.SessionID, session.ID)
	}
	if task.SessionID != "" {
		if task, err = l.again(ctx, protocol.TaskAgainRequest{ID: task.ID, By: req.By}); err != nil {
			return task, err
		}
	}
	if server == l.serverID {
		return l.linkHere(task, session.SessionID, req.By)
	}
	ctx, cancel := context.WithTimeout(ctx, taskSyncTimeout)
	defer cancel()
	var out protocol.TaskRecord
	err = l.d.conn.links.Call(ctx, server, protocol.MsgTaskLinkReq, protocol.TaskLinkRequest{ID: task.ID, SessionID: session.SessionID, By: req.By, ServerID: server, Task: &task}, &out)
	if err != nil {
		return task, fmt.Errorf("%s: %w", session.HostName, err)
	}
	out.HostName = session.HostName
	return out, nil
}

// again makes a task ready for another session once the one that worked on it ended. A record here goes on under its ID. That of another host stays there without its card, because that host would write over it, and the task goes on as a new one here.
func (l *taskLedger) again(ctx context.Context, req protocol.TaskAgainRequest) (protocol.TaskRecord, error) {
	task, err := l.get(req.ID)
	if err != nil {
		return task, err
	}
	if err := task.CheckAgain(); err != nil {
		return task, err
	}
	switch {
	case task.Status == protocol.TaskPlanned:
		return task, nil
	case task.ServerID == l.serverID && task.ContinuedOn == "":
		return l.againHere(task.ID, req.By)
	}
	r := task
	r.ID, r.ServerID, r.HostName, r.HostOffline = "tk-"+strings.ReplaceAll(uuid.NewString(), "-", "")[:16], l.serverID, l.d.ownName(), false
	now := time.Now().UTC()
	r.PlanAgain(req.By, now)
	r.UpdatedAt = now
	if _, err := l.changeTask(ctx, protocol.TaskUpdateRequest{ID: task.ID, Column: protocol.TaskColumnNone, By: req.By}); err != nil {
		return task, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return r, l.save(r)
}

func (l *taskLedger) againHere(id, who string) (protocol.TaskRecord, error) {
	l.mu.Lock()
	r, ok, err := l.d.store.TaskRecord(l.serverID, id)
	if err == nil && !ok {
		err = errTaskNotFound(id)
	}
	if err == nil {
		err = r.CheckAgain()
	}
	if err != nil {
		l.mu.Unlock()
		return r, err
	}
	now, was := time.Now().UTC(), r
	if r.SessionID != "" && (r.Card == nil || r.Card.Body == "") {
		// The record has only the beginning of what the first session was told.
		if rows, err := l.d.store.ListTimelinePrompts(r.SessionID); err == nil && len(rows) > 0 {
			r.PutOnBoard(now)
			c := *r.Card
			c.Body = protocol.TaskBody(rows[0].Item.Text)
			r.Card = &c
		}
	}
	r.PlanAgain(who, now)
	r.UpdatedAt = now
	err = l.save(r)
	if err == nil && was.SessionID != "" {
		// The session keeps a record of its own, which enters the board if somebody goes on with it.
		was.ID, was.Key, was.Card, was.Acceptance, was.UpdatedAt = ownTaskID(was.SessionID), "", nil, nil, now
		was.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventLinked, Detail: "the task goes on as " + r.ID})
		err = l.save(was)
	}
	l.mu.Unlock()
	if err == nil && was.SessionID != "" {
		l.labelSession(was.SessionID, was.ID)
	}
	return r, err
}

// ownTaskID is the ID of the record of a session whose first one went on with another session.
func ownTaskID(sessionID string) string {
	return "tk-" + strings.ReplaceAll(uuid.NewSHA1(uuid.NameSpaceOID, []byte(sessionID)).String(), "-", "")[:16]
}

// labelSession has the session carry the ID of its task to another host when it moves.
func (l *taskLedger) labelSession(sessionID, taskID string) {
	if _, live := l.d.sessions.Get(sessionID); !live {
		return
	}
	if _, err := l.d.sessions.Update(protocol.UpdateSessionRequest{SessionID: sessionID, Labels: map[string]string{protocol.LabelTaskID: taskID}}); err != nil {
		l.d.logger().Warn("task board: label the session of a task", "session", sessionID, "error", err)
	}
}

func (l *taskLedger) linkHere(task protocol.TaskRecord, sessionID, who string) (protocol.TaskRecord, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	was, ok, err := l.d.store.TaskRecordOfSession(l.serverID, sessionID)
	if err != nil {
		return was, err
	}
	if !ok {
		return was, errTaskNotFound(sessionID)
	}
	now := time.Now().UTC()
	r := was
	r.ID, r.Key, r.MergedInto = task.ID, cmp.Or(task.Key, was.Key), ""
	if task.CreatedAt.Before(r.CreatedAt) {
		r.CreatedAt = task.CreatedAt
	}
	r.PutOnBoard(now)
	edited := r.Card.EditedAt
	if task.Card != nil {
		c := *task.Card
		// Linking it is an edit, but it does not say where the task belongs: that is for the merge below.
		c.Column, c.Order, c.MovedAt, c.EditedAt, edited = r.Card.Column, r.Card.Order, r.Card.MovedAt, nil, &now
		if r.Card.Column == protocol.TaskColumnNone {
			c.Column = task.Card.Column
		}
		c.Labels = slices.Clone(task.Card.Labels)
		c.Issues = slices.Clone(task.Card.Issues)
		if task.Card.DueAt != nil {
			u := task.Card.DueAt.UTC()
			c.DueAt = &u
		}
		c.Evidence = protocol.MergeTaskEvidence(task.Card.Evidence, r.Card.Evidence)
		if r.Card.RejectedAt.After(c.RejectedAt) {
			c.RejectedAt = r.Card.RejectedAt
		}
		r.Card = &c
	}
	r.Title = cmp.Or(r.Card.Title, r.Title)
	r.Acceptance = cmp.Or(was.Acceptance, task.Acceptance)
	links := make([]string, len(task.PullRequests))
	for i, p := range task.PullRequests {
		links[i] = p.URL
	}
	r.AddPullRequests(links)
	r.FollowMerge(now)
	c := *r.Card
	c.EditedAt = edited
	r.Card = &c
	history := append(slices.Clone(task.History), was.History...)
	slices.SortStableFunc(history, func(a, b protocol.TaskEvent) int { return a.At.Compare(b.At) })
	r.History = nil
	for _, ev := range history {
		r.AddEvent(ev)
	}
	r.AddEvent(protocol.TaskEvent{At: now, Type: protocol.TaskEventLinked, Detail: strings.TrimSpace(sessionID + " " + by(who))})
	r.UpdatedAt = now
	if err := l.save(r); err != nil {
		return r, err
	}
	was.SessionID, was.MergedInto, was.UpdatedAt = "", r.ID, now
	was.SetStatus(protocol.TaskArchived, protocol.TaskEventLinked, r.ID, now)
	if err := l.save(was); err != nil {
		return r, err
	}
	l.labelSession(sessionID, r.ID)
	return r, nil
}

// plannedAs is the ID of the task on the board that has key and no session yet, or "".
func (l *taskLedger) plannedAs(key string) string {
	records, err := l.d.store.OwnTaskRecords(l.serverID)
	if err != nil {
		return ""
	}
	i := slices.IndexFunc(records, func(r protocol.TaskRecord) bool {
		return r.Key == key && r.SessionID == "" && r.Status == protocol.TaskPlanned && r.OnBoard()
	})
	if i < 0 {
		return ""
	}
	return records[i].ID
}

// handleTaskBoardRPC serves what the board adds to task.*.
func (d *Daemon) handleTaskBoardRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage, err error) bool {
	serve := func(resp string, run func() (any, error)) bool {
		pass := d.passToControl
		if sm.Type == protocol.MsgTaskBoardReq {
			pass = d.passViewToControl
		}
		if err == nil && pass(ctx, client, sm, resp) {
			return true
		}
		var res any
		if err == nil {
			res, err = run()
		}
		d.sendSessionReply(client, resp, sm.RequestID, res, err)
		return true
	}
	switch sm.Type {
	case protocol.MsgTaskBoardReq:
		return serve(protocol.MsgTaskBoardResp, func() (any, error) {
			var req protocol.TaskBoardRequest
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return nil, err
			}
			d.tasks.watchBoard(client)
			return d.tasks.board(req)
		})
	case protocol.MsgTaskExportReq:
		return serve(protocol.MsgTaskExportResp, func() (any, error) { return d.tasks.export() })
	case protocol.MsgTaskCreateReq:
		return serve(protocol.MsgTaskCreateResp, func() (any, error) {
			var req protocol.TaskCreateRequest
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return nil, err
			}
			return d.tasks.create(req)
		})
	case protocol.MsgTaskUpdateReq:
		return serve(protocol.MsgTaskUpdateResp, func() (any, error) {
			var req protocol.TaskUpdateRequest
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return nil, err
			}
			return d.tasks.changeTask(ctx, req)
		})
	case protocol.MsgTaskLinkReq:
		return serve(protocol.MsgTaskLinkResp, func() (any, error) {
			var req protocol.TaskLinkRequest
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return nil, err
			}
			return d.tasks.link(ctx, req)
		})
	case protocol.MsgTaskAgainReq:
		return serve(protocol.MsgTaskAgainResp, func() (any, error) {
			var req protocol.TaskAgainRequest
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				return nil, err
			}
			return d.tasks.again(ctx, req)
		})
	}
	return false
}
