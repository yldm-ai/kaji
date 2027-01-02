//go:build !js

package server

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// Session admission and access management (principals, device credentials, pairing invitations), following Paseo's docs/permissions.md and session-admission-auth.ts.

const (
	invitationTokenPrefix = protocol.InvitationTokenPrefix
	deviceTokenPrefix     = "kji_dev_"
	// webTokenPrefix marks the credential in a link to the control pages (control_pages.go).
	webTokenPrefix = "kji_web_"

	defaultInvitationTTL = 15 * time.Minute
	maxInvitationTTL     = 7 * 24 * time.Hour
)

var (
	errPasswordRequired  = errors.New("password required")
	errIncorrectPassword = errors.New("invalid authentication token")
	errUnknownDevice     = errors.New("device credential is unknown or revoked")
	// Apps recognize a refusal that pairing solves by the words "device credential".
	errDeviceNotPaired = errors.New("a device credential is required: pair this device with the computer first")
)

// connMeta describes how a socket reached the daemon and the app or device it reported in its hello.
type connMeta struct {
	transport  string // protocol.SessionTransport*: "local", "direct", or "tailscale"
	remoteAddr string
	// forwarded says that a proxy or tunnel on this computer passed the connection on, so its loopback peer is not the client.
	forwarded  bool
	clientInfo *protocol.HelloClientInfo
}

// onThisComputer reports whether the client itself runs on the daemon's computer.
func (m connMeta) onThisComputer() bool {
	return m.transport == protocol.SessionTransportLocal && !m.forwarded
}

func (m connMeta) needsPairing() bool {
	return m.transport == protocol.SessionTransportTailscale
}

// admission is the authority resolved for a hello.
type admission struct {
	principalID   string
	principalName string
	permissions   []protocol.DaemonPermission
	issued        string
}

func ownerAdmission() admission {
	return admission{principalID: protocol.OwnerPrincipalID, permissions: protocol.AllDaemonPermissions}
}

func randomToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// admit resolves the authority for a hello token. Order: local credential (owner), pairing invitation (redeemed into a new principal), device credential (that principal's grants), then the daemon password. Without a configured password, a client on this computer (local) is admitted as owner with any other token or none; every other client has to be paired.
//
// name is what the client calls itself. A paired device that nobody named is listed by it, as its owner could not tell otherwise which one to revoke.
func (d *Daemon) admit(token string, clientType protocol.ClientType, name string, local bool) (admission, error) {
	token = strings.TrimSpace(token)
	if token != "" && config.MatchesLocalCredential(d.localCredential, token) {
		return ownerAdmission(), nil
	}
	if strings.HasPrefix(token, invitationTokenPrefix) {
		return d.redeemInvitation(token, clientType, name)
	}
	if strings.HasPrefix(token, deviceTokenPrefix) {
		p, ok, err := d.store.PrincipalForCredential(token)
		if err != nil {
			return admission{}, err
		}
		if ok && !p.Expired(time.Now()) {
			now := time.Now().UTC()
			p.LastSeenAt = &now
			if p.Name == "" && p.ClientType == clientType {
				// An app that comes through another daemon uses the credential of that one.
				p.Name = name
			}
			_ = d.store.SavePrincipal(p)
			return admission{principalID: p.ID, principalName: p.Name, permissions: protocol.NormalizePermissions(p.Permissions)}, nil
		}
		// A device credential that no longer resolves was revoked or expired: never fall back to the passwordless owner admission, or an auto-reconnecting revoked device would come back with full authority.
		return admission{}, errUnknownDevice
	}
	// A link to the control pages or an outside MCP token opens no socket, not even as the owner that a passwordless daemon takes this computer for.
	if strings.HasPrefix(token, webTokenPrefix) || strings.HasPrefix(token, mcpTokenPrefix) {
		return admission{}, errUnknownDevice
	}
	if !d.cfgMgr.PasswordConfigured() {
		if !local {
			return admission{}, errDeviceNotPaired
		}
		return ownerAdmission(), nil
	}
	if token == "" {
		return admission{}, errPasswordRequired
	}
	if d.cfgMgr.VerifyPassword(token) {
		return ownerAdmission(), nil
	}
	return admission{}, errIncorrectPassword
}

