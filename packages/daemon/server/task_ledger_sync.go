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

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	taskSyncPage    = 200
	taskSyncTimeout = 30 * time.Second
	// taskSyncInterval is how often the records of a host are read without a word from it.
	taskSyncInterval = 5 * time.Minute
	taskSyncRetry    = 10 * time.Second
	// taskSyncPause gathers the changes of a busy host into one read.
	taskSyncPause = time.Second
)

// taskLedgerHost is a connected host whose records are copied.
type taskLedgerHost struct {
	protocol.TaskHost
	// cli is the link being followed, nil while the host is offline; cancel ends that.
	cli    *client.Client
	cancel context.CancelFunc
	poke   chan struct{}
	// offlineSince is when the link was lost, or first missed since this daemon started; zero while there is one.
	offlineSince time.Time
}

func (l *taskLedger) closeSync() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	for _, h := range l.hosts {
		if h.cancel != nil {
			h.cancel()
		}
	}
}

// hostsChanged follows the host links: the records of a host whose link came up are read.
func (l *taskLedger) hostsChanged() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if l.stopped.Err() != nil {
		return
	}
	var list []protocol.ConnectedHost
	// Only the control computer copies. The others ask it.
	if l.d.isControl() {
		var err error
		if list, err = l.d.listHosts(); err != nil {
			l.d.logger().Warn("task ledger: list hosts", "error", err)
			return
		}
	}
	// The same daemon may be saved under several addresses; the one that is connected counts.
	slices.SortStableFunc(list, func(a, b protocol.ConnectedHost) int { return cmp.Compare(offlineRank(a), offlineRank(b)) })
	seen, kept := map[string]bool{l.serverID: true}, map[string]bool{}
	for _, ch := range list {
		if ch.Disabled || ch.ServerID != "" && seen[ch.ServerID] {
			continue
		}
		seen[ch.ServerID], kept[ch.ID] = true, true
		h := l.hosts[ch.ID]
		if h == nil {
			h = &taskLedgerHost{poke: make(chan struct{}, 1)}
			l.hosts[ch.ID] = h
		}
		h.HostID, h.ServerID, h.Name = ch.ID, ch.ServerID, cmp.Or(ch.Name, ch.ID)
		cli, _, err := l.d.conn.links.Client(ch.ID)
		if err != nil {
			cli = nil
		}
		if h.Online = cli != nil; h.Online {
			h.offlineSince = time.Time{}
		} else if h.offlineSince.IsZero() {
			h.offlineSince = time.Now()
		}
		if ch.ServerID == "" {
			cli = nil
		}
		if cli == h.cli {
			if cli == nil {
				h.Error = cmp.Or(ch.Error, h.Error)
			}
			continue
		}
		if h.cancel != nil {
			h.cancel()
			h.cancel = nil
		}
		h.cli, h.Error = cli, ch.Error
		if cli != nil {
			var ctx context.Context
			ctx, h.cancel = context.WithCancel(l.stopped)
			go l.copyFrom(ctx, h, cli, ch.ServerID)
		}
	}
	for id, h := range l.hosts {
		if !kept[id] {
			if h.cancel != nil {
				h.cancel()
			}
			delete(l.hosts, id)
		}
	}
}

// hostTasksChanged hears that a connected host has news.
func (l *taskLedger) hostTasksChanged(hostID string) {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if h := l.hosts[hostID]; h != nil {
		select {
		case h.poke <- struct{}{}:
		default:
		}
	}
}

// copyFrom keeps the copies of a host's records up to date until its link is lost.
func (l *taskLedger) copyFrom(ctx context.Context, h *taskLedgerHost, cli *client.Client, serverID string) {
	// What was ended here while the host was away is as the host says. Its revision did not change, so everything is read again.
	again, err := l.hasLost(serverID)
	if err != nil {
		l.d.logger().Warn("task ledger: read records", "error", err)
	}
	for {
		err := l.pull(ctx, cli, serverID, again)
		again = again && err != nil
		if ctx.Err() != nil {
			return
		}
		old := protocol.IsUnsupportedRPCError(err)
		l.syncMu.Lock()
		if h.cli == cli {
			switch {
			case old:
				h.Error = "runs an older Kaji that keeps no task records; update it"
			case err != nil:
				h.Error = "its task records cannot be read: " + err.Error()
			default:
				now := time.Now().UTC()
				h.SyncedAt, h.Error = &now, ""
			}
		}
		l.syncMu.Unlock()
		if old {
			return
		}
		wait := taskSyncInterval
		if err != nil {
			wait = taskSyncRetry
		}
		select {
		case <-ctx.Done():
			return
		case <-h.poke:
			select {
			case <-ctx.Done():
				return
			case <-time.After(taskSyncPause):
			}
		case <-time.After(wait):
		}
	}
}

