//go:build !js

package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// unsavedIdle is how long a node with unsaved work is idle at least before that is copied here and the node destroyed. A node costs the same whatever it holds, so this is the usual idle time, and only keeps a shorter one from ending a session that waits for an answer.
	unsavedIdle = defaultIdleMinutes * time.Minute
	// salvageRetry is the wait after a copy that failed. It doubles up to salvageRetryMax while the reason stays the same, since each attempt can move gigabytes.
	salvageRetry    = 30 * time.Minute
	salvageRetryMax = 6 * time.Hour
	packTimeout     = 15 * time.Minute
	fetchTimeout    = 30 * time.Minute
	// stateTimeout is less than the time for which a node holds new work.
	stateTimeout = time.Minute
)

// salvage copies the unsaved work of an idle node here and then destroys the node. Whatever fails before the copy is complete and checked keeps the node.
func (m *Manager) salvage(n *node) {
	if time.Now().Before(n.salvageAt) {
		return
	}
	n.quiet.Lock()
	defer n.quiet.Unlock()
	path, err := m.salvageAndCondemn(n)
	id := m.record(n).Node.ID
	if err == nil {
		m.o.Logger.Info("destroying idle cloud node, its unsaved work is kept here", "node", id, "path", path)
		return
	}
	if path != "" {
		_ = os.Remove(path)
	}
	if n.step.Err() != nil {
		return
	}
	m.release(n)
	m.o.Logger.Warn("unsaved work of an idle cloud node could not be copied, the node is kept", "node", id, "error", err)
	if n.salvagePause == 0 || err.Error() != n.salvageErr {
		n.salvagePause = salvageRetry
	} else {
		n.salvagePause = min(2*n.salvagePause, salvageRetryMax)
	}
	n.salvageAt = time.Now().Add(n.salvagePause)
	if n.salvageErr == "" {
		// Once, not at each attempt: somebody has to look at it, since the node goes on costing money.
		m.event(protocol.HookCloudStepFailed, m.record(n).Node, protocol.HookCloud{Step: "copy the unsaved work", Error: err.Error(), CostUSD: m.costOf(id)})
	}
	n.salvageErr = err.Error()
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		// The attempt can take longer than staleCheck, and the node did nothing meanwhile that its next answer does not tell.
		rec.CheckedAt = time.Now().UTC()
		if !strings.HasSuffix(rec.Node.Detail, n.salvageErr) {
			rec.Node.Detail += "; it could not be copied here: " + n.salvageErr
		}
	}); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Warn("save cloud node", "error", err)
	}
}

// salvageAndCondemn returns the path of the copy, also with an error once there is one.
func (m *Manager) salvageAndCondemn(n *node) (string, error) {
	rec := m.record(n)
	began := time.Now()
	idle := func(a protocol.CloudActivity) error {
		if len(a.Working) > 0 {
			return errors.New("the node has work again")
		}
		return nil
	}
	if err := m.quiesce(n.step, n, idle); err != nil {
		return "", err
	}
	var packed protocol.CloudSalvage
	ctx, cancel := context.WithTimeout(n.step, packTimeout)
	err := m.o.Hosts.Call(ctx, rec.Node.HostID, protocol.MsgCloudSalvageReq, nil, &packed)
	cancel()
	if err != nil {
		return "", fmt.Errorf("the node did not pack it: %w", err)
	}
	path, err := m.fetchSalvage(n.step, rec, packed)
	if err != nil {
		return path, err
	}
	// The hold on the node may have ended during a long copy, and a turn that ran since is not in it.
	if err := m.quiesce(n.step, n, func(a protocol.CloudActivity) error {
		if err := idle(a); err != nil {
			return err
		}
		if time.Duration(a.QuietSeconds)*time.Second < time.Since(began)-time.Second {
			return errors.New("a session went on while the work was copied")
		}
		return nil
	}); err != nil {
		return path, err
	}
	// Files can change without a session, such as in the editor or a terminal of somebody who looks at the node.
	if packed.State != "" {
		var now protocol.CloudSalvage
		ctx, cancel := context.WithTimeout(n.step, stateTimeout)
		err := m.o.Hosts.Call(ctx, rec.Node.HostID, protocol.MsgCloudSalvageStateReq, nil, &now)
		cancel()
		if err != nil {
			return path, fmt.Errorf("the node did not say whether its files changed since: %w", err)
		}
		if now.State != packed.State {
			return path, errors.New("files changed while the work was copied")
		}
	}
	return path, m.condemnSaved(n, "", path)
}

// fetchSalvage copies the archive of a node here and checks it.
func (m *Manager) fetchSalvage(ctx context.Context, rec store.CloudNodeRecord, packed protocol.CloudSalvage) (string, error) {
	if packed.Path == "" || packed.Size <= 0 || packed.Size > protocol.MaxCloudSalvageBytes {
		return "", fmt.Errorf("the node packed %d bytes, which cannot be right", packed.Size)
	}
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.o.SalvageDir, 0o700); err != nil {
		return "", err
	}
	part, err := os.CreateTemp(m.o.SalvageDir, ".part-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(part.Name())
	defer part.Close()
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	sum := sha256.New()
	to := &boundedWriter{w: io.MultiWriter(part, sum), left: packed.Size}
	if err := m.o.Fetch(ctx, target, packed.Path, to); err != nil {
		return "", fmt.Errorf("copy it from the node: %w", err)
	}
	if to.left != 0 || !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), packed.SHA256) {
		return "", errors.New("the copy differs from what the node packed")
	}
	// Once the machine is gone this is the only copy.
	if err := errors.Join(part.Sync(), part.Close()); err != nil {
		return "", err
	}
	path := filepath.Join(m.o.SalvageDir, rec.Node.ID+"-"+time.Now().UTC().Format("20060102-150405")+".tar.gz")
	return path, os.Rename(part.Name(), path)
}

// release lets a node take work again that was held for its destruction.
func (m *Manager) release(n *node) {
	id := m.record(n).Node.HostID
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	if err := m.o.Hosts.Call(ctx, id, protocol.MsgDaemonPrepareRestartCancelReq, nil, nil); err != nil {
		m.o.Logger.Warn("release cloud node", "node", id, "error", err)
	}
}

// boundedWriter refuses more than was announced, so that a node cannot fill this computer's disk.
type boundedWriter struct {
	w    io.Writer
	left int64
}

func (b *boundedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > b.left {
		return 0, errors.New("the node sent more than it packed")
	}
	n, err := b.w.Write(p)
	b.left -= int64(n)
	return n, err
}
