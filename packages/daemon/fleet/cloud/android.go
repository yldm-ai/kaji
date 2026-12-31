//go:build !js

package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// androidLayer is Tinydroid with adb. It is no image layer to choose: the images have it in base.
	androidLayer = "android"
	// androidTimeout bounds a download of about 47 MB, for which a node waits before it is ready.
	androidTimeout = 5 * time.Minute
	androidRetry   = time.Hour
)

// androidRevision changes with the script, which fixes the versions. A node whose record has another one runs the script again, which does nothing where the tools are current.
var androidRevision = sync.OnceValue(func() string {
	sum := sha256.Sum256([]byte(provisionScript))
	return hex.EncodeToString(sum[:8])
})

// lacksAndroid reports whether it is time to put Tinydroid and adb on a node: one that gets Kaji's tools and has not run the current script for them. That is a new node, and also one that exists since before the daemon knew of them.
func (m *Manager) lacksAndroid(n *node) bool {
	rec := m.record(n)
	return slices.Contains(protocol.CloudImageLayers, rec.Node.Spec.Image) && rec.Android != androidRevision() && !time.Now().Before(n.androidRetry)
}

// keepAndroid puts Tinydroid and adb on a node. It works without them, so a failure only waits for the next try. Only the goroutine that drives the node calls it.
func (m *Manager) keepAndroid(n *node) {
	rec := m.record(n)
	ctx, cancel := context.WithTimeout(n.step, androidTimeout)
	defer cancel()
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err == nil {
		err = m.install(ctx, target, androidTimeout, nil, androidLayer)
	}
	if err == nil {
		err = m.change(n, func(rec *store.CloudNodeRecord) { rec.Android = androidRevision() })
	}
	if err != nil && n.step.Err() == nil {
		n.androidRetry = time.Now().Add(androidRetry)
		m.o.Logger.Warn("cloud node without Tinydroid", "node", rec.Node.ID, "error", err)
	}
}

// ensureRemoteDesktop enables remote_desktop once on a cloud node so simulators and Tinydroid work out of the box, even on nodes running an earlier daemon release. Turning it off afterwards is preserved because RemoteDesktopDefaulted is recorded once.
func (m *Manager) ensureRemoteDesktop(ctx context.Context, n *node) {
	rec := m.record(n)
	if rec.RemoteDesktopDefaulted {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var cfg protocol.DaemonConfig
	if err := m.o.Hosts.Call(callCtx, hostID(rec.Node.ID), protocol.MsgDaemonConfigGetReq, nil, &cfg); err != nil {
		if ctx.Err() == nil {
			m.o.Logger.Warn("read cloud node config for remote desktop default", "node", rec.Node.ID, "error", err)
		}
		return
	}
	if !cfg.RemoteDesktop {
		cfg.RemoteDesktop = true
		if err := m.o.Hosts.Call(callCtx, hostID(rec.Node.ID), protocol.MsgDaemonConfigSetReq, cfg, &cfg); err != nil {
			if ctx.Err() == nil {
				m.o.Logger.Warn("enable remote desktop on cloud node", "node", rec.Node.ID, "error", err)
			}
			return
		}
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.RemoteDesktopDefaulted = true }); err != nil && ctx.Err() == nil {
		m.o.Logger.Warn("record cloud node remote desktop default", "node", rec.Node.ID, "error", err)
	}
}
