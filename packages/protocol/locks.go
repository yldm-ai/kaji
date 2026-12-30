package protocol

import "time"

// Session messages of session locks.
const (
	MsgSessionLockListReq     = "session.lock.list.request"
	MsgSessionLockListResp    = "session.lock.list.response"
	MsgSessionLockAcquireReq  = "session.lock.acquire.request"
	MsgSessionLockAcquireResp = "session.lock.acquire.response"
	MsgSessionLockReleaseReq  = "session.lock.release.request"
	MsgSessionLockReleaseResp = "session.lock.release.response"
	MsgSessionLockRenewReq    = "session.lock.renew.request"
	MsgSessionLockRenewResp   = "session.lock.renew.response"
	MsgSessionLockNotifyReq   = "session.lock.notify.request"
	MsgSessionLockNotifyResp  = "session.lock.notify.response"
	MsgSessionLockDropReq     = "session.lock.drop.request"
	MsgSessionLockDropResp    = "session.lock.drop.response"
)

// Lock kinds classify what a lock protects.
const (
	SessionLockKindProject  = "project"
	SessionLockKindDevice   = "device"
	SessionLockKindResource = "resource"
)

// Lock scopes report whether locks are coordinated globally by the fleet control computer or locally on one host.
const (
	SessionLockScopeHub   = "hub"
	SessionLockScopeLocal = "local"
)

// SessionLockRequest names a lock and the session that takes, renews, or gives it up.
// Device names a test device or simulator (optionally scoped by DeviceHost);
// Resource is a free-form name shared across sessions (such as "port-5173");
// when both are empty, the lock targets the repository containing Cwd (unified across worktrees and across fleet hosts sharing the same git remote).
type SessionLockRequest struct {
	// SessionID is the acting session. A release without one is the user's: it takes the lock from whoever holds it.
	SessionID string `json:"sessionId,omitempty"`
	// ServerID identifies the daemon that owns SessionID; empty means the handling daemon.
	ServerID string `json:"serverId,omitempty"`
	// ServerName is the display name of the host owning SessionID.
	ServerName string `json:"serverName,omitempty"`
	// SessionTitle is the display title of SessionID when forwarded from another host.
	SessionTitle string `json:"sessionTitle,omitempty"`
	Resource     string `json:"resource,omitempty"`
	// Device names a test device, emulator, or simulator to lock exclusively.
	Device string `json:"device,omitempty"`
	// DeviceHost names the server ID or connected host that owns Device; empty defaults to the acting host.
	DeviceHost string `json:"deviceHost,omitempty"`
	// RepoURL is the canonical git remote URL of the repository when known.
	RepoURL string `json:"repoUrl,omitempty"`
	// Cwd picks the repository; empty is the session's working directory.
	Cwd string `json:"cwd,omitempty"`
	// Reason tells the other sessions what the lock is held for.
	Reason string `json:"reason,omitempty"`
	// NoWait leaves the queue alone when another session holds the lock.
	NoWait bool `json:"noWait,omitempty"`
	// TTLSeconds sets an explicit lease duration in seconds; 0 uses default idle eviction while others wait.
	TTLSeconds int `json:"ttlSeconds,omitempty"`
}

// SessionLockClaim is one session holding a lock or waiting for it. Since is when it got the lock, or joined the queue.
type SessionLockClaim struct {
	SessionID  string     `json:"sessionId"`
	ServerID   string     `json:"serverId,omitempty"`
	ServerName string     `json:"serverName,omitempty"`
	Title      string     `json:"title,omitempty"`
	Reason     string     `json:"reason,omitempty"`
	Since      time.Time  `json:"since"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
}

// SessionLock is a held lock with the sessions waiting for it, next one first.
type SessionLock struct {
	Kind       string             `json:"kind,omitempty"`
	Key        string             `json:"key,omitempty"`
	Scope      string             `json:"scope,omitempty"`
	Name       string             `json:"name"`
	Repo       string             `json:"repo,omitempty"`
	Device     string             `json:"device,omitempty"`
	DeviceHost string             `json:"deviceHost,omitempty"`
	Holder     SessionLockClaim   `json:"holder"`
	Queue      []SessionLockClaim `json:"queue,omitempty"`
}

// SessionLockAcquireResult says whether the session holds the lock now. Position is its place in the queue, 1 being next, and 0 when it does not wait.
type SessionLockAcquireResult struct {
	Acquired bool        `json:"acquired"`
	Position int         `json:"position,omitempty"`
	Lock     SessionLock `json:"lock"`
	Guidance string      `json:"guidance"`
}

// SessionLockReleaseResult says whether there was a claim to give up; Next is the session that holds the lock now.
type SessionLockReleaseResult struct {
	Name     string            `json:"name"`
	Released bool              `json:"released"`
	Next     *SessionLockClaim `json:"next,omitempty"`
}

// SessionLockRenewResult reports whether the caller's lease was extended.
type SessionLockRenewResult struct {
	Renewed bool        `json:"renewed"`
	Lock    SessionLock `json:"lock"`
}

// SessionLockNotifyRequest delivers a lock-granted or lock-lost wakeup from the hub control computer to the daemon hosting SessionID.
type SessionLockNotifyRequest struct {
	SessionID string `json:"sessionId"`
	Event     string `json:"event"`
	Name      string `json:"name"`
	Text      string `json:"text"`
}

// SessionLockDropRequest asks the hub control computer to drop all lock claims of a session that archived, closed, or was deleted on a worker host.
type SessionLockDropRequest struct {
	ServerID  string `json:"serverId"`
	SessionID string `json:"sessionId"`
}
