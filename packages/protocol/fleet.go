package protocol

import "time"

// FleetPath is the daemon's web page with the state of every daemon it knows, and FleetDataPath the FleetStatus behind it.
const (
	FleetPath     = "/status"
	FleetDataPath = "/status.json"
)

// States of a FleetNode.
const (
	FleetActive   = "active"
	FleetDraining = "draining" // holds new work before a restart
	FleetUpdating = "updating" // one daemon takes over from another
	FleetFailed   = "failed"   // in reach, but it does not answer
	FleetOffline  = "offline"
)

// FleetSample is the load of a host at one moment. A nil percentage is unknown.
type FleetSample struct {
	At            time.Time `json:"at"`
	CPUPercent    *float64  `json:"cpuPercent"`
	MemoryPercent *float64  `json:"memoryPercent"`
	// Running counts the sessions at work, and the ones about to start.
	Running int `json:"running"`
}

// PlacementSpan covers consecutive observations of the same placement reason.
// Start and End are Unix seconds on the observer. End is the next change or
// the last observation before a gap. An empty reason means work could start.
type PlacementSpan struct {
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Reason string `json:"reason,omitempty"`
	// Value and Limit are the reading and cap at the start, in percent,
	// sessions or GiB free. Value is absent when the reading was unknown.
	Value *float64 `json:"value,omitempty"`
	Limit int      `json:"limit,omitempty"`
}

// FleetNode is a host with its daemon.
type FleetNode struct {
	// ID is the connected host's ID, or empty for the daemon that answers.
	ID       string `json:"id"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	State    string `json:"state"`
	// Error says why the state is FleetFailed or FleetOffline, when that is known.
	Error string `json:"error,omitempty"`
	// Version is the last known one of a host out of reach.
	Version string `json:"version,omitempty"`
	// Status is nil for a host that did not answer.
	Status *DaemonStatus `json:"status,omitempty"`
	// Load is nil for a host that did not answer or predates placement.
	Load *HostLoad `json:"load,omitempty"`
	// History is the load of about the last half hour, oldest first, with a sample every 10 seconds or so and none from when the host did not answer. A host that is out of reach now keeps it.
	History []FleetSample `json:"history,omitempty"`
	// PlacementHistory holds up to 128 spans intersecting the last day, oldest first.
	PlacementHistory []PlacementSpan `json:"placementHistory,omitempty"`
	// Reason says why the host gets no automatically placed work, and Next marks the one that gets the next.
	Reason string `json:"reason,omitempty"`
	Next   bool   `json:"next,omitempty"`
	// Control marks the control computer of a fleet of several hosts.
	Control bool `json:"control,omitempty"`
	// Versions is nil for a daemon that something else replaces.
	Versions *DaemonVersions `json:"versions,omitempty"`
}

// MsgFleetStatusReq asks the control computer for the FleetStatus.
const (
	MsgFleetStatusReq  = "fleet.status.request"
	MsgFleetStatusResp = "fleet.status.response"
)

// FleetStatus lists every host a daemon knows, itself first.
type FleetStatus struct {
	Nodes []FleetNode `json:"nodes"`
	// Why is PlacementStatus.Why.
	Why         string    `json:"why,omitempty"`
	CollectedAt time.Time `json:"collectedAt"`
}
