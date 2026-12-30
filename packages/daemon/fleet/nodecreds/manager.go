//go:build !js

package nodecreds

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
)

const (
	roundInterval = time.Minute
	// settle lets several changes of the hosts go into one round.
	settle = time.Second
	// checkInterval is how often a node is asked what it lacks.
	checkInterval = 10 * time.Minute
	// againAfter makes a node that could not be reached due in the next round.
	againAfter   = roundInterval / 2
	issueTimeout = 2 * time.Minute
	// nodeTimeout covers a node that installs its agents.
	nodeTimeout  = 12 * time.Minute
	clearTimeout = 10 * time.Second
	// maxIssues bounds how often a node gets the same credential within NodeCredentialRenew. Without it a node that says it lost its token would get past its quota.
	maxIssues = 3

	cloudPrefix = "cloud-"

	turnedOff = "node credentials were turned off"
	// noSessions begins what a node says when its agent is not ready.
	noSessions = "sessions through EveryAPI: "
)

// Store keeps the record of every credential.
type Store interface {
	SaveNodeCredential(protocol.NodeCredential) error
	DeleteNodeCredential(id string) error
	ListNodeCredentials() ([]protocol.NodeCredential, error)
}

// Tokens issues EveryAPI tokens; cloud.EveryAPI does.
type Tokens interface {
	IssueFor(ctx context.Context, name, address string, quotaUSD float64, ttl time.Duration) (cloud.Token, error)
	Revoke(ctx context.Context, name string) error
}

// ErrUnreachable is the error of a Call that got no answer because the link was down or ended.
var ErrUnreachable = errors.New("the node could not be reached")

// Hosts are the connected hosts of the daemon.
type Hosts interface {
	// List returns them with the state of their links.
	List() ([]protocol.ConnectedHost, error)
	// Supports reports whether the daemon there takes credentials. While the link is down that is unknown, which is no refusal: a Call then says what is wrong.
	Supports(id string) bool
	Call(ctx context.Context, id, msgType string, req, out any) error
}

// Options are what the manager works with. Tokens and DeployKeys may be nil, and then nodes get none.
type Options struct {
	Store  Store
	Tokens Tokens
	// Account returns why the EveryAPI account of this computer cannot issue tokens. Without a choice of the user's, nodes are left alone then; it may be nil.
	Account    func(ctx context.Context) error
	DeployKeys cloud.DeployKeys
	// Quotas watches what the tokens have left; it may be nil.
	Quotas Quotas
	// RestoreCloud gives a cloud node the key of its token again; it may be nil.
	RestoreCloud func(ctx context.Context, node string) error
	// CloudLimit returns what the settings let the token of a cloud node spend; ok is false when they do not say. It may be nil, and then those tokens keep the limit they have.
	CloudLimit func(node string) (limit float64, ok bool)
	// OnQuota hears that a token has less left than the last state it was in; it may be nil.
	OnQuota func(c protocol.NodeCredential)
	// RunTool runs a command of a configured tool and returns what it prints.
	RunTool  func(ctx context.Context, command string, env []string) (string, error)
	Hosts    Hosts
	Settings func() protocol.NodeCredentials
	// Projects lists the addresses of this daemon's repositories.
	Projects func(ctx context.Context) []string
	// CloudNodes lists the host IDs of the cloud nodes that exist.
	CloudNodes func() ([]string, error)
	// Self is the serverId of this daemon.
	Self string
	// Node is this computer as a node of another daemon, and Left whether it was removed from the fleet.
	Node *Node
	Left func() bool
	// Paused reports whether another computer looks after the hosts now. Nothing is issued or renewed then, and what was issued ends when it expires or its node is removed; it may be nil.
	Paused func() bool
	// OnCredential hears that a node got a credential, once it exists, or that it was taken back; it may be nil.
	OnCredential func(issued bool, c protocol.NodeCredential)
	Logger       *slog.Logger
}

// Manager issues, renews and revokes the credentials of all nodes. What it does follows from the hosts, the settings and the record alone, so whatever a restart or an error interrupts is done in a later round.
type Manager struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}

	// ledger makes reading and changing the record one step.
	ledger sync.Mutex

	mu     sync.Mutex
	closed bool
	nodes  map[string]*nodeState
	last   protocol.NodeCredentials
	// looking is whether the quotas are being read and nextQuota when they are read again. off has the nodes with too little left for new work, and told which nodes know whether theirs is used up.
	looking   bool
	nextQuota time.Time
	off, told map[string]bool
}

