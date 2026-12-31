package protocol

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// Connected clients (Paseo daemon.clients / connectedClients; daemon.clients.list itself is MsgDaemonClientsListReq in access.go), connected-host links and routed sessions (Paseo hosts.*), per-port tunnel exposures (Paseo tunnel.*), and the TCP network tunnel (Paseo network.tunnel.*).
const (
	MsgTailnetReq              = "daemon.tailnet.request"
	MsgTailnetResp             = "daemon.tailnet.response"
	MsgDaemonClientsChanged    = "daemon.clients.changed"
	MsgDaemonClientKickReq     = "daemon.clients.disconnect.request"
	MsgDaemonClientKickResp    = "daemon.clients.disconnect.response"
	MsgHubUpdateHostReq        = "hub.hosts.update.request"
	MsgHubUpdateHostResp       = "hub.hosts.update.response"
	MsgHubHostsChanged         = "hub.hosts.changed"
	MsgHubRouteOpenReq         = "hub.route.open.request"
	MsgHubRouteOpenResp        = "hub.route.open.response"
	MsgHubRouteFrame           = "hub.route.frame"
	MsgHubRouteCloseReq        = "hub.route.close.request"
	MsgHubRouteCloseResp       = "hub.route.close.response"
	MsgHubRouteClosed          = "hub.route.closed"
	MsgHubRouteCallReq         = "hub.route.call.request"
	MsgHubRouteCallResp        = "hub.route.call.response"
	MsgHubFleetSyncReq         = "hub.fleet.sync.request"
	MsgHubFleetSyncResp        = "hub.fleet.sync.response"
	MsgTunnelProvidersReq      = "tunnel.providers.list.request"
	MsgTunnelProvidersResp     = "tunnel.providers.list.response"
	MsgTunnelExposuresReq      = "tunnel.exposures.list.request"
	MsgTunnelExposuresResp     = "tunnel.exposures.list.response"
	MsgTunnelExposureOpenReq   = "tunnel.exposure.open.request"
	MsgTunnelExposureOpenResp  = "tunnel.exposure.open.response"
	MsgTunnelExposureCloseReq  = "tunnel.exposure.close.request"
	MsgTunnelExposureCloseResp = "tunnel.exposure.close.response"
	MsgTunnelExposureChanged   = "tunnel.exposure.changed"
	MsgScriptTunnelOpenReq     = "workspace.script.tunnel.open.request"
	MsgScriptTunnelOpenResp    = "workspace.script.tunnel.open.response"
	MsgScriptTunnelCloseReq    = "workspace.script.tunnel.close.request"
	MsgScriptTunnelCloseResp   = "workspace.script.tunnel.close.response"
	MsgNetTunnelTicketReq      = "network.tunnel.create_ticket.request"
	MsgNetTunnelTicketResp     = "network.tunnel.create_ticket.response"
)

const (
	MsgHubHostsReq    = "hub.hosts.list.request"
	MsgHubHostsResp   = "hub.hosts.list.response"
	MsgHubAddHostReq  = "hub.hosts.add.request"
	MsgHubAddHostResp = "hub.hosts.add.response"
	MsgHubRemoveReq   = "hub.hosts.remove.request"
	MsgHubRemoveResp  = "hub.hosts.remove.response"
	MsgHubProbeReq    = "hub.hosts.probe.request"
	MsgHubProbeResp   = "hub.hosts.probe.response"
)

// EnvelopeTunnelHello is the first frame of a socket that carries a multiplexed TCP network tunnel instead of a session; it redeems a single-use ticket.
const EnvelopeTunnelHello EnvelopeType = "tunnel_hello"

// HelloClientInfo describes the connecting app or device in the hello envelope.
type HelloClientInfo struct {
	Name     string `json:"name,omitempty"`
	Platform string `json:"platform,omitempty"`
	// Language is the BCP 47 tag of the language the app shows, "" from a client without one and from apps older than the field.
	Language string `json:"language,omitempty"`
	// Computer names the computer that a link between two daemons comes from. All links have the same Name.
	Computer string `json:"computer,omitempty"`
}

