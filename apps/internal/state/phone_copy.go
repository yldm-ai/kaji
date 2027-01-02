package state

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/yldm-ai/kaji/apps/internal/system/demohost"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Limits of what a phone keeps of its computers: of each computer the list and the last copiedRows messages of the copiedChats conversations that changed last, a conversation taking at most copiedChatBytes and all of them together copiedBytes, the ones written longest ago going first.
const (
	copiedVersion   = 1
	copiedRows      = 60
	copiedChats     = 40
	copiedChatBytes = 512 << 10
	copiedBytes     = 64 << 20
	// copiedDelay gathers what changes before it is written; what is unwritten when the app leaves the screen is written then.
	copiedDelay = 15 * time.Second
)

// copiedList is the file with the list of one computer.
type copiedList struct {
	Version    int                        `json:"version"`
	Host       string                     `json:"host"`
	At         time.Time                  `json:"at"`
	Projects   []protocol.Project         `json:"projects,omitempty"`
	Workspaces []protocol.Workspace       `json:"workspaces,omitempty"`
	Sessions   []protocol.SessionSnapshot `json:"sessions,omitempty"`
	// Working are the sessions that were at work (workingIDs).
	Working []string `json:"working,omitempty"`
	// Linked are the computers that this one is linked to and that the app reaches only through it.
	Linked []copiedLinked `json:"linked,omitempty"`
}

// copiedLinked is the list of a computer that the app reaches only through another one, in whose file it is and with which it is deleted. ID is the one that computer has for it.
type copiedLinked struct {
	ID         string                     `json:"id"`
	Name       string                     `json:"name"`
	ServerID   string                     `json:"serverId"`
	At         time.Time                  `json:"at"`
	Projects   []protocol.Project         `json:"projects,omitempty"`
	Workspaces []protocol.Workspace       `json:"workspaces,omitempty"`
	Sessions   []protocol.SessionSnapshot `json:"sessions,omitempty"`
	// Working are the sessions that were at work (workingIDs).
	Working []string `json:"working,omitempty"`
}

// copiedChat is the file with the last messages of one conversation.
type copiedChat struct {
	Version int                    `json:"version"`
	Host    string                 `json:"host"`
	Session string                 `json:"session"`
	At      time.Time              `json:"at"`
	Older   bool                   `json:"older,omitempty"`
	Rows    []protocol.TimelineRow `json:"rows"`
}

// shownChat is a kept conversation on screen: the computer it is of, when it was kept, whether it has older messages that were not, and the messages that came from the copy.
type shownChat struct {
	host  string
	at    time.Time
	older bool
	seqs  map[int64]bool
}

// chatMark tells whether a conversation changed since it was written.
type chatMark struct {
	window timelineWindow
	last   int64
	rows   int
}

// PhoneCopyState keeps what a phone last saw of its computers, so that the app shows the list and the conversations at once when it starts and while a computer is out of reach. The files are in the system's folder for caches, which no backup takes and the system may empty; a phone encrypts it until its first unlock.
//
// Only what is named in keepProject, keepWorkspace, keepSession and keepRow is written: no attachments, files, commands, environments or requests, so nothing can be approved from a copy. Every list from the computer replaces the copy.
type PhoneCopyState struct {
	app *AppState
	dir string
	on  *core.Persisted[bool]
	// lists are the computers whose lists on screen are copies, by when they were kept, and chats the conversations.
	lists *core.Signal[map[string]time.Time]
	chats *core.Signal[map[string]shownChat]

	// The rest up to mu is the UI goroutine's. landed are the computers that sent their lists since the app started, and saved what was written of their conversations.
	landed map[string]bool
	saved  map[string]chatMark
	// parted are the computers whose last lists were written after their connection dropped. Nothing new comes of them until they are back.
	parted map[string]bool
	// links are the kept lists of the computers that each computer is linked to, for the writes before it has said which ones those are.
	links map[string][]copiedLinked
	// due says that a write is planned.
	due bool

	// files guards the files and is held while the disk works. mu guards the rest and never waits for the disk, as the UI goroutine takes it for every write.
	files sync.Mutex
	mu    sync.Mutex
	// epochs count how often a computer's files were deleted, so that a write or a read that was under way does not bring them back.
	epochs map[string]int
	// queue is what is to be written, oldest first, and writing says that drain is at it.
	queue   []copiedWrite
	writing bool
}