// pull copies the records that changed since the newest one that is here, or all of them.
func (l *taskLedger) pull(ctx context.Context, cli *client.Client, serverID string, all bool) error {
	after, err := l.d.store.TaskRevision(serverID)
	if all {
		after = 0
	}
	if err != nil {
		return err
	}
	for {
		call, cancel := context.WithTimeout(ctx, taskSyncTimeout)
		var page protocol.TaskSyncResponse
		err := cli.Call(call, protocol.MsgTaskSyncReq, protocol.TaskSyncRequest{After: after}, &page)
		cancel()
		if err != nil {
			return err
		}
		if err := l.d.store.CopyTaskRecords(serverID, page.Records, page.Revisions); err != nil {
			return err
		}
		if len(page.Records) > 0 {
			l.announceBoard()
		}
		if !page.More || len(page.Revisions) == 0 {
			return nil
		}
		next := page.Revisions[len(page.Revisions)-1]
		if next <= after {
			return errors.New("it repeats its task records")
		}
		after = next
	}
}

// syncPage answers a daemon that copies the records of this one. It is told of changes from now on, before the page is read, so that none falls in between.
func (l *taskLedger) syncPage(c *wsClient, req protocol.TaskSyncRequest) (res protocol.TaskSyncResponse, err error) {
	l.syncMu.Lock()
	l.watchers[c] = struct{}{}
	l.syncMu.Unlock()
	res.Records, res.Revisions, err = l.d.store.TaskRecordsAfter(l.serverID, req.After, taskSyncPage)
	res.More = len(res.Records) == taskSyncPage
	return res, err
}

// announce tells the daemons that copy the records of this one to read them again.
func (l *taskLedger) announce() {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	tellTasksChanged(l.watchers)
	tellTasksChanged(l.boardWatchers)
}

func errTaskNotFound(id string) error { return fmt.Errorf("no task %q in the ledger", id) }

// hostList says how current the copies are, this daemon first.
func (l *taskLedger) hostList() []protocol.TaskHost {
	now := time.Now().UTC()
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	out := make([]protocol.TaskHost, 1, len(l.hosts)+1)
	out[0] = protocol.TaskHost{ServerID: l.serverID, Name: l.d.ownName(), Online: true, SyncedAt: &now}
	for _, h := range l.hosts {
		out = append(out, h.TaskHost)
	}
	if len(out) > 2 {
		slices.SortFunc(out[1:], func(a, b protocol.TaskHost) int {
			return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.HostID, b.HostID))
		})
	}
	return out
}

// all returns the records of the fleet, one for each task, the last changed first, with what this daemon read about their pull requests itself.
func (l *taskLedger) all() ([]protocol.TaskRecord, []protocol.TaskHost, error) {
	records, hosts, err := l.reported()
	if err == nil {
		l.links.describe(records, time.Now())
	}
	return records, hosts, err
}