// admitHello admits a hello and records the resolved authority on the socket. Principal-bound tokens are resolved and applied under accessMu, so a concurrent grant update or revocation either sees the new session or is seen by it; password and local-credential hellos skip the lock so bcrypt never serializes them.
func (d *Daemon) admitHello(client *wsClient, env protocol.Envelope) error {
	token := strings.TrimSpace(env.AuthToken)
	paired := strings.HasPrefix(token, invitationTokenPrefix) || strings.HasPrefix(token, deviceTokenPrefix)
	// Network membership is not a Kaji credential. Require an invitation or an existing device even on a passwordless host.
	if client.meta.needsPairing() && !paired {
		return errUnknownDevice
	}
	if paired {
		d.accessMu.Lock()
		defer d.accessMu.Unlock()
	}
	adm, err := d.admit(token, env.ClientType, deviceNameOf(env.ClientInfo), client.meta.onThisComputer())
	if err != nil {
		return err
	}
	client.applyAdmission(adm, env)
	if adm.issued != "" {
		d.recordAccess(client.actor(), deviceEntry(protocol.AccessPaired, protocol.AccessPrincipal{ID: adm.principalID, Name: adm.principalName, Permissions: adm.permissions}))(nil)
	}
	return nil
}

// sawPrincipal records that a paired device was here at that time.
func (d *Daemon) sawPrincipal(id string, at time.Time) {
	// Read under accessMu, so that a grant update or a revocation meanwhile is not overwritten.
	d.accessMu.Lock()
	defer d.accessMu.Unlock()
	if p, ok, err := d.store.GetPrincipal(id); err == nil && ok {
		p.LastSeenAt = &at
		_ = d.store.SavePrincipal(p)
	}
}

// maxDeviceName bounds, in characters, the name that a device gives itself.
const maxDeviceName = 64

// deviceNameOf returns what a client says that its device is called, or "" when that would not tell it from others: the sessions between daemons all have the same name.
func deviceNameOf(info *protocol.HelloClientInfo) string {
	if info == nil {
		return ""
	}
	name := info.Computer
	if name == "" && !strings.HasPrefix(info.Name, "Kaji ") {
		name = info.Name
	}
	// It is printed in terminals.
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, name))
	if r := []rune(name); len(r) > maxDeviceName {
		name = string(r[:maxDeviceName])
	}
	return name
}

func (d *Daemon) redeemInvitation(token string, clientType protocol.ClientType, name string) (admission, error) {
	credential, err := randomToken(deviceTokenPrefix)
	if err != nil {
		return admission{}, err
	}
	p, err := d.store.RedeemInvitation(token, protocol.AccessPrincipal{
		ID:         "pr-" + uuid.NewString()[:8],
		Name:       name,
		ClientType: clientType,
	}, credential, time.Now().UTC())
	if errors.Is(err, store.ErrInvitationUnavailable) {
		return admission{}, err
	}
	if err != nil {
		return admission{}, fmt.Errorf("redeem invitation: %w", err)
	}
	d.accessEvent(protocol.HookAuthIssued, p)
	if d.conn != nil {
		d.conn.fleet.Wake()
	}
	return admission{principalID: p.ID, principalName: p.Name, permissions: p.Permissions, issued: credential}, nil
}

// applyAdmission records the resolved authority on the socket.
func (c *wsClient) applyAdmission(adm admission, env protocol.Envelope) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clientID = env.ClientID
	c.clientType = env.ClientType
	c.appVersion = env.AppVersion
	c.chosenModes = env.Capabilities != nil && env.Capabilities.ChosenModes
	c.meta.clientInfo = env.ClientInfo
	c.principalID = adm.principalID
	c.principalName = adm.principalName
	if env.Permissions != nil {
		limit := newSessionPermissions(env.Permissions)
		if c.limited {
			limit &= c.limit
		}
		c.limited, c.limit = true, limit
	}
	c.setAuthLocked(true, newSessionPermissions(adm.permissions))
	c.issuedCredential = adm.issued
}

func (c *wsClient) setAuthLocked(authenticated bool, perms sessionPermissions) {
	if c.limited {
		perms &= c.limit
	}
	c.authenticated = authenticated
	c.perms = perms
	c.authFlag.Store(authenticated)
	if authenticated {
		c.permBits.Store(uint32(perms))
	} else {
		c.permBits.Store(0)
	}
}

func (c *wsClient) permissions() sessionPermissions {
	if p := c.permBits.Load(); p != 0 {
		return sessionPermissions(p)
	}
	return c.permissionsSlow()
}

