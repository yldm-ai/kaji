package protocol

import "time"

// A standalone daemon replaces itself by another version (package selfupdate of the daemon). One that something else replaces, such as the desktop app, answers the status with Managed set and refuses actions.
const (
	MsgDaemonVersionStatusReq  = "daemon.version.get_status.request"
	MsgDaemonVersionStatusResp = "daemon.version.get_status.response"
	// MsgDaemonVersionActionReq starts an action and answers once it is accepted. The connection drops when the daemon is replaced, so clients follow the outcome in DaemonVersions.Rollout.
	MsgDaemonVersionActionReq  = "daemon.version.action.request"
	MsgDaemonVersionActionResp = "daemon.version.action.response"
)

// Actions of DaemonVersionAction and DaemonRollout.
const (
	// DaemonUpdate looks for a newer release now and installs it, also when auto-update is off or the release failed before.
	DaemonUpdate = "update"
	// DaemonRollBack goes back to the previous version. Auto-update then skips the version it replaces.
	DaemonRollBack = "roll_back"
	// DaemonDeploy installs the build that `kaji rollout` delivered to this computer.
	DaemonDeploy = "deploy"
)

// Rollout states.
const (
	RolloutRunning = "running"
	RolloutWaiting = "waiting" // work runs that would be cut short; tried again soon
	RolloutDone    = "done"
	RolloutFailed  = "failed" // the old version goes on or is back
)

// DaemonRollout is the last replacement of a daemon.
type DaemonRollout struct {
	Action string `json:"action"`
	From   string `json:"from"`
	To     string `json:"to"`
	State  string `json:"state"`
	Error  string `json:"error,omitempty"`
	// Busy counts the work that a waiting rollout waits for, which Error names in English. It is nil when something else holds it up.
	Busy       *DaemonBusy `json:"busy,omitempty"`
	StartedAt  time.Time   `json:"startedAt"`
	FinishedAt *time.Time  `json:"finishedAt,omitempty"`
}

// DaemonVersions says which version of the daemon runs and what can take its place.
type DaemonVersions struct {
	Version string `json:"version"`
	// Managed is set when something else replaces the daemon, for example the desktop app.
	Managed bool           `json:"managed,omitempty"`
	Rollout *DaemonRollout `json:"rollout,omitempty"`
	// Update is the state of auto-update; nil for a build that is not a release.
	Update *AutoUpdateStatus `json:"update,omitempty"`
	// Previous is the version DaemonRollBack goes back to, or empty.
	Previous string `json:"previous,omitempty"`
}

// DaemonVersionAction asks for DaemonUpdate, DaemonRollBack or DaemonDeploy.
type DaemonVersionAction struct {
	Action string `json:"action"`
}