// reported returns the records as their daemons wrote them.
func (l *taskLedger) reported() ([]protocol.TaskRecord, []protocol.TaskHost, error) {
	records, err := l.d.store.TaskRecords()
	if err != nil {
		return nil, nil, err
	}
	hosts := l.hostList()
	byServer := make(map[string]protocol.TaskHost, len(hosts))
	for _, h := range hosts {
		if h.ServerID != "" {
			byServer[h.ServerID] = h
		}
	}
	now := time.Now()
	records = slices.DeleteFunc(records, func(r protocol.TaskRecord) bool { return r.MergedInto != "" })
	records = mergeTaskRecords(records)
	needKeys := false
	for i := range records {
		r := &records[i]
		at := r.ServerID
		if r.ContinuedOn != "" {
			at = r.ContinuedOn
		}
		h, known := byServer[at]
		if known {
			r.HostName = h.Name
		}
		r.HostOffline = !known || !h.Online
		if r.Card == nil && !protocol.TaskStatusEnded(r.Status) && boardable(r) {
			// Its host runs a version without a board.
			r.PutOnBoard(r.UpdatedAt)
		}
		// Copies from an older or lost host may still have an ended task in Doing.
		r.LeaveDoing(r.UpdatedAt)
		if r.Key == "" {
			needKeys = true
		}
		for n := range r.Needs {
			// The clock of a host can be ahead.
			r.Needs[n].AgeSeconds = int64(max(0, now.Sub(r.Needs[n].Since)) / time.Second)
		}
	}
	if needKeys {
		c := l.d.control
		c.mu.Lock()
		for i := range records {
			if records[i].Key == "" {
				records[i].Key = c.taskOfLocked(records[i].ServerID, records[i].SessionID)
			}
		}
		c.mu.Unlock()
	}
	slices.SortFunc(records, func(a, b protocol.TaskRecord) int {
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return records, append(hosts, l.unreadHosts()...), nil
}

// unreadHosts are the hosts whose records this daemon does not have, because the control computer does not answer: that comes first. The control computer reads them all, and the others ask it, so without it they know only their own.
func (l *taskLedger) unreadHosts() []protocol.TaskHost {
	if l.d.isControl() {
		return nil
	}
	_, h, err := l.d.controlLink()
	if err == nil {
		return nil
	}
	// Many hosts are known only from the control computer, and it may have no address here either.
	list, err := l.d.fleetHosts()
	if err != nil {
		l.d.logger().Warn("task ledger: list hosts", "error", err)
	}
	control := protocol.TaskHost{HostID: h.ID, ServerID: l.d.conn.fleet.Control(), Name: h.Name}
	var others []protocol.TaskHost
	for _, h := range list {
		switch {
		case h.Disabled || h.ServerID == l.serverID:
		case h.ServerID == control.ServerID:
			control.HostID, control.Name = h.ID, cmp.Or(h.Name, h.ID)
		default:
			// Those that only the control computer reaches are out of reach with it.
			others = append(others, protocol.TaskHost{HostID: h.ID, ServerID: h.ServerID, Name: cmp.Or(h.Name, h.ID), Online: h.Status == "online" && !h.FromFleet})
		}
	}
	slices.SortFunc(others, func(a, b protocol.TaskHost) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.HostID, b.HostID))
	})
	out := append([]protocol.TaskHost{control}, others...)
	for i := range out {
		out[i].Error = fmt.Sprintf("they are read by %s, the control computer, which does not answer", control.Name)
	}
	return out
}

// passViewToControl is passToControl for the list and the board of tasks.
func (d *Daemon) passViewToControl(ctx context.Context, c *wsClient, sm protocol.SessionMessage, respType string) bool {
	out, asked, err := d.askControl(ctx, c, sm)
	if asked {
		if err == nil {
			out = d.tasks.nameUnread(out)
		}
		d.sendSessionReply(c, respType, sm.RequestID, out, err)
	}
	return asked
}

// nameUnread adds this daemon to the hosts in an answer of the control computer that does not know it. A daemon can have a link to the control computer that leads only one way, and its own tasks would be missing without a word.
func (l *taskLedger) nameUnread(answer json.RawMessage) json.RawMessage {
	var view map[string]json.RawMessage
	var hosts []protocol.TaskHost
	if json.Unmarshal(answer, &view) != nil || json.Unmarshal(view["hosts"], &hosts) != nil || len(hosts) == 0 {
		return answer
	}
	if slices.ContainsFunc(hosts, func(h protocol.TaskHost) bool { return h.ServerID == l.serverID }) {
		return answer
	}
	control := cmp.Or(hosts[0].Name, "the control computer")
	var err error
	if view["hosts"], err = json.Marshal(append(hosts, protocol.TaskHost{ServerID: l.serverID, Name: l.d.ownName(), Online: true, Error: fmt.Sprintf("they are read by %s, the control computer, which has no connection to this one", control)})); err != nil {
		return answer
	}
	named, err := json.Marshal(view)
	if err != nil {
		return answer
	}
	return named
}