func (c *wsClient) permissionsSlow() sessionPermissions {
	if c.authFlag.Load() {
		return 0
	}
	// Fallback for tests that construct wsClient literals directly without calling setAuthLocked.
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.authenticated {
		return 0
	}
	return c.perms
}

// takeIssuedCredential returns the credential minted for this hello once, then forgets it.
func (c *wsClient) takeIssuedCredential() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.issuedCredential
	c.issuedCredential = ""
	return v
}

// binaryFrameAllowed gates terminal input, file transfer and remote desktop frames: input, resize, and uploads need workspace.write; downloads, including workspace mirror parts, need workspace.read; session move parts need workspace.manage, like the session.import request that applies them; remote desktop acks need daemon.manage, like starting the stream.
func binaryFrameAllowed(perms sessionPermissions, raw []byte) bool {
	if len(raw) == 0 || perms == 0 {
		return false
	}
	if protocol.IsRemoteDesktopOpcode(raw[0]) {
		return perms.has(protocol.PermDaemonManage)
	}
	if op := protocol.FileTransferOpcode(raw[0]); op >= protocol.FileOpBegin && op <= protocol.FileOpError {
		if op == protocol.FileOpBegin {
			if frame, err := protocol.DecodeFileTransferFrame(raw); err == nil {
				var meta protocol.FileBeginMeta
				if json.Unmarshal(frame.Payload, &meta) == nil {
					if meta.MirrorPackage != "" {
						return perms.has(protocol.PermWorkspaceRead)
					}
					if meta.MoveID != "" {
						return perms.has(protocol.PermWorkspaceManage)
					}
					if meta.Direction == "download" {
						return perms.has(protocol.PermWorkspaceRead)
					}
				}
			}
		}
		if op == protocol.FileOpChunk || op == protocol.FileOpEnd {
			// handleFileTransferFrame checks each stream against its own kind (workspace.manage for session moves, workspace.write for file uploads).
			return perms.has(protocol.PermWorkspaceWrite) || perms.has(protocol.PermWorkspaceManage)
		}
		return perms.has(protocol.PermWorkspaceWrite)
	}
	return perms.has(protocol.PermWorkspaceWrite)
}

// rejectInbound replies with a permission error when the session may not run msgType.
func (d *Daemon) rejectInbound(client *wsClient, sm protocol.SessionMessage) bool {
	return d.rejectInboundWithPerms(client, client.permissions(), sm)
}

func (d *Daemon) rejectInboundWithPerms(client *wsClient, perms sessionPermissions, sm protocol.SessionMessage) bool {
	if perms.allowsInbound(sm.Type) {
		return false
	}
	names := make([]string, 0, len(requiredForInbound(sm.Type)))
	for _, p := range requiredForInbound(sm.Type) {
		names = append(names, string(p))
	}
	d.sendSessionReply(client, protocol.MsgRPCError, sm.RequestID, nil, fmt.Errorf("permission denied: %s requires %s", sm.Type, strings.Join(names, " or ")))
	return true
}

