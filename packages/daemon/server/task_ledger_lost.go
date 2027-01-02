//go:build !js

package server

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// taskLostInterval is how often tasks are looked for whose host is gone.
	taskLostInterval = 5 * time.Minute
	// taskLostAfter is how long a cloud node may fail to answer before its tasks end here. Other computers sleep and come back, so theirs stay as they are.
	taskLostAfter = time.Hour
)

// settleLost ends the tasks that nothing can end any more because their host is gone, and says why in their records. Only copies change, so a host that comes back after all has its tasks as they are there (copyFrom reads them all again).
//
// Note: why tasks end and are not started again elsewhere, see .agents/notes/implemented/bug-fix/2026-12-29-tasks-of-lost-hosts-end.md.
func (l *taskLedger) settleLost(now time.Time) {
	if !l.d.isControl() {
		return
	}
	// A link that comes up waits for lostMu before it decides what to read, so no record is ended after it was read.
	l.lostMu.Lock()
	defer l.lostMu.Unlock()
	hosts, err := l.d.fleetHosts()
	if err != nil {
		l.d.logger().Warn("task ledger: list hosts", "error", err)
		return
	}
	records, _, err := l.all()
	if err != nil {
		l.d.logger().Warn("task ledger: read records", "error", err)
		return
	}
	failedDelay, err := l.d.cfgMgr.Config().ArchiveFailedDelay()
	if err != nil {
		l.d.logger().Warn("task ledger: archive_failed_after", "error", err)
		failedDelay = 0
	}
	for _, r := range records {
		// A planned task waits for somebody and not for its host.
		if !r.HostOffline || r.Status == protocol.TaskPlanned {
			continue
		}
		if protocol.TaskStatusEnded(r.Status) {
			if r.Status != protocol.TaskFailed || failedDelay == 0 {
				continue
			}
			if at := taskFailedAt(r); !at.IsZero() && now.Sub(at) < failedDelay {
				continue
			}
		}
		why := l.lostBecause(r, hosts, now)
		if why == "" {
			continue
		}
		if _, err := l.endLost(r, why, false); err != nil {
			l.d.logger().Warn("task ledger: end the task of a lost host", "task", r.ID, "error", err)
			continue
		}
		l.d.logger().Info("task ledger: ended the task of a lost host", "task", r.ID, "was", r.Status, "reason", why)
	}
}

// taskFailedAt returns when a failed task ended, falling back to its last update or creation time.
func taskFailedAt(r protocol.TaskRecord) time.Time {
	if r.FinishedAt != nil && !r.FinishedAt.IsZero() {
		return *r.FinishedAt
	}
	if !r.UpdatedAt.IsZero() {
		return r.UpdatedAt
	}
	return r.CreatedAt
}

// taskServer is the daemon that has the task now.
func taskServer(r protocol.TaskRecord) string { return cmp.Or(r.ContinuedOn, r.ServerID) }

// lostBecause says why nothing more is to be expected from the offline host of r, or "" when it can come back.
func (l *taskLedger) lostBecause(r protocol.TaskRecord, hosts []protocol.ConnectedHost, now time.Time) string {
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == taskServer(r) })
	if i < 0 {
		return fmt.Sprintf("its host %s is gone: the cloud node was destroyed, or the host was removed", cmp.Or(r.HostName, taskServer(r)))
	}
	// A node that is stopped for the budget, or starts again, goes on with its work.
	if h := hosts[i]; l.d.cloud.ShouldAnswer(h.ID) {
		if since := l.offlineSince(h.ID); !since.IsZero() && now.Sub(since) >= taskLostAfter {
			return fmt.Sprintf("its cloud node %s has not answered since %s", h.Name, since.UTC().Format("2006-01-02 15:04 MST"))
		}
	}
	return ""
}

func (l *taskLedger) offlineSince(hostID string) time.Time {
	l.syncMu.Lock()
	defer l.syncMu.Unlock()
	if h := l.hosts[hostID]; h != nil {
		return h.offlineSince
	}
	return time.Time{}
}

// endLost archives a task whose host cannot do it, and takes it off the board when somebody puts it away. lostMu is held.
func (l *taskLedger) endLost(r protocol.TaskRecord, why string, away bool) (protocol.TaskRecord, error) {
	set := func(r *protocol.TaskRecord, now time.Time) error {
		if r.Status == protocol.TaskArchived {
			return nil
		}
		if !protocol.TaskStatusEnded(r.Status) {
			if len(r.Needs) > 0 && r.Needs[0].Kind == protocol.TaskNeedPermission {
				// The reason is read from outside too (pageExport), and the text can be a command.
				why += "; it waited for a permission"
			} else if len(r.Needs) > 0 && r.Needs[0].Text != "" {
				why += "; it waited for: " + r.Needs[0].Text
			}
			if r.Outcome = protocol.TaskFailed; r.Merged() {
				r.Outcome = protocol.TaskDone
			} else {
				r.Failure = protocol.TaskFailure(why)
			}
		} else if r.Status == protocol.TaskFailed {
			if r.Outcome == "" {
				if r.Merged() {
					r.Outcome = protocol.TaskDone
				} else {
					r.Outcome = protocol.TaskFailed
				}
			}
			if r.Failure == "" && r.Outcome == protocol.TaskFailed {
				r.Failure = protocol.TaskFailure(why)
			}
		}
		r.SetStatus(protocol.TaskArchived, protocol.TaskEventHostLost, protocol.TaskSummary(why), now)
		if away {
			r.LeaveBoard(now)
		}
		return nil
	}
	if r.ServerID == l.serverID {
		return l.update(r.ID, set)
	}
	now := time.Now().UTC()
	if err := set(&r, now); err != nil {
		return r, err
	}
	r.UpdatedAt = now
	err := l.d.store.ReplaceTaskCopy(r)
	if err == nil {
		l.announceBoard()
	}
	return r, err
}

// archiveLost puts away the task named by id when its host is out of reach, and reports whether it was one for this. A task that ended on a host that may come back is left to that host, which has the record.
func (l *taskLedger) archiveLost(id string) (protocol.TaskRecord, bool, error) {
	l.lostMu.Lock()
	defer l.lostMu.Unlock()
	r, err := l.get(id)
	if err != nil || !r.HostOffline || r.Status == protocol.TaskArchived {
		return r, false, err
	}
	known := slices.ContainsFunc(l.hostList(), func(h protocol.TaskHost) bool { return h.ServerID == taskServer(r) })
	if known && protocol.TaskStatusEnded(r.Status) {
		return r, false, nil
	}
	r, err = l.endLost(r, fmt.Sprintf("it was put away while its host %s was out of reach", cmp.Or(r.HostName, taskServer(r))), true)
	return r, true, err
}

// hasLost reports whether tasks of a daemon were ended here while it was away.
func (l *taskLedger) hasLost(serverID string) (bool, error) {
	l.lostMu.Lock()
	defer l.lostMu.Unlock()
	records, err := l.d.store.OwnTaskRecords(serverID)
	return slices.ContainsFunc(records, func(r protocol.TaskRecord) bool {
		return slices.ContainsFunc(r.History, func(ev protocol.TaskEvent) bool { return ev.Type == protocol.TaskEventHostLost })
	}), err
}