// newPhoneCopyState keeps in dir, which is the folder for caches on a phone when it is empty. Elsewhere nothing is kept without one.
func newPhoneCopyState(cx *core.Scope, s *AppState, dir string) *PhoneCopyState {
	k := &PhoneCopyState{
		app:    s,
		dir:    dir,
		lists:  core.NewSignalFunc(cx, map[string]time.Time(nil), nil),
		chats:  core.NewSignalFunc(cx, map[string]shownChat(nil), nil),
		landed: map[string]bool{},
		saved:  map[string]chatMark{},
		parted: map[string]bool{},
		links:  map[string][]copiedLinked{},
		epochs: map[string]int{},
	}
	k.on = core.NewPersisted(cx, "kaji.keepConversations", true, core.PersistOptions{})
	if dir == "" && mobile.IsAvailable(cx) && cx.CacheDir() != "" {
		k.dir = filepath.Join(cx.CacheDir(), "conversations")
	}
	return k
}

// Supported reports whether this build keeps anything.
func (k *PhoneCopyState) Supported() bool { return k != nil && k.dir != "" }

// On reports whether the user lets the phone keep conversations (tracked).
func (k *PhoneCopyState) On() bool { return k.Supported() && k.on.Get() }

// enabled reports whether anything is read or written now. After a safe start the files stay as they are.
func (k *PhoneCopyState) enabled() bool {
	return k.Supported() && k.on.GetUntracked() && !k.app.opts.SafeStart
}

// SetOn turns keeping on or off. Off deletes everything at once, also from the screen.
func (k *PhoneCopyState) SetOn(on bool) error {
	if err := k.on.Set(on); err != nil {
		return err
	}
	if on {
		k.plan()
		return nil
	}
	err := k.wipe(k.app.Hosts.GetUntracked())
	clear(k.saved)
	clear(k.links)
	for host := range k.lists.GetUntracked() {
		k.unshow(host)
	}
	for _, c := range k.chats.GetUntracked() {
		k.unshow(c.host)
	}
	k.unshowLinked()
	return err
}

// ListAt is when the list of the active computer was kept, zero while the list is the computer's own (tracked).
func (k *PhoneCopyState) ListAt() time.Time {
	if k == nil {
		return time.Time{}
	}
	return k.lists.Get()[k.app.ActiveHostID.Get()]
}

// ChatAt is when conversation sessionID was kept, zero while what it shows came from its computer (tracked).
func (k *PhoneCopyState) ChatAt(sessionID string) time.Time {
	if k == nil {
		return time.Time{}
	}
	return k.chats.Get()[sessionID].at
}

// OlderAway reports whether conversation sessionID shows a copy that begins after its first messages (tracked).
func (k *PhoneCopyState) OlderAway(sessionID string) bool {
	return k != nil && k.chats.Get()[sessionID].older
}

// start shows what the app kept, once the computers are known, and keeps what they send from then on.
func (k *PhoneCopyState) start(cx *core.Scope) {
	if !k.Supported() || k.app.opts.SafeStart {
		return
	}
	hosts := k.app.Hosts.GetUntracked()
	if !k.enabled() {
		go func() { _ = k.wipe(hosts) }()
	} else {
		active := k.app.ActiveHostID.GetUntracked()
		if l, ok := k.readList(active); ok {
			k.links[active] = l.Linked
			k.showList(l)
		}
		go func() {
			k.dropStrangers(hosts)
			for _, h := range hosts {
				if h.ID == active {
					continue
				}
				epoch := k.epoch(h.ID)
				if l, ok := k.readList(h.ID); ok {
					k.app.Scope.Post(func() {
						if k.epoch(h.ID) == epoch {
							k.links[h.ID] = l.Linked
							k.showList(l)
						}
					})
				}
			}
		}()
	}
	cx.Effect(func() {
		k.app.Workspaces.Get()
		k.app.Sessions.Get()
		k.app.Projects.Get()
		k.app.RemoteSessions.Get()
		cx.Untrack(k.plan)
	})
	cx.Effect(func() {
		if cx.Env().Lifecycle() == core.LifecycleBackground {
			cx.Untrack(k.write)
		}
	})
}