func (d *Daemon) handleAccessSessionRPC(client *wsClient, sm protocol.SessionMessage) bool {
	switch sm.Type {
	case protocol.MsgAccessPrincipalsListReq:
		list, err := d.listPrincipals()
		d.sendSessionReply(client, protocol.MsgAccessPrincipalsListResp, sm.RequestID, list, err)

	case protocol.MsgAccessPrincipalUpdateReq:
		var req protocol.UpdatePrincipalRequest
		if err := json.Unmarshal(sm.Data, &req); err != nil {
			d.sendSessionReply(client, protocol.MsgAccessPrincipalUpdateResp, sm.RequestID, nil, err)
			return true
		}
		p, err := d.updatePrincipal(client, req)
		d.recordAccess(client.actor(), deviceEntry(protocol.AccessChanged, p))(err)
		d.sendSessionReply(client, protocol.MsgAccessPrincipalUpdateResp, sm.RequestID, p, err)

	case protocol.MsgAccessPrincipalRevokeReq:
		var req protocol.AccessIDRequest
		_ = json.Unmarshal(sm.Data, &req)
		d.accessMu.Lock()
		// Its name is gone with it.
		revoked, exists, err := d.store.GetPrincipal(req.ID)
		switch {
		case err != nil:
		case !exists:
			err = errors.New("principal not found")
		case !client.permissions().covers(revoked.Permissions):
			err = errors.New("cannot revoke a principal with permissions this session does not hold")
		default:
			var ok bool
			ok, err = d.store.RevokePrincipal(req.ID)
			if err == nil && !ok {
				err = errors.New("principal not found")
			}
		}
		var ended []*wsClient
		if err == nil {
			ended = d.lockOut(req.ID)
		}
		d.accessMu.Unlock()
		if err == nil {
			d.endRevoked(req.ID, ended, "credential revoked")
			d.conn.fleet.Wake()
			revoked.ID = req.ID
			d.accessEvent(protocol.HookAuthRevoked, revoked)
			d.recordAccess(client.actor(), deviceEntry(protocol.AccessRevoked, revoked))(nil)
		}
		d.sendSessionReply(client, protocol.MsgAccessPrincipalRevokeResp, sm.RequestID, map[string]bool{"revoked": err == nil}, err)

	case protocol.MsgAccessInvitesListReq:
		list, err := d.store.ListInvitations(time.Now().UTC())
		d.sendSessionReply(client, protocol.MsgAccessInvitesListResp, sm.RequestID, list, err)

	case protocol.MsgAccessLogListReq:
		var req protocol.AccessLogRequest
		var res protocol.AccessLogResponse
		// A filter that does not parse must not pass for no filter.
		err := unmarshalWireJSON(sm.Data, &req)
		if err == nil {
			res.Entries, err = d.store.ListAccessLog(req)
		}
		d.sendSessionReply(client, protocol.MsgAccessLogListResp, sm.RequestID, res, err)

	case protocol.MsgAccessInviteCreateReq:
		var req protocol.CreateInvitationRequest
		if len(sm.Data) > 0 {
			if err := json.Unmarshal(sm.Data, &req); err != nil {
				d.sendSessionReply(client, protocol.MsgAccessInviteCreateResp, sm.RequestID, nil, err)
				return true
			}
		}
		res, err := d.createInvitation(client, req)
		d.recordAccess(client.actor(), invitationEntry(protocol.AccessInvited, res.Invitation))(err)
		d.sendSessionReply(client, protocol.MsgAccessInviteCreateResp, sm.RequestID, res, err)

	case protocol.MsgAccessMCPClientCreateReq:
		d.handleMCPClientCreate(client, sm)

	case protocol.MsgAccessInviteRevokeReq:
		var req protocol.AccessIDRequest
		_ = json.Unmarshal(sm.Data, &req)
		// Its label is gone with it.
		invitations, _ := d.store.ListInvitations(time.Now().UTC())
		revoked := protocol.PairingInvitation{ID: req.ID}
		if i := slices.IndexFunc(invitations, func(inv protocol.PairingInvitation) bool { return inv.ID == req.ID }); i >= 0 {
			revoked = invitations[i]
		}
		ok, err := d.store.RevokeInvitation(req.ID)
		if err == nil && !ok {
			err = errors.New("invitation not found")
		}
		if err == nil {
			d.recordAccess(client.actor(), invitationEntry(protocol.AccessInvitationRevoked, revoked))(nil)
		}
		d.sendSessionReply(client, protocol.MsgAccessInviteRevokeResp, sm.RequestID, map[string]bool{"revoked": err == nil}, err)

	default:
		return false
	}
	return true
}

// CreateInvitation issues a pairing invitation on behalf of the daemon owner (used by the CLI and tests).
func (d *Daemon) CreateInvitation(req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	return d.issueInvitation(newSessionPermissions(protocol.AllDaemonPermissions), protocol.OwnerPrincipalID, req)
}

func (d *Daemon) createInvitation(client *wsClient, req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	client.mu.Lock()
	issuer := client.principalID
	client.mu.Unlock()
	return d.issueInvitation(client.permissions(), issuer, req)
}