// AppLanguage is the language the app shows, "" when i is nil or does not say.
func (i *HelloClientInfo) AppLanguage() string {
	if i == nil {
		return ""
	}
	return i.Language
}

// Session transports reported for connected clients.
const (
	SessionTransportLocal     = "local"
	SessionTransportDirect    = "direct"
	SessionTransportTailscale = "tailscale"
	SessionTransportVia       = "via"
)

// ConnectedClientsSnapshot is returned by daemon.clients.list and pushed as daemon.clients.changed.
type ConnectedClientsSnapshot struct {
	Sessions []ConnectedClient `json:"sessions"`
}

// ConnectedClientsRequest asks for the session list; includeInternal also returns CLI and MCP sessions.
type ConnectedClientsRequest struct {
	IncludeInternal bool `json:"includeInternal,omitempty"`
	Observe         bool `json:"observe,omitempty"` // also push daemon.clients.changed to this session
}

// DisconnectClientRequest closes every socket of one session (by sessionId) or of one client (by clientId).
type DisconnectClientRequest struct {
	SessionID string `json:"sessionId,omitempty"`
	ClientID  string `json:"clientId,omitempty"`
}

// UpdateConnectedHostRequest changes a saved host; empty fields keep their value. ReplaceIdentity accepts a destination whose serverId differs from the pinned one.
type UpdateConnectedHostRequest struct {
	ID              string  `json:"id"`
	Name            *string `json:"name,omitempty"`
	URL             *string `json:"url,omitempty"`
	AuthToken       *string `json:"authToken,omitempty"`
	Disabled        *bool   `json:"disabled,omitempty"`
	ReplaceIdentity bool    `json:"replaceIdentity,omitempty"`
}

// FleetMember is what one daemon knows about a daemon of its fleet. It holds no credential.
type FleetMember struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name,omitempty"`
	// Addresses are URLs under which the daemon may answer, the best first. It has none when it left the fleet or only answers to a credential.
	Addresses []string `json:"addresses,omitempty"`
	// JoinedAt and RemovedAt are the last times, in Unix milliseconds, that a user added the daemon to the fleet and removed it. The later one counts.
	JoinedAt  int64 `json:"joinedAt,omitempty"`
	RemovedAt int64 `json:"removedAt,omitempty"`
	// ControlAt is the last time that the daemon was made the control computer of the fleet. The highest one of the members counts, see FleetControl.
	ControlAt int64 `json:"controlAt,omitempty"`
	// EntryAddresses are where a paired device can enter the fleet by the daemon, written like PairingOffer.Addresses, and EntryKey is the public key it answers with there. The latest EntryAt, in Unix milliseconds, counts.
	EntryAddresses string `json:"entryAddresses,omitempty"`
	EntryKey       string `json:"entryKey,omitempty"`
	EntryAt        int64  `json:"entryAt,omitempty"`
	// Online and Version are how the control computer sees the daemon. They mean nothing in what others send.
	Online  bool   `json:"online,omitempty"`
	Version string `json:"version,omitempty"`
}

// Left reports whether the daemon was removed from the fleet and not added again.
func (m FleetMember) Left() bool { return m.RemovedAt > 0 && m.RemovedAt >= m.JoinedAt }

// FleetControl returns the serverId of the control computer: the one daemon that places work, watches the hosts and keeps a link to each. It is "" as long as nobody was chosen.
func FleetControl(members map[string]FleetMember) string {
	best := FleetMember{}
	for _, m := range members {
		if m.ControlAt == 0 || m.Left() {
			continue
		}
		if m.ControlAt > best.ControlAt || m.ControlAt == best.ControlAt && m.ServerID < best.ServerID {
			best = m
		}
	}
	return best.ServerID
}

// FleetSync is what one daemon tells another about the fleet, as the request and as the response of hub.fleet.sync.
type FleetSync struct {
	ServerID string        `json:"serverId"` // of the daemon that sends it
	Members  []FleetMember `json:"members"`
	// Others are the hosts that only the sender reaches, such as its cloud nodes. The control computer names them, so that every entry lists the same hosts.
	Others []FleetMember `json:"others,omitempty"`
	// Devices are the devices paired with the fleet, only in a request. A daemon takes them from who is its owner there, and so could pair them itself.
	Devices []FleetDevice `json:"devices,omitempty"`
}