// mergeTaskRecords leaves out the records of daemons that sent a task on, once the one that has it now has a record of its own, which takes over what only the first one knows.
func mergeTaskRecords(records []protocol.TaskRecord) []protocol.TaskRecord {
	rank := func(r *protocol.TaskRecord) int {
		switch {
		case r.ContinuedOn != "":
			return 1
		case r.SessionID == "":
			return 0
		}
		return 2
	}
	best := make(map[string]int, len(records))
	for i := range records {
		r := &records[i]
		j, ok := best[r.ID]
		if !ok || cmp.Or(cmp.Compare(rank(r), rank(&records[j])), r.UpdatedAt.Compare(records[j].UpdatedAt)) > 0 {
			best[r.ID] = i
		}
	}
	out := make([]protocol.TaskRecord, 0, len(best))
	for i := range records {
		r := &records[i]
		w := &records[best[r.ID]]
		if r == w || rank(r) == 2 {
			continue
		}
		w.Key = cmp.Or(w.Key, r.Key)
		if w.DispatchedBy.Kind == "" {
			w.DispatchedBy = r.DispatchedBy
		}
		if w.Acceptance == nil {
			w.Acceptance = r.Acceptance
		}
		mergeCards(w, r)
		if r.CreatedAt.Before(w.CreatedAt) {
			w.CreatedAt = r.CreatedAt
		}
	}
	for i := range records {
		// Two sessions with an ID of their own are two tasks, whatever the ID.
		if best[records[i].ID] == i || rank(&records[i]) == 2 {
			out = append(out, records[i])
		}
	}
	return out
}

// taskServers are the serverIds of the hosts named by want.
func taskServers(names []string, hosts []protocol.TaskHost, records []protocol.TaskRecord) (map[string]bool, error) {
	servers := map[string]bool{}
	for _, want := range names {
		known := false
		for _, h := range hosts {
			if strings.EqualFold(h.Name, want) || h.ServerID != "" && h.ServerID == want || h.HostID != "" && h.HostID == want {
				known, servers[h.ServerID] = true, true
			}
		}
		// Records outlive the connection to their host.
		for _, r := range records {
			if r.ServerID == want || strings.EqualFold(r.HostName, want) {
				known, servers[taskServer(r)] = true, true
			}
		}
		if !known {
			return nil, fmt.Errorf("no host %q is connected or has a task in the ledger", want)
		}
	}
	return servers, nil
}

func (l *taskLedger) list(req protocol.TaskListRequest) (protocol.TaskListResponse, error) {
	res := protocol.TaskListResponse{Tasks: []protocol.TaskRecord{}}
	for i, s := range req.Statuses {
		status, err := protocol.ParseTaskStatus(s)
		if err != nil {
			return res, err
		}
		req.Statuses[i] = status
	}
	if req.Limit < 0 {
		return res, errors.New("the limit must not be negative")
	}
	limit := min(cmp.Or(req.Limit, protocol.DefaultTaskListLimit), protocol.MaxTaskListLimit)
	records, hosts, err := l.all()
	if err != nil {
		return res, err
	}
	res.Hosts = hosts
	servers, err := taskServers(req.Hosts, hosts, records)
	if err != nil {
		return res, err
	}
	for _, r := range records {
		if len(req.Statuses) > 0 && len(req.Hosts) == 0 && r.OutOfReach() && slices.Contains(req.Statuses, r.Status) && (req.Since == nil || !r.UpdatedAt.Before(*req.Since)) {
			res.OutOfReach++
			continue
		}
		if len(req.Statuses) > 0 && !slices.Contains(req.Statuses, r.Status) ||
			len(req.Hosts) > 0 && !servers[cmp.Or(r.ContinuedOn, r.ServerID)] ||
			req.Since != nil && r.UpdatedAt.Before(*req.Since) {
			continue
		}
		res.Total++
		if len(res.Tasks) < limit {
			r.History = nil
			res.Tasks = append(res.Tasks, r)
		}
	}
	return res, nil
}