func (d *Daemon) issueInvitation(issuerPerms sessionPermissions, issuer string, req protocol.CreateInvitationRequest) (protocol.CreateInvitationResponse, error) {
	perms, err := protocol.ParseDaemonPermissions(permissionStrings(req.Permissions))
	if err != nil {
		return protocol.CreateInvitationResponse{}, err
	}
	if len(perms) == 0 {
		preset := req.Preset
		if preset == "" {
			preset = protocol.PresetOperator
		}
		if perms, err = protocol.PresetPermissions(preset); err != nil {
			return protocol.CreateInvitationResponse{}, err
		}
	}
	if !issuerPerms.covers(perms) {
		return protocol.CreateInvitationResponse{}, errors.New("cannot grant permissions this session does not hold")
	}
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if ttl <= 0 {
		ttl = defaultInvitationTTL
	}
	if ttl > maxInvitationTTL {
		ttl = maxInvitationTTL
	}
	token, err := randomToken(invitationTokenPrefix)
	if err != nil {
		return protocol.CreateInvitationResponse{}, err
	}
	now := time.Now().UTC()
	inv := protocol.PairingInvitation{
		ID:          "inv-" + uuid.NewString()[:8],
		Label:       strings.TrimSpace(req.Label),
		Permissions: perms,
		CreatedAt:   now,
		ExpiresAt:   now.Add(ttl),
		CreatedBy:   issuer,
	}
	if err := d.store.CreateInvitation(inv, token); err != nil {
		return protocol.CreateInvitationResponse{}, err
	}
	offer := d.pairingOffer()
	offer.AuthToken = token
	link, _ := relay.EncodePairingURL(offer)
	return protocol.CreateInvitationResponse{Invitation: inv, Offer: offer, Link: link}, nil
}

// reachableAddr is addr with an address of this computer that other devices can dial in place of a wildcard, one on the local network if there is any.
func reachableAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !isWildcardAddr(addr) {
		return addr
	}
	ips := deviceAddrs(host == "0.0.0.0")
	if len(ips) == 0 {
		return addr
	}
	i := max(0, slices.IndexFunc(ips, func(ip netip.Addr) bool { return networkOf(ip) == protocol.PageNetworkLAN }))
	return net.JoinHostPort(ips[i].String(), port)
}

// pairingOffer is how another device reaches this daemon. With Kaji's own Tailscale node it has no DirectURL, whose connection is not encrypted; those to the Addresses are, so nobody at another computer's address gets the token.
func (d *Daemon) pairingOffer() protocol.PairingOffer {
	offer := d.cfgMgr.PairingOffer(reachableAddr(d.listenAddr))
	offer.Hostname = pairingName(cmp.Or(d.fleetName(), offer.Hostname))
	offer.Addresses = d.addresses()
	if d.conn != nil && d.conn.tailnet != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		st, err := d.conn.tailnet.Manage(ctx, protocol.TailnetRequest{Action: "status"})
		if err == nil && st.IP != "" {
			offer.TailnetURL = "ws://" + net.JoinHostPort(st.IP, "6767") + "/relay/ws"
			offer.DirectURL = ""
		}
	}
	return offer
}

func permissionStrings(perms []protocol.DaemonPermission) []string {
	out := make([]string, len(perms))
	for i, p := range perms {
		out[i] = string(p)
	}
	return out
}

func (d *Daemon) updatePrincipal(client *wsClient, req protocol.UpdatePrincipalRequest) (protocol.AccessPrincipal, error) {
	perms, err := protocol.ParseDaemonPermissions(permissionStrings(req.Permissions))
	if err != nil {
		return protocol.AccessPrincipal{}, err
	}
	if !client.permissions().covers(perms) {
		return protocol.AccessPrincipal{}, errors.New("cannot grant permissions this session does not hold")
	}
	p, live, err := d.savePrincipalGrants(client.permissions(), req, perms)
	if err != nil {
		return p, err
	}
	d.endNarrowed(p, live)
	d.conn.fleet.Wake()
	return p, nil
}

// savePrincipalGrants stores the new grants and applies them to the live sessions of the principal, which it returns.
func (d *Daemon) savePrincipalGrants(callerPerms sessionPermissions, req protocol.UpdatePrincipalRequest, perms []protocol.DaemonPermission) (protocol.AccessPrincipal, []*wsClient, error) {
	d.accessMu.Lock()
	defer d.accessMu.Unlock()
	p, ok, err := d.store.GetPrincipal(req.PrincipalID)
	if err != nil {
		return p, nil, err
	}
	if !ok {
		return p, nil, errors.New("principal not found")
	}
	if !callerPerms.covers(p.Permissions) {
		return protocol.AccessPrincipal{}, nil, errors.New("cannot modify a principal with permissions this session does not hold")
	}
	if p.Kind == protocol.PrincipalKindWebLink && (len(perms) != 1 || perms[0] != protocol.PermDaemonRead) {
		return protocol.AccessPrincipal{}, nil, errors.New("a control page link may only hold daemon.read")
	}
	p.Permissions = perms
	if name := strings.TrimSpace(req.Name); name != "" {
		p.Name = name
	}
	if err := d.store.ChangePrincipal(p); err != nil {
		return p, nil, err
	}
	live := d.applyGrants(p)
	p.Online = len(live) > 0
	return p, live, nil
}

