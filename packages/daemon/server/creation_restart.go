//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// creationLockWait is how long a daemon waits for a git or a hook that the last one left at work on a worktree.
const creationLockWait = time.Minute

func (c *creationService) journalPath(identity string) string {
	return filepath.Join(c.journals, identity)
}

// provision makes the workspace of a creation. What git makes for it is kept in a journal, which is locked until nothing of the creation is at work any more. The journal is deleted once the receipt says how it ended.
func (c *creationService) provision(ctx context.Context, identity, workspaceID string, in creationInput) (protocol.Workspace, error) {
	if c.journals == "" {
		return in.provision(ctx, workspaceID)
	}
	if err := os.MkdirAll(c.journals, 0o700); err != nil {
		return protocol.Workspace{}, creationRejectedError{err}
	}
	lock, err := config.LockFile(c.journalPath(identity), time.Second)
	if err != nil {
		return protocol.Workspace{}, creationRejectedError{err}
	}
	defer lock.Release()
	if err := lock.File().Truncate(0); err != nil {
		return protocol.Workspace{}, creationRejectedError{err}
	}
	return in.provision(git.WithWorktreeJournal(ctx, lock.File()), workspaceID)
}

func (c *creationService) dropJournal(identity string) {
	if c.journals != "" {
		_ = os.Remove(c.journalPath(identity))
	}
}

// recoverCut goes over the creations that the last daemon was stopped in while it made their workspaces. discard removes what is left of one; when it can, the same request may run again. Until that is decided, create waits and subscribe answers that the creation is under way. It is called before the first create.
func (c *creationService) recoverCut(workspaceExists func(id string) bool, discard func(ctx context.Context, journal *os.File) error) {
	if c.journals == "" {
		return
	}
	journals, _ := os.ReadDir(c.journals)
	for _, e := range journals {
		identity := e.Name()
		rec, ok, err := c.store.GetCreationReceipt(identity)
		if err != nil {
			continue
		}
		if !ok || rec.Snapshot.Phase.Terminal() || rec.InFlight != protocol.CreationStageWorkspace || workspaceExists(rec.Snapshot.WorkspaceID) {
			c.dropJournal(identity)
			continue
		}
		run := &creationRun{done: make(chan struct{}), settles: true}
		c.mu.Lock()
		c.active[identity] = run
		c.mu.Unlock()
		go func() {
			defer close(run.done)
			run.err = c.settleCut(identity, rec, discard)
		}()
	}
}

// settleCut decides one creation of recoverCut. After an error, which leaves it to the next daemon, its run stays active, so that nobody decides otherwise.
func (c *creationService) settleCut(identity string, rec store.CreationReceipt, discard func(ctx context.Context, journal *os.File) error) error {
	lock, err := c.lockCut(identity)
	if err == nil {
		err = discard(c.stopped, lock.File())
		lock.Release()
	}
	if stopped := c.stopped.Err(); stopped != nil {
		return stopped
	}
	if err != nil {
		c.log.Warn("what an interrupted workspace creation left was not removed", "workspace", rec.Snapshot.WorkspaceID, "err", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.settle(identity, &rec, err != nil); err != nil {
		return err
	}
	c.dropJournal(identity)
	delete(c.active, identity)
	return nil
}

func (c *creationService) lockCut(identity string) (*config.InstanceLock, error) {
	for deadline := time.Now().Add(creationLockWait); ; {
		lock, err := config.LockFile(c.journalPath(identity), 100*time.Millisecond)
		if err == nil || time.Now().After(deadline) || c.stopped.Err() != nil {
			return lock, err
		}
	}
}