// summary is the ledger for the digest and the status of the control center. It takes the lock of the control center.
func (l *taskLedger) summary(now time.Time) *protocol.ControlLedger {
	records, hosts, err := l.all()
	if err != nil {
		l.d.logger().Warn("task ledger: read records", "error", err)
		return nil
	}
	out := &protocol.ControlLedger{Tasks: []protocol.TaskRecord{}, Counts: map[string]int{}, Total: len(records), Board: protocol.NewTaskBoardSummary(records), Hosts: hosts}
	var ended []protocol.TaskRecord
	for _, r := range records {
		if r.OutOfReach() {
			out.OutOfReach++
		} else {
			out.Counts[r.Status]++
		}
		r.History = nil
		switch {
		case !protocol.TaskStatusEnded(r.Status) && r.Status != protocol.TaskPlanned:
			out.Tasks = append(out.Tasks, r)
		case r.FinishedAt != nil && now.Sub(*r.FinishedAt) <= controlFinishedFor:
			ended = append(ended, r)
		}
	}
	out.Tasks = append(out.Tasks, ended...)
	out.Tasks = out.Tasks[:min(len(out.Tasks), protocol.MaxControlLedgerTasks)]
	withoutTaskContent(out.Tasks)
	return out
}

// ledgerNews keeps of the ledger what makes a digest worth sending: which tasks have not ended, and where each is. One that ended is missing from them.
func ledgerNews(l *protocol.ControlLedger) *protocol.ControlLedger {
	if l == nil {
		return nil
	}
	out := &protocol.ControlLedger{Board: l.Board}
	for _, r := range l.Tasks {
		if !protocol.TaskStatusEnded(r.Status) {
			out.Tasks = append(out.Tasks, protocol.TaskRecord{ID: r.ID, ServerID: r.ServerID, Status: r.Status})
		}
	}
	slices.SortFunc(out.Tasks, func(a, b protocol.TaskRecord) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.ServerID, b.ServerID))
	})
	return out
}

// withoutTaskContent takes out what a session was told and where it works: the control page and the webhook carry the records over the network.
func withoutTaskContent(records []protocol.TaskRecord) {
	for i := range records {
		r := &records[i]
		r.Prompt, r.Worktree, r.Failure, r.Checkpoint = "", "", "", ""
		r.Blocked = ""
		if r.Card != nil {
			// The card is shared with the cache.
			r.Card = &protocol.TaskCard{Column: r.Card.Column, Order: r.Card.Order, Priority: r.Card.Priority, DueAt: r.Card.DueAt, MovedAt: r.Card.MovedAt}
		}
		if r.Progress != nil {
			r.Progress.Step = ""
		}
		if r.Acceptance != nil {
			r.Acceptance.Note = ""
		}
		for n := range r.Needs {
			r.Needs[n].Text = ""
		}
	}
}

// get finds a task by its ID, its key, its session or the beginning of its ID.
func (l *taskLedger) get(ref string) (protocol.TaskRecord, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.TaskRecord{}, errors.New("a task ID is required")
	}
	records, _, err := l.all()
	if err != nil {
		return protocol.TaskRecord{}, err
	}
	for i, match := range []func(r protocol.TaskRecord) bool{
		func(r protocol.TaskRecord) bool { return r.ID == ref || r.SessionID == ref },
		func(r protocol.TaskRecord) bool { return r.Key == ref },
		func(r protocol.TaskRecord) bool { return strings.HasPrefix(r.ID, ref) },
	} {
		var found []protocol.TaskRecord
		for _, r := range records {
			if match(r) {
				found = append(found, r)
			}
		}
		if on := slices.DeleteFunc(slices.Clone(found), func(r protocol.TaskRecord) bool { return !r.OnBoard() }); i == 1 && len(found) > 1 && len(on) == 1 {
			// A key goes on with the task that was started again.
			found = on
		}
		switch len(found) {
		case 0:
			continue
		case 1:
			return found[0], nil
		}
		var names []string
		for _, r := range found[:min(len(found), 10)] {
			names = append(names, fmt.Sprintf("%s (session %s on %s)", r.ID, cmp.Or(r.SessionID, "none"), r.HostName))
		}
		return protocol.TaskRecord{}, fmt.Errorf("%q means %d tasks: %s", ref, len(found), strings.Join(names, ", "))
	}
	// A task that was linked to another one is found under its old ID too.
	own, err := l.d.store.TaskRecords()
	if err != nil {
		return protocol.TaskRecord{}, err
	}
	if i := slices.IndexFunc(own, func(r protocol.TaskRecord) bool { return r.ID == ref && r.MergedInto != "" && r.MergedInto != ref }); i >= 0 {
		into := own[i].MergedInto
		if j := slices.IndexFunc(records, func(r protocol.TaskRecord) bool { return r.ID == into }); j >= 0 {
			return records[j], nil
		}
	}
	return protocol.TaskRecord{}, errTaskNotFound(ref)
}