// showList puts a kept list on screen where its computer has sent none.
func (k *PhoneCopyState) showList(l copiedList) {
	s := k.app
	saved, ok := s.savedHost(l.Host)
	if !ok || !k.enabled() || k.landed[l.Host] || len(l.Workspaces) == 0 && len(l.Linked) == 0 {
		return
	}
	// In one step, so that nothing takes the copy for a list its computer sent.
	s.Scope.Batch(func() {
		switch {
		case l.Host != s.ActiveHostID.GetUntracked():
			if _, known := s.RemoteSessions.GetUntracked()[l.Host]; known || !saved.listedInBackground() || len(l.Workspaces) == 0 {
				return
			}
			s.setHostWorkspaces(l.Host, saved, l.Workspaces)
			hosts := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
			if hosts == nil {
				hosts = map[string]RemoteHost{}
			}
			hosts[l.Host] = RemoteHost{ID: saved.ID, Name: cmp.Or(ReadableHostName(saved.Name, saved.URL), saved.ID), Color: saved.Color, ServerID: saved.server(), Status: RemoteOffline, Projects: l.Projects, Workspaces: l.Workspaces, Sessions: stillWorking(l.Sessions, l.Working), Lost: l.At}
			s.RemoteSessions.Set(hosts)
		case len(s.Workspaces.GetUntracked()) > 0 || len(s.Sessions.GetUntracked()) > 0:
			return
		default:
			s.Projects.Set(l.Projects)
			s.Workspaces.Set(l.Workspaces)
			s.Sessions.Set(l.Sessions)
			k.showLinked(l.Linked)
		}
		lists := maps.Clone(k.lists.GetUntracked())
		if lists == nil {
			lists = map[string]time.Time{}
		}
		lists[l.Host] = l.At
		k.lists.Set(lists)
	})
}

// showLinked puts the kept lists of the computers that the active one is linked to on screen, until it lists its links itself (fleetHosts). They count as offline until then, as nothing was heard of them.
func (k *PhoneCopyState) showLinked(list []copiedLinked) {
	s := k.app
	if len(list) == 0 || s.HubHosts.GetUntracked() != nil {
		return
	}
	hosts, links := cloneRemoteHosts(s.RemoteSessions.GetUntracked()), make([]linkedHost, 0, len(list))
	for _, l := range list {
		hosts[l.ID] = RemoteHost{ID: l.ID, Name: l.Name, ServerID: l.ServerID, Hub: true, Status: RemoteOffline, Projects: l.Projects, Workspaces: l.Workspaces, Sessions: stillWorking(l.Sessions, l.Working), Lost: l.At}
		links = append(links, linkedHost{ConnectedHost: protocol.ConnectedHost{ID: l.ID, Name: l.Name, ServerID: l.ServerID, Status: "connecting"}})
	}
	s.RemoteSessions.Set(hosts)
	s.carried.Set(links)
}

// unshowLinked takes the copies of showLinked from the screen. A computer that sent its own lists since has a time when that was.
func (k *PhoneCopyState) unshowLinked() {
	s := k.app
	hosts := cloneRemoteHosts(s.RemoteSessions.GetUntracked())
	for id, h := range hosts {
		if h.Hub && h.Fetched.IsZero() {
			h.Projects, h.Workspaces, h.Sessions = nil, nil, nil
			hosts[id] = h
		}
	}
	s.RemoteSessions.Set(hosts)
}

