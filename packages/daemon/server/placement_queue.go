//go:build !js

package server

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// placementQueue runs the work that placement finds a host for. It belongs to the daemon: whoever asked for it only waits for the answer, and may go away or come back under the same key. The rows of placement_queue carry it over a restart.
//
// Note: why the daemon owns the queue, see .agents/notes/implemented/bug-fix/2026-12-27-the-daemon-owns-queued-work.md.
type placementQueue struct {
	d    *Daemon
	ctx  context.Context
	stop context.CancelFunc
	wg   sync.WaitGroup

	mu     sync.Mutex
	closed bool
	runs   map[string]*placementRun
}

// placementRun is one piece of work. resp and err are set once done is closed.
type placementRun struct {
	rules protocol.HostRules
	// task is what the work goes on as without its client, "" when it does not outlive the daemon.
	task string
	done chan struct{}
	resp protocol.CreateWorkspaceResponse
	err  error

	// said is the last news, for those who come later. Both are guarded by placementQueue.mu.
	said     protocol.PlacementUpdate
	watchers map[*wsClient]struct{}
}

func newPlacementQueue(d *Daemon) *placementQueue {
	q := &placementQueue{d: d, runs: map[string]*placementRun{}}
	q.ctx, q.stop = context.WithCancel(context.Background())
	return q
}

// length counts the pieces of work that are not done.
func (q *placementQueue) length() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.runs)
}

// place starts the work of w, or joins it when it is under way, and waits for its outcome. When ctx ends, only the wait does.
func (q *placementQueue) place(ctx context.Context, client *wsClient, w store.QueuedPlacement) (protocol.CreateWorkspaceResponse, error) {
	run, err := q.join(w, false)
	if err != nil {
		return protocol.CreateWorkspaceResponse{}, err
	}
	if !sameRules(run.rules, w.Request.Placement.HostRules) {
		return protocol.CreateWorkspaceResponse{}, creationKeyConflictError{protocol.CreationKindWorkspace}
	}
	told := new(atomic.Bool)
	if client != nil && w.Request.Subscribe {
		defer q.d.creationService().observe(creationIdentity(protocol.CreationKindWorkspace, w.Key), func(snap protocol.CreationSnapshot) {
			told.Store(true)
			q.d.sendCreationUpdate(client, snap)
		})()
		q.mu.Lock()
		run.watchers[client] = struct{}{}
		said := run.said
		q.mu.Unlock()
		if said.Message != "" {
			q.d.tellPlacement(client, true, w.Key)(said)
		}
		defer func() {
			q.mu.Lock()
			delete(run.watchers, client)
			q.mu.Unlock()
		}()
	}
	select {
	case <-run.done:
		// A creation that had ended before is answered without any progress.
		if c := run.resp.Creation; client != nil && w.Request.Subscribe && c != nil && run.resp.Host == nil && !told.Load() {
			q.d.sendCreationUpdate(client, *c)
		}
		return run.resp, run.err
	case <-ctx.Done():
		return protocol.CreateWorkspaceResponse{}, ctx.Err()
	}
}

// join returns the run of w and starts it if there is none. resumed is work of the last daemon.
func (q *placementQueue) join(w store.QueuedPlacement, resumed bool) (*placementRun, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil, context.Canceled
	}
	if run := q.runs[w.Key]; run != nil {
		return run, nil
	}
	// The environment of a session is never written to disk, so such work is lost with the daemon unless its client asks again.
	task := ""
	if len(w.Request.InitialSession.Env) == 0 {
		if err := q.d.store.SaveQueuedPlacement(w); err != nil {
			return nil, err
		}
		task = q.taskID(w)
	}
	run := &placementRun{rules: w.Request.Placement.HostRules, task: task, done: make(chan struct{}), watchers: map[*wsClient]struct{}{}}
	q.runs[w.Key] = run
	q.wg.Go(func() {
		if resumed {
			q.awaitControl()
		}
		q.run(run, w)
	})
	return run, nil
}

// awaitControl gives a daemon that has just started the time to reach the control computer, which it would take for away and start the work here.
func (q *placementQueue) awaitControl() {
	for end := time.Now().Add(hostRelink); !q.d.isControl() && time.Now().Before(end); {
		if _, _, err := q.d.controlLink(); err == nil {
			return
		}
		select {
		case <-q.ctx.Done():
			return
		case <-time.After(hostResend):
		}
	}
}

func (q *placementQueue) run(run *placementRun, w store.QueuedPlacement) {
	req := w.Request
	req.CreatedBy, req.OpenRepos, req.Subscribe = w.CreatedBy, w.OpenRepos, false
	run.resp, run.err = q.d.placeKeyed(q.ctx, nil, func(up protocol.PlacementUpdate) { q.say(run, w.Key, up) }, req, w.Key)
	// What fails while the daemon stops is for the next one.
	if run.err == nil || !q.d.stopping() {
		if err := q.d.store.DeleteQueuedPlacement(w.Key); err != nil {
			q.d.logger().Error("queued work could not be taken off the queue", "key", w.Key, "error", err)
		}
	}
	q.mu.Lock()
	delete(q.runs, w.Key)
	q.mu.Unlock()
	close(run.done)
}

// say passes news on to everyone who waits for the run.
func (q *placementQueue) say(run *placementRun, key string, up protocol.PlacementUpdate) {
	up.TaskID = run.task
	q.mu.Lock()
	run.said = up
	watchers := slices.Collect(maps.Keys(run.watchers))
	q.mu.Unlock()
	for _, c := range watchers {
		q.d.tellPlacement(c, true, key)(up)
	}
}

// resume goes on with the work that waited when the last daemon stopped.
func (q *placementQueue) resume() {
	for _, w := range q.stored() {
		if _, err := q.join(w, true); err != nil {
			q.d.logger().Error("queued work could not be taken up again", "key", w.Key, "error", err)
		}
	}
}

func (q *placementQueue) stored() []store.QueuedPlacement {
	list, err := q.d.store.ListQueuedPlacements()
	if err != nil {
		q.d.logger().Error("read the work that waits for a host", "error", err)
	}
	return slices.DeleteFunc(list, func(w store.QueuedPlacement) bool {
		return w.Key == "" || w.Request.InitialSession == nil || w.Request.Placement == nil
	})
}

// taskIDs are the tasks that resume goes on with.
func (q *placementQueue) taskIDs() map[string]bool {
	out := map[string]bool{}
	for _, w := range q.stored() {
		out[q.taskID(w)] = true
	}
	return out
}

// taskID is the task that placeKeyed records w as.
func (q *placementQueue) taskID(w store.QueuedPlacement) string {
	req := w.Request
	req.CreatedBy = w.CreatedBy
	return cmp.Or(req.InitialSession.Labels[protocol.LabelTaskID], q.d.tasks.taskLabels(req)[protocol.LabelTaskID])
}

// interrupt ends the search for hosts. The work stays queued for the next daemon.
func (q *placementQueue) interrupt() {
	q.mu.Lock()
	q.closed = true
	q.mu.Unlock()
	q.stop()
}

// close waits until interrupted work has let go of the store.
func (q *placementQueue) close() {
	q.interrupt()
	q.wg.Wait()
}

// newPlacementKey names work whose client gave it no key.
func newPlacementKey() string { return "placed-" + uuid.NewString() }