// applyGrants narrows or widens the live sessions of p to its grants and returns them. The caller holds accessMu, and calls endNarrowed without it.
func (d *Daemon) applyGrants(p protocol.AccessPrincipal) []*wsClient {
	live := d.sessionsForPrincipal(p.ID)
	for _, c := range live {
		c.mu.Lock()
		c.setAuthLocked(c.authenticated, newSessionPermissions(p.Permissions))
		c.principalName = p.Name
		c.mu.Unlock()
	}
	return live
}

// endNarrowed ends what p may no longer do, and tells its live sessions which rights they have now.
func (d *Daemon) endNarrowed(p protocol.AccessPrincipal, live []*wsClient) {
	if !slices.Contains(p.Permissions, protocol.PermTunnelManage) {
		d.revokePrincipalTunnels(p.ID)
	}
	if !slices.Contains(p.Permissions, protocol.PermWorkspaceRead) {
		_ = d.hub.UnregisterPushDevicesByOwner(p.ID)
	}
	for _, c := range live {
		d.endLostGrants(c)
		c.mu.Lock()
		version := c.sessionProtocol
		c.mu.Unlock()
		// Before its first server_info a client takes none for a change, and that one has the new rights anyway. Clients that predate this ignore a second one.
		if version != 0 {
			d.sendServerInfo(c, version)
		}
	}
}

// lockOut takes all rights from the live sessions of a principal that is gone and returns them. The caller holds accessMu, and calls endRevoked without it.
func (d *Daemon) lockOut(principalID string) []*wsClient {
	live := d.sessionsForPrincipal(principalID)
	for _, c := range live {
		c.mu.Lock()
		c.setAuthLocked(false, 0)
		c.mu.Unlock()
	}
	return live
}

// endRevoked closes the sessions of a principal that is gone, with what they started.
func (d *Daemon) endRevoked(principalID string, live []*wsClient, reason string) {
	d.revokePrincipalTunnels(principalID)
	_ = d.hub.UnregisterPushDevicesByOwner(principalID)
	for _, c := range live {
		d.endLostGrants(c)
		// A peer that does not answer holds this up for seconds.
		go c.transport.Close(websocket.StatusPolicyViolation, reason)
	}
}

// endLostGrants ends what a session started under a grant it no longer has and that goes on without another request: what is sent to it, and what runs on a socket of its own. Call it without accessMu, as a stream takes a moment to end.
func (d *Daemon) endLostGrants(c *wsClient) {
	// A session on another host has the rights that this one began it with. The device opens it again with those it has now.
	d.endClientRoutes(c)
	d.endUngranted(c)
}

// serveRequest answers a request that was let in while the client had the rights admitted. When it lost some of them since, what the request started came too late for endLostGrants.
func (d *Daemon) serveRequest(ctx context.Context, c *wsClient, sm protocol.SessionMessage, admitted sessionPermissions) {
	d.handleSessionRPC(ctx, c, sm)
	if admitted&^c.permissions() != 0 {
		// openRoute looks at the rights by itself.
		d.endUngranted(c)
	}
}

func (d *Daemon) endUngranted(c *wsClient) {
	perms := c.permissions()
	if !perms.has(protocol.PermDaemonManage) {
		d.remoteDesktop.StopClient(c.id, "this device may no longer control this computer")
		d.plugins.ReleaseOwner(c.id)
	}
	if !perms.has(protocol.PermWorkspaceWrite) {
		d.browserTools.UnregisterConnection(c.id)
		d.gitHost.ReleaseClient(c.id)
	}
	if !perms.has(protocol.PermTunnelManage) {
		d.conn.net.RevokeOwner(netTunnelOwner(c))
	}
	if !perms.has(protocol.PermWorkspaceRead) {
		d.eventHooks.unwatch(c)
		d.tasks.unwatch(c)
		d.unsubscribeAllWorkspaceMirrors(c)
		d.dropCheckoutDiffs(c)
	}
	if !perms.has(protocol.PermDaemonRead) || !perms.has(protocol.PermWorkspaceRead) {
		d.tasks.unwatchBoard(c)
	}
	var ended []func()
	var abortedUploads []*pendingFileUpload
	c.mu.Lock()
	if !perms.has(protocol.PermAccessManage) {
		c.clientsSub = false
	}
	if !perms.has(protocol.PermWorkspaceRead) {
		ended = c.takeSubscriptionsLocked()
	}
	for sid, up := range c.fileUploads {
		if up.move != nil && !perms.has(protocol.PermWorkspaceManage) || up.move == nil && !perms.has(protocol.PermWorkspaceWrite) {
			abortedUploads = append(abortedUploads, up)
			delete(c.fileUploads, sid)
		}
	}
	c.mu.Unlock()
	for _, up := range abortedUploads {
		if up.move != nil {
			up.move.abort()
		}
		if up.add != nil {
			up.add.Abort()
		}
	}
	for _, fn := range ended {
		fn()
	}
}

