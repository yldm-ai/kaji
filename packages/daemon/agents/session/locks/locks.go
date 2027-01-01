//go:build !js

// Package locks lets sessions take turns on what they cannot share: merging into a repository's main branch, a test device, a port. A lock is advisory. A session that has to wait ends its turn and is woken by a message once the lock is its own, so nobody polls. When coordinated by a fleet control computer, locks span all connected hosts.
package locks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// DefaultIdleLimit is how long a holder may sit without a running turn while others wait before the lock moves on.
	DefaultIdleLimit = 15 * time.Minute
	// DefaultSweepInterval is how often holders are checked against the idle limit and lease expiration.
	DefaultSweepInterval = 30 * time.Second
	// DefaultMaxLeaseTTL is the upper bound for an explicit lease TTL unless configured otherwise.
	DefaultMaxLeaseTTL = 24 * time.Hour
)

// Deps wires the table to persistence, sessions, repositories, and optional multi-host hub coordination.
type Deps struct {
	Load   func() (map[string][]byte, error)
	Save   func(key string, data []byte) error
	Delete func(key string) error
	// Session returns the latest snapshot of a local session.
	Session func(sessionID string) (protocol.SessionSnapshot, bool)
	// SessionRemote optionally inspects a session on another host. known is false when the remote host cannot be reached right now.
	SessionRemote func(ctx context.Context, serverID, sessionID string) (snap protocol.SessionSnapshot, active bool, known bool)
	// Deliver sends a local session a message about the lock called name; it starts a turn when the session is idle.
	Deliver func(sessionID, event, name, text string) error
	// DeliverRemote optionally sends a lock notice to a session hosted on another daemon.
	DeliverRemote func(ctx context.Context, serverID, sessionID, event, name, text string) error
	// RepoRoot returns the main checkout of the repository containing cwd, the same for all its worktrees.
	RepoRoot func(ctx context.Context, cwd string) (string, bool)
	// RepoCanonical optionally maps a repository (via cwd or remote URL) to a canonical cross-host project key, display name, and repo label.
	RepoCanonical func(ctx context.Context, serverID, cwd, repoURL string) (key, name, repo string, ok bool)
	// LocalServerID and LocalServerName identify this daemon for multi-host claims.
	LocalServerID   string
	LocalServerName string
	// Scope optionally returns protocol.SessionLockScopeHub or protocol.SessionLockScopeLocal.
	Scope         func() string
	IdleLimit     time.Duration
	MaxLeaseTTL   time.Duration
	SweepInterval time.Duration
	Logf          func(format string, args ...any)
}

