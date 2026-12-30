package state

import (
	"context"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/apps/internal/system/demohost"
	"github.com/yldm-ai/kaji/packages/relay"
)

// HostTransportDemo marks the demo computer, which exists only in this app (internal/system/demohost).
const HostTransportDemo = "demo"

// demoScheme starts the address of the demo computer, which ends with the language it speaks.
const demoScheme = "demo:"

// StartDemo shows the demo computer, for trying the app before a computer is paired.
func (s *AppState) StartDemo() {
	if i := slices.IndexFunc(s.Hosts.GetUntracked(), func(h HostEntry) bool { return h.ID == demohost.ID }); i >= 0 {
		go s.ConnectHost(s.Hosts.GetUntracked()[i])
		return
	}
	locale := s.Scope.Env().Locale()
	s.saveAndConnectHost(HostEntry{ID: demohost.ID, Name: demohost.Name(locale), URL: demoScheme + locale, Transport: HostTransportDemo, Color: "amber"})
}

// InDemo reports whether the app shows the demo computer (tracked).
func (s *AppState) InDemo() bool { return s.ActiveHostID.Get() == demohost.ID }

// LeaveDemo removes the demo computer and all it showed.
func (s *AppState) LeaveDemo() { s.RemoveHost(demohost.ID) }

// demoComputer is the demo computer, which lives until endDemo.
func (x *hostExtState) demoComputer(locale string) *demohost.Host {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.demo == nil {
		x.demo = demohost.New(locale)
	}
	return x.demo
}

// endDemo ends the demo computer with its sessions.
func (x *hostExtState) endDemo() {
	x.mu.Lock()
	demo := x.demo
	x.demo = nil
	x.mu.Unlock()
	if demo != nil {
		demo.Close()
	}
}

// demoDialer reaches the demo computer inside this app.
func (s *AppState) demoDialer(host HostEntry) func(context.Context) (relay.Transport, error) {
	return s.hostExt.demoComputer(strings.TrimPrefix(host.URL, demoScheme)).Dial
}