// netTunnelOwner names the owner of the network tunnels a client opens: its principal and its connection. A tunnel has a socket of its own and can outlive that connection.
func netTunnelOwner(c *wsClient) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.principalID + "/" + c.id
}

// revokePrincipalTunnels ends the network tunnels of a principal, also those whose connection is gone.
func (d *Daemon) revokePrincipalTunnels(principalID string) {
	d.conn.net.RevokeOwners(func(owner string) bool { return strings.HasPrefix(owner, principalID+"/") })
}

func (d *Daemon) listPrincipals() ([]protocol.AccessPrincipal, error) {
	list, err := d.store.ListPrincipals()
	if err != nil {
		return nil, err
	}
	online := map[string]bool{}
	d.mu.RLock()
	for _, c := range d.clients {
		c.mu.Lock()
		if c.authenticated {
			online[c.principalID] = true
		}
		c.mu.Unlock()
	}
	d.mu.RUnlock()
	for i := range list {
		list[i].Online = online[list[i].ID]
	}
	return list, nil
}

func (d *Daemon) sessionsForPrincipal(id string) []*wsClient {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var out []*wsClient
	for _, c := range d.clients {
		c.mu.Lock()
		match := c.authenticated && c.principalID == id
		c.mu.Unlock()
		if match {
			out = append(out, c)
		}
	}
	return out
}

// connMetaFor classifies a direct peer: "local" (loopback), "tailscale", or "direct".
func connMetaFor(remoteAddr string) connMeta {
	m := directClientMeta(remoteAddr)
	if m.transport == protocol.SessionTransportDirect {
		host := remoteAddr
		if i := strings.LastIndex(host, ":"); i != -1 {
			host = host[:i]
		}
		if isLoopbackAlias(host) {
			m.transport = protocol.SessionTransportLocal
		}
	}
	return m
}

// helloRejection builds the status frame sent before closing a rejected hello.
func helloRejection(err error) []byte {
	rejected := protocol.HelloRejectedPayload{Status: "hello.rejected", Error: err.Error()}
	var mismatch *protocol.ProtocolMismatchError
	if errors.As(err, &mismatch) {
		rejected.Code, rejected.Protocols, rejected.Version = protocol.HelloProtocolMismatch, &mismatch.Daemon, Version
	}
	payload, _ := json.Marshal(rejected)
	env, _ := json.Marshal(protocol.Envelope{Type: protocol.EnvelopeStatus, Payload: payload})
	return env
}

// writeAndClose sends a final frame (best effort) and closes the transport.
func writeAndClose(ctx context.Context, t relay.Transport, frame []byte, reason string) {
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	_ = t.Write(wctx, websocket.MessageText, frame)
	cancel()
	_ = t.Close(websocket.StatusPolicyViolation, reason)
}

// maxPairingName is how many bytes the name of a computer may have in a pairing link. With a longer one and two addresses beside it, the QR code is wider than the 80 columns of a terminal.
const maxPairingName = 24

// pairingName is what a pairing link calls a computer. A name that is too long, such as the full one of a cloud machine, goes without its domain, and what is still too long is cut. It is only for people: a device tells computers apart by their server ID.
func pairingName(name string) string {
	if len(name) <= maxPairingName {
		return name
	}
	if label, _, _ := strings.Cut(name, "."); label != "" {
		name = label
	}
	if len(name) <= maxPairingName {
		return name
	}
	const more = "…"
	end := maxPairingName - len(more)
	for end > 0 && !utf8.RuneStart(name[end]) {
		end--
	}
	return strings.TrimRight(name[:end], " -_.") + more
}