type claim struct {
	SessionID    string     `json:"sessionId"`
	ServerID     string     `json:"serverId,omitempty"`
	ServerName   string     `json:"serverName,omitempty"`
	Title        string     `json:"title,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	Since        time.Time  `json:"since"`
	LeaseSeconds int        `json:"leaseSeconds,omitempty"`
	ExpiresAt    *time.Time `json:"expiresAt,omitempty"`
	// Untold marks a holder that got the lock from the queue and has not received the message saying so, which a restart then repeats.
	Untold bool `json:"untold,omitempty"`
}

type lock struct {
	Kind       string  `json:"kind,omitempty"`
	Name       string  `json:"name"`
	Repo       string  `json:"repo,omitempty"`
	Device     string  `json:"device,omitempty"`
	DeviceHost string  `json:"deviceHost,omitempty"`
	Holder     claim   `json:"holder"`
	Queue      []claim `json:"queue,omitempty"`
	// idleSince is when the holder was first seen without a running turn; zero while it works.
	idleSince time.Time
}

type notice struct {
	serverID, sessionID, event, name, text string
	// granted is the key of the lock the message hands over.
	granted string
}

type lateNotice struct{ serverID, sessionID, name string }

// Table holds every lock of the daemon (or fleet when acting as the control computer). Sessions are never read, nor messages sent, with mu held: both can call back into the table.
type Table struct {
	deps Deps

	mu       sync.Mutex
	locks    map[string]*lock
	notices  []notice
	draining bool
	closed   bool
	// late are the messages about a lost lock whose host was out of reach, by its session and lock. They go out once it answers.
	late map[lateNotice]notice
	// unread is set while the saved locks could not be read. No lock changes hands until then.
	unread bool
	stop   chan struct{}
	wg     sync.WaitGroup
}

// New creates the table; call Start to restore saved locks.
func New(deps Deps) *Table {
	if deps.IdleLimit <= 0 {
		deps.IdleLimit = DefaultIdleLimit
	}
	if deps.MaxLeaseTTL <= 0 {
		deps.MaxLeaseTTL = DefaultMaxLeaseTTL
	}
	if deps.SweepInterval <= 0 {
		deps.SweepInterval = DefaultSweepInterval
	}
	if deps.Logf == nil {
		deps.Logf = func(string, ...any) {}
	}
	return &Table{deps: deps, locks: make(map[string]*lock), late: make(map[lateNotice]notice), stop: make(chan struct{})}
}

// Start restores the saved locks, dropping the claims of sessions that are gone, and starts checking for idle or expired holders. Locks that cannot be read are read again with each check and before a lock changes hands.
func (t *Table) Start() error {
	t.mu.Lock()
	t.unread = true
	t.mu.Unlock()
	err := t.restore()
	t.wg.Go(func() {
		tick := time.NewTicker(t.deps.SweepInterval)
		defer tick.Stop()
		for {
			select {
			case <-t.stop:
				return
			case <-tick.C:
				if err := t.restore(); err != nil {
					t.deps.Logf("locks: %v", err)
				}
				t.sweep(time.Now())
			}
		}
	})
	return err
}

func (t *Table) normServer(serverID string) string {
	serverID = strings.TrimSpace(serverID)
	if serverID == "" {
		return t.deps.LocalServerID
	}
	return serverID
}

func (t *Table) isLocalServer(serverID string) bool {
	return t.normServer(serverID) == t.deps.LocalServerID
}

func (t *Table) sameClaim(c claim, serverID, sessionID string) bool {
	return c.SessionID == sessionID && t.normServer(c.ServerID) == t.normServer(serverID)
}

func (t *Table) position(l *lock, serverID, sessionID string) int {
	return slices.IndexFunc(l.Queue, func(c claim) bool { return t.sameClaim(c, serverID, sessionID) })
}

type claimRef struct {
	serverID  string
	sessionID string
}

// restore takes over the saved locks, unless that is done.
func (t *Table) restore() error {
	sessions := make(map[claimRef]bool)
	t.mu.Lock()
	if !t.unread || t.closed {
		t.mu.Unlock()
		return nil
	}
	saved, err := t.deps.Load()
	if err != nil {
		t.mu.Unlock()
		return fmt.Errorf("the saved locks cannot be read, so nobody knows who holds one: %w", err)
	}
	t.unread = false
	for key, data := range saved {
		var l lock
		if err := json.Unmarshal(data, &l); err != nil {
			t.deps.Logf("locks: read %s: %v", key, err)
			continue
		}
		if l.Kind == "" {
			l.Kind = inferKind(key, l)
		}
		t.locks[key] = &l
		for _, c := range append([]claim{l.Holder}, l.Queue...) {
			sessions[claimRef{serverID: t.normServer(c.ServerID), sessionID: c.SessionID}] = true
		}
		if l.Holder.Untold {
			t.grantedLocked(key, &l)
		}
	}
	t.mu.Unlock()
	for ref := range sessions {
		if !t.isLocalServer(ref.serverID) {
			// No other computer is connected yet when the daemon starts. The checks ask them later.
			continue
		}
		if _, active, known := t.sessionState(context.Background(), ref.serverID, ref.sessionID); known && !active {
			t.DropRemote(ref.serverID, ref.sessionID)
		}
	}
	return nil
}

func inferKind(key string, l lock) string {
	switch {
	case strings.HasPrefix(key, "device:") || l.Device != "":
		return protocol.SessionLockKindDevice
	case strings.HasPrefix(key, "resource:"):
		return protocol.SessionLockKindResource
	default:
		return protocol.SessionLockKindProject
	}
}

// Close stops the checks and waits for a message being sent. Locks and unsent grants stay saved for the next start.
func (t *Table) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	close(t.stop)
	t.mu.Unlock()
	t.wg.Wait()
}

func (t *Table) sessionState(ctx context.Context, serverID, sessionID string) (protocol.SessionSnapshot, bool, bool) {
	if sessionID == "" {
		return protocol.SessionSnapshot{}, false, true
	}
	if t.isLocalServer(serverID) || t.deps.SessionRemote == nil {
		if !t.isLocalServer(serverID) {
			return protocol.SessionSnapshot{}, false, false
		}
		snap, ok := t.deps.Session(sessionID)
		return snap, ok && !snap.Archived && snap.Status != protocol.SessionStatusClosed, true
	}
	return t.deps.SessionRemote(ctx, t.normServer(serverID), sessionID)
}

func (t *Table) active(ctx context.Context, serverID, sessionID string) (protocol.SessionSnapshot, bool) {
	snap, active, known := t.sessionState(ctx, serverID, sessionID)
	if !known {
		return protocol.SessionSnapshot{}, false
	}
	return snap, active
}

func (t *Table) validateTTL(ttlSeconds int) error {
	if ttlSeconds < 0 {
		return errors.New("ttlSeconds must not be negative")
	}
	// Compared in seconds: a huge number would overflow a Duration and pass as a negative one.
	if int64(ttlSeconds) > int64(t.deps.MaxLeaseTTL/time.Second) {
		return fmt.Errorf("ttlSeconds exceeds maximum lease duration (%s)", t.deps.MaxLeaseTTL)
	}
	return nil
}

// target resolves the lock a request names.
func (t *Table) target(ctx context.Context, req protocol.SessionLockRequest) (string, lock, error) {
	device := strings.TrimSpace(req.Device)
	resource := strings.TrimSpace(req.Resource)
	if device == "" && len(resource) > len("device:") && strings.EqualFold(resource[:len("device:")], "device:") {
		device = strings.TrimSpace(resource[len("device:"):])
	}
	if device != "" {
		host := strings.TrimSpace(req.DeviceHost)
		if host == "" {
			host = t.normServer(req.ServerID)
		}
		key := "device:" + strings.ToLower(device)
		if host != "" {
			key = "device:" + strings.ToLower(host) + ":" + strings.ToLower(device)
		}
		return key, lock{
			Kind:       protocol.SessionLockKindDevice,
			Name:       device,
			Device:     device,
			DeviceHost: host,
		}, nil
	}
	if resource != "" {
		return "resource:" + strings.ToLower(resource), lock{
			Kind: protocol.SessionLockKindResource,
			Name: resource,
		}, nil
	}
	serverID := t.normServer(req.ServerID)
	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" && req.SessionID != "" && t.isLocalServer(serverID) {
		snap, _ := t.deps.Session(req.SessionID)
		cwd = snap.Cwd
	}
	repoURL := strings.TrimSpace(req.RepoURL)
	if t.deps.RepoCanonical != nil {
		if key, name, repo, ok := t.deps.RepoCanonical(ctx, serverID, cwd, repoURL); ok {
			return key, lock{
				Kind: protocol.SessionLockKindProject,
				Name: name,
				Repo: repo,
			}, nil
		}
	}
	if cwd == "" {
		return "", lock{}, errors.New("name a resource, device, or folder of the repository to lock")
	}
	if !t.isLocalServer(serverID) {
		root := filepath.Clean(cwd)
		return "repo:" + serverID + ":" + root, lock{
			Kind: protocol.SessionLockKindProject,
			Name: filepath.Base(root),
			Repo: root,
		}, nil
	}
	root, ok := t.deps.RepoRoot(ctx, cwd)
	if !ok {
		return "", lock{}, fmt.Errorf("%s is not in a Git repository; name a resource or device to lock instead", cwd)
	}
	return "repo:" + root, lock{
		Kind: protocol.SessionLockKindProject,
		Name: filepath.Base(root),
		Repo: root,
	}, nil
}

// Acquire gives the session the lock, or a place in its queue. Asking again is harmless and updates the reason or lease TTL.
func (t *Table) Acquire(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, error) {
	if err := t.validateTTL(req.TTLSeconds); err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	serverID := t.normServer(req.ServerID)
	snap, ok := t.active(ctx, serverID, req.SessionID)
	if !ok {
		return protocol.SessionLockAcquireResult{}, errors.New("locks belong to sessions: the session is unknown or no longer active")
	}
	if req.SessionTitle == "" {
		req.SessionTitle = snap.Title
	}
	if req.ServerID == "" {
		req.ServerID = serverID
	}
	if req.ServerName == "" && t.isLocalServer(serverID) {
		req.ServerName = t.deps.LocalServerName
	}
	key, fresh, err := t.target(ctx, req)
	if err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	if err := t.restore(); err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	res, held, err := t.acquire(key, fresh, req)
	if err != nil {
		return protocol.SessionLockAcquireResult{}, err
	}
	res.Lock = t.describe(key, held)
	switch {
	case res.Acquired:
		res.Guidance = "The lock is yours. Release it as soon as the work it covers is done, also when that work fails."
	case res.Position > 0:
		res.Guidance = "Another session holds the lock. End your turn now without starting the work: you get a message when the lock is yours. Do not poll. To stop waiting, release the lock."
	default:
		res.Guidance = "Another session holds the lock and you are not waiting for it."
	}
	return res, nil
}

func (t *Table) acquire(key string, fresh lock, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, lock, error) {
	var res protocol.SessionLockAcquireResult
	id := req.SessionID
	serverID := t.normServer(req.ServerID)
	reason := strings.TrimSpace(req.Reason)
	now := time.Now().UTC()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return res, lock{}, errors.New("the daemon is stopping")
	}
	l := t.locks[key]
	if l != nil {
		if t.sameClaim(l.Holder, serverID, id) {
			changed := false
			if reason != "" {
				l.Holder.Reason = reason
				changed = true
			}
			if req.SessionTitle != "" && l.Holder.Title != req.SessionTitle {
				l.Holder.Title = req.SessionTitle
				changed = true
			}
			if req.TTLSeconds > 0 {
				exp := now.Add(time.Duration(req.TTLSeconds) * time.Second)
				l.Holder.LeaseSeconds = req.TTLSeconds
				l.Holder.ExpiresAt = &exp
				l.idleSince = time.Time{}
				changed = true
			}
			if changed {
				t.saveLocked(key, l)
			}
			res.Acquired = true
			return res, l.copy(), nil
		}
		if i := t.position(l, serverID, id); i >= 0 {
			changed := false
			if reason != "" {
				l.Queue[i].Reason = reason
				changed = true
			}
			if req.TTLSeconds > 0 {
				l.Queue[i].LeaseSeconds = req.TTLSeconds
				changed = true
			}
			if changed {
				t.saveLocked(key, l)
			}
			res.Position = i + 1
			return res, l.copy(), nil
		}
	}
	// A session never waits while it holds a lock, so sessions cannot end up waiting for each other.
	holds := ""
	for _, o := range t.locks {
		if t.position(o, serverID, id) >= 0 {
			return res, lock{}, fmt.Errorf("you are waiting for the lock on %s: end your turn to get it, or release it first to leave its queue", o.Name)
		}
		if t.sameClaim(o.Holder, serverID, id) {
			holds = o.Name
		}
	}
	mine := claim{
		SessionID:    id,
		ServerID:     serverID,
		ServerName:   strings.TrimSpace(req.ServerName),
		Title:        strings.TrimSpace(req.SessionTitle),
		Reason:       reason,
		Since:        now,
		LeaseSeconds: req.TTLSeconds,
	}
	if l == nil {
		if mine.LeaseSeconds > 0 {
			exp := now.Add(time.Duration(mine.LeaseSeconds) * time.Second)
			mine.ExpiresAt = &exp
		}
		fresh.Holder = mine
		t.locks[key] = &fresh
		t.saveLocked(key, &fresh)
		res.Acquired = true
		return res, fresh.copy(), nil
	}
	if req.NoWait {
		return res, l.copy(), nil
	}
	if holds != "" {
		return res, lock{}, fmt.Errorf("another session holds the lock on %s, and you cannot wait for it while you hold the one on %s: release that first", l.Name, holds)
	}
	l.Queue = append(l.Queue, mine)
	t.saveLocked(key, l)
	res.Position = len(l.Queue)
	return res, l.copy(), nil
}

// Renew extends the lease of a lock currently held by the session and resets its idle timer. Without a TTL the lease keeps its length, and a lock without a lease stays without one.
func (t *Table) Renew(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockRenewResult, error) {
	if req.SessionID == "" {
		return protocol.SessionLockRenewResult{}, errors.New("locks belong to sessions: sessionId is required to renew a lock")
	}
	if err := t.validateTTL(req.TTLSeconds); err != nil {
		return protocol.SessionLockRenewResult{}, err
	}
	key, named, err := t.target(ctx, req)
	if err != nil {
		return protocol.SessionLockRenewResult{}, err
	}
	if err := t.restore(); err != nil {
		return protocol.SessionLockRenewResult{}, err
	}
	serverID := t.normServer(req.ServerID)
	reason := strings.TrimSpace(req.Reason)
	now := time.Now().UTC()
	var (
		res  protocol.SessionLockRenewResult
		copy lock
		has  bool
	)
	t.mu.Lock()
	if l := t.locks[key]; l != nil && !t.closed {
		has = true
		if t.sameClaim(l.Holder, serverID, req.SessionID) {
			ttl := time.Duration(req.TTLSeconds) * time.Second
			if ttl <= 0 && l.Holder.LeaseSeconds > 0 {
				ttl = time.Duration(l.Holder.LeaseSeconds) * time.Second
			}
			if ttl > 0 {
				exp := now.Add(ttl)
				l.Holder.LeaseSeconds = int(ttl / time.Second)
				l.Holder.ExpiresAt = &exp
			}
			l.idleSince = time.Time{}
			if reason != "" {
				l.Holder.Reason = reason
			}
			t.saveLocked(key, l)
			res.Renewed = true
		}
		copy = l.copy()
	}
	t.mu.Unlock()
	if has {
		res.Lock = t.describe(key, copy)
	} else {
		res.Lock = protocol.SessionLock{Kind: named.Kind, Key: key, Scope: t.scope(), Name: named.Name, Repo: named.Repo, Device: named.Device, DeviceHost: named.DeviceHost}
	}
	return res, nil
}

// Release gives up the session's lock or its place in the queue. Without a session it is the user's release, which takes the lock from its holder and tells it.
func (t *Table) Release(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockReleaseResult, error) {
	key, named, err := t.target(ctx, req)
	if err != nil {
		return protocol.SessionLockReleaseResult{}, err
	}
	if err := t.restore(); err != nil {
		return protocol.SessionLockReleaseResult{}, err
	}
	serverID := t.normServer(req.ServerID)
	res := protocol.SessionLockReleaseResult{Name: named.Name}
	var nextClaim *claim
	t.mu.Lock()
	if l := t.locks[key]; l != nil && !t.closed {
		if req.SessionID == "" {
			t.notifyLocked(notice{
				serverID:  l.Holder.ServerID,
				sessionID: l.Holder.SessionID,
				event:     protocol.SessionNotificationLockLost,
				name:      l.Name,
				text:      fmt.Sprintf("The user released your lock on %s. Do not continue the work it covered before you acquire the lock again.", l.Name),
			})
			t.promoteLocked(key, l)
			res.Released = true
		} else {
			res.Released = t.dropLocked(key, l, serverID, req.SessionID)
		}
	}
	if l := t.locks[key]; l != nil && res.Released {
		c := l.Holder
		nextClaim = &c
	}
	t.mu.Unlock()
	if nextClaim != nil {
		shown := t.describeClaim(*nextClaim)
		res.Next = &shown
	}
	return res, nil
}

// List returns every held lock, sorted by name and key.
func (t *Table) List() []protocol.SessionLock {
	type keyed struct {
		key string
		l   lock
	}
	t.mu.Lock()
	held := make([]keyed, 0, len(t.locks))
	for k, l := range t.locks {
		held = append(held, keyed{key: k, l: l.copy()})
	}
	t.mu.Unlock()
	slices.SortFunc(held, func(a, b keyed) int {
		return strings.Compare(a.l.Name+"\x00"+a.l.Repo+"\x00"+a.key, b.l.Name+"\x00"+b.l.Repo+"\x00"+b.key)
	})
	out := make([]protocol.SessionLock, 0, len(held))
	for _, item := range held {
		out = append(out, t.describe(item.key, item.l))
	}
	return out
}

// Waiting returns the name of the lock the local session waits for, until the message that it got the lock has reached it.
func (t *Table) Waiting(sessionID string) (string, bool) {
	return t.WaitingFor(t.deps.LocalServerID, sessionID)
}

// WaitingFor returns the name of the lock the given (serverID, sessionID) waits for.
func (t *Table) WaitingFor(serverID, sessionID string) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.locks {
		if t.position(l, serverID, sessionID) >= 0 || (t.sameClaim(l.Holder, serverID, sessionID) && l.Holder.Untold) {
			return l.Name, true
		}
	}
	return "", false
}

// SessionUpdated follows a local session's state: an archived or closed one gives up its claims, and a working one is not idle.
func (t *Table) SessionUpdated(snap protocol.SessionSnapshot) {
	t.SessionUpdatedRemote(t.deps.LocalServerID, snap)
}

// SessionUpdatedRemote follows a session's state on serverID.
func (t *Table) SessionUpdatedRemote(serverID string, snap protocol.SessionSnapshot) {
	if snap.Archived || snap.Status == protocol.SessionStatusClosed {
		t.DropRemote(serverID, snap.ID)
		return
	}
	if !working(snap) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, l := range t.locks {
		if t.sameClaim(l.Holder, serverID, snap.ID) {
			l.idleSince = time.Time{}
		}
	}
}

// Drop gives up everything a local session holds or waits for.
func (t *Table) Drop(sessionID string) {
	t.DropRemote(t.deps.LocalServerID, sessionID)
}

// DropRemote gives up everything a session on serverID holds or waits for.
func (t *Table) DropRemote(serverID, sessionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return
	}
	for key, l := range t.locks {
		t.dropLocked(key, l, serverID, sessionID)
	}
}

func working(snap protocol.SessionSnapshot) bool {
	return snap.Status == protocol.SessionStatusRunning || snap.Status == protocol.SessionStatusInitializing
}

// tellLate sends the messages whose host answers again, unless the session is gone or got the lock again.
func (t *Table) tellLate() {
	t.mu.Lock()
	late := maps.Clone(t.late)
	t.mu.Unlock()
	for key, n := range late {
		_, active, known := t.sessionState(context.Background(), n.serverID, n.sessionID)
		if !known {
			continue
		}
		t.mu.Lock()
		delete(t.late, key)
		again := false
		for _, l := range t.locks {
			again = again || l.Name == n.name && t.sameClaim(l.Holder, n.serverID, n.sessionID)
		}
		if active && !again {
			t.notifyLocked(n)
		}
		t.mu.Unlock()
	}
}

// sweep moves on the locks whose lease expired, whose holder is gone, or whose holder has been idle for the limit while others wait.
func (t *Table) sweep(now time.Time) {
	t.tellLate()
	type holderInfo struct {
		serverID  string
		sessionID string
		expiresAt *time.Time
	}
	t.mu.Lock()
	holders := make(map[string]holderInfo, len(t.locks))
	for key, l := range t.locks {
		var exp *time.Time
		if l.Holder.ExpiresAt != nil {
			v := *l.Holder.ExpiresAt
			exp = &v
		}
		holders[key] = holderInfo{serverID: l.Holder.ServerID, sessionID: l.Holder.SessionID, expiresAt: exp}
	}
	t.mu.Unlock()
	for key, h := range holders {
		if h.expiresAt != nil && !now.Before(*h.expiresAt) {
			t.mu.Lock()
			l := t.locks[key]
			if !t.closed && l != nil && t.sameClaim(l.Holder, h.serverID, h.sessionID) && l.Holder.ExpiresAt != nil && !now.Before(*l.Holder.ExpiresAt) {
				t.notifyLocked(notice{
					serverID:  h.serverID,
					sessionID: h.sessionID,
					event:     protocol.SessionNotificationLockLost,
					name:      l.Name,
					text:      fmt.Sprintf("Your lease on %s expired. Do not continue the work it covered before you acquire the lock again.", l.Name),
				})
				t.promoteLocked(key, l)
			}
			t.mu.Unlock()
			continue
		}
		snap, active, known := t.sessionState(context.Background(), h.serverID, h.sessionID)
		t.mu.Lock()
		l := t.locks[key]
		switch {
		case t.closed || l == nil || !t.sameClaim(l.Holder, h.serverID, h.sessionID):
		case known && !active:
			t.promoteLocked(key, l)
		case !known:
			// Remote host temporarily unreachable; wait for reconnect or explicit TTL expiry.
		case l.Holder.Untold && !t.draining:
			// Its host was out of reach when the lock became its own.
			t.grantedLocked(key, l)
		case working(snap) || len(l.Queue) == 0:
			l.idleSince = time.Time{}
		case l.idleSince.IsZero():
			l.idleSince = now
		case now.Sub(l.idleSince) >= t.deps.IdleLimit:
			t.notifyLocked(notice{
				serverID:  h.serverID,
				sessionID: h.sessionID,
				event:     protocol.SessionNotificationLockLost,
				name:      l.Name,
				text:      fmt.Sprintf("Your lock on %s went to the next session, as you were idle for %d minutes while others waited. Do not continue the work it covered before you acquire the lock again. If that work is done, there is nothing to do.", l.Name, int(t.deps.IdleLimit.Minutes())),
			})
			t.promoteLocked(key, l)
		}
		t.mu.Unlock()
	}
}

func (l *lock) copy() lock {
	out := *l
	if l.Holder.ExpiresAt != nil {
		v := *l.Holder.ExpiresAt
		out.Holder.ExpiresAt = &v
	}
	out.Queue = slices.Clone(l.Queue)
	for i := range out.Queue {
		if out.Queue[i].ExpiresAt != nil {
			v := *out.Queue[i].ExpiresAt
			out.Queue[i].ExpiresAt = &v
		}
	}
	return out
}

func (t *Table) scope() string {
	if t.deps.Scope != nil {
		if s := t.deps.Scope(); s != "" {
			return s
		}
	}
	return protocol.SessionLockScopeLocal
}

func (t *Table) describeClaim(c claim) protocol.SessionLockClaim {
	title := c.Title
	if t.isLocalServer(c.ServerID) && t.deps.Session != nil {
		if snap, ok := t.deps.Session(c.SessionID); ok && snap.Title != "" {
			title = snap.Title
		}
	}
	serverID := t.normServer(c.ServerID)
	serverName := c.ServerName
	if serverName == "" && t.isLocalServer(serverID) {
		serverName = t.deps.LocalServerName
	}
	var exp *time.Time
	if c.ExpiresAt != nil {
		v := *c.ExpiresAt
		exp = &v
	}
	return protocol.SessionLockClaim{
		SessionID:  c.SessionID,
		ServerID:   serverID,
		ServerName: serverName,
		Title:      title,
		Reason:     c.Reason,
		Since:      c.Since,
		ExpiresAt:  exp,
	}
}

func (t *Table) describe(key string, l lock) protocol.SessionLock {
	kind := l.Kind
	if kind == "" {
		kind = inferKind(key, l)
	}
	out := protocol.SessionLock{
		Kind:       kind,
		Key:        key,
		Scope:      t.scope(),
		Name:       l.Name,
		Repo:       l.Repo,
		Device:     l.Device,
		DeviceHost: l.DeviceHost,
		Holder:     t.describeClaim(l.Holder),
	}
	for _, c := range l.Queue {
		out.Queue = append(out.Queue, t.describeClaim(c))
	}
	return out
}

func (t *Table) saveLocked(key string, l *lock) {
	data, err := json.Marshal(l)
	if err == nil {
		err = t.deps.Save(key, data)
	}
	if err != nil {
		t.deps.Logf("locks: save %s: %v", key, err)
	}
}

// dropLocked removes the session from a lock and reports whether it had a claim on it.
func (t *Table) dropLocked(key string, l *lock, serverID, sessionID string) bool {
	if t.sameClaim(l.Holder, serverID, sessionID) {
		t.promoteLocked(key, l)
		return true
	}
	i := t.position(l, serverID, sessionID)
	if i < 0 {
		return false
	}
	l.Queue = slices.Delete(l.Queue, i, i+1)
	t.saveLocked(key, l)
	return true
}

// promoteLocked hands the lock to the next session in the queue, or forgets it when nobody waits.
func (t *Table) promoteLocked(key string, l *lock) {
	if len(l.Queue) == 0 {
		delete(t.locks, key)
		if err := t.deps.Delete(key); err != nil {
			t.deps.Logf("locks: forget %s: %v", key, err)
		}
		return
	}
	now := time.Now().UTC()
	l.Holder = l.Queue[0]
	l.Holder.Since = now
	if l.Holder.LeaseSeconds > 0 {
		exp := now.Add(time.Duration(l.Holder.LeaseSeconds) * time.Second)
		l.Holder.ExpiresAt = &exp
	} else {
		l.Holder.ExpiresAt = nil
	}
	l.Holder.Untold = true
	l.Queue = slices.Delete(l.Queue, 0, 1)
	l.idleSince = time.Time{}
	t.saveLocked(key, l)
	t.grantedLocked(key, l)
}

func (t *Table) grantedLocked(key string, l *lock) {
	text := fmt.Sprintf("The lock on %s is yours now. Things may have changed while you waited, so check the current state first (for a repository, fetch and rebase). Release the lock as soon as the work it covers is done, also when that work fails.", l.Name)
	if l.Holder.Reason != "" {
		text += "\n\nYou asked for it for: " + l.Holder.Reason
	}
	t.notifyLocked(notice{
		serverID:  l.Holder.ServerID,
		sessionID: l.Holder.SessionID,
		event:     protocol.SessionNotificationLockGranted,
		name:      l.Name,
		text:      text,
		granted:   key,
	})
}

// notifyLocked queues a message; one goroutine sends them in order, outside mu.
func (t *Table) notifyLocked(n notice) {
	t.notices = append(t.notices, n)
	if t.draining || t.closed {
		return
	}
	t.draining = true
	t.wg.Go(t.drain)
}

func (t *Table) deliver(n notice) error {
	if t.isLocalServer(n.serverID) {
		return t.deps.Deliver(n.sessionID, n.event, n.name, n.text)
	}
	if t.deps.DeliverRemote == nil {
		return fmt.Errorf("cannot deliver lock notice to remote server %s", n.serverID)
	}
	return t.deps.DeliverRemote(context.Background(), t.normServer(n.serverID), n.sessionID, n.event, n.name, n.text)
}

func (t *Table) drain() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.notices) > 0 && !t.closed {
		n := t.notices[0]
		t.notices[0] = notice{}
		t.notices = t.notices[1:]
		if len(t.notices) == 0 {
			t.notices = nil
		}
		if n.granted != "" {
			if l := t.locks[n.granted]; l == nil || !t.sameClaim(l.Holder, n.serverID, n.sessionID) || !l.Holder.Untold {
				// Given up again before the message went out.
				continue
			}
		}
		t.mu.Unlock()
		err := t.deliver(n)
		later := false
		if err != nil && !t.isLocalServer(n.serverID) {
			// The host may be out of reach for a moment only: the session keeps its turn, or goes on with work whose lock it lost, and sweep tells it once the host answers.
			_, active, known := t.sessionState(context.Background(), n.serverID, n.sessionID)
			if later = !known; active {
				err = t.deliver(n)
			}
		}
		t.mu.Lock()
		if err != nil {
			t.deps.Logf("locks: tell %s about %s: %v", n.sessionID, n.name, err)
		}
		if later && n.event == protocol.SessionNotificationLockLost {
			t.late[lateNotice{t.normServer(n.serverID), n.sessionID, n.name}] = n
		}
		l := t.locks[n.granted]
		if n.granted == "" || l == nil || !t.sameClaim(l.Holder, n.serverID, n.sessionID) {
			continue
		}
		if later {
			continue
		}
		if err != nil {
			// A session that cannot be woken would keep the lock for good.
			t.promoteLocked(n.granted, l)
			continue
		}
		l.Holder.Untold = false
		t.saveLocked(n.granted, l)
	}
	t.draining = false
}