// FleetDevice is a paired device as the daemons of a fleet tell each other, so that it can enter by any of them.
type FleetDevice struct {
	ID string `json:"id"`
	// TokenHash is the digest of its credential, which no daemon keeps itself.
	TokenHash   string             `json:"tokenHash,omitempty"`
	Name        string             `json:"name,omitempty"`
	Permissions []DaemonPermission `json:"permissions,omitempty"`
	ClientType  ClientType         `json:"clientType,omitempty"`
	CreatedAt   time.Time          `json:"createdAt,omitzero"`
	ExpiresAt   *time.Time         `json:"expiresAt,omitempty"`
	// ChangedAt, in Unix milliseconds, is when a user last changed its name or rights. The latest counts.
	ChangedAt int64 `json:"changedAt,omitempty"`
	// Revoked devices keep nothing but their ID, and never come back.
	Revoked bool `json:"revoked,omitempty"`
}

// HostRouteOpenRequest opens an isolated virtual session to a connected host through this daemon.
type HostRouteOpenRequest struct {
	HostID string `json:"hostId"`
	// Limited says that the hello will limit the session (Envelope.Permissions), so a host that does not know such a limit is refused.
	Limited bool `json:"limited,omitempty"`
}

// HostRouteOpenResponse identifies the opened route.
type HostRouteOpenResponse struct {
	RouteID  string `json:"routeId"`
	HostID   string `json:"hostId"`
	ServerID string `json:"serverId,omitempty"`
}

// HostRouteFrame carries one WebSocket frame of a routed session in either direction. Text frames use Text, binary frames use Binary (base64 in JSON).
type HostRouteFrame struct {
	RouteID string `json:"routeId"`
	Text    string `json:"text,omitempty"`
	Binary  []byte `json:"binary,omitempty"`
	IsBin   bool   `json:"isBinary,omitempty"`
}

// HostRouteCloseRequest closes a routed session.
type HostRouteCloseRequest struct {
	RouteID string `json:"routeId"`
	Reason  string `json:"reason,omitempty"`
}

// HostRouteCallRequest forwards one session RPC to a connected host over the daemon's persistent link and returns its raw response data.
type HostRouteCallRequest struct {
	HostID string `json:"hostId"`
	Type   string `json:"type"`
	Data   any    `json:"data,omitempty"`
}

// Tunnel exposure states (Paseo TunnelExposureState).
const (
	TunnelStateConnecting = "connecting"
	TunnelStateReady      = "ready"
	TunnelStateError      = "error"
	TunnelStateClosed     = "closed"
)

// TunnelProviderInfo describes a registered tunnel provider and whether it can be used.
type TunnelProviderInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	DocsURL     string `json:"docsUrl,omitempty"`
	Available   bool   `json:"available"`
	Reason      string `json:"reason,omitempty"`
}

// TunnelExposureTarget is the local host:port that a tunnel exposes.
type TunnelExposureTarget struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Label string `json:"label,omitempty"`
	Slug  string `json:"slug,omitempty"`
}

// TunnelExposure is one public exposure of a local port through a provider.
type TunnelExposure struct {
	ID         string               `json:"id"`
	ProviderID string               `json:"providerId"`
	Target     TunnelExposureTarget `json:"target"`
	State      string               `json:"state"`
	URL        string               `json:"url,omitempty"`
	Stability  string               `json:"stability,omitempty"` // "ephemeral" | "stable"
	Error      string               `json:"error,omitempty"`
	CreatedAt  time.Time            `json:"createdAt"`
	UpdatedAt  time.Time            `json:"updatedAt"`
}

// TunnelExposureOpenRequest exposes host:port through a provider; ID is optional and makes the call idempotent.
type TunnelExposureOpenRequest struct {
	ID         string `json:"id,omitempty"`
	ProviderID string `json:"providerId"`
	Host       string `json:"host,omitempty"`
	Port       int    `json:"port"`
	Label      string `json:"label,omitempty"`
	Slug       string `json:"slug,omitempty"`
}