// accept records an acceptance check with the daemon that has the record, so that every copy gets it.
func (l *taskLedger) accept(ctx context.Context, req protocol.TaskAcceptRequest) (protocol.TaskRecord, error) {
	if err := req.Normalize(); err != nil {
		return protocol.TaskRecord{}, err
	}
	return l.edit(ctx, req.ID, req.ServerID, protocol.MsgTaskAcceptReq, func(id, serverID string) any {
		req.ID, req.ServerID = id, serverID
		return req
	}, func(r *protocol.TaskRecord, now time.Time) error {
		r.SetAcceptance(protocol.TaskAcceptance{Status: req.Status, By: req.By, Note: req.Note, At: now})
		typ := protocol.TaskEventAccepted
		if req.Status == protocol.TaskRejected {
			typ = protocol.TaskEventRejected
		}
		detail := "by " + req.By
		if req.Note != "" {
			detail += ": " + req.Note
		}
		r.AddEvent(protocol.TaskEvent{At: now, Type: typ, Detail: detail})
		r.AddEvidence(req.Evidence, req.By, now)
		r.FollowAcceptance(now)
		return nil
	})
}

// archive puts away a task that ended without a session, or whose host is out of reach, and takes it off the board. The others are archived with their session, which has the same record. One that is archived already only leaves the board.
func (l *taskLedger) archive(ctx context.Context, req protocol.TaskArchiveRequest) (protocol.TaskRecord, error) {
	if req.ID = strings.TrimSpace(req.ID); req.ID == "" {
		return protocol.TaskRecord{}, errors.New("a task ID is required")
	}
	if req.ServerID == "" {
		r, done, err := l.archiveLost(req.ID)
		if done || err != nil {
			return r, err
		}
		if r.Status == protocol.TaskArchived {
			if !r.OnBoard() || r.Card.Column == protocol.TaskColumnDone {
				return r, nil
			}
			return l.changeTask(ctx, protocol.TaskUpdateRequest{ID: r.ID, Column: protocol.TaskColumnNone})
		}
	}
	return l.edit(ctx, req.ID, req.ServerID, protocol.MsgTaskArchiveReq, func(id, serverID string) any {
		return protocol.TaskArchiveRequest{ID: id, ServerID: serverID}
	}, func(r *protocol.TaskRecord, now time.Time) error {
		switch {
		case r.Status == protocol.TaskArchived:
			return nil
		case r.SessionID != "":
			return fmt.Errorf("the task has the session %s; archive that one", r.SessionID)
		case !protocol.TaskStatusEnded(r.Status) && r.Status != protocol.TaskPlanned:
			return fmt.Errorf("the task has not ended, it is %s", r.Status)
		}
		r.SetStatus(protocol.TaskArchived, protocol.TaskEventArchived, "", now)
		r.LeaveBoard(now)
		return nil
	})
}