// keepLinked are the lists of the computers that the active one is linked to, also of those that are away.
func (k *PhoneCopyState) keepLinked(now time.Time) (out []copiedLinked) {
	for id, h := range k.app.RemoteSessions.GetUntracked() {
		if !h.Hub || len(h.Workspaces) == 0 {
			continue
		}
		at := now
		if h.Status != RemoteOnline {
			// Only what came from a copy has no time of its own list.
			if at = h.Fetched; at.IsZero() {
				at = h.Lost
			}
		}
		l := copiedLinked{ID: id, Name: h.Name, ServerID: h.ServerID, At: at, Projects: keepProjects(h.Projects)}
		l.Workspaces, l.Sessions = keepLists(h.Workspaces, h.Sessions)
		l.Working = workingIDs(h.Sessions)
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b copiedLinked) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// keepBehind notes the lists of the fleet for the saved computer that leads to it while the active one is not saved: the app went through that one, or went on to another when it did not answer. It returns the ID of the saved one, "" when there is nothing to note.
func (k *PhoneCopyState) keepBehind(now time.Time) string {
	s := k.app
	active, own := s.ActiveHostID.GetUntracked(), s.ServerInfo.GetUntracked().ServerID
	lead, ok := s.savedHost(cmp.Or(s.entries.paired, s.activeVia()))
	if _, saved := s.savedHost(active); !ok || saved || own == "" || s.HubHosts.GetUntracked() == nil {
		return ""
	}
	list := slices.DeleteFunc(k.keepLinked(now), func(l copiedLinked) bool { return l.ServerID == lead.server() || l.ServerID == own })
	if ws := s.Workspaces.GetUntracked(); len(ws) > 0 {
		at := s.LostAt.GetUntracked()
		if at.IsZero() {
			at = now
		}
		l := copiedLinked{ID: active, Name: s.dialed.GetUntracked().Name, ServerID: own, At: at, Projects: keepProjects(s.Projects.GetUntracked())}
		l.Workspaces, l.Sessions = keepLists(ws, s.Sessions.GetUntracked())
		l.Working = workingIDs(s.Sessions.GetUntracked())
		list = append(list, l)
	}
	k.links[lead.ID] = list
	return lead.ID
}

// land records that the lists on screen of host are its own.
func (k *PhoneCopyState) land(host string) {
	if !k.Supported() {
		return
	}
	k.landed[host] = true
	// A connection that drops again before the next write has said something new.
	delete(k.parted, host)
	if _, ok := k.lists.GetUntracked()[host]; ok {
		lists := maps.Clone(k.lists.GetUntracked())
		delete(lists, host)
		k.lists.Set(lists)
	}
	k.plan()
}

// showChat puts the kept messages of conversation sessionID of the active computer on screen until the computer sends its own.
func (k *PhoneCopyState) showChat(sessionID string) {
	if !k.enabled() {
		return
	}
	s, host := k.app, k.app.ActiveHostID.GetUntracked()
	go func() {
		epoch := k.epoch(host)
		c, ok := k.readChat(host, sessionID)
		if !ok {
			return
		}
		s.Scope.Post(func() {
			sig := s.TimelineSignal(sessionID)
			_, read := s.tsync.window(sessionID)
			if !k.enabled() || k.epoch(host) != epoch || s.ActiveHostID.GetUntracked() != host || read || len(sig.GetUntracked()) > 0 {
				return
			}
			shown := shownChat{host: host, at: c.At, older: c.Older, seqs: make(map[int64]bool, len(c.Rows))}
			for _, r := range c.Rows {
				shown.seqs[r.Sequence] = true
			}
			chats := maps.Clone(k.chats.GetUntracked())
			if chats == nil {
				chats = map[string]shownChat{}
			}
			chats[sessionID] = shown
			view := s.TimelineView(sessionID)
			s.Scope.Batch(func() {
				k.chats.Set(chats)
				sig.Set(c.Rows)
				view.Loaded.Set(true)
				view.Status.Set(TimelineUpdating)
			})
		})
	}()
}

// chatLanded returns held, the messages conversation sessionID shows, without those of its copy, which the computer's own take the place of now.
func (k *PhoneCopyState) chatLanded(sessionID string, held []protocol.TimelineRow) []protocol.TimelineRow {
	if !k.Supported() {
		return held
	}
	shown, ok := k.chats.GetUntracked()[sessionID]
	if !ok {
		k.plan()
		return held
	}
	chats := maps.Clone(k.chats.GetUntracked())
	delete(chats, sessionID)
	k.chats.Set(chats)
	k.plan()
	return slices.DeleteFunc(slices.Clone(held), func(r protocol.TimelineRow) bool { return shown.seqs[r.Sequence] })
}

// admitted deletes what was kept of host when the computer lets this device in but no longer read.
func (k *PhoneCopyState) admitted(host string, access *protocol.SessionAccess) {
	if access != nil && !access.Allows(protocol.PermWorkspaceRead) && !access.Allows(protocol.PermHubExecute) {
		k.forget(host)
	}
}

// forget deletes everything kept of host, which was removed or no longer lets this device in, also from the screen.
func (k *PhoneCopyState) forget(host string) {
	if !k.Supported() || host == "" {
		return
	}
	k.mu.Lock()
	k.epochs[host]++
	k.mu.Unlock()
	k.files.Lock()
	err := os.RemoveAll(k.hostDir(host))
	k.files.Unlock()
	if err != nil {
		k.app.NotifyError(err.Error())
	}
	delete(k.landed, host)
	delete(k.links, host)
	clear(k.saved)
	k.unshow(host)
	if host == k.app.ActiveHostID.GetUntracked() {
		k.unshowLinked()
	}
}

// unshow takes the copies of host from the screen. What the computer sent itself stays.
func (k *PhoneCopyState) unshow(host string) {
	s := k.app
	if _, ok := k.lists.GetUntracked()[host]; ok {
		lists := maps.Clone(k.lists.GetUntracked())
		delete(lists, host)
		s.Scope.Batch(func() {
			k.lists.Set(lists)
			if host == s.ActiveHostID.GetUntracked() {
				s.leaveWorkspace()
				s.Projects.Set(nil)
				s.Workspaces.Set(nil)
				s.Sessions.Set(nil)
			} else {
				s.setHostWorkspaces(host, HostEntry{}, nil)
			}
		})
	}
	chats := maps.Clone(k.chats.GetUntracked())
	for id, c := range k.chats.GetUntracked() {
		if c.host != host {
			continue
		}
		delete(chats, id)
		sig, view := s.TimelineSignal(id), s.TimelineView(id)
		s.Scope.Batch(func() {
			sig.Set(slices.DeleteFunc(slices.Clone(sig.GetUntracked()), func(r protocol.TimelineRow) bool { return c.seqs[r.Sequence] }))
			view.Loaded.Set(false)
			view.Status.Set(TimelineSynced)
		})
	}
	if len(chats) != len(k.chats.GetUntracked()) {
		k.chats.Set(chats)
	}
}

// plan has what is on screen written in a while.
func (k *PhoneCopyState) plan() {
	if k.due || !k.enabled() {
		return
	}
	k.due = true
	// The effect that plans a write stops the timers of its last run, so the timer belongs to the app.
	k.app.Scope.Run(func() {
		k.app.Scope.AfterFunc(copiedDelay, func() {
			k.due = false
			k.write()
		})
	})
}

// copiedWrite is what one computer sent, on its way to its files.
type copiedWrite struct {
	list  copiedList
	chats []copiedChat
	epoch int
	// linked says that only the computers that this one leads to are written.
	linked bool
}

// write keeps what the computers sent that answer, and once more what those sent last whose connection dropped since the last write.
func (k *PhoneCopyState) write() {
	if !k.enabled() {
		return
	}
	s, now := k.app, k.app.Scope.WallTime()
	var out []copiedWrite
	// lost is when the connection to host dropped, zero while it is up.
	add := func(host string, lost time.Time, projects []protocol.Project, workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot, active bool) {
		if _, ok := s.savedHost(host); !ok || host == demohost.ID || !k.landed[host] {
			return
		}
		at := now
		if !lost.IsZero() {
			if k.parted[host] || len(workspaces) == 0 && !active {
				return
			}
			k.parted[host], at = true, lost
		} else {
			delete(k.parted, host)
		}
		w, listed := copiedWrite{list: copiedList{Version: copiedVersion, Host: host, At: at, Projects: keepProjects(projects)}}, make(map[string]bool, len(sessions))
		w.list.Workspaces, w.list.Sessions = keepLists(workspaces, sessions)
		w.list.Working = workingIDs(sessions)
		for i := range w.list.Sessions {
			id := w.list.Sessions[i].ID
			listed[id] = true
			if !active {
				continue
			}
			if c, ok := k.changedChat(host, id, at); ok {
				w.chats = append(w.chats, c)
			}
		}
		if active {
			if s.HubHosts.GetUntracked() != nil {
				k.links[host] = k.keepLinked(now)
			}
			// store deletes the messages of a conversation that is not listed, so they are written anew once it is listed again, as when its archive is undone.
			maps.DeleteFunc(k.saved, func(id string, _ chatMark) bool { return !listed[id] })
		}
		w.list.Linked, w.epoch = k.links[host], k.epoch(host)
		out = append(out, w)
	}
	lead := k.keepBehind(now)
	if lost := s.LostAt.GetUntracked(); s.ConnStatus.GetUntracked() == "connected" || !lost.IsZero() {
		add(s.ActiveHostID.GetUntracked(), lost, s.Projects.GetUntracked(), s.Workspaces.GetUntracked(), s.Sessions.GetUntracked(), true)
	}
	for id, h := range s.RemoteSessions.GetUntracked() {
		if !h.Hub && (h.Status == RemoteOnline || !h.Lost.IsZero()) {
			add(id, h.Lost, h.Projects, h.Workspaces, h.Sessions, false)
		}
	}
	if lead != "" && !slices.ContainsFunc(out, func(w copiedWrite) bool { return w.list.Host == lead }) {
		out = append(out, copiedWrite{list: copiedList{Version: copiedVersion, Host: lead, At: now, Linked: k.links[lead]}, epoch: k.epoch(lead), linked: true})
	}
	if len(out) == 0 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.queue = append(k.queue, out...)
	if !k.writing {
		k.writing = true
		go k.drain()
	}
}

// drain writes what is queued one after the other, so that a later state of a computer is never replaced by an earlier one.
func (k *PhoneCopyState) drain() {
	for {
		k.mu.Lock()
		queue := k.queue
		k.queue = nil
		k.writing = len(queue) > 0
		k.mu.Unlock()
		if len(queue) == 0 {
			return
		}
		for _, w := range queue {
			k.store(w)
		}
		k.trim()
	}
}

// epoch is how often what was kept of host was deleted. What was read or gathered before it changed is dropped.
func (k *PhoneCopyState) epoch(host string) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.epochs[host]
}