type nodeState struct {
	// busy is held while credentials of the node are issued or revoked, so that none is issued after the node's were revoked.
	busy  sync.Mutex
	next  time.Time
	state protocol.NodeCredentialState
	// unreached is whether the last provide got no answer from the node. Only the holder of busy uses it.
	unreached bool
}

func NewManager(o Options) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{o: o, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), nodes: map[string]*nodeState{}, told: map[string]bool{}}
}

func (m *Manager) Start() { m.wg.Go(m.run) }

func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
	if m.o.Node != nil {
		m.o.Node.Close()
	}
}

// Wake starts a round soon. It never blocks.
func (m *Manager) Wake() {
	if m == nil {
		return
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) run() {
	tick := time.NewTicker(roundInterval)
	defer tick.Stop()
	for {
		m.round()
		select {
		case <-m.ctx.Done():
			return
		case <-tick.C:
		case <-m.wake:
			select {
			case <-m.ctx.Done():
				return
			case <-time.After(settle):
			}
		}
	}
}

// nodeKey is how the record names a host: a cloud node by its host ID, which its machine keeps, any other by its daemon.
func nodeKey(h protocol.ConnectedHost) string {
	if strings.HasPrefix(h.ID, cloudPrefix) {
		return h.ID
	}
	return h.ServerID
}

func (m *Manager) node(key string) *nodeState {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := m.nodes[key]
	if n == nil {
		n = &nodeState{}
		m.nodes[key] = n
	}
	return n
}

// settings are those in force. Without a choice of the user's a node gets what EveryAPI needs and nothing that opens a repository or another service. Whoever turned it off before there was a default keeps it off.
// Note: see .agents/notes/implemented/bug-fix/2026-12-30-a-host-that-joins-gets-everyapi-by-itself.md.
func (m *Manager) settings() (protocol.NodeCredentials, error) {
	s := m.o.Settings()
	if !s.Automatic {
		return s, nil
	}
	s.DeployKeys, s.Tools = false, nil
	list, err := m.o.Store.ListNodeCredentials()
	if err != nil {
		return s, err
	}
	if s.QuotaUSD == 0 || slices.ContainsFunc(list, func(c protocol.NodeCredential) bool { return c.Reason == turnedOff }) {
		s.Enabled, s.Automatic = false, false
	}
	return s, nil
}

func (m *Manager) round() {
	if m.o.Left() {
		if err := m.o.Node.Clear(m.ctx, ""); err != nil {
			m.o.Logger.Warn("delete the credentials of a computer that left the fleet", "error", err)
		}
	}
	hosts, err := m.o.Hosts.List()
	if err != nil {
		m.o.Logger.Warn("list hosts for their credentials", "error", err)
		return
	}
	s, err := m.settings()
	if err != nil {
		m.o.Logger.Warn("read the credentials of nodes", "error", err)
		return
	}
	m.sweep(hosts, s)
	// Also while nothing is issued: cloud nodes have tokens either way.
	m.watchQuotas(hosts)
	m.mu.Lock()
	if !reflect.DeepEqual(m.last, s) {
		m.last = s
		for _, n := range m.nodes {
			n.next = time.Time{}
		}
	}
	m.mu.Unlock()
	if !s.Enabled || m.o.Paused != nil && m.o.Paused() {
		return
	}
	// The issuer is no host of its own list. It gets Pi alone, which its sign-in in EveryAPI is enough for.
	if !s.Automatic && s.InstallAgents && s.QuotaUSD != 0 && m.o.Node != nil {
		for _, problem := range m.o.Node.installMore([]agentInstall{piInstall}) {
			m.o.Logger.Debug("an agent is missing on this computer", "error", problem)
		}
	}
	for _, h := range hosts {
		if key := nodeKey(h); key == "" || key == m.o.Self || h.Disabled || h.Status != "online" || strings.HasPrefix(key, cloudPrefix) && len(s.Tools) == 0 {
			continue
		}
		n := m.node(nodeKey(h))
		m.mu.Lock()
		due := !m.closed && time.Now().After(n.next)
		m.mu.Unlock()
		// A node that installs its agents takes minutes, for which the others do not wait.
		if due && n.busy.TryLock() {
			m.wg.Go(func() {
				defer m.Wake()
				defer n.busy.Unlock()
				if err := m.provide(m.ctx, n, h, ""); err != nil && m.ctx.Err() == nil {
					m.o.Logger.Warn("a node lacks credentials", "host", h.Name, "error", err)
				}
				wait := checkInterval
				if n.unreached {
					wait = againAfter
				}
				m.mu.Lock()
				n.next = time.Now().Add(wait)
				m.mu.Unlock()
			})
		}
	}
}

// ended says why a credential has to be revoked, or "".
func (m *Manager) ended(c protocol.NodeCredential, s protocol.NodeCredentials, hosts, clouds []string, now time.Time) string {
	isCloud := strings.HasPrefix(c.Node, cloudPrefix)
	if isCloud && c.Kind != protocol.NodeCredentialTool {
		// The manager of cloud nodes issues and revokes these itself. What it has given up on ends here.
		if clouds != nil && !slices.Contains(clouds, c.Node) {
			return "the cloud node is gone"
		}
		return ""
	}
	switch {
	case !slices.Contains(hosts, c.Node):
		return "the node was removed"
	case !s.Enabled:
		return turnedOff
	case now.After(c.ExpiresAt):
		return "it expired"
	case c.Kind == protocol.NodeCredentialEveryAPI && s.QuotaUSD == 0, c.Kind == protocol.NodeCredentialGitHub && !s.DeployKeys,
		c.Kind == protocol.NodeCredentialTool && !slices.ContainsFunc(s.Tools, func(t protocol.NodeToolCredential) bool { return t.Name == c.Scope }):
		return "nodes get none of this kind any more"
	}
	return ""
}

// sweep revokes what no node should have any more.
func (m *Manager) sweep(hosts []protocol.ConnectedHost, s protocol.NodeCredentials) {
	list, err := m.live("")
	if err != nil {
		m.o.Logger.Warn("read the credentials of nodes", "error", err)
		return
	}
	var here []string
	online := map[string]string{}
	for _, h := range hosts {
		here = append(here, nodeKey(h))
		if h.Status == "online" {
			online[nodeKey(h)] = h.ID
		}
	}
	m.mu.Lock()
	for key := range m.nodes {
		if !slices.Contains(here, key) {
			// One that comes back is new.
			m.nodes[key].next, m.nodes[key].state = time.Time{}, protocol.NodeCredentialState{}
		}
	}
	m.mu.Unlock()
	if len(list) == 0 {
		return
	}
	clouds, err := m.o.CloudNodes()
	if err != nil {
		m.o.Logger.Warn("list cloud nodes for their credentials", "error", err)
		clouds = nil
	} else if clouds == nil {
		clouds = []string{}
	}
	now := time.Now()
	cleared := map[string]bool{}
	for _, c := range list {
		why := m.ended(c, s, here, clouds, now)
		if why == "" {
			continue
		}
		n := m.node(c.Node)
		if !n.busy.TryLock() {
			continue // the round after it is free
		}
		if id := online[c.Node]; !s.Enabled && id != "" && !cleared[c.Node] && !strings.HasPrefix(c.Node, cloudPrefix) {
			cleared[c.Node] = true
			m.clear(m.ctx, id)
		}
		if err := m.revoke(m.ctx, c, why); err != nil && m.ctx.Err() == nil {
			m.o.Logger.Warn("a credential of a node could not be revoked", "node", c.Node, "name", c.Name, "error", err)
		}
		n.busy.Unlock()
	}
}

// live returns the credentials that may still work, of one node or of all.
func (m *Manager) live(node string) ([]protocol.NodeCredential, error) {
	list, err := m.o.Store.ListNodeCredentials()
	return slices.DeleteFunc(list, func(c protocol.NodeCredential) bool { return !c.Live() || node != "" && c.Node != node }), err
}

func (m *Manager) end(ctx context.Context, c protocol.NodeCredential) error {
	ctx, cancel := context.WithTimeout(ctx, issueTimeout)
	defer cancel()
	switch c.Kind {
	case protocol.NodeCredentialEveryAPI:
		if m.o.Tokens == nil {
			return errors.New("this daemon has no EveryAPI account")
		}
		return m.o.Tokens.Revoke(ctx, c.Name)
	case protocol.NodeCredentialGitHub:
		if m.o.DeployKeys == nil {
			return errors.New("this daemon has no GitHub account")
		}
		return m.o.DeployKeys.RemoveKey(ctx, c.Scope, c.Name)
	case protocol.NodeCredentialGitHubToken:
		return nil // nobody renews it any more, so it ends within the hour
	}
	for _, t := range m.o.Settings().Tools {
		if t.Name == c.Scope {
			_, err := m.o.RunTool(ctx, t.Revoke, toolEnv(c))
			return err
		}
	}
	return fmt.Errorf("node_credentials.tools has no %s any more, whose command would revoke it", c.Scope)
}

func (m *Manager) revoke(ctx context.Context, c protocol.NodeCredential, why string) error {
	err := m.end(ctx, c)
	if err != nil {
		c.Error = err.Error()
	} else {
		now := time.Now().UTC()
		c.RevokedAt, c.Reason, c.Error = &now, why, ""
		m.o.Logger.Info("revoked a credential of a node", "node", c.Node, "kind", c.Kind, "name", c.Name, "reason", why)
		m.report(false, c)
	}
	return errors.Join(err, m.o.Store.SaveNodeCredential(c))
}

func (m *Manager) report(issued bool, c protocol.NodeCredential) {
	if m.o.OnCredential != nil {
		m.o.OnCredential(issued, c)
	}
}

func toolEnv(c protocol.NodeCredential) []string {
	return []string{"KAJI_CREDENTIAL_NAME=" + c.Name, "KAJI_NODE_NAME=" + c.NodeName, "KAJI_EXPIRES_AT=" + strconv.FormatInt(c.ExpiresAt.Unix(), 10)}
}

func randomID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// issue records a credential, has make create it and gives it up again when that fails.
func (m *Manager) issue(ctx context.Context, c protocol.NodeCredential, create func(ctx context.Context, c protocol.NodeCredential) error) (protocol.NodeCredential, error) {
	now := time.Now().UTC()
	c.ID, c.IssuedAt, c.ExpiresAt = randomID(), now, now.Add(protocol.NodeCredentialTTL)
	if err := m.o.Store.SaveNodeCredential(c); err != nil {
		return c, err
	}
	issueCtx, cancel := context.WithTimeout(ctx, issueTimeout)
	defer cancel()
	err := create(issueCtx, c)
	if err == nil {
		m.o.Logger.Info("issued a credential to a node", "node", c.Node, "kind", c.Kind, "name", c.Name, "scope", c.Scope)
		m.report(true, c)
		return c, nil
	}
	// The answer may only have been lost. When it cannot be taken back now either, the record stays and a later round does it.
	if m.end(ctx, c) == nil {
		return c, errors.Join(err, m.o.Store.DeleteNodeCredential(c.ID))
	}
	c.ExpiresAt, c.Error = now, err.Error()
	return c, errors.Join(err, m.o.Store.SaveNodeCredential(c))
}

// tooOften reports whether a node got a credential of this kind so often that another one would get around its limit.
func (m *Manager) tooOften(node, kind, scope string, limit float64) (bool, error) {
	list, err := m.o.Store.ListNodeCredentials()
	n := 0
	for _, c := range list {
		if c.Node == node && c.Kind == kind && c.Scope == scope && c.LimitUSD == limit && c.InstalledAt != nil && time.Since(c.IssuedAt) < protocol.NodeCredentialRenew {
			n++
		}
	}
	return n >= maxIssues, err
}

func (m *Manager) clear(ctx context.Context, host string) {
	ctx, cancel := context.WithTimeout(ctx, clearTimeout)
	defer cancel()
	if err := m.o.Hosts.Call(ctx, host, protocol.MsgNodeCredentialsClearReq, protocol.NodeClearRequest{Issuer: m.o.Self}, nil); err != nil {
		m.o.Logger.Info("a node keeps the files of credentials that no longer work", "host", host, "error", err)
	}
}

// Release makes a node that is about to be removed delete what it was given, if it can be reached. Its credentials are revoked in the next round either way.
func (m *Manager) Release(ctx context.Context, host string) {
	hosts, err := m.o.Hosts.List()
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ID == host })
	if err != nil || i < 0 || hosts[i].Status != "online" || hosts[i].ServerID == "" || !m.o.Hosts.Supports(host) {
		return
	}
	if list, err := m.live(hosts[i].ServerID); err == nil && len(list) > 0 {
		m.clear(ctx, host)
	}
}