// ScriptTunnelRequest opens or closes the tunnel of a workspace script's port.
type ScriptTunnelRequest struct {
	WorkspaceID string `json:"workspaceId"`
	ScriptID    string `json:"scriptId"`
	ProviderID  string `json:"providerId,omitempty"`
}

// NetTunnelTicket is a single-use credential for opening a network tunnel socket.
type NetTunnelTicket struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// TunnelHelloPayload is sent in the tunnel_hello envelope payload.
type TunnelHelloPayload struct {
	Ticket string `json:"ticket"`
}

// TailnetRequest manages only the embedded node on this computer.
type TailnetRequest struct {
	Action     string `json:"action"`
	ControlURL string `json:"controlUrl,omitempty"`
}

const (
	tailnetErrPrefix = "tailnet_"
	// TailnetErrElsewhere refuses a client that is not on the daemon's computer, whose user alone signs it in.
	TailnetErrElsewhere = tailnetErrPrefix + "elsewhere"
	// TailnetErrDemo is a demo daemon, which joins no network.
	TailnetErrDemo = tailnetErrPrefix + "demo"
)

// TailnetError says why a daemon does not manage its Tailscale node.
type TailnetError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *TailnetError) Error() string { return e.Message }

// IsTailnetErrorCode reports whether code belongs to a TailnetError.
func IsTailnetErrorCode(code string) bool { return strings.HasPrefix(code, tailnetErrPrefix) }

// TailnetStatus is returned only to local administrative clients. AuthURL is a short-lived sign-in link.
type TailnetStatus struct {
	State      string `json:"state"`
	ControlURL string `json:"controlUrl,omitempty"`
	AuthURL    string `json:"authUrl,omitempty"`
	IP         string `json:"ip,omitempty"`
}

type ConnectedHost struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	URL           string     `json:"url"`
	AuthToken     string     `json:"authToken,omitempty"`
	Status        string     `json:"status"` // "online" | "offline" | "unknown" | "connecting" | "error" | "disabled" | "busy", which is on but does not answer in time
	ServerID      string     `json:"serverId,omitempty"`
	Version       string     `json:"version,omitempty"`
	SessionsCount int        `json:"sessionsCount,omitempty"`
	LatencyMs     int64      `json:"latencyMs,omitempty"`
	LastSeenAt    *time.Time `json:"lastSeenAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	Disabled      bool       `json:"disabled,omitempty"` // opt out of the persistent daemon link
	Error         string     `json:"error,omitempty"`    // last link error (identity mismatch, auth, unreachable)
	// FromFleet marks a host that another daemon told this one about, not a user.
	FromFleet bool `json:"fromFleet,omitempty"`
	// EntryAddresses and EntryKey are where a paired device can enter the fleet by this host instead, see FleetMember.
	EntryAddresses string `json:"entryAddresses,omitempty"`
	EntryKey       string `json:"entryKey,omitempty"`
}

// FindConnectedHost returns the host that ref means: its ID or server ID, or its name in any case. A name that several hosts share is an error, since a guess could send files or a session to the wrong computer.
func FindConnectedHost(hosts []ConnectedHost, ref string) (ConnectedHost, error) {
	ref = strings.TrimSpace(ref)
	var named []ConnectedHost
	for _, h := range hosts {
		if ref != "" && (h.ID == ref || h.ServerID == ref) {
			return h, nil
		}
		if strings.EqualFold(h.Name, ref) {
			named = append(named, h)
		}
	}
	switch {
	case ref == "" || len(named) == 0:
		return ConnectedHost{}, fmt.Errorf("connected host %q %w", ref, ErrHostNotFound)
	case len(named) == 1:
		return named[0], nil
	}
	ids := make([]string, len(named))
	for i, h := range named {
		ids[i] = cmp.Or(h.ID, h.ServerID)
	}
	return ConnectedHost{}, fmt.Errorf("%d connected hosts are called %q, use an ID: %s", len(named), ref, strings.Join(ids, ", "))
}