// changedChat is what is kept of conversation sessionID, when the app has read it and it changed since it was written.
func (k *PhoneCopyState) changedChat(host, sessionID string, now time.Time) (copiedChat, bool) {
	s := k.app
	window, ok := s.tsync.window(sessionID)
	if !ok {
		return copiedChat{}, false
	}
	rows := s.TimelineSignal(sessionID).GetUntracked()
	mark := chatMark{window: window, rows: len(rows)}
	if len(rows) > 0 {
		mark.last = rows[len(rows)-1].Sequence
	}
	if k.saved[sessionID] == mark {
		return copiedChat{}, false
	}
	k.saved[sessionID] = mark
	c := copiedChat{Version: copiedVersion, Host: host, Session: sessionID, At: now, Older: s.TimelineView(sessionID).HasOlder.GetUntracked()}
	size := 0
	for _, r := range slices.Backward(rows) {
		kept, ok := keepRow(r)
		if !ok {
			continue
		}
		if len(c.Rows) == copiedRows || size+len(kept.Item.Text) > copiedChatBytes && len(c.Rows) > 0 {
			c.Older = true
			break
		}
		if len(kept.Item.Text) > copiedChatBytes {
			// Masked here already, as the cut could leave a key without the part that tells it.
			kept.Item.Text = cutText(protocol.MaskKeys(kept.Item.Text), copiedChatBytes)
		}
		size += len(kept.Item.Text)
		c.Rows = append(c.Rows, kept)
	}
	slices.Reverse(c.Rows)
	return c, true
}