// Prepare gives a node access to a repository before work for it goes there.
func (m *Manager) Prepare(ctx context.Context, host, address string) error {
	repo := cloud.SpelledRepo(address)
	if s, err := m.settings(); err != nil || m.o.Paused != nil && m.o.Paused() || !s.Enabled || !s.DeployKeys || repo == "" || strings.HasPrefix(host, cloudPrefix) {
		return err
	}
	hosts, err := m.o.Hosts.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ID == host })
	if i < 0 || hosts[i].ServerID == "" {
		return nil
	}
	n := m.node(hosts[i].ServerID)
	n.busy.Lock()
	defer n.busy.Unlock()
	return m.provide(ctx, n, hosts[i], repo)
}

func addRepo(list []string, repo string) []string {
	if repo == "" || hasRepo(list, repo) {
		return list
	}
	return append(list, repo)
}

func hasRepo(list []string, repo string) bool {
	return slices.ContainsFunc(list, func(r string) bool { return strings.EqualFold(r, repo) })
}

// Private reports whether nobody between two computers can read what goes over a link to address.
func Private(address string) bool {
	if strings.HasPrefix(address, "ssh://") || anytls.IsURI(address) {
		return true
	}
	u, err := url.Parse(address)
	if err != nil {
		return false
	}
	if u.Scheme == "wss" || strings.EqualFold(u.Hostname(), "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err == nil && (ip.Unmap().IsLoopback() || tailscaleV4.Contains(ip.Unmap()) || tailscaleV6.Contains(ip))
}

var (
	tailscaleV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailscaleV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// provide gives a node what it lacks, and access to one more repository. The caller holds n.busy.
func (m *Manager) provide(ctx context.Context, n *nodeState, h protocol.ConnectedHost, repo string) (err error) {
	key := nodeKey(h)
	n.unreached = false
	st := protocol.NodeCredentialState{Node: key, Name: h.Name}
	var problems []error
	lacks := func(what string, err error) {
		st.Missing = append(st.Missing, what+": "+err.Error())
		problems = append(problems, fmt.Errorf("%s: %w", what, err))
	}
	defer func() {
		st.CheckedAt = time.Now().UTC()
		m.mu.Lock()
		n.state = st
		m.mu.Unlock()
	}()
	// It may have been removed since the caller listed it.
	hosts, err := m.o.Hosts.List()
	if err != nil || !slices.ContainsFunc(hosts, func(o protocol.ConnectedHost) bool { return o.ID == h.ID && nodeKey(o) == key }) {
		return err
	}
	s, err := m.settings()
	if err != nil {
		return err
	}
	if s.Automatic && m.o.Account != nil {
		accountCtx, cancel := context.WithTimeout(ctx, issueTimeout)
		err := m.o.Account(accountCtx)
		cancel()
		if err != nil {
			// Not everybody uses EveryAPI, so nothing is installed for it either, and this is no problem to warn of.
			st.Missing = append(st.Missing, "EveryAPI: the control computer cannot issue a token: "+err.Error())
			return nil
		}
	}
	switch {
	case !m.o.Hosts.Supports(h.ID):
		lacks("credentials", errors.New("its Kaji is too old to take them: update it there first"))
		return errors.Join(problems...)
	case !Private(h.URL):
		lacks("credentials", errors.New("the link to it is not encrypted: connect it over SSH, wss:// or Tailscale"))
		return errors.Join(problems...)
	}
	isCloud := strings.HasPrefix(key, cloudPrefix)
	list, err := m.live(key)
	if err != nil {
		return err
	}
	req := protocol.NodePrepareRequest{Issuer: m.o.Self, EveryAPI: !isCloud && s.QuotaUSD != 0, Agents: s.InstallAgents}
	// Before work goes to a repository nobody waits for that.
	req.Verify = req.EveryAPI && repo == ""
	if !isCloud && s.DeployKeys {
		for _, r := range s.Repos {
			req.Repos = addRepo(req.Repos, r)
		}
		req.Repos = addRepo(req.Repos, repo)
		for _, c := range list {
			if c.Kind == protocol.NodeCredentialGitHub {
				req.Repos = addRepo(req.Repos, c.Scope)
			}
		}
	}
	call := func(msgType string, req, out any) error {
		ctx, cancel := context.WithTimeout(ctx, nodeTimeout)
		defer cancel()
		err := m.o.Hosts.Call(ctx, h.ID, msgType, req, out)
		n.unreached = errors.Is(err, ErrUnreachable)
		return err
	}
	var have protocol.NodePrepareResponse
	if err := call(protocol.MsgNodeCredentialsPrepareReq, req, &have); err != nil {
		lacks("credentials", err)
		return errors.Join(problems...)
	}
	st.Missing, st.Ready = append(st.Missing, have.Missing...), have.Ready
	if have.OwnEveryAPI && !isCloud {
		st.Own = append(st.Own, protocol.NodeCredentialEveryAPI)
	}
	if have.OwnGitHub && !isCloud {
		st.Own = append(st.Own, protocol.NodeCredentialGitHub)
	}
	if !isCloud && s.DeployKeys && !have.OwnGitHub {
		// Only what both have: a node does not get access by naming a repository.
		asked := len(req.Repos)
		mine := m.o.Projects(ctx)
		for _, p := range have.Projects {
			if r := cloud.GitHubRepo(p); r != "" && slices.ContainsFunc(mine, func(o string) bool { return cloud.GitHubRepo(o) == r }) {
				req.Repos = addRepo(req.Repos, cloud.SpelledRepo(p))
			}
		}
		if len(req.Repos) > asked {
			req.EveryAPI, req.Verify = false, false
			if err := call(protocol.MsgNodeCredentialsPrepareReq, req, &have); err != nil {
				lacks("credentials", err)
				return errors.Join(problems...)
			}
		}
	}

	install := protocol.NodeInstallRequest{Issuer: m.o.Self}
	var fresh []protocol.NodeCredential
	var secrets []string
	of := func(kind, scope string) (out []protocol.NodeCredential) {
		for _, c := range list {
			if c.Kind == kind && strings.EqualFold(c.Scope, scope) {
				out = append(out, c)
			}
		}
		return out
	}
	base := protocol.NodeCredential{Node: key, NodeName: h.Name}
	title := "kaji-node-" + strings.TrimPrefix(key, "kaji-")
	// fits reports whether a credential has the limit of the settings, or one that watchQuotas is about to take off: the node keeps its key then.
	fits := func(c protocol.NodeCredential, limit float64) bool {
		return c.LimitUSD == limit || m.o.Quotas != nil && limit == protocol.UnlimitedEveryAPIQuotaUSD && c.LimitUSD > 0
	}
	// current returns whether the node has a credential that needs no renewal.
	current := func(has bool, kind, scope string, limit float64) bool {
		return has && slices.ContainsFunc(of(kind, scope), func(c protocol.NodeCredential) bool {
			return !c.Replaced && c.InstalledAt != nil && fits(c, limit) && time.Since(c.IssuedAt) < protocol.NodeCredentialRenew
		})
	}
	renew := func(what string, c protocol.NodeCredential, create func(context.Context, protocol.NodeCredential) error) {
		often, err := m.tooOften(key, c.Kind, c.Scope, c.LimitUSD)
		if err == nil && often {
			err = fmt.Errorf("it got %d within 30 days already, more would get around its limit", maxIssues)
		}
		if err == nil {
			c.Name = title + "-" + randomID()
			c, err = m.issue(ctx, c, create)
		}
		if err != nil {
			lacks(what, err)
			return
		}
		fresh = append(fresh, c)
	}
	if !isCloud && s.QuotaUSD != 0 && !have.OwnEveryAPI && !current(have.HasEveryAPI, protocol.NodeCredentialEveryAPI, "", s.QuotaUSD) {
		var restore *cloud.Token
		var lostErr error
		if m.o.Quotas != nil && !have.HasEveryAPI && current(true, protocol.NodeCredentialEveryAPI, "", s.QuotaUSD) {
			i := slices.IndexFunc(list, func(c protocol.NodeCredential) bool {
				return c.Kind == protocol.NodeCredentialEveryAPI && !c.Replaced && c.InstalledAt != nil && fits(c, s.QuotaUSD)
			})
			restore, lostErr = m.lost(ctx, list[i])
		}
		if lostErr != nil {
			lacks("EveryAPI", lostErr)
		} else if restore != nil {
			install.EveryAPI, secrets = &protocol.NodeEveryAPIKey{Gateway: restore.Gateway, Key: restore.Key}, append(secrets, restore.Key)
		} else if m.o.Tokens == nil {
			lacks("EveryAPI", errors.New("this daemon has no account"))
		} else {
			c := base
			c.Kind, c.LimitUSD = protocol.NodeCredentialEveryAPI, s.QuotaUSD
			renew("EveryAPI", c, func(ctx context.Context, c protocol.NodeCredential) error {
				token, err := m.o.Tokens.IssueFor(ctx, c.Name, "", c.LimitUSD, protocol.NodeCredentialTTL)
				if err == nil {
					install.EveryAPI, secrets = &protocol.NodeEveryAPIKey{Gateway: token.Gateway, Key: token.Key}, append(secrets, token.Key)
				}
				return err
			})
		}
	}
	for _, t := range s.Tools {
		if current(slices.Contains(have.HasFiles, t.File), protocol.NodeCredentialTool, t.Name, 0) {
			continue
		}
		c := base
		c.Kind, c.Scope = protocol.NodeCredentialTool, t.Name
		renew(t.Name, c, func(ctx context.Context, c protocol.NodeCredential) error {
			out, err := m.o.RunTool(ctx, t.Issue, toolEnv(c))
			if err == nil && strings.TrimSpace(out) == "" {
				err = errors.New("its issue command printed nothing")
			}
			if err == nil {
				install.Files, secrets = append(install.Files, protocol.NodeFile{Path: t.File, Content: out}), append(secrets, strings.TrimSpace(out))
			}
			return err
		})
	}
	if !isCloud && s.DeployKeys && !have.OwnGitHub {
		for _, r := range req.Repos {
			old := of(protocol.NodeCredentialGitHub, strings.ToLower(r))
			if len(old) > 0 && old[0].InstalledAt != nil && hasRepo(have.HasRepos, r) {
				// GitHub ends no deploy key by itself. This one lasts as long as the node shows up.
				if c := old[0]; time.Until(c.ExpiresAt) < protocol.NodeCredentialTTL-24*time.Hour {
					c.ExpiresAt = time.Now().UTC().Add(protocol.NodeCredentialTTL)
					err = errors.Join(err, m.o.Store.SaveNodeCredential(c))
				}
				continue
			}
			if m.o.DeployKeys == nil {
				lacks("GitHub", errors.New("this daemon has no account"))
				break
			}
			// An earlier key has the same title, so it ends before the next one comes.
			stale := false
			for _, c := range old {
				if e := m.revoke(ctx, c, "the node has another key"); e != nil {
					lacks(r, e)
					stale = true
				}
			}
			if stale {
				continue
			}
			c := base
			c.Kind, c.Scope, c.Name = protocol.NodeCredentialGitHub, strings.ToLower(r), title
			c, e := m.issue(ctx, c, func(ctx context.Context, c protocol.NodeCredential) error {
				if have.Keys[r] == "" {
					return errors.New("the node made no key")
				}
				if err := m.o.DeployKeys.RemoveKey(ctx, c.Scope, c.Name); err != nil {
					return err
				}
				return m.o.DeployKeys.AddKey(ctx, c.Scope, c.Name, have.Keys[r])
			})
			if e != nil {
				lacks(r, e)
				continue
			}
			fresh, install.Repos = append(fresh, c), append(install.Repos, r)
		}
	}
	if have.OwnGitHub {
		for _, c := range list {
			if c.Kind == protocol.NodeCredentialGitHub {
				err = errors.Join(err, m.revoke(ctx, c, "the node has access of its own"))
			}
		}
	}
	if len(fresh) == 0 && install.EveryAPI == nil {
		return errors.Join(append(problems, err)...)
	}
	if e := call(protocol.MsgNodeCredentialsInstallReq, install, nil); e != nil {
		text := e.Error()
		for _, secret := range secrets {
			text = strings.ReplaceAll(text, secret, "[secret]")
		}
		lacks("credentials", errors.New(text))
		for _, c := range fresh {
			err = errors.Join(err, m.revoke(context.WithoutCancel(ctx), c, "the node did not take it"))
		}
		return errors.Join(append(problems, err)...)
	}
	now := time.Now().UTC()
	for _, c := range fresh {
		c.InstalledAt = &now
		err = errors.Join(err, m.o.Store.SaveNodeCredential(c))
		if c.Kind == protocol.NodeCredentialGitHub {
			continue
		}
		for _, old := range of(c.Kind, c.Scope) {
			has := have.HasEveryAPI
			if c.Kind == protocol.NodeCredentialTool {
				has = slices.ContainsFunc(s.Tools, func(t protocol.NodeToolCredential) bool {
					return t.Name == c.Scope && slices.Contains(have.HasFiles, t.File)
				})
			}
			if has && old.InstalledAt != nil {
				// What runs with it goes on until it expires.
				old.Replaced = true
				err = errors.Join(err, m.o.Store.SaveNodeCredential(old))
			} else {
				err = errors.Join(err, m.revoke(ctx, old, "the node no longer had it"))
			}
		}
	}
	if install.EveryAPI != nil && repo == "" {
		// A token on its disk is no proof that the node can work with it.
		var now protocol.NodePrepareResponse
		if e := call(protocol.MsgNodeCredentialsPrepareReq, protocol.NodePrepareRequest{Issuer: m.o.Self, Verify: true}, &now); e != nil {
			lacks("credentials", e)
		} else {
			// The first look was at the key that this one replaces.
			st.Missing = slices.DeleteFunc(st.Missing, func(text string) bool { return strings.HasPrefix(text, noSessions) })
			st.Missing, st.Ready = append(st.Missing, now.Missing...), now.Ready
			m.o.Logger.Info("a node has its EveryAPI token", "host", h.Name, "ready", now.Ready, "missing", now.Missing)
		}
	}
	return errors.Join(append(problems, err)...)
}

// List returns the record and what the last look at each node found.
func (m *Manager) List() (protocol.NodeCredentialList, error) {
	out := protocol.NodeCredentialList{Nodes: []protocol.NodeCredentialState{}, Credentials: []protocol.NodeCredential{}}
	s, err := m.settings()
	if err != nil {
		return out, err
	}
	out.Enabled, out.Automatic = s.Enabled, s.Automatic
	list, err := m.o.Store.ListNodeCredentials()
	out.Credentials = append(out.Credentials, list...)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.nodes {
		if !n.state.CheckedAt.IsZero() {
			out.Nodes = append(out.Nodes, n.state)
		}
	}
	slices.SortFunc(out.Nodes, func(a, b protocol.NodeCredentialState) int { return strings.Compare(a.Name+a.Node, b.Name+b.Node) })
	return out, err
}

// CloudIssued and CloudRevoked keep what the manager of cloud nodes does in the same record. It is written before the credential exists.
func (m *Manager) CloudIssued(c protocol.NodeCredential) error {
	m.ledger.Lock()
	defer m.ledger.Unlock()
	list, err := m.live(c.Node)
	if err != nil || slices.ContainsFunc(list, func(o protocol.NodeCredential) bool { return o.Kind == c.Kind && o.Scope == c.Scope }) {
		return err
	}
	c.ID, c.IssuedAt = randomID(), time.Now().UTC()
	return m.o.Store.SaveNodeCredential(c)
}

func (m *Manager) CloudRevoked(node, kind, scope string) error {
	m.ledger.Lock()
	defer m.ledger.Unlock()
	list, err := m.live(node)
	for _, c := range list {
		if c.Kind == kind && c.Scope == scope {
			now := time.Now().UTC()
			c.RevokedAt, c.Reason, c.Error = &now, "the cloud node ends", ""
			err = errors.Join(err, m.o.Store.SaveNodeCredential(c))
		}
	}
	return err
}
