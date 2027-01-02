//go:build !js

package nodecreds

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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
	// ghTokenRenew is how long before its 1-hour expiry a GitHub App token is replaced.
	ghTokenRenew = 30 * time.Minute
	// ghAccessCheck is how often GitHub is asked whether the app's permissions or installations changed.
	ghAccessCheck = 5 * time.Minute
	// ghRetryInterval is how soon a node retries after a failed GitHub App token issue.
	ghRetryInterval = 5 * time.Minute
	// ownersAgain is how long the GitHub App's installed owners are cached.
	ownersAgain = 5 * time.Minute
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
	Account      func(ctx context.Context) error
	DeployKeys   cloud.DeployKeys
	GitHubTokens cloud.GitHubTokens
	// GitIdentity returns the global git user.name and user.email of this computer for nodes that have none; it may be nil.
	GitIdentity func(ctx context.Context) (name, email string)
	// PoolProjects lists cloud_pool.projects so joining hosts can also receive GitHub App tokens for them; it may be nil.
	PoolProjects func() []string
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
	// OnReduced hears that a node can no longer change something in a repository that it could, with the permissions of GitHub it lost; it may be nil.
	OnReduced func(c protocol.NodeCredential, lost []string)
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

	ownersMu sync.Mutex
	owners   []string
	ownersOf protocol.CloudGitHubApp
	ownersAt time.Time
}

