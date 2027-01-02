//go:build !js

package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// controlStateFresh is how old the state of the last run may be to report what changed since. After a longer absence nobody wants all of it.
	controlStateFresh = 72 * time.Hour
	// controlResumeAfter leaves the sessions of a starting daemon the time to be taken up again: until then one that goes on can look as if it had ended.
	controlResumeAfter = 15 * time.Second
)

// savedControlState is what a control center knows, kept over a restart so that what happens meanwhile is reported and what was reported is not repeated.
type savedControlState struct {
	NextDigest time.Time                   `json:"nextDigest,omitzero"`
	LastDigest string                      `json:"lastDigest,omitempty"`
	Hosts      map[string]savedControlHost `json:"hosts"`
}

// savedControlHost is the lasting part of a controlHost. This daemon has the empty host ID.
type savedControlHost struct {
	ServerID        string                             `json:"serverId,omitempty"`
	Name            string                             `json:"name,omitempty"`
	Epoch           string                             `json:"epoch,omitempty"`
	Sequence        int64                              `json:"sequence,omitempty"`
	Sessions        map[string]protocol.ControlSession `json:"sessions,omitempty"`
	Load            *protocol.HookHost                 `json:"load,omitempty"`
	ReportedOffline bool                               `json:"reportedOffline,omitempty"`
	Stopped         map[string]time.Time               `json:"stopped,omitempty"`
	Escalated       map[string]time.Time               `json:"escalated,omitempty"`
	Told            map[string]toldWait                `json:"told,omitempty"`
	Stalled         map[string]time.Time               `json:"stalled,omitempty"`
	UnderPressure   bool                               `json:"underPressure,omitempty"`
	DiskLow         string                             `json:"diskLow,omitempty"`
	Severe          bool                               `json:"severe,omitempty"`
}

func (c *controlCenter) stateFile() string {
	return filepath.Join(c.d.cfgMgr.HomeDir(), "control-center.json")
}

// loadState reads what the last run knew. It is called before anything else uses c.
func (c *controlCenter) loadState(now time.Time) {
	c.resumeAt, c.atStart = now.Add(controlResumeAfter), maps.Clone(c.local.sessions)
	if !c.on() {
		return
	}
	info, err := os.Stat(c.stateFile())
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var b []byte
	if err == nil {
		b, err = os.ReadFile(c.stateFile())
	}
	var st savedControlState
	if err == nil {
		err = json.Unmarshal(b, &st)
	}
	if err != nil {
		c.d.logger().Warn("control center: read the last state", "error", err)
		return
	}
	if now.Sub(info.ModTime()) > controlStateFresh {
		return
	}
	c.nextDigest, c.lastDigest, c.saved = st.NextDigest, st.LastDigest, st.Hosts
	own := c.saved[""]
	delete(c.saved, "")
	if own.ServerID != c.local.serverID {
		return
	}
	c.local.stopped, c.local.stalled, c.local.told = own.Stopped, own.Stalled, own.Told
	c.local.escalated, c.local.underPressure, c.local.diskLow, c.local.severe = own.Escalated, own.UnderPressure, own.DiskLow, own.Severe
	c.resume, c.restored = own.Sessions, true
}

// restoreLocked gives a host that is followed for the first time what the last run knew of it. The answer to the watch then tells what it missed.
func (c *controlCenter) restoreLocked(h *controlHost, serverID string) {
	old, ok := c.saved[h.id]
	delete(c.saved, h.id)
	if !ok || old.ServerID != serverID {
		if ok {
			c.stateRev++
		}
		return
	}
	c.stateRev++
	h.epoch, h.seq, h.load, h.reportedOffline = old.Epoch, old.Sequence, old.Load, old.ReportedOffline
	h.stopped, h.stalled, h.told = old.Stopped, old.Stalled, old.Told
	h.escalated, h.underPressure, h.diskLow, h.severe = old.Escalated, old.UnderPressure, old.DiskLow, old.Severe
	if old.Sessions != nil {
		h.sessions = old.Sessions
	}
}

// resumeLocalLocked reports the sessions of this daemon that are in another state than at the end of the last run, and those whose prompt this start found cut off. One that changed since the start has reported that itself.
func (c *controlCenter) resumeLocalLocked(now time.Time) {
	if c.atStart == nil || now.Before(c.resumeAt) {
		return
	}
	for id, s := range c.local.sessions {
		// The last run may have ended before it wrote down a new session.
		if _, ok := c.resume[id]; !ok && s.State == c.atStart[id].State {
			c.cutLocked(c.local, s, protocol.ControlSession{})
		}
	}
	for id, last := range c.resume {
		s, ok := c.local.sessions[id]
		if !ok || s.State != c.atStart[id].State {
			continue
		}
		if s.State == last.State {
			c.cutLocked(c.local, s, last)
			continue
		}
		c.local.sessions[id] = last
		c.changedLocked(c.local, s, last, true)
	}
	c.resolvedMeanwhileLocked(c.local)
	c.resume, c.atStart = nil, nil
	c.stateRev++
}

// saveState writes the state down when it changed. A daemon without the role has none.
func (c *controlCenter) saveState() {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	if !c.on() {
		if err := os.Remove(c.stateFile()); err == nil || errors.Is(err, fs.ErrNotExist) {
			c.written = nil
			c.savedRev = 0
		}
		return
	}
	c.mu.Lock()
	rev := c.stateRev
	if rev == c.savedRev && c.written != nil {
		c.mu.Unlock()
		return
	}
	st := savedControlState{NextDigest: c.nextDigest, LastDigest: c.lastDigest, Hosts: make(map[string]savedControlHost, len(c.hosts)+1)}
	for id, h := range c.saved {
		// Not followed yet since the start.
		st.Hosts[id] = h
	}
	for _, h := range c.hostsLocked() {
		s := savedControlHost{
			ServerID: h.serverID, Name: h.name, Epoch: h.epoch, Sequence: h.seq, Sessions: h.sessions, Load: h.load,
			ReportedOffline: h.reportedOffline, Stopped: h.stopped, Escalated: h.escalated, Told: h.told, Stalled: h.stalled, UnderPressure: h.underPressure, DiskLow: h.diskLow, Severe: h.severe,
		}
		if h == c.local && c.resume != nil {
			s.Sessions = c.resume
		}
		st.Hosts[h.id] = s
	}
	b, err := json.Marshal(st)
	c.mu.Unlock()
	if err == nil && bytes.Equal(b, c.written) {
		c.savedRev = rev
		return
	}
	if err == nil {
		err = config.WriteFileAtomic(c.stateFile(), b, 0o600)
	}
	if err != nil {
		c.d.logger().Warn("control center: save the state", "error", err)
		return
	}
	c.written = b
	c.savedRev = rev
}
