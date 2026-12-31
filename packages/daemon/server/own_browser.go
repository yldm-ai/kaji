//go:build !js

package server

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/browsertools"
	"github.com/yldm-ai/kaji/packages/daemon/agents/hostbrowser"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// ownBrowserConnection is what the daemon's own browser has in place of the connection of an app.
	ownBrowserConnection = "own-browser"
	// ownBrowserTimeout leaves time for the first command, which starts the browser.
	ownBrowserTimeout = 45 * time.Second
)

// ownBrowser is the browser the daemon runs for its sessions while no app shows web pages (DaemonConfig.BrowserOnHost).
type ownBrowser struct {
	*hostbrowser.Browser
	mu sync.Mutex
	// leave takes it out of the broker; nil while it is off.
	leave func()
}

// ownBrowserDir is the folder in Kaji's home that the browser has while it runs.
func ownBrowserDir(home string) string { return filepath.Join(home, "browser") }

func (d *Daemon) startOwnBrowser() {
	// A person in a group chat, or a page that steers its session, does not get the trust that this computer and its network have.
	d.ownBrowser.PublicOnly = func(session string) bool {
		snap, ok := d.sessions.Get(session)
		return !ok || bots.GroupChat(snap) != ""
	}
	go func() {
		// Also while the setting is off: it may have been on when the last daemon was killed.
		if err := d.ownBrowser.Tidy(); err != nil {
			d.logger().Warn("what a browser of the last daemon left is still there", "err", err)
		}
	}()
	d.ownBrowserConfigChanged(d.cfgMgr.Config())
}

// ownBrowserConfigChanged offers the browser to sessions, or takes it away and stops it.
func (d *Daemon) ownBrowserConfigChanged(cfg protocol.DaemonConfig) {
	b := &d.ownBrowser
	b.mu.Lock()
	defer b.mu.Unlock()
	on := cfg.BrowserTools && cfg.BrowserOnHost
	switch {
	case on && b.leave == nil:
		_, b.leave = d.browserTools.Register(browsertools.HostClient{
			ConnectionID:      ownBrowserConnection,
			HostKind:          "browser of the host",
			Label:             "Browser of this host",
			SupportedCommands: hostbrowser.Commands,
			Spare:             true,
			Timeout:           ownBrowserTimeout,
			Send: func(req protocol.BrowserAutomationRequest) error {
				go func() { d.browserTools.Receive(d.runInOwnBrowser(req), ownBrowserConnection) }()
				return nil
			},
		})
	case !on && b.leave != nil:
		b.leave()
		b.leave = nil
		go b.Forget()
	}
}

// runInOwnBrowser runs a command for a session of this daemon. Everybody else would share one set of pages and sign-ins that no end of a session clears away.
func (d *Daemon) runInOwnBrowser(req protocol.BrowserAutomationRequest) protocol.BrowserAutomationResponse {
	if snap, ok := d.sessions.Get(req.SessionID); !ok || snap.Archived || snap.Status == protocol.SessionStatusClosed {
		return protocol.BrowserFailure(req.RequestID, protocol.BrowserErrDenied, "The browser of this host works only for open sessions of this host.", false)
	}
	resp := d.ownBrowser.Do(req, req.SessionID)
	// It may have ended while the command ran.
	if snap, ok := d.sessions.Get(req.SessionID); !ok || snap.Archived || snap.Status == protocol.SessionStatusClosed {
		d.ownBrowser.EndSession(req.SessionID)
	}
	return resp
}

// sessionEnded closes the pages of a session and forgets its sign-ins. Its caller holds locks of sessions, and the browser takes a moment.
func (b *ownBrowser) sessionEnded(id string) { go b.EndSession(id) }

func (d *Daemon) handleOwnBrowserRPC(client *wsClient, sm protocol.SessionMessage) bool {
	if sm.Type != protocol.MsgHostBrowserStatusReq {
		return false
	}
	s := protocol.HostBrowserStatus{Running: d.ownBrowser.Running()}
	path, err := d.ownBrowser.Installed()
	if err != nil {
		s.Problem = err.Error()
	}
	s.Path = path
	d.sendSessionReply(client, protocol.MsgHostBrowserStatusResp, sm.RequestID, s, nil)
	return true
}