type nodeState struct {
	// busy is held while credentials of the node are issued or revoked, so that none is issued after the node's were revoked.
	busy  sync.Mutex
	next  time.Time
	state protocol.NodeCredentialState
	// unreached is whether the last provide got no answer from the node, and retryShort whether a GitHub App token needs a quicker retry. Only the holder of busy uses these and the GitHub App token fields below.
	unreached     bool
	retryShort    bool
	gitHub        cloud.GitHubToken
	gitHubFor     string
	gitHubApp     protocol.CloudGitHubApp
	gitHubChecked time.Time
	gitHubPushSet string
	tokenRepo     string
	extraRepos    []string
	reads         map[string]cloud.GitHubToken
	ownGH         bool
	// owners are the tokens of further owners, beside the one that gh is signed in with. ownersFor has the repositories that each was looked up for and ownersChecked when. remembered is whether the record was read for those from before a restart.
	owners        map[string]cloud.GitHubToken
	ownersFor     map[string]string
	ownersChecked map[string]time.Time
	remembered    bool
	// could is what the node was able to change in each repository, and told what of it was reported as lost.
	could map[string][]string
	told  map[string]string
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

// settings are those in force. Without a choice of the user's a node gets EveryAPI and (when a GitHub App is configured) GitHub App tokens, and nothing that issues personal deploy keys or other tools. Whoever turned it off before there was a default keeps it off.
// Note: see .agents/notes/implemented/bug-fix/2026-12-30-a-host-that-joins-gets-everyapi-by-itself.md and .agents/notes/implemented/feature/2026-12-30-every-host-gets-github-app-tokens.md.
func (m *Manager) settings() (protocol.NodeCredentials, error) {
	s := m.o.Settings()
	if s.GitHubOff {
		s.DeployKeys = false
		s.GitHubApp = protocol.CloudGitHubApp{}
		s.ReadRepos = nil
	}
	if !s.Automatic {
		return s, nil
	}
	s.DeployKeys, s.Tools = false, nil
	list, err := m.o.Store.ListNodeCredentials()
	if err != nil {
		return s, err
	}
	hasGitHubApp := s.GitHubApp.ID != 0 && m.o.GitHubTokens != nil
	if (s.QuotaUSD == 0 && !hasGitHubApp) || slices.ContainsFunc(list, func(c protocol.NodeCredential) bool { return c.Reason == turnedOff }) {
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
	if m.o.Node != nil {
		if err := m.o.Node.EndReadTokens(m.ctx); err != nil {
			m.o.Logger.Warn("delete the expired read-only tokens of this computer", "error", err)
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
				} else if n.retryShort {
					wait = ghRetryInterval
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
		c.Kind == protocol.NodeCredentialGitHubToken && (s.GitHubOff || s.GitHubApp.ID == 0),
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
	var removed []*nodeState
	m.mu.Lock()
	for key, n := range m.nodes {
		if !slices.Contains(here, key) {
			// One that comes back is new.
			n.next, n.state = time.Time{}, protocol.NodeCredentialState{}
			removed = append(removed, n)
		} else if online[key] == "" {
			// Check immediately when an offline host reconnects.
			n.next = time.Time{}
		}
	}
	m.mu.Unlock()
	for _, n := range removed {
		if n.busy.TryLock() {
			n.tokenRepo, n.extraRepos, n.ownGH, n.could, n.told = "", nil, false, nil, nil
			n.busy.Unlock()
		}
	}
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
		// The token of an expired record is over by itself, and the host may have a newer one for other repositories.
		if !strings.HasPrefix(c.Node, cloudPrefix) && m.o.GitHubTokens != nil && time.Now().Before(c.ExpiresAt) {
			n := m.node(c.Node)
			var err error
			if n.gitHub.Value != "" && (len(n.gitHub.Repos) == 0 || hasRepo(n.gitHub.Repos, c.Scope) || c.Scope == n.gitHub.Login) {
				err = errors.Join(err, m.o.GitHubTokens.RevokeToken(ctx, n.gitHub.Value))
				n.gitHub, n.gitHubFor, n.gitHubPushSet = cloud.GitHubToken{}, "", ""
			}
			for owner, t := range n.owners {
				if hasRepo(t.Repos, c.Scope) {
					err = errors.Join(err, m.o.GitHubTokens.RevokeToken(ctx, t.Value))
					delete(n.owners, owner)
				}
			}
			for owner, rt := range n.reads {
				if rt.Value != "" && hasRepo(rt.Repos, c.Scope) {
					err = errors.Join(err, m.o.GitHubTokens.RevokeToken(ctx, rt.Value))
					delete(n.reads, owner)
				}
			}
			if err != nil {
				m.o.Logger.Warn("a GitHub token of a node ends by itself", "node", c.Node, "scope", c.Scope, "error", err)
			}
		}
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
		m.ledger.Lock()
		defer m.ledger.Unlock()
		if list, lerr := m.o.Store.ListNodeCredentials(); lerr == nil {
			for _, cur := range list {
				if cur.ID == c.ID && !cur.Live() {
					return nil
				}
			}
		}
		c.Error = err.Error()
		return errors.Join(err, m.o.Store.SaveNodeCredential(c))
	}
	return m.revoked(c, why)
}

// revoked records that a credential ended.
func (m *Manager) revoked(c protocol.NodeCredential, why string) error {
	m.ledger.Lock()
	defer m.ledger.Unlock()
	if list, lerr := m.o.Store.ListNodeCredentials(); lerr == nil {
		for _, cur := range list {
			if cur.ID == c.ID && !cur.Live() {
				return nil
			}
		}
	}
	now := time.Now().UTC()
	c.RevokedAt, c.Reason, c.Error = &now, why, ""
	m.o.Logger.Info("revoked a credential of a node", "node", c.Node, "kind", c.Kind, "name", c.Name, "reason", why)
	m.report(false, c)
	return m.o.Store.SaveNodeCredential(c)
}

// hadGitHub reports whether a node was given a GitHub token in the last hour, whose files may still be there although it was revoked.
func (m *Manager) hadGitHub(node string) (bool, error) {
	list, err := m.o.Store.ListNodeCredentials()
	return slices.ContainsFunc(list, func(c protocol.NodeCredential) bool {
		return c.Node == node && c.Kind == protocol.NodeCredentialGitHubToken && time.Now().Before(c.ExpiresAt)
	}), err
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

// AppOwners lists the accounts that the configured GitHub App is installed on.
func (m *Manager) AppOwners(ctx context.Context) []string {
	s, err := m.settings()
	if err != nil || !s.Enabled || s.GitHubOff || s.GitHubApp.ID == 0 || m.o.GitHubTokens == nil {
		return nil
	}
	m.ownersMu.Lock()
	defer m.ownersMu.Unlock()
	if m.ownersOf == s.GitHubApp && time.Since(m.ownersAt) < ownersAgain {
		return m.owners
	}
	ctx, cancel := context.WithTimeout(ctx, issueTimeout)
	defer cancel()
	owners, err := m.o.GitHubTokens.Owners(ctx, s.GitHubApp)
	if err != nil {
		m.o.Logger.Warn("the installations of the GitHub App could not be listed", "error", err)
		if m.ownersOf == s.GitHubApp {
			return m.owners
		}
		return nil
	}
	m.owners, m.ownersOf, m.ownersAt = owners, s.GitHubApp, time.Now()
	return owners
}

// AcceptsRepos reports whether host is a connected non-cloud host that can be given repository access by this manager.
func (m *Manager) AcceptsRepos(host string) bool {
	if host == "" || strings.HasPrefix(host, cloudPrefix) || m.o.Paused != nil && m.o.Paused() {
		return false
	}
	s, err := m.settings()
	if err != nil || !s.Enabled || (!s.DeployKeys && (s.GitHubOff || s.GitHubApp.ID == 0 || m.o.GitHubTokens == nil)) {
		return false
	}
	hosts, err := m.o.Hosts.List()
	if err != nil {
		return false
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ID == host })
	return i >= 0 && hosts[i].ServerID != "" && hosts[i].ServerID != m.o.Self && !hosts[i].Disabled
}

// Prepare gives a node access to a repository before work for it goes there.
func (m *Manager) Prepare(ctx context.Context, host, address string) error {
	repo := cloud.SpelledRepo(address)
	s, err := m.settings()
	hasApp := !s.GitHubOff && s.GitHubApp.ID != 0 && m.o.GitHubTokens != nil
	if err != nil || m.o.Paused != nil && m.o.Paused() || !s.Enabled || (!s.DeployKeys && !hasApp) || repo == "" || strings.HasPrefix(host, cloudPrefix) {
		return err
	}
	hosts, err := m.o.Hosts.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ID == host })
	if i < 0 || hosts[i].ServerID == "" || hosts[i].ServerID == m.o.Self {
		return nil
	}
	n := m.node(hosts[i].ServerID)
	n.busy.Lock()
	defer n.busy.Unlock()
	low := strings.ToLower(repo)
	if !s.DeployKeys && hasApp && !n.ownGH && n.gitHubApp == s.GitHubApp && n.opens(low) {
		return nil
	}
	n.tokenRepo = repo
	n.extraRepos = addRepo(n.extraRepos, repo)
	return m.provide(ctx, n, hosts[i], repo)
}

// OpenRepos gives a connected host access to repositories named by work sent to it.
func (m *Manager) OpenRepos(ctx context.Context, host string, repos []string) error {
	if len(repos) == 0 || !m.AcceptsRepos(host) {
		return nil
	}
	hosts, err := m.o.Hosts.List()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ID == host })
	if i < 0 || hosts[i].ServerID == "" || hosts[i].ServerID == m.o.Self {
		return nil
	}
	n := m.node(hosts[i].ServerID)
	n.busy.Lock()
	defer n.busy.Unlock()
	var first string
	for _, r := range repos {
		if spelled := cloud.SpelledRepo(r); spelled != "" {
			if first == "" {
				first = spelled
			}
			n.extraRepos = addRepo(n.extraRepos, spelled)
		}
	}
	if first == "" {
		return nil
	}
	n.tokenRepo = first
	return m.provide(ctx, n, hosts[i], first)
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