// edit has the daemon that has the record named by id apply set to it, so that every copy gets the change. serverID is set when another daemon asks. msgType and request pass it on.
func (l *taskLedger) edit(ctx context.Context, id, serverID, msgType string, request func(id, serverID string) any, set func(r *protocol.TaskRecord, now time.Time) error) (protocol.TaskRecord, error) {
	if serverID != "" {
		if serverID != l.serverID {
			return protocol.TaskRecord{}, errors.New("the task belongs to another daemon")
		}
		return l.update(id, set)
	}
	r, err := l.get(id)
	if err != nil {
		return r, err
	}
	if r.ServerID == l.serverID {
		return l.update(r.ID, set)
	}
	hosts := l.hostList()
	i := slices.IndexFunc(hosts, func(h protocol.TaskHost) bool { return h.ServerID == r.ServerID })
	// Of an edit here, only the card and the acceptance outlive the next copy from the host (CopyTaskRecords), so a host that may come back keeps the word on the rest.
	if i < 0 || !hosts[i].Online && protocol.TaskStatusEnded(r.Status) && msgType != protocol.MsgTaskArchiveReq {
		// Its host is gone, or offline after the task already ended, so record the edit on this copy.
		now := time.Now().UTC()
		if err := set(&r, now); err != nil {
			return r, err
		}
		r.UpdatedAt = now
		err = l.d.store.ReplaceTaskCopy(r)
		if err == nil {
			l.announceBoard()
		}
		return r, err
	}
	if !hosts[i].Online {
		return r, fmt.Errorf("the task belongs to %s, which is offline; try again once it is back", hosts[i].Name)
	}
	name, offline := r.HostName, r.HostOffline
	ctx, cancel := context.WithTimeout(ctx, taskSyncTimeout)
	defer cancel()
	// Not into r: the answer leaves out what is empty now, and the values from before would stay.
	var changed protocol.TaskRecord
	if err := l.d.conn.links.Call(ctx, r.ServerID, msgType, request(r.ID, r.ServerID), &changed); err != nil {
		return r, fmt.Errorf("%s: %w", name, err)
	}
	changed.HostName, changed.HostOffline = name, offline
	return changed, nil
}

// handleTaskRPC serves task.*. A record tells of sessions as well as of hosts, so reading those of the fleet needs both permissions; a daemon that copies them reads this daemon's sessions only.
func (d *Daemon) handleTaskRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	var err error
	if sm.Type != protocol.MsgTaskSyncReq && !client.permissions().has(protocol.PermWorkspaceRead) {
		err = errors.New("the task ledger needs the workspace.read permission")
	}
	if d.handleTaskBoardRPC(ctx, client, sm, err) {
		return true
	}
	switch {
	case err != nil:
	case sm.Type == protocol.MsgTaskListReq && d.passViewToControl(ctx, client, sm, protocol.MsgTaskListResp),
		sm.Type == protocol.MsgTaskGetReq && d.passToControl(ctx, client, sm, protocol.MsgTaskGetResp),
		sm.Type == protocol.MsgTaskAcceptReq && d.passToControl(ctx, client, sm, protocol.MsgTaskAcceptResp),
		sm.Type == protocol.MsgTaskArchiveReq && d.passToControl(ctx, client, sm, protocol.MsgTaskArchiveResp):
		return true
	}
	switch sm.Type {
	case protocol.MsgTaskListReq:
		var req protocol.TaskListRequest
		var res protocol.TaskListResponse
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.list(req)
		}
		d.sendSessionReply(client, protocol.MsgTaskListResp, sm.RequestID, res, err)
	case protocol.MsgTaskGetReq:
		var req protocol.TaskGetRequest
		var res protocol.TaskRecord
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.get(req.ID)
		}
		d.sendSessionReply(client, protocol.MsgTaskGetResp, sm.RequestID, res, err)
	case protocol.MsgTaskAcceptReq:
		var req protocol.TaskAcceptRequest
		var res protocol.TaskRecord
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.accept(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgTaskAcceptResp, sm.RequestID, res, err)
	case protocol.MsgTaskArchiveReq:
		var req protocol.TaskArchiveRequest
		var res protocol.TaskRecord
		if err = cmp.Or(err, json.Unmarshal(sm.Data, &req)); err == nil {
			res, err = d.tasks.archive(ctx, req)
		}
		d.sendSessionReply(client, protocol.MsgTaskArchiveResp, sm.RequestID, res, err)
	case protocol.MsgTaskSyncReq:
		var req protocol.TaskSyncRequest
		var res protocol.TaskSyncResponse
		if err = json.Unmarshal(sm.Data, &req); err == nil {
			res, err = d.tasks.syncPage(client, req)
		}
		d.sendSessionReply(client, protocol.MsgTaskSyncResp, sm.RequestID, res, err)
	default:
		return false
	}
	return true
}
