// Package hostview is what the desktop and the compact layout both say about a host: its name, whether it answers, how loaded it is and what it runs short of. It imports neither layout; only PhonePressure is a view, built from the phone kit for the phone screens that share it.
package hostview

import (
	"cmp"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

// Name is what a computer is called in a list. One that is known only by an address has no name to show, and Address tells it from the others.
func Name(cx *core.Scope, h state.HostEntry) string {
	name := cmp.Or(state.ReadableHostName(h.Name, h.URL), h.ID)
	if state.IsHostAddressName(name) {
		return locales.HostUnnamed(cx)
	}
	return name
}

// Via is how a computer is reached.
func Via(cx *core.Scope, h state.HostEntry) string {
	switch {
	case h.IsLocal:
		return locales.HostLocal(cx)
	case h.Transport == state.HostTransportSSH:
		return "SSH"
	case h.Transport == protocol.SessionTransportTailscale:
		return "Tailscale"
	case h.Transport == state.HostTransportAnyTLS:
		return "AnyTLS"
	case h.OnLAN():
		return locales.PhSettingsLan(cx)
	}
	if _, host, ok := state.URLHost(h.URL); ok {
		return host
	}
	return ""
}

// Address is the address of h when another computer has the same name, which tells the two apart (tracked).
func Address(app *state.AppState, h state.HostEntry) string {
	if !app.HasDuplicateHostName(h) {
		return ""
	}
	if h.SSHTarget != "" {
		return h.SSHTarget
	}
	if h.Transport == state.HostTransportAnyTLS {
		return h.Address()
	}
	if hostPort, _, ok := state.URLHost(cmp.Or(h.URL, app.LinkedURL(h))); ok {
		return hostPort
	}
	return ""
}

// LinkedAddress is Address of a computer that a daemon is linked to: where that daemon reaches it (tracked).
func LinkedAddress(app *state.AppState, h protocol.ConnectedHost) string {
	entry := state.HostEntry{ID: h.ID, Name: h.Name, URL: h.URL}
	if anytls.IsURI(h.URL) {
		entry.Transport = state.HostTransportAnyTLS
	}
	// One that is saved here too is the same computer under another ID.
	if h.ServerID != "" {
		sessions := app.RemoteSessions.Get()
		for _, c := range app.Computers() {
			if c.ServerID == h.ServerID || sessions[c.ID].ServerID == h.ServerID {
				entry.ID = c.ID
				break
			}
		}
	}
	return Address(app, entry)
}

// Label is the name of h, with its address when another computer has the same name (tracked).
func Label(app *state.AppState, h state.HostEntry) string {
	return withAddress(h.Name, Address(app, h))
}

// LinkedLabel is Label of a computer that a daemon is linked to (tracked).
func LinkedLabel(app *state.AppState, h protocol.ConnectedHost) string {
	return withAddress(h.Name, LinkedAddress(app, h))
}

// ProposedLabel is LinkedLabel of the computer that a session asks to move to (tracked).
func ProposedLabel(app *state.AppState, p protocol.SessionMoveProposal) string {
	for _, h := range app.HubHosts.Get() {
		if h.ID == p.HostID {
			return LinkedLabel(app, h)
		}
	}
	return p.HostName
}

func withAddress(name, address string) string {
	switch {
	case address == "":
		return name
	case state.IsHostAddressName(name):
		// The address says it all.
		return address
	}
	return name + " · " + address
}

// State is whether a computer answers.
type State struct {
	Online, Connecting bool
	// Since is when it stopped answering, zero when that is not known.
	Since time.Time
}

// LostSince is when the current computer stopped answering, or when the list was kept that a phone shows of one that has not answered since the app started (tracked).
func LostSince(app *state.AppState) time.Time {
	if since := app.LostAt.Get(); !since.IsZero() {
		return since
	}
	return app.PhoneCopy.ListAt()
}

// StateOf reads the state of h: of the current computer from the connection, of another one from the session that keeps its workspaces listed (tracked).
func StateOf(app *state.AppState, h state.HostEntry) State {
	if h.ID == app.ActiveHostID.Get() {
		switch app.ShownStatus() {
		case "connected":
			return State{Online: true}
		case "connecting":
			return State{Connecting: true}
		}
		return State{Since: LostSince(app)}
	}
	remotes := app.RemoteSessions.Get()
	remote, ok := remotes[h.ID]
	switch {
	case ok && remote.Status == state.RemoteOnline, !app.Unreachable() && Linked(remotes, h.ID, h.ServerID):
		return State{Online: true}
	case ok && remote.Status == state.RemoteStale && !app.Unreachable(), app.DialingHosts.Get()[h.ID]:
		return State{Connecting: true}
	case remote.Hub:
		// One that is polled was there when its last list came.
		return State{Since: remote.Fetched}
	}
	return State{Since: remote.Lost}
}

// Linked reports whether the daemon that the app is connected to says that the computer with id is online. serverID names one that the app has saved and never reached itself.
func Linked(remotes map[string]state.RemoteHost, id, serverID string) bool {
	r := remotes[id]
	return r.Linked() || !r.Hub && r.Status == state.RemoteOffline && state.LinkedTo(remotes, cmp.Or(r.ServerID, serverID)) || r.ID == "" && state.LinkedTo(remotes, serverID)
}

// Words says how a computer is: connected and how, connecting, or since when it is offline.
func Words(cx *core.Scope, app *state.AppState, h state.HostEntry, now time.Time) string {
	switch s := StateOf(app, h); {
	case s.Online:
		if via := Via(cx, h); via != "" {
			return locales.PhSettingsOn(cx, via)
		}
		return locales.HostConnected(cx)
	case s.Connecting:
		return locales.PhSettingsConnecting(cx)
	case h.ID == app.ActiveHostID.Get() && app.ActiveHostNeedsPairing():
		return locales.PhonePairAgain(cx)
	case !s.Since.IsZero():
		return locales.PhSettingsOff(cx, Since(cx, s.Since, now))
	}
	return locales.HomeHostOffline(cx)
}

// LinkedWords says how the current computer reaches h, one of those it is linked to.
func LinkedWords(cx *core.Scope, h protocol.ConnectedHost) string {
	switch h.Status {
	case "online", "busy":
		return locales.HostConnected(cx)
	case "connecting":
		return locales.HostConnecting(cx)
	case "unknown", "":
		return locales.NodeChecking(cx)
	}
	return locales.HomeHostOffline(cx)
}

// Since is at as a time of day, yesterday's time or a date, whichever says enough at now.
func Since(cx *core.Scope, at, now time.Time) string {
	at = at.In(now.Location())
	lang := i18n.WithHourCycle(cx, i18n.Language(cx))
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case !at.Before(midnight):
		return i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: "jm"})
	case !at.Before(midnight.AddDate(0, 0, -1)):
		return locales.PhSettingsYesterday(cx, i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: "jm"}))
	}
	return i18n.FormatDate(lang, at, i18n.DateOptions{Skeleton: "MMMd"})
}

// Connect shows another computer, or dials the current one again.
func Connect(app *state.AppState, h state.HostEntry) {
	if h.ID == app.ActiveHostID.GetUntracked() {
		app.Reconnect()
		return
	}
	go app.ConnectHost(h)
}