func sameGitHubAccess(a, b cloud.GitHubAccess) bool {
	if a.Installation != b.Installation || a.Login != b.Login || !reflect.DeepEqual(a.Permissions, b.Permissions) {
		return false
	}
	ar, br := slices.Clone(a.Repos), slices.Clone(b.Repos)
	slices.Sort(ar)
	slices.Sort(br)
	return slices.Equal(ar, br)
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
	n.unreached, n.retryShort = false, false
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
	isCloud := strings.HasPrefix(key, cloudPrefix)
	useEveryAPI := !isCloud && s.QuotaUSD != 0
	useGitHubApp := !isCloud && !s.GitHubOff && s.GitHubApp.ID != 0 && m.o.GitHubTokens != nil
	if s.Automatic && useEveryAPI && m.o.Account != nil {
		accountCtx, cancel := context.WithTimeout(ctx, issueTimeout)
		accountErr := m.o.Account(accountCtx)
		cancel()
		if accountErr != nil {
			// Not everybody uses EveryAPI, so nothing is installed for it either, and this is no problem to warn of.
			st.Missing = append(st.Missing, "EveryAPI: the control computer cannot issue a token: "+accountErr.Error())
			useEveryAPI = false
			if !useGitHubApp {
				// Where GitHub was just turned off, the node still has to end its read-only tokens.
				if had, err := m.hadGitHub(key); err != nil || !had {
					return err
				}
			}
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
	list, err := m.live(key)
	if err != nil {
		return err
	}
	req := protocol.NodePrepareRequest{Issuer: m.o.Self, EveryAPI: useEveryAPI, Agents: s.InstallAgents, GitHubApp: useGitHubApp}
	// Before work goes to a repository nobody waits for that.
	req.Verify = req.EveryAPI && repo == ""
	if !isCloud && s.DeployKeys {
		// With a GitHub App a host keeps the keys that it has, and gets tokens for everything else: GitHub mails the owner of a repository for each key that is added.
		if !useGitHubApp {
			for _, r := range s.Repos {
				req.Repos = addRepo(req.Repos, r)
			}
			req.Repos = addRepo(req.Repos, repo)
		}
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
	if (have.OwnGitHub || have.OwnGH) && !isCloud {
		st.Own = append(st.Own, protocol.NodeCredentialGitHub)
	}
	var mine []string
	if !isCloud && (s.DeployKeys && !have.OwnGitHub || useGitHubApp) {
		mine = m.o.Projects(ctx)
	}
	if !isCloud && s.DeployKeys && !useGitHubApp && !have.OwnGitHub {
		// Only what both have: a node does not get access by naming a repository.
		asked := len(req.Repos)
		for _, p := range have.Projects {
			if r := cloud.GitHubRepo(p); r != "" && slices.ContainsFunc(mine, func(o string) bool { return cloud.GitHubRepo(o) == r }) {
				req.Repos = addRepo(req.Repos, cloud.SpelledRepo(p))
			}
		}
		if len(req.Repos) > asked {
			req.EveryAPI, req.Verify, req.GitHubApp = false, false, false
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
	if useEveryAPI && !have.OwnEveryAPI && !current(have.HasEveryAPI, protocol.NodeCredentialEveryAPI, "", s.QuotaUSD) {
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
			if stale || useGitHubApp {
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

	var pendingGH *cloud.GitHubToken
	var pendingGHFor, pendingGHPushSet string
	var pendingReads map[string]cloud.GitHubToken
	pendingOwners := map[string]cloud.GitHubToken{}
	var ownersWanted map[string][]string
	var appRepos []string
	byOwner := map[string][]string{}
	if useGitHubApp {
		switch {
		case !have.SupportsGitHubToken:
			lacks("GitHub", errors.New("its Kaji is too old to take a GitHub App token: update it there first"))
		case have.OwnGH:
			n.ownGH = true
			for _, c := range list {
				if c.Kind == protocol.NodeCredentialGitHubToken {
					err = errors.Join(err, m.revoke(ctx, c, "the node has access of its own"))
				}
			}
		default:
			n.ownGH = false
			var deployRepos []string
			if s.DeployKeys && !have.OwnGitHub {
				for _, r := range have.HasRepos {
					deployRepos = addRepo(deployRepos, r)
				}
				for _, r := range install.Repos {
					deployRepos = addRepo(deployRepos, r)
				}
			}
			if have.SupportsOwnerTokens {
				n.rememberOwners(list, s.ReadRepos, have.HasOwnerTokens)
			}
			var spelled map[string]string
			appRepos, spelled = m.gitHubAppRepos(repo, n, s, have.Projects, mine)
			if have.SupportsOwnerTokens {
				appRepos = n.keepOwner(appRepos, have.HasOwnerTokens)
			}
			sortedApp := slices.Clone(appRepos)
			slices.Sort(sortedApp)
			wanted := strings.Join(sortedApp, " ")
			pushKey := func(tok cloud.GitHubToken) (push []string, keyStr string) {
				for _, r := range tok.Repos {
					if !tok.Pushes(r) || hasRepo(deployRepos, r) {
						continue
					}
					push = append(push, r)
					if sp := spelled[r]; sp != "" && sp != r && !slices.Contains(push, sp) {
						push = append(push, sp)
					}
					for _, sp := range tok.Spelled {
						if sp != r && strings.EqualFold(sp, r) && cloud.GitHubRepo(sp) == r && !slices.Contains(push, sp) {
							push = append(push, sp)
						}
					}
				}
				slices.Sort(push)
				return push, strings.Join(push, " ")
			}
			_, curPushKey := pushKey(n.gitHub)
			primaryMissing := len(appRepos) > 0 && len(n.gitHub.Repos) > 0 && !hasRepo(n.gitHub.Repos, appRepos[0]) && (repo != "" || n.gitHubFor != wanted)
			due := !have.HasGitHubToken || n.gitHub.Value == "" || n.gitHubApp != s.GitHubApp || n.gitHubFor != wanted || primaryMissing || curPushKey != n.gitHubPushSet || time.Until(n.gitHub.ExpiresAt) <= ghTokenRenew
			if due || time.Since(n.gitHubChecked) >= ghAccessCheck {
				accessCtx, cancel := context.WithTimeout(ctx, issueTimeout)
				access, accessErr := m.o.GitHubTokens.FindAccess(accessCtx, s.GitHubApp, appRepos)
				if accessErr != nil && len(appRepos) > 0 && repo == "" && cloud.IsAppRefusal(accessErr) && strings.Contains(accessErr.Error(), "not installed on") {
					access, accessErr = m.o.GitHubTokens.FindAccess(accessCtx, s.GitHubApp, nil)
				}
				cancel()
				if accessErr != nil {
					if cloud.IsAppRefusal(accessErr) {
						n.gitHub.ExpiresAt = time.Time{}
					} else if !due {
						m.o.Logger.Warn("the access of the GitHub App could not be looked at", "host", h.Name, "error", accessErr)
						n.gitHubChecked = time.Now()
					}
					if !time.Now().Before(n.gitHub.ExpiresAt) {
						lacks("GitHub", accessErr)
						n.retryShort = true
					}
				} else {
					n.gitHubChecked = time.Now()
					needIssue := !have.HasGitHubToken || n.gitHub.Value == "" || n.gitHubApp != s.GitHubApp || curPushKey != n.gitHubPushSet || time.Until(n.gitHub.ExpiresAt) <= ghTokenRenew || !sameGitHubAccess(access, n.gitHub.GitHubAccess)
					weaker := reduced(n.gitHub.GitHubAccess, access, appRepos)
					if len(weaker) > 0 && have.SupportsOwnerTokens && have.HasGitHubToken && n.gitHubApp == s.GitHubApp && time.Until(n.gitHub.ExpiresAt) > keepStronger {
						// It comes when the one before is about to end: the app may have its permission back by then.
						n.retryShort = true
						m.o.Logger.Warn("a node keeps its GitHub App token, as the next one could write less", "host", h.Name, "repos", weaker, "until", n.gitHub.ExpiresAt)
					} else if needIssue {
						tokCtx, cancel := context.WithTimeout(ctx, issueTimeout)
						token, tokErr := m.o.GitHubTokens.IssueToken(tokCtx, s.GitHubApp, access)
						cancel()
						if tokErr != nil {
							if !time.Now().Before(n.gitHub.ExpiresAt) {
								lacks("GitHub", tokErr)
								n.retryShort = true
							}
						} else if !cloud.ValidGitHubToken(token.Value) {
							revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), issueTimeout)
							_ = m.o.GitHubTokens.RevokeToken(revokeCtx, token.Value)
							cancelRevoke()
							lacks("GitHub", errors.New("GitHub answered with a token that cannot be used"))
							n.retryShort = true
						} else {
							pushRepos, pushSet := pushKey(token)
							install.GitHubToken = &protocol.NodeGitHubToken{Login: token.Login, Token: token.Value, PushRepos: pushRepos}
							secrets = append(secrets, token.Value)
							pendingGH = &token
							pendingGHFor, pendingGHPushSet = wanted, pushSet
						}
					} else {
						n.gitHubFor = wanted
					}
				}
			}
			if have.SupportsOwnerTokens {
				signedIn := n.gitHub
				if pendingGH != nil {
					signedIn = *pendingGH
				}
				ownersWanted = n.ownerRepos(signedIn)
				for _, owner := range slices.Sorted(maps.Keys(ownersWanted)) {
					token, tokErr := m.ownerToken(ctx, n, s.GitHubApp, owner, ownersWanted[owner], slices.Contains(have.HasOwnerTokens, owner))
					if tokErr != nil {
						n.retryShort = true
						if !time.Now().Before(n.owners[owner].ExpiresAt) {
							lacks("GitHub "+owner, tokErr)
						}
					}
					if token.Value == "" {
						continue
					}
					push, _ := pushKey(token)
					install.OwnerTokens = append(install.OwnerTokens, protocol.NodeGitHubReadToken{Owner: owner, Token: token.Value, Repos: push})
					secrets, pendingOwners[owner] = append(secrets, token.Value), token
				}
			}
			// Read-only tokens for private dependencies (read_repos).
			if len(s.ReadRepos) > 0 {
				covered := slices.Clone(deployRepos)
				activeTok := n.gitHub
				if pendingGH != nil {
					activeTok = *pendingGH
				}
				for _, r := range activeTok.Repos {
					covered = addRepo(covered, r)
				}
				for owner := range ownersWanted {
					t, ok := pendingOwners[owner]
					if !ok {
						t = n.owners[owner]
					}
					for _, r := range t.Repos {
						if t.Pushes(r) && time.Now().Before(t.ExpiresAt) {
							covered = addRepo(covered, r)
						}
					}
				}
				for _, r := range s.ReadRepos {
					if hasRepo(covered, r) {
						continue
					}
					owner, _, ok := strings.Cut(strings.ToLower(r), "/")
					if ok && !hasRepo(byOwner[owner], r) {
						byOwner[owner] = append(byOwner[owner], r)
					}
				}
				for _, owner := range slices.Sorted(maps.Keys(byOwner)) {
					repos := byOwner[owner]
					haveRead := n.reads[owner]
					if slices.Contains(have.HasReadOwners, owner) && slices.Equal(haveRead.Repos, repos) && time.Until(haveRead.ExpiresAt) > ghTokenRenew {
						continue
					}
					tokCtx, cancel := context.WithTimeout(ctx, issueTimeout)
					rt, rtErr := m.o.GitHubTokens.ReadToken(tokCtx, s.GitHubApp, repos)
					cancel()
					if rtErr == nil && !cloud.ValidGitHubToken(rt.Value) {
						revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), issueTimeout)
						_ = m.o.GitHubTokens.RevokeToken(revokeCtx, rt.Value)
						cancelRevoke()
						rtErr = errors.New("GitHub answered with a read token that cannot be used")
					}
					if rtErr != nil {
						if !time.Now().Before(haveRead.ExpiresAt) {
							lacks("GitHub read "+owner, rtErr)
							n.retryShort = true
						}
						continue
					}
					if pendingReads == nil {
						pendingReads = map[string]cloud.GitHubToken{}
					}
					pendingReads[owner] = rt
					install.ReadTokens = append(install.ReadTokens, protocol.NodeGitHubReadToken{Owner: owner, Token: rt.Value, Repos: repos})
					secrets = append(secrets, rt.Value)
				}
			}
			if !have.HasGitIdentity && m.o.GitIdentity != nil {
				idCtx, cancel := context.WithTimeout(ctx, issueTimeout)
				name, email := m.o.GitIdentity(idCtx)
				cancel()
				if name != "" && email != "" {
					install.GitIdentity = &protocol.NodeGitIdentity{Name: name, Email: email}
				}
			}
		}
	}
	if have.EndsReadTokens {
		for _, owner := range have.HasReadOwners {
			if len(byOwner[owner]) == 0 {
				install.EndReadOwners = append(install.EndReadOwners, owner)
			}
		}
	}
	for _, owner := range have.HasOwnerTokens {
		if len(ownersWanted[owner]) == 0 {
			install.EndOwners = append(install.EndOwners, owner)
		}
	}
	if useGitHubApp && !have.OwnGH {
		// At the end, when it is known which tokens the node took.
		defer func() { st.Missing = append(st.Missing, m.watchAccess(n, base, appRepos)...) }()
	}
	if len(fresh) == 0 && install.EveryAPI == nil && install.GitHubToken == nil && len(install.OwnerTokens) == 0 && len(install.EndOwners) == 0 && len(install.ReadTokens) == 0 && len(install.EndReadOwners) == 0 && install.GitIdentity == nil {
		if useGitHubApp && !have.OwnGH && have.HasGitHubToken && time.Now().Before(n.gitHub.ExpiresAt) {
			st.GitHubReady = true
		}
		return errors.Join(append(problems, err)...)
	}
	if e := call(protocol.MsgNodeCredentialsInstallReq, install, nil); e != nil {
		text := e.Error()
		for _, secret := range secrets {
			text = strings.ReplaceAll(text, secret, "[secret]")
		}
		lacks("credentials", errors.New(text))
		for _, c := range fresh {
			revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), issueTimeout)
			err = errors.Join(err, m.revoke(revokeCtx, c, "the node did not take it"))
			cancelRevoke()
		}
		if pendingGH != nil {
			revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), issueTimeout)
			_ = m.o.GitHubTokens.RevokeToken(revokeCtx, pendingGH.Value)
			cancelRevoke()
		}
		for _, rt := range slices.Concat(slices.Collect(maps.Values(pendingReads)), slices.Collect(maps.Values(pendingOwners))) {
			revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(ctx), issueTimeout)
			_ = m.o.GitHubTokens.RevokeToken(revokeCtx, rt.Value)
			cancelRevoke()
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
	recordGHToken := func(scopes []string, expires time.Time) {
		for _, scope := range scopes {
			scope = strings.ToLower(scope)
			old := of(protocol.NodeCredentialGitHubToken, scope)
			if len(old) > 0 {
				c := old[0]
				c.InstalledAt, c.ExpiresAt = &now, expires
				err = errors.Join(err, m.o.Store.SaveNodeCredential(c))
				continue
			}
			c := base
			c.ID, c.Kind, c.Name, c.Scope = randomID(), protocol.NodeCredentialGitHubToken, title, scope
			c.IssuedAt, c.ExpiresAt, c.InstalledAt = now, expires, &now
			if saveErr := m.o.Store.SaveNodeCredential(c); saveErr != nil {
				err = errors.Join(err, saveErr)
				continue
			}
			list = append(list, c)
			m.report(true, c)
		}
	}
	if pendingGH != nil {
		n.gitHub, n.gitHubFor, n.gitHubApp, n.gitHubPushSet = *pendingGH, pendingGHFor, s.GitHubApp, pendingGHPushSet
		scopes := pendingGH.Repos
		if len(scopes) == 0 {
			scopes = []string{pendingGH.Login}
		}
		recordGHToken(scopes, pendingGH.ExpiresAt)
		m.o.Logger.Info("a node has its GitHub App token", "host", h.Name, "login", pendingGH.Login, "repos", pendingGH.Repos)
	}
	for _, owner := range install.EndOwners {
		// Where gh is signed in for that owner now, a command may still be under way with this one, which ends by itself.
		if t := n.owners[owner]; t.Value != "" && pendingGH == nil {
			if e := m.o.GitHubTokens.RevokeToken(ctx, t.Value); e != nil {
				m.o.Logger.Warn("a GitHub token of a node ends by itself", "node", key, "owner", owner, "error", e)
			}
		}
		delete(n.owners, owner)
	}
	for owner, t := range pendingOwners {
		if n.owners == nil {
			n.owners = map[string]cloud.GitHubToken{}
		}
		n.owners[owner] = t
		recordGHToken(t.Repos, t.ExpiresAt)
		m.o.Logger.Info("a node has its GitHub App token for one more owner", "host", h.Name, "owner", owner, "repos", t.Repos)
	}
	for _, owner := range install.EndReadOwners {
		if rt := n.reads[owner]; rt.Value != "" {
			if e := m.o.GitHubTokens.RevokeToken(ctx, rt.Value); e != nil {
				m.o.Logger.Warn("a read-only token of a node ends by itself", "node", key, "owner", owner, "error", e)
			}
			delete(n.reads, owner)
		}
		for _, c := range list {
			// The token of gh may cover the repository now, and keeps its record.
			if c.Kind == protocol.NodeCredentialGitHubToken && strings.HasPrefix(c.Scope, owner+"/") && !hasRepo(n.gitHub.Repos, c.Scope) && !hasRepo(n.owners[owner].Repos, c.Scope) {
				err = errors.Join(err, m.revoked(c, "the node has no use for it any more"))
			}
		}
	}
	if len(pendingReads) > 0 {
		if n.reads == nil {
			n.reads = map[string]cloud.GitHubToken{}
		}
		for owner, rt := range pendingReads {
			n.reads[owner] = rt
			recordGHToken(rt.Repos, rt.ExpiresAt)
		}
	}
	if useGitHubApp && !have.OwnGH && (have.HasGitHubToken || pendingGH != nil) && time.Now().Before(n.gitHub.ExpiresAt) {
		st.GitHubReady = true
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

// gitHubAppRepos collects candidate repositories (in lower case) for a node's GitHub App token in priority order, returning both the ordered list and a map from lower-case repo to original spelling.
func (m *Manager) gitHubAppRepos(repo string, n *nodeState, s protocol.NodeCredentials, hostProjects, mine []string) (repos []string, spelled map[string]string) {
	spelled = map[string]string{}
	add := func(address string) {
		sp := cloud.SpelledRepo(address)
		low := strings.ToLower(sp)
		if low == "" {
			return
		}
		if _, ok := spelled[low]; !ok {
			spelled[low] = sp
			repos = append(repos, low)
		}
	}
	add(repo)
	add(n.tokenRepo)
	for _, r := range n.extraRepos {
		add(r)
	}
	// Shared projects first so the installation matches what both hosts actively work on.
	for _, p := range hostProjects {
		if r := cloud.GitHubRepo(p); r != "" && slices.ContainsFunc(mine, func(o string) bool { return cloud.GitHubRepo(o) == r }) {
			add(p)
		}
	}
	for _, p := range hostProjects {
		add(p)
	}
	for _, r := range s.Repos {
		add(r)
	}
	if m.o.PoolProjects != nil {
		for _, p := range m.o.PoolProjects() {
			add(p)
		}
	}
	for _, p := range mine {
		add(p)
	}
	return repos, spelled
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