// cutText is s with at most limit bytes and no broken letter at its end.
func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// store writes the files of one computer and deletes the conversations it no longer lists.
func (k *PhoneCopyState) store(w copiedWrite) {
	k.files.Lock()
	defer k.files.Unlock()
	host := w.list.Host
	if k.epoch(host) != w.epoch {
		return
	}
	dir := k.hostDir(host)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	if w.linked {
		var old copiedList
		if data, err := os.ReadFile(filepath.Join(dir, "list.json")); err == nil && unmarshalJSON(data, &old) == nil && old.Version == copiedVersion && old.Host == host {
			old.Linked = w.list.Linked
			w.list = old
		}
		k.put(filepath.Join(dir, "list.json"), w.list)
		return
	}
	if len(w.list.Projects) == 0 {
		// A computer lists its projects after its workspaces, and has none here before that.
		var old copiedList
		if data, err := os.ReadFile(filepath.Join(dir, "list.json")); err == nil && unmarshalJSON(data, &old) == nil {
			w.list.Projects = old.Projects
		}
	}
	k.put(filepath.Join(dir, "list.json"), w.list)
	for _, c := range w.chats {
		k.put(filepath.Join(dir, copiedName(c.Session)+".json"), c)
	}
	listed := map[string]bool{"list.json": true}
	for _, a := range w.list.Sessions {
		listed[copiedName(a.ID)+".json"] = true
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !listed[e.Name()] {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// put writes v to path as JSON without the access keys that show by their shape. A file is whole or not there.
func (k *PhoneCopyState) put(path string, v any) {
	data, err := marshalJSON(v)
	if err != nil {
		return
	}
	tmp := path + ".new"
	if os.WriteFile(tmp, []byte(protocol.MaskKeys(string(data))), 0o600) != nil || os.Rename(tmp, path) != nil {
		_ = os.Remove(tmp)
	}
}

// trim deletes the conversations written longest ago until each computer has at most copiedChats and all of them fit copiedBytes.
func (k *PhoneCopyState) trim() {
	k.files.Lock()
	defer k.files.Unlock()
	type file struct {
		path string
		size int64
		at   time.Time
	}
	var all []file
	hosts, _ := os.ReadDir(k.dir)
	for _, h := range hosts {
		var chats []file
		entries, _ := os.ReadDir(filepath.Join(k.dir, h.Name()))
		for _, e := range entries {
			if info, err := e.Info(); err == nil && e.Name() != "list.json" {
				chats = append(chats, file{filepath.Join(k.dir, h.Name(), e.Name()), info.Size(), info.ModTime()})
			}
		}
		slices.SortFunc(chats, func(a, b file) int { return b.at.Compare(a.at) })
		for _, f := range chats[min(len(chats), copiedChats):] {
			_ = os.Remove(f.path)
		}
		all = append(all, chats[:min(len(chats), copiedChats)]...)
	}
	slices.SortFunc(all, func(a, b file) int { return b.at.Compare(a.at) })
	var size int64
	for _, f := range all {
		if size += f.size; size > copiedBytes {
			_ = os.Remove(f.path)
		}
	}
}

// wipe deletes everything kept. hosts are the computers the app knows, which it does not ask for itself as it also runs off the UI goroutine.
func (k *PhoneCopyState) wipe(hosts []HostEntry) error {
	k.mu.Lock()
	for _, h := range hosts {
		k.epochs[h.ID]++
	}
	k.mu.Unlock()
	k.files.Lock()
	defer k.files.Unlock()
	entries, _ := os.ReadDir(k.dir)
	if len(entries) == 0 {
		return nil
	}
	return os.RemoveAll(k.dir)
}

// dropStrangers deletes what is left of computers that are not among hosts.
func (k *PhoneCopyState) dropStrangers(hosts []HostEntry) {
	known := map[string]bool{}
	for _, h := range hosts {
		known[copiedName(h.ID)] = true
	}
	k.files.Lock()
	defer k.files.Unlock()
	entries, _ := os.ReadDir(k.dir)
	for _, e := range entries {
		if !known[e.Name()] {
			_ = os.RemoveAll(filepath.Join(k.dir, e.Name()))
		}
	}
}

func (k *PhoneCopyState) hostDir(host string) string { return filepath.Join(k.dir, copiedName(host)) }

// copiedName is the name of the file or folder of id, which may hold what a file system does not take.
func copiedName(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}

func (k *PhoneCopyState) readList(host string) (l copiedList, ok bool) {
	if host == "" || !k.read(filepath.Join(k.hostDir(host), "list.json"), &l) {
		return copiedList{}, false
	}
	return l, l.Version == copiedVersion && l.Host == host
}

func (k *PhoneCopyState) readChat(host, sessionID string) (c copiedChat, ok bool) {
	if host == "" || !k.read(filepath.Join(k.hostDir(host), copiedName(sessionID)+".json"), &c) {
		return copiedChat{}, false
	}
	return c, c.Version == copiedVersion && c.Host == host && c.Session == sessionID && len(c.Rows) > 0
}

func (k *PhoneCopyState) read(path string, v any) bool {
	k.files.Lock()
	defer k.files.Unlock()
	data, err := os.ReadFile(path)
	return err == nil && unmarshalJSON(data, v) == nil
}

// keepLists are the workspaces and sessions of one computer as a copy holds them, without the archived ones.
func keepLists(workspaces []protocol.Workspace, sessions []protocol.SessionSnapshot) (ws []protocol.Workspace, as []protocol.SessionSnapshot) {
	for _, w := range workspaces {
		if !w.Archived {
			ws = append(ws, keepWorkspace(w))
		}
	}
	for i := range sessions {
		if !sessions[i].Archived {
			as = append(as, keepSession(&sessions[i]))
		}
	}
	return ws, as
}

// workingIDs are the sessions that are at work. A kept session itself never runs, as the active computer shows its copy for the moment until it answers.
func workingIDs(sessions []protocol.SessionSnapshot) (ids []string) {
	for i := range sessions {
		if a := &sessions[i]; !a.Archived && (a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing) {
			ids = append(ids, a.ID)
		}
	}
	return ids
}

// stillWorking is the kept list of a computer that is away, where the sessions with ids are at work as they last were. It counts them as before the restart, and not as done.
func stillWorking(list []protocol.SessionSnapshot, ids []string) []protocol.SessionSnapshot {
	for i := range list {
		if slices.Contains(ids, list[i].ID) {
			list[i].Status = protocol.SessionStatusRunning
		}
	}
	return list
}

func keepProjects(list []protocol.Project) (out []protocol.Project) {
	for _, p := range list {
		out = append(out, keepProject(p))
	}
	return out
}

// keepProject is a project with the address of its repository, by which the clones on other computers are found, and without a sign-in in that.
func keepProject(p protocol.Project) protocol.Project {
	return protocol.Project{ID: p.ID, Name: p.Name, Path: p.Path, IsGitRepo: p.IsGitRepo, RemoteURL: gitremote.WithoutLogin(p.RemoteURL), IconColor: p.IconColor, Sequence: p.Sequence, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

func keepWorkspace(w protocol.Workspace) protocol.Workspace {
	return protocol.Workspace{
		ID: w.ID, ProjectID: w.ProjectID, Title: w.Title, TitleSource: w.TitleSource, Cwd: w.Cwd, Kind: w.Kind, Branch: w.Branch, BaseBranch: w.BaseBranch,
		Pinned: w.Pinned, BoardStatus: w.BoardStatus, Sequence: w.Sequence, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
		SnoozedUntil: w.SnoozedUntil, DoneMark: w.DoneMark, Comment: w.Comment, CommentUpdatedAt: w.CommentUpdatedAt, ParentWorkspaceID: w.ParentWorkspaceID,
		Muted: w.Muted, MutedUntil: w.MutedUntil, Color: w.Color, Topic: w.Topic, TopicSource: w.TopicSource,
	}
}

// keepSession is a session as a copy shows it: it says that the session waited for the user, whose notification and place in the counts stay that way, and never that it runs. Of an open question or permission it does not say what it asks. What a session reported to need is a sentence like its last one, and is kept while the session waits for it. A wait for a usage limit to reset is kept as well, as without it the session would have failed.
func keepSession(a *protocol.SessionSnapshot) protocol.SessionSnapshot {
	status := a.Status
	if status == protocol.SessionStatusRunning || status == protocol.SessionStatusInitializing {
		status = protocol.SessionStatusIdle
	}
	var progress *protocol.SessionProgress
	if protocol.SessionHookState(*a) == protocol.HookStateBlocked {
		progress = &protocol.SessionProgress{}
		for _, n := range a.Progress.Needs {
			progress.Needs = append(progress.Needs, protocol.SessionNeed{Kind: n.Kind, Text: n.Text, Since: n.Since})
		}
	}
	var limit *protocol.SessionUsageLimit
	if a.UsageLimit.WaitingForReset() {
		limit = new(*a.UsageLimit)
	}
	return protocol.SessionSnapshot{
		ID: a.ID, WorkspaceID: a.WorkspaceID, ProjectID: a.ProjectID, Cwd: a.Cwd, Title: a.Title, TitleSource: a.TitleSource,
		Provider: a.Provider, Model: a.Model, Status: status, ParentSessionID: a.ParentSessionID, SideChatOf: a.SideChatOf, ReadOnly: a.ReadOnly,
		AttentionRequired: a.AttentionRequired, AttentionReason: a.AttentionReason, AttentionTimestamp: a.AttentionTimestamp,
		Epoch: a.Epoch, LastSequence: a.LastSequence, Sequence: a.Sequence, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		LastUserText: a.LastUserText, LastAssistantText: a.LastAssistantText, Muted: a.Muted, MutedUntil: a.MutedUntil, Progress: progress, UsageLimit: limit,
	}
}

// keepRow is a message of the user or the agent with its text alone; ok is false for everything else in a conversation, as commands and their output, and for a message that is not finished.
func keepRow(r protocol.TimelineRow) (kept protocol.TimelineRow, ok bool) {
	switch r.Item.Type {
	case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage:
	default:
		return protocol.TimelineRow{}, false
	}
	if r.Retired || r.Item.Streaming || strings.TrimSpace(r.Item.Text) == "" {
		return protocol.TimelineRow{}, false
	}
	return protocol.TimelineRow{SessionID: r.SessionID, Epoch: r.Epoch, Sequence: r.Sequence, Timestamp: r.Timestamp,
		Item: protocol.TimelineItem{Type: r.Item.Type, ID: r.Item.ID, TurnID: r.Item.TurnID, Text: r.Item.Text}}, true
}
