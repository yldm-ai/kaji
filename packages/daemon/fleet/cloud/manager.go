//go:build !js

package cloud

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

var (
	cloudJSONMarshalOpts   = jsonv1.DefaultOptionsV1()
	cloudJSONUnmarshalOpts = jsonv2.JoinOptions(
		jsonv1.DefaultOptionsV1(),
		jsonv1.ReportErrorsWithLegacySemantics(false),
	)
)

const (
	quoteTTL = 15 * time.Minute
	// maxSetup bounds the setup script of a node.
	maxSetup = 256 << 10

	pollInterval   = 5 * time.Second
	requestTimeout = 5 * time.Minute
	// leaveTimeout bounds the removal of what was made in a zone without machines; Azure takes minutes to delete a resource group.
	leaveTimeout = 15 * time.Minute
	// bootTimeout counts from the request for the machine, also across restarts of the daemon. A healthy one at Google Cloud needs about a minute.
	bootTimeout = 8 * time.Minute
	// answerTimeout is how long a machine with an address may give no answer over SSH.
	answerTimeout = 4 * time.Minute
	// lookTimeout ends one SSH connection to a machine that starts, so that one that hangs is not waited for until bootTimeout. It is longer than readyScript takes.
	lookTimeout = 90 * time.Second
	// bootGrace is what a machine gets at least when the daemon was off meanwhile.
	bootGrace    = 2 * time.Minute
	setupTimeout = 20 * time.Minute
	// toolsTimeout bounds the installation of an image's tools, which takes about 4 minutes, also across restarts of the daemon, and toolsGrace is what is left at least after one.
	toolsTimeout = 12 * time.Minute
	toolsGrace   = 5 * time.Minute
	// toolsSilence is how long that may print nothing. It is longer than any single step of provision.sh may take.
	toolsSilence   = 5 * time.Minute
	tokenTimeout   = 5 * time.Minute
	installTimeout = 10 * time.Minute
	linkTimeout    = 3 * time.Minute
	cloneTimeout   = 10 * time.Minute
	callTimeout    = 30 * time.Second

	// listedAfter is how long a new machine may be missing from the provider's list; until then "not listed" does not mean that there is none.
	listedAfter = 2 * time.Minute

	checkInterval = time.Minute
	// staleCheck is the gap between two answers of a node from which on the gap is no idle time: nobody saw what the node did meanwhile. What it was idle before still counts, since each update of Kaji can take the owner away for longer than this.
	staleCheck = 3 * checkInterval
	// lostInterval is how often the provider is asked about a node that does not answer.
	lostInterval = 5 * time.Minute
	// silencesToTell is after how many of these answers that the machine is there, while the node says nothing, that is an event, and silencesToRestart after how many a node of the pool is stopped and started again. The latter is less than the hour after which its tasks are given up (taskLostAfter in package server), so that they can go on.
	silencesToTell    = 3
	silencesToRestart = 8

	destroyRetry    = 5 * time.Second
	destroyRetryMax = 5 * time.Minute
	// destroyFailures is after how many failed attempts the failure is an event. One attempt can fail for a moment; the next ones go on.
	destroyFailures = 3
)

// Store keeps the nodes.
type Store interface {
	SaveCloudNode(store.CloudNodeRecord) error
	DeleteCloudNode(id string) error
	ListCloudNodes() ([]store.CloudNodeRecord, error)
	// SetCloudRate and ListCloudSpend keep what the nodes cost each account.
	SetCloudRate(node, account string, at time.Time, hourly float64) error
	ListCloudSpend(since time.Time) ([]store.CloudSpend, error)
}

// Secrets seals values that never leave the daemon.
type Secrets interface {
	GetInternal(key string) (string, bool, error)
	SetInternal(key, value string) error
	DeleteInternal(key string) error
}

// Hosts are the daemon's connected hosts, among which placement chooses.
type Hosts interface {
	Add(id, name, url string) error
	Remove(id string) error
	// CloudHosts are the IDs of the hosts that were added for nodes.
	CloudHosts() ([]string, error)
	Call(ctx context.Context, id, msgType string, req, out any) error
}

// Ledger is the record of the credentials of all nodes.
type Ledger interface {
	// CloudIssued is called before a credential is created, and again when that is repeated.
	CloudIssued(c protocol.NodeCredential) error
	CloudRevoked(node, kind, scope string) error
}

// Options are what the manager works with; every field but Tokens, DeployKeys and Ledger is needed.
type Options struct {
	Store   Store
	Secrets Secrets
	Hosts   Hosts
	// Config returns the current configuration of the providers, by their ID.
	Config func() map[string]protocol.CloudProviderConfig
	// Dir holds the SSH keys of the nodes.
	Dir string
	// SalvageDir gets the unsaved work of nodes that are destroyed. Nothing deletes it.
	SalvageDir string
	Open       Opener
	// Installable reports why kaji cannot be installed on a Linux machine of an architecture, before one is paid for.
	Installable func(arch string) error
	// Install puts kaji on a node and starts its daemon as a service.
	Install func(ctx context.Context, t sshtunnel.Target, progress func(string)) error
	// Run runs a shell script on a node.
	Run func(ctx context.Context, t sshtunnel.Target, script string) (string, error)
	// RunLines is Run that also gives line each line the script prints; without it nobody sees them before the end.
	RunLines func(ctx context.Context, t sshtunnel.Target, script string, line func(string)) (string, error)
	// Fetch copies a file of a node to w.
	Fetch func(ctx context.Context, t sshtunnel.Target, path string, w io.Writer) error
	// Tokens gives each node an EveryAPI token of its own; without it nodes get none.
	Tokens Tokens
	// DeployKeys gives each node access to its GitHub repositories while cloud_pool.github_app names no app, and removes the keys that are left.
	DeployKeys DeployKeys
	// GitHubTokens lets nodes read, push, and open and merge pull requests when cloud_pool.github_app names an app; it may be nil.
	GitHubTokens GitHubTokens
	// GitIdentity returns the author of commits on nodes; it may be nil.
	GitIdentity func(ctx context.Context) (name, email string)
	// Ledger keeps the record of what nodes were given; it may be nil.
	Ledger Ledger
	// Pool returns the settings in force.
	Pool func() protocol.CloudPool
	// Project returns the folder of the daemon's project that a node is for: the one that project names, or else the one of a repository. It is "" when there is none for the repository.
	Project  func(project, repo string) (string, error)
	OnChange func()
	// OnEvent hears of each step in the life of a node (the cloud events of package protocol). It can be called with the lock of the manager held and must not call it back; it may be nil.
	OnEvent func(eventType string, c protocol.HookCloud)
	// OnCredential hears that a node got a credential, once it exists, or that it was taken back; it may be nil.
	OnCredential func(issued bool, c protocol.NodeCredential)
	// OnAlert reports that the day's cost of an account of the pool passed cloud_pool.daily_alert_usd.
	OnAlert func(protocol.HookCloud)
	// OnRefused hears that the stored credentials of an account create nothing, because they belong to another account than the configured one. It hears it once until they are replaced or accepted again; it may be nil.
	OnRefused func(ref, title string, err error)
	// PollInterval is how often a node that starts is looked at; 0 is every 5 seconds.
	PollInterval time.Duration
	Logger       *slog.Logger
}

// Manager owns the cloud nodes of a daemon. One goroutine drives each node from its request to the destruction of its machine, and takes up where it was after a restart.
type Manager struct {
	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu     sync.RWMutex
	closed bool
	quotes map[string]quote
	nodes  map[string]*node

	// owners are the accounts that the app ownersOf was installed on at ownersAt.
	ownersMu sync.Mutex
	owners   []string
	ownersOf protocol.CloudGitHubApp
	ownersAt time.Time

	// waiting is the work that asked for a node, with the last time it did. growWaits holds back the accounts in which the pool could not create one.
	waiting   map[string]waitingWork
	growing   bool
	growWaits map[string]growWait
	// typeWaits holds back single machine types that an account refused, by typeKey.
	typeWaits map[string]growWait
	// refusedAs has the accounts whose stored credentials belong to another one, with the error that OnRefused heard.
	refusedAs map[string]string
}

// growWait is why the pool creates nothing in an account until a time.
type growWait struct {
	until time.Time
	why   string
}

type quote struct {
	protocol.CloudQuote
	image     string
	zones     string
	provision string
	setup     string
}

type node struct {
	rec store.CloudNodeRecord // guarded by Manager.mu
	// step is cancelled when the node has to be destroyed, whatever it is doing.
	step context.Context
	stop context.CancelFunc
	// quiet serializes the checks that end in a destruction, since each of them holds and releases the node's work.
	quiet sync.Mutex
	// prepare serializes what is installed for the work of other projects. It guards the fields below.
	prepare sync.Mutex
	// gitHub is the last token the node got, gitHubFor the repositories it was asked for, and gitHubLacks those of them that it does not open.
	gitHub      GitHubToken
	gitHubFor   string
	gitHubLacks []string
	// reads has the token of each owner for the repositories of cloud_pool.read_repos, readFor lists these, and readSet those that Git on the node asks the tokens for.
	reads            map[string]GitHubToken
	readFor, readSet string
	// pushes has the token of each owner that Git uses for the repositories the node opens, and pushSet lists those that Git on the node asks the tokens for.
	pushes  map[string]pushToken
	pushSet string
	// gitHubChecked is when the permissions of the app were last looked at, and ownGitHub whether somebody signed in to GitHub on the node.
	gitHubChecked time.Time
	ownGitHub     bool
	identified    bool
	accessRetry   time.Time
	// salvageAt is when the unsaved work may be copied again after salvageErr, and salvagePause how long that is after the attempt. Only watch uses them.
	salvageAt    time.Time
	salvagePause time.Duration
	salvageErr   string
	// refusals counts the attempts in a row to destroy the node for being idle that it did not let through, and refusal is the last reason. Only watch uses them.
	refusals int
	refusal  string
	// unstopped counts the attempts in a row to stop the node over budget that failed, and rest is the pause before a stopped node is started again after it did not come up. Only the goroutine that drives the node uses them.
	unstopped int
	rest      time.Duration
	// androidRetry is when Tinydroid may be installed again after a failure. Only the goroutine that drives the node uses it.
	androidRetry time.Time
	// refused has the repositories that the node may not have, and until when that is taken for granted.
	refused map[string]time.Time
}

var errDestroying = errors.New("the node is being destroyed")

// NewManager returns a manager that does nothing until Start.
func NewManager(o Options) *Manager {
	o.PollInterval = cmp.Or(o.PollInterval, pollInterval)
	if o.Config == nil {
		o.Config = func() map[string]protocol.CloudProviderConfig { return nil }
	}
	if o.Pool == nil {
		o.Pool = func() protocol.CloudPool { return protocol.CloudPool{} }
	}
	m := &Manager{o: o, quotes: map[string]quote{}, nodes: map[string]*node{}, waiting: map[string]waitingWork{}, growWaits: map[string]growWait{}, typeWaits: map[string]growWait{}, refusedAs: map[string]string{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	return m
}

// Start takes up the nodes of an earlier run.
func (m *Manager) Start() error {
	recs, err := m.o.Store.ListCloudNodes()
	if err != nil {
		return err
	}
	m.removeOrphanHosts(recs)
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, rec := range recs {
		if rec.Damaged {
			m.keepDamaged(rec.Node.ID)
			continue
		}
		// The prices in the configuration may have changed while the daemon was off.
		if err := m.o.Store.SetCloudRate(rec.Node.ID, rec.Node.Spec.AccountRef(), now, rate(m.o.Pool(), rec)); err != nil {
			m.o.Logger.Error("save what a cloud node costs", "node", rec.Node.ID, "error", err)
		}
		m.launch(rec)
	}
	// Open spend spans for nodes that are no longer in cloud_nodes would otherwise accrue phantom cost against the budget on every later day.
	if spans, err := m.o.Store.ListCloudSpend(now); err != nil {
		m.o.Logger.Warn("read cloud spend", "error", err)
	} else {
		for _, s := range spans {
			if !s.End.IsZero() {
				continue
			}
			if n := m.nodes[s.NodeID]; n != nil {
				if n.rec.Damaged {
					// What it costs is still known, so it counts in the budget of its account.
					n.rec.RequestedAt = s.Start
					n.rec.Node.Spec.Provider, n.rec.Node.Spec.Account, _ = protocol.SplitCloudAccount(s.Account)
					n.rec.Node.Price = protocol.CloudPrice{Known: true, Hourly: s.HourlyUSD, Currency: usd}
				}
				continue
			}
			if err := m.o.Store.SetCloudRate(s.NodeID, s.Account, now, 0); err != nil {
				m.o.Logger.Warn("close cloud spend of a missing node", "node", s.NodeID, "account", s.Account, "error", err)
			} else {
				m.o.Logger.Warn("closed cloud spend of a missing node", "node", s.NodeID, "account", s.Account)
			}
		}
	}
	m.wg.Go(m.govern)
	return nil
}

// removeOrphanHosts removes the hosts of nodes that are not in recs, before any node is driven. A node is forgotten before its host, so a daemon that ended in between, or could not remove the host, leaves one that is offline for good.
func (m *Manager) removeOrphanHosts(recs []store.CloudNodeRecord) {
	hosts, err := m.o.Hosts.CloudHosts()
	if err != nil {
		m.o.Logger.Warn("read the hosts of cloud nodes", "error", err)
		return
	}
	for _, id := range hosts {
		if slices.ContainsFunc(recs, func(r store.CloudNodeRecord) bool { return hostID(r.Node.ID) == id }) {
			continue
		}
		if err := m.o.Hosts.Remove(id); err != nil {
			m.o.Logger.Warn("remove the host of a missing cloud node", "host", id, "error", err)
		} else {
			m.o.Logger.Info("removed the host of a missing cloud node", "host", id)
		}
	}
}

// Close stops driving the nodes and leaves their machines alone.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
}

// launch needs m.mu.
func (m *Manager) launch(rec store.CloudNodeRecord) {
	n := &node{rec: rec}
	n.step, n.stop = context.WithCancel(m.ctx)
	m.nodes[rec.Node.ID] = n
	m.wg.Go(func() { m.drive(n) })
}

// keepDamaged lists a node whose record cannot be read. Its machine may exist and cost money, but nothing says where it is, so it is neither watched nor destroyed until the user forgets it. It needs m.mu.
func (m *Manager) keepDamaged(id string) {
	m.o.Logger.Error("the record of a cloud node is damaged; its machine is not watched", "node", id)
	n := &node{rec: store.CloudNodeRecord{Damaged: true, Node: protocol.CloudNode{
		ID: id, Spec: protocol.CloudNodeSpec{Name: id}, HostID: hostID(id), Phase: protocol.CloudNodeDestroying,
		Error: "the record of this node is damaged and cannot be read, so Kaji can neither use nor destroy it; delete the machine " + (Request{NodeID: id}).resourceName() + " at the provider, then run `kaji cloud destroy " + id + " --forget`",
	}}}
	n.step, n.stop = context.WithCancel(m.ctx)
	m.nodes[id] = n
}

func (m *Manager) dir(id string) string { return filepath.Join(m.o.Dir, id) }

// credentialsKey takes an account as protocol.CloudAccountRef names it, so the default account keeps the key it had before there were named ones.
func credentialsKey(ref string) string { return "cloud.credentials." + ref }
func setupKey(id string) string        { return "cloud.setup." + id }

// hostID names the connected host of a node.
func hostID(id string) string { return "cloud-" + id }

func displayName(n protocol.CloudNode) string {
	return cmp.Or(n.Spec.Name, n.Spec.Provider+"-"+n.ID)
}

// provider opens the cloud of a node, or of one that could be made, with the stored credentials of its account.
func (m *Manager) provider(spec protocol.CloudNodeSpec) (Provider, error) {
	e, err := lookup(spec.Provider)
	if err != nil {
		return nil, err
	}
	e.Account = spec.Account
	raw, ok, err := m.o.Secrets.GetInternal(credentialsKey(e.Ref()))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("there are no credentials for %s; run `kaji cloud login %s`", e.title(), e.Ref())
	}
	var credentials map[string]string
	if err := jsonv2.Unmarshal([]byte(raw), &credentials, cloudJSONUnmarshalOpts); err != nil {
		return nil, fmt.Errorf("the stored credentials for %s are damaged", e.title())
	}
	return m.o.Open(e.ID, credentials)
}

// Status lists the accounts and nodes.
func (m *Manager) Status() (protocol.CloudStatus, error) {
	var out protocol.CloudStatus
	now := time.Now()
	cfg := m.o.Config()
	pool := m.o.Pool()
	m.mu.RLock()
	all, spendErr := m.budgetsLocked(pool, now)
	out.Nodes = make([]protocol.CloudNode, 0, len(m.nodes))
	for _, n := range m.nodes {
		node := n.rec.Node
		node.CloudSessionCost = sessionCost(pool, node.Spec, node.Price)
		out.Nodes = append(out.Nodes, node)
		all.entry(n.rec.Node.Spec.AccountRef()) // listed also when the costs are not known
	}
	waits := m.heldLocked(pool, Want{}, now)
	m.mu.RUnlock()
	if spendErr != nil {
		m.o.Logger.Warn("read cloud spend", "error", spendErr)
	}
	signedIn := map[string]bool{}
	for _, e := range accounts(cfg, all) {
		_, c, _ := configuredWith(e, e.Account, cfg)
		_, ok, err := m.o.Secrets.GetInternal(credentialsKey(e.Ref()))
		if err != nil {
			return out, err
		}
		signedIn[e.Ref()] = ok
		p := e.CloudProvider
		p.Configured = ok
		p.Images = e.layers(c)
		p.Image = c.Image
		if p.Image == "" {
			p.Image = protocol.CloudStockImage
			if e.tools {
				p.Image = autoImage
			}
		}
		if spendErr == nil {
			p.Budget = budgetToStatus(all.of(e.Ref()), c)
		}
		out.Providers = append(out.Providers, p)
	}
	out.Pool = protocol.CloudPoolStatus{Enabled: pool.Enabled, Accounts: pool.AccountRefs(), DailyAlertUSD: pool.DailyAlertUSD, HourlyCapUSD: pool.HourlyCapUSD, Tiers: pool.TierNodes()}
	if len(pool.Accounts) > 0 {
		out.Pool.Provider = pool.Accounts[0].Provider
	}
	switch {
	case !pool.Enabled:
	case spendErr != nil:
		out.Pool.Blocked = spendErr.Error()
	default:
		out.Pool.Blocked = poolBlocked(pool, all, signedIn, waits, now)
	}
	slices.SortFunc(out.Nodes, func(a, b protocol.CloudNode) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return out, nil
}

// machines returns the nodes of an account that may have a machine, and those whose account is unknown because their record is damaged.
func (m *Manager) machines(ref string) []store.CloudNodeRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.CloudNodeRecord
	for _, n := range m.nodes {
		if (n.rec.Node.Spec.AccountRef() == ref || n.rec.Damaged && n.rec.Node.Spec.Provider == "") && n.rec.Node.Phase != protocol.CloudNodeFailed {
			out = append(out, n.rec)
		}
	}
	return out
}

// Login stores the credentials of an account. Those of another account would make the daemon believe that its machines are gone, so new credentials have to show the machines that exist.
func (m *Manager) Login(ctx context.Context, req protocol.CloudLoginRequest) error {
	e, err := lookup(req.Provider)
	if err != nil {
		return err
	}
	e, c, known := m.configured(e, req.Account)
	if !known {
		return protocol.UnknownCloudAccount(e.ID, req.Account)
	}
	credentials, err := e.checkCredentials(req.Credentials)
	if err != nil {
		return err
	}
	p, err := m.o.Open(e.ID, credentials)
	if err != nil {
		return err
	}
	if err := e.checkAccount(ctx, p, c); err != nil {
		return err
	}
	for _, rec := range m.machines(e.Ref()) {
		if rec.Damaged {
			// Nothing says where to look for its machine.
			continue
		}
		machine, err := p.Find(ctx, Request{NodeID: rec.Node.ID, Spec: rec.Node.Spec})
		if err != nil {
			return fmt.Errorf("looking up node %s with these credentials: %w", rec.Node.ID, refused(err))
		}
		if machine == nil {
			return fmt.Errorf("these credentials do not show the machine of node %s; use the account that it belongs to, or destroy the node first", rec.Node.ID)
		}
	}
	b, err := jsonv2.Marshal(credentials, cloudJSONMarshalOpts)
	if err != nil {
		return err
	}
	if err := m.o.Secrets.SetInternal(credentialsKey(e.Ref()), string(b)); err != nil {
		return err
	}
	m.mu.Lock()
	// The reason may have been the credentials.
	delete(m.growWaits, e.Ref())
	delete(m.refusedAs, e.Ref())
	maps.DeleteFunc(m.typeWaits, func(key string, _ growWait) bool { return strings.HasPrefix(key, typeKey(e.Ref(), "")) })
	m.mu.Unlock()
	m.o.OnChange()
	return nil
}

// checkAccount is catalogEntry.checkAccount for the stored credentials. Work that waits goes to another provider meanwhile, so nobody would see the refusal: OnRefused tells about it.
func (m *Manager) checkAccount(ctx context.Context, e catalogEntry, p Provider, c protocol.CloudProviderConfig) error {
	err := e.checkAccount(ctx, p, c)
	wrong := errors.As(err, new(wrongAccountError))
	if err != nil && !wrong {
		return err // such as STS out of reach, which says nothing about the account
	}
	m.mu.Lock()
	told := m.refusedAs[e.Ref()]
	if wrong {
		m.refusedAs[e.Ref()] = err.Error()
	} else {
		delete(m.refusedAs, e.Ref())
	}
	m.mu.Unlock()
	if wrong && told != err.Error() {
		m.o.Logger.Error("cloud credentials of the wrong account are refused", "account", e.Ref(), "error", err)
		if m.o.OnRefused != nil {
			m.o.OnRefused(e.Ref(), e.title(), err)
		}
	}
	return err
}

// Logout forgets the credentials of an account without machines. One that was taken out of the configuration can still have some.
func (m *Manager) Logout(req protocol.CloudLogoutRequest) error {
	e, err := lookup(req.Provider)
	if err != nil {
		return err
	}
	e, _, known := m.configured(e, req.Account)
	if recs := m.machines(e.Ref()); len(recs) > 0 {
		return fmt.Errorf("node %s still needs the credentials for %s; destroy it first", recs[0].Node.ID, e.title())
	}
	if !known {
		if _, ok, err := m.o.Secrets.GetInternal(credentialsKey(e.Ref())); err != nil || !ok {
			return cmp.Or(err, fmt.Errorf("there is no cloud account %q", e.Ref()))
		}
	}
	if err := m.o.Secrets.DeleteInternal(credentialsKey(e.Ref())); err != nil {
		return err
	}
	m.o.OnChange()
	return nil
}

func validNodeName(s string) bool {
	if len(s) == 0 || len(s) > 60 {
		return false
	}
	c := s[0]
	if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == ' ' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Quote prices a node. It creates nothing, here or at the provider. What the request leaves out takes the settings of the account and of the pool. Without a provider, the pool chooses the account.
func (m *Manager) Quote(ctx context.Context, req protocol.CloudQuoteRequest) (protocol.CloudQuote, error) {
	pool := m.o.Pool()
	if req.Spec.Provider != "" {
		return m.quote(ctx, pool, req)
	}
	if req.Spec.Account != "" {
		return protocol.CloudQuote{}, fmt.Errorf("the account %q needs its provider, such as gcp/%s", req.Spec.Account, req.Spec.Account)
	}
	candidates := m.candidates(pool, Want{Tier: req.Spec.Tier})
	if t := req.Spec.InstanceType; slices.ContainsFunc(candidates, func(a protocol.CloudPoolAccount) bool { return a.Provider == protocol.CloudTypeProvider(t) }) && t != "" {
		candidates = slices.DeleteFunc(candidates, func(a protocol.CloudPoolAccount) bool { return a.Provider != protocol.CloudTypeProvider(t) })
	}
	// The first account that the pool may use, else the first that has an offer to approve, else the first error.
	var offered *protocol.CloudQuote
	var failed error
	for _, a := range candidates {
		req.Spec.Provider, req.Spec.Account = a.Provider, a.Account
		q, err := m.quote(ctx, pool, req)
		if err == nil && (q.Covered || !pool.Enabled) {
			return q, nil
		}
		if err == nil && offered == nil {
			offered = &q
		}
		failed = cmp.Or(failed, err)
	}
	if offered != nil {
		return *offered, nil
	}
	return protocol.CloudQuote{}, cmp.Or(failed, errors.New("cloud_pool.accounts names no account"))
}

func (m *Manager) quote(ctx context.Context, pool protocol.CloudPool, req protocol.CloudQuoteRequest) (protocol.CloudQuote, error) {
	e, err := lookup(req.Spec.Provider)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	e, c, known := m.configured(e, req.Spec.Account)
	if !known {
		return protocol.CloudQuote{}, protocol.UnknownCloudAccount(e.ID, e.Account)
	}
	if err := req.Spec.Tier.Validate(); err != nil {
		return protocol.CloudQuote{}, err
	}
	if tier := req.Spec.Tier; req.Spec.InstanceType == "" && (tier == protocol.TaskTierLight || tier == protocol.TaskTierHeavy) {
		if req.Spec.InstanceType = pool.TierType(e.ID, tier); req.Spec.InstanceType == "" {
			return protocol.CloudQuote{}, fmt.Errorf("Kaji knows no machine type of %s for %s work; name one with its type", e.title(), tier)
		}
	}
	if req.Spec.BuildsImage {
		if req.Spec, err = buildSpec(req.Spec, req.Setup); err != nil {
			return protocol.CloudQuote{}, err
		}
	}
	// The disk follows the machine, so that a standard one that stands in for a heavy one costs no more than usual.
	made := protocol.TierOfCores(protocol.CloudTypeCores(cmp.Or(req.Spec.InstanceType, e.InstanceType)))
	req.Spec.Tier = cmp.Or(req.Spec.Tier, made)
	req.Spec.DiskGB = cmp.Or(req.Spec.DiskGB, pool.TierDiskGB(made))
	req.Spec.IdleMinutes = cmp.Or(req.Spec.IdleMinutes, int(pool.IdleDestroy/time.Minute))
	spec, err := e.complete(req.Spec)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	if err := e.allows(spec.InstanceType); err != nil {
		return protocol.CloudQuote{}, err
	}
	if spec.Name != "" && !validNodeName(spec.Name) {
		return protocol.CloudQuote{}, errors.New("a node name has up to 60 letters, digits, spaces, dashes and underscores and starts with a letter or digit")
	}
	if req.Setup == "" && pool.SetupFile != "" && !spec.BuildsImage {
		b, err := os.ReadFile(pool.SetupFile)
		if err != nil {
			return protocol.CloudQuote{}, fmt.Errorf("cloud_pool.setup_file: %w", err)
		}
		req.Setup = string(b)
	}
	if len(req.Setup) > maxSetup {
		return protocol.CloudQuote{}, fmt.Errorf("the setup script is larger than %d KB", maxSetup>>10)
	}
	dir, err := m.o.Project(spec.Project, spec.Repo)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	p, err := m.provider(spec)
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	if err := m.checkAccount(ctx, e, p, c); err != nil {
		return protocol.CloudQuote{}, err
	}
	offer, err := p.Offer(ctx, spec)
	if err != nil {
		return protocol.CloudQuote{}, fmt.Errorf("%s: %w", e.title(), refused(err))
	}
	var chosen choice
	if spec.BuildsImage {
		_, err = builderAt(e, p)
		chosen = choice{offer: offer, provision: spec.Image, note: "made on a machine that is destroyed afterwards"}
	} else {
		chosen, err = e.image(ctx, p, c, offer, dir)
	}
	if err != nil {
		return protocol.CloudQuote{}, err
	}
	offer = chosen.offer
	// Whoever wants plain Ubuntu gets it without agents, which would be all that a token is for.
	quota := 0.0
	if m.o.Tokens != nil && offer.Spec.Image != protocol.CloudStockImage && !spec.BuildsImage {
		quota = c.EveryAPIQuota()
	}
	if !spec.BuildsImage {
		if err := m.o.Installable(offer.Arch); err != nil {
			return protocol.CloudQuote{}, err
		}
	}
	account, pooled := pool.Account(e.Ref())
	if listed, ok := pool.Types[offer.Spec.InstanceType]; ok && !offer.Price.Known && pooled && offer.Spec.Region == account.Region {
		offer.Price = protocol.CloudPrice{Known: true, Hourly: listed, Currency: usd, Note: "the price is the one in cloud_pool.types; " + offer.Price.Note}
	}
	var id [6]byte
	_, _ = rand.Read(id[:])
	now := time.Now().UTC()
	q := quote{protocol.CloudQuote{ID: hex.EncodeToString(id[:]), Spec: offer.Spec, Arch: offer.Arch, Price: offer.Price, ImageNote: chosen.note, EveryAPIQuotaUSD: quota, ExpiresAt: now.Add(quoteTTL), CloudSessionCost: sessionCost(pool, offer.Spec, offer.Price)}, offer.Image, offer.Zones, chosen.provision, req.Setup}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, old := range m.quotes {
		if now.After(old.ExpiresAt) {
			delete(m.quotes, id)
		}
	}
	if q.NotCovered, err = m.coversLocked(pool, q.Spec, q.Price); err != nil {
		return protocol.CloudQuote{}, err
	}
	q.Covered = q.NotCovered == ""
	m.quotes[q.ID] = q
	return q.CloudQuote, nil
}

// Approve creates the node of a quote, once, after its price was accepted or if the pool's budget still covers it.
func (m *Manager) Approve(req protocol.CloudApproveRequest) (protocol.CloudNode, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return protocol.CloudNode{}, errors.New("the daemon is stopping")
	}
	q, ok := m.quotes[req.QuoteID]
	if !ok || time.Now().After(q.ExpiresAt) {
		return protocol.CloudNode{}, errors.New("there is no such quote, or it was used or has expired; ask for a new one")
	}
	e, err := lookup(q.Spec.Provider)
	if err != nil {
		return protocol.CloudNode{}, err
	}
	// Again and not only with the quote: the configuration may have changed since, and other nodes may have been created.
	e, c, _ := m.configured(e, q.Spec.Account)
	if err := e.allows(q.Spec.InstanceType); err != nil {
		return protocol.CloudNode{}, err
	}
	if req.WithinBudget {
		why, err := m.coversLocked(m.o.Pool(), q.Spec, q.Price)
		if err != nil {
			return protocol.CloudNode{}, err
		}
		if why != "" {
			return protocol.CloudNode{}, errors.New("the pool does not cover this node: " + why)
		}
	} else if q.Price.Known {
		if req.Hourly != q.Price.Hourly || req.Currency != q.Price.Currency {
			return protocol.CloudNode{}, fmt.Errorf("the approval has to name the price of the quote, %v %s per hour", q.Price.Hourly, q.Price.Currency)
		}
	} else if !req.AcceptUnknownPrice {
		return protocol.CloudNode{}, errors.New("the price of this quote is unknown; the approval has to accept that")
	}
	if _, ok, err := m.o.Secrets.GetInternal(credentialsKey(e.Ref())); err != nil || !ok {
		return protocol.CloudNode{}, cmp.Or(err, errors.New("the credentials for the account are gone"))
	}
	now := time.Now().UTC()
	rec := store.CloudNodeRecord{Image: q.image, Zones: q.zones, Provision: q.provision, TokenQuotaUSD: q.EveryAPIQuotaUSD, SetupDone: q.setup == "", Node: protocol.CloudNode{
		ID: q.ID, Spec: q.Spec, Arch: q.Arch, Price: q.Price, Phase: protocol.CloudNodeCreating, CreatedAt: now, HostID: hostID(q.ID), Pool: req.WithinBudget,
	}}
	if !req.WithinBudget {
		if err := m.admit(rec.Node, e, c, now); err != nil {
			return protocol.CloudNode{}, err
		}
	}
	err = createKeys(m.dir(q.ID))
	if err == nil && q.setup != "" {
		err = m.o.Secrets.SetInternal(setupKey(q.ID), q.setup)
	}
	if err == nil {
		err = m.o.Store.SaveCloudNode(rec)
	}
	if err != nil {
		m.cleanup(q.ID)
		return protocol.CloudNode{}, err
	}
	delete(m.quotes, q.ID)
	m.event(protocol.HookCloudApproved, rec.Node, protocol.HookCloud{})
	m.launch(rec)
	m.o.OnChange()
	return rec.Node, nil
}

// cleanup removes the files and secrets of a node.
func (m *Manager) cleanup(id string) {
	if err := errors.Join(m.o.Secrets.DeleteInternal(setupKey(id)), os.RemoveAll(m.dir(id))); err != nil {
		m.o.Logger.Warn("remove cloud node files", "node", id, "error", err)
	}
}

// OwnsHost reports whether a connected host is a cloud node, which goes away with its machine only.
func (m *Manager) OwnsHost(host string) bool {
	id, ok := strings.CutPrefix(host, "cloud-")
	if !ok {
		return false
	}
	m.mu.RLock()
	_, owned := m.nodes[id]
	m.mu.RUnlock()
	return owned
}

// find returns a node by ID or name.
func (m *Manager) find(ref string) (*node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n := m.nodes[ref]; n != nil {
		return n, nil
	}
	var found *node
	for _, n := range m.nodes {
		if ref != "" && n.rec.Node.Spec.Name == ref {
			if found != nil {
				return nil, fmt.Errorf("more than one node is called %q; use the ID", ref)
			}
			found = n
		}
	}
	if found == nil {
		return nil, fmt.Errorf("there is no cloud node %q", ref)
	}
	return found, nil
}

// Destroy starts the destruction of a node, or drops one whose machine is gone. It refuses while the node has work, unless forced.
func (m *Manager) Destroy(ctx context.Context, req protocol.CloudDestroyRequest) error {
	n, err := m.find(req.NodeID)
	if err != nil {
		return err
	}
	rec := m.record(n)
	if rec.Damaged && !req.Forget {
		return errors.New(rec.Node.Error)
	}
	switch rec.Node.Phase {
	case protocol.CloudNodeFailed:
		return m.drop(n)
	case protocol.CloudNodeDestroying:
		if !req.Forget {
			return nil
		}
		if rec.Node.Error == "" {
			return errors.New("the node is being destroyed and nothing has gone wrong yet; wait for it")
		}
		n.stop()
		if err := m.drop(n); err != nil {
			return err
		}
		m.event(protocol.HookCloudDestroyFailed, rec.Node, protocol.HookCloud{CostUSD: m.costOf(rec.Node.ID), Error: "It was forgotten before the provider said that its machine is gone: " + rec.Node.Error})
		return nil
	case protocol.CloudNodePaused:
		if !req.Force {
			return errors.New("the node is stopped for now, and may hold work that was not finished or pushed; destroy it by force if that does not matter")
		}
	case protocol.CloudNodeReady:
		if req.Forget {
			return errors.New("destroy the node first; only a node that cannot be destroyed can be forgotten")
		}
		if !req.Force {
			n.quiet.Lock()
			defer n.quiet.Unlock()
			if err := m.quiesce(ctx, n, func(a protocol.CloudActivity) error {
				if len(a.Working) > 0 {
					return fmt.Errorf("the node is working (%s); wait, or destroy it by force", strings.Join(a.Working, ", "))
				}
				if len(a.Unsaved) > 0 {
					return fmt.Errorf("the node holds work that exists nowhere else (%s); push it, or destroy the node by force", strings.Join(a.Unsaved, ", "))
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	return m.condemn(n, "")
}

// quiesce holds new work on a node, checks that it is quiet and leaves the hold in place if so. The hold ends by itself on a node that is not destroyed after all.
func (m *Manager) quiesce(ctx context.Context, n *node, check func(protocol.CloudActivity) error) error {
	id := m.record(n).Node.HostID
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// Ask first: preparing a restart ends in a refusal only after a wait.
	ask := func() error {
		var a protocol.CloudActivity
		if err := m.o.Hosts.Call(ctx, id, protocol.MsgCloudActivityReq, nil, &a); err != nil {
			return fmt.Errorf("the node cannot be asked whether it is working; destroy it by force if it does not matter: %w", err)
		}
		return check(a)
	}
	if err := ask(); err != nil {
		return err
	}
	var held protocol.DaemonPrepareRestartResponse
	if err := m.o.Hosts.Call(ctx, id, protocol.MsgDaemonPrepareRestartReq, protocol.DaemonPrepareRestartRequest{Deadline: time.Now().Add(5 * time.Second)}, &held); err != nil {
		return fmt.Errorf("the node did not stop taking new work: %w", err)
	}
	if !held.Ready {
		return errors.New("the node has just started to work")
	}
	err := ask()
	if err != nil {
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
		defer cancel()
		if err := m.o.Hosts.Call(release, id, protocol.MsgDaemonPrepareRestartCancelReq, nil, nil); err != nil {
			m.o.Logger.Warn("release cloud node", "node", id, "error", err)
		}
	}
	return err
}

// condemn moves a node to its destruction; failure is why, if the user did not ask for it.
func (m *Manager) condemn(n *node, failure string) error { return m.condemnSaved(n, failure, "") }

// condemnSaved is condemn for a node whose unsaved work was copied to the file salvaged.
func (m *Manager) condemnSaved(n *node, failure, salvaged string) error {
	err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Salvaged = salvaged
		rec.Node.Phase, rec.Node.Detail, rec.Node.Error = protocol.CloudNodeDestroying, "", failure
		rec.Failure = failure
	})
	if errors.Is(err, errDestroying) {
		return nil
	}
	if err == nil {
		n.stop()
	}
	return err
}

func (m *Manager) record(n *node) store.CloudNodeRecord {
	m.mu.Lock()
	defer m.mu.Unlock()
	return n.rec
}

// change saves a change of a node before it takes effect. Once the node is to be destroyed, only its destruction changes it.
func (m *Manager) change(n *node, fn func(*store.CloudNodeRecord)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changeLocked(n, fn)
}

func (m *Manager) changeLocked(n *node, fn func(*store.CloudNodeRecord)) error {
	return m.saveLocked(n, func(rec *store.CloudNodeRecord) error {
		if rec.Node.Phase == protocol.CloudNodeDestroying {
			return errDestroying
		}
		fn(rec)
		return nil
	})
}

func (m *Manager) save(n *node, fn func(*store.CloudNodeRecord) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveLocked(n, fn)
}

func (m *Manager) saveLocked(n *node, fn func(*store.CloudNodeRecord) error) error {
	if m.nodes[n.rec.Node.ID] != n {
		return errors.New("the node is gone")
	}
	rec := n.rec
	if err := fn(&rec); err != nil {
		return err
	}
	if rec == n.rec {
		return nil
	}
	// First, so that no machine is requested whose cost is not written down.
	if err := m.o.Store.SetCloudRate(rec.Node.ID, rec.Node.Spec.AccountRef(), time.Now(), rate(m.o.Pool(), rec)); err != nil {
		return fmt.Errorf("save what the node costs: %w", err)
	}
	if err := m.o.Store.SaveCloudNode(rec); err != nil {
		return err
	}
	n.rec = rec
	m.o.OnChange()
	return nil
}

// drop forgets a node.
func (m *Manager) drop(n *node) error {
	m.mu.Lock()
	id := n.rec.Node.ID
	// The cost ends first: once the node is forgotten, nothing would end it any more.
	err := m.o.Store.SetCloudRate(id, n.rec.Node.Spec.AccountRef(), time.Now(), 0)
	if err == nil {
		err = m.o.Store.DeleteCloudNode(id)
	}
	if err == nil {
		delete(m.nodes, id)
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if err := m.o.Hosts.Remove(hostID(id)); err != nil {
		m.o.Logger.Warn("remove cloud node host", "node", id, "error", err)
	}
	m.cleanup(id)
	m.o.OnChange()
	return nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// drive takes a node through its life.
func (m *Manager) drive(n *node) {
	defer n.stop()
	rec := m.record(n)
	id := rec.Node.ID
	told := false
	if rec.Prepared && rec.Node.Phase == protocol.CloudNodeBooting {
		m.startAgain(n)
	}
	for n.step.Err() == nil {
		switch m.record(n).Node.Phase {
		case protocol.CloudNodeCreating, protocol.CloudNodeBooting, protocol.CloudNodeInstalling:
			if err := m.bringUp(n); err != nil && !m.awaitVerification(n, err) && n.step.Err() == nil {
				m.o.Logger.Warn("cloud node did not come up", "node", id, "error", err)
				if m.record(n).Node.Pool && !rec.Node.Spec.BuildsImage {
					step := new(stepError)
					// Such as a quota for cores. What fails on a machine that runs would fail on another one too.
					noMachine := errors.As(err, &step) && step.step == stepCreate && onlyForTier(m.o.Pool(), rec.Node.Spec.AccountRef(), rec.Node.Spec.InstanceType, rec.Node.Spec.Tier)
					m.mu.Lock()
					ref, why := rec.Node.Spec.AccountRef(), "the last node did not come up: "+err.Error()
					switch key := typeKey(ref, rec.Node.Spec.InstanceType); {
					case errors.As(err, new(typeRefusedError)):
						m.typeWaits[key] = growWait{time.Now().Add(typeBackoff), why}
					case noMachine, errors.As(err, new(noCapacityError)):
						m.typeWaits[key] = growWait{time.Now().Add(growBackoff), why}
					default:
						m.growWaits[ref] = growWait{time.Now().Add(growBackoff), why}
					}
					m.mu.Unlock()
				}
				failed := protocol.HookCloud{Step: "setup", Error: err.Error(), Fatal: !m.record(n).Prepared}
				if step := new(stepError); errors.As(err, &step) {
					failed.Step = step.step
				}
				// A node that was stopped is started again and again.
				if failed.Fatal || !told {
					m.event(protocol.HookCloudStepFailed, rec.Node, failed)
				}
				told = true
				if m.record(n).Prepared {
					// It holds work from before it was stopped, which is not destroyed for a machine that is slow to start.
					m.detail(n, "It could not be started again: "+err.Error())
					if m.overBudget(n) {
						m.hold(n, protocol.CloudActivity{Working: []string{"what it was stopped with"}})
						continue
					}
					if m.restUp(n, err) {
						continue
					}
					if sleep(n.step, lostInterval) != nil {
						break
					}
					continue
				}
				m.mustCondemn(n, err.Error())
			}
		case protocol.CloudNodeReady:
			told, n.rest = false, 0
			m.watch(n)
		case protocol.CloudNodePaused:
			m.waitForBudget(n)
		default:
			n.stop()
		}
	}
	if m.ctx.Err() == nil && m.record(n).Node.Phase == protocol.CloudNodeDestroying {
		m.destroy(n)
	}
}

// mustCondemn repeats condemn until it is saved: a machine that nothing leads to destruction would cost money for good.
func (m *Manager) mustCondemn(n *node, failure string) {
	for {
		err := m.condemn(n, failure)
		if err == nil {
			return
		}
		m.o.Logger.Error("save cloud node", "node", hostID(m.record(n).Node.ID), "error", err)
		if sleep(n.step, checkInterval) != nil {
			return
		}
	}
}

func (m *Manager) request(rec store.CloudNodeRecord) Request {
	return Request{NodeID: rec.Node.ID, Spec: rec.Node.Spec, Arch: rec.Node.Arch, Image: rec.Image}
}

// signedOut begins the note about a node without its EveryAPI token, which is tried again when the node goes on after a stop.
const signedOut = "The node is not signed in to EveryAPI: "

// bringUp takes a node from its approval to ready. Every step can be repeated, since a restart of the daemon begins the one it interrupted again.
func (m *Manager) bringUp(n *node) error {
	ctx := n.step
	rec := m.record(n)
	id := rec.Node.ID
	p, err := m.provider(rec.Node.Spec)
	if err != nil {
		return err
	}
	if rec.Node.Phase == protocol.CloudNodeCreating {
		if err := m.create(ctx, n, p); err != nil {
			return failedStep(stepCreate, fmt.Errorf("the machine could not be created: %w", err))
		}
		m.event(protocol.HookCloudCreated, rec.Node, protocol.HookCloud{})
	}
	if m.record(n).Node.Phase == protocol.CloudNodeBooting {
		if err := m.boot(ctx, n, p); err != nil {
			return m.elsewhere(ctx, n, p, "start the machine", err)
		}
	}
	rec = m.record(n)
	target, err := nodeTarget(m.dir(id), rec.Node.Address)
	if err != nil {
		return err
	}
	if rec.Provision != "" && !rec.ProvisionDone {
		if err := m.provision(ctx, n, target); err != nil {
			return m.elsewhere(ctx, n, p, "install the tools", fmt.Errorf("the tools of the image %s could not be installed: %w", rec.Provision, err))
		}
	}
	if rec.Node.Spec.BuildsImage {
		return m.buildImage(ctx, n, p, target)
	}
	if m.lacksAndroid(n) {
		m.detail(n, "Installing Tinydroid and adb")
		m.keepAndroid(n)
	}
	// A node without the token still runs what needs no EveryAPI, so this does not end it.
	var notes []string
	lacks := func(step string, more ...string) {
		if len(more) > 0 {
			notes = append(notes, more...)
		}
		if len(more) > 0 && ctx.Err() == nil {
			m.event(protocol.HookCloudStepFailed, rec.Node, protocol.HookCloud{Step: step, Error: strings.Join(more, " ")})
		}
	}
	if rec.TokenQuotaUSD != 0 && !rec.TokenDone {
		if err := m.signIn(ctx, n, target); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			m.o.Logger.Warn("cloud node without EveryAPI", "node", id, "error", err)
			lacks("sign in to EveryAPI", signedOut+err.Error()+".")
		}
	}
	pool := m.o.Pool()
	repos := nodeRepos(rec.Node.Spec, pool)
	if !rec.Prepared {
		m.openRepos(ctx, n, target, pool, repos)
	}
	n.prepare.Lock()
	m.equip(ctx, n, target)
	n.prepare.Unlock()
	if !rec.Prepared {
		// With a GitHub App the tokens decided that just now.
		lacks("open the repositories", strings.FieldsFunc(m.record(n).NoAccess, func(r rune) bool { return r == '\n' })...)
	}
	if note := m.record(n).AccessNote; note != "" && ctx.Err() == nil {
		m.event(protocol.HookCloudStepFailed, rec.Node, protocol.HookCloud{Step: "give access to GitHub", Error: note})
	}
	if !rec.SetupDone {
		if err := m.setup(ctx, n, target); err != nil {
			return failedStep("run the setup script", fmt.Errorf("the setup script failed: %w", err))
		}
	}
	installCtx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	if err := m.o.Install(installCtx, target, func(line string) { m.detail(n, line) }); err != nil {
		return failedStep("install Kaji", fmt.Errorf("kaji could not be installed: %w", err))
	}
	m.detail(n, "Connecting to the node's daemon")
	if err := m.o.Hosts.Add(hostID(id), displayName(rec.Node), target.URI()); err != nil {
		return err
	}
	if err := m.link(ctx, id); err != nil {
		return failedStep("connect to the node", fmt.Errorf("the node's daemon does not answer: %w", err))
	}
	m.ensureRemoteDesktop(ctx, n)
	want := wantedProviders(rec, pool)
	if rec.Prepared {
		// It has its projects, and work that exists nowhere else, which a provider that is out of order is no reason to destroy.
		repos, want = nil, nil
		if old := m.record(n).Node.Missing; old != "" && !strings.HasPrefix(old, signedOut) {
			notes = append(notes, old)
		}
	}
	lacks("clone the repositories", m.cloneRepos(ctx, n, repos)...)
	missing, err := m.checkProviders(ctx, n, want)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		// Why there is no sign-in explains why no provider works.
		return failedStep("check the agents", errors.New(strings.Join(append([]string{err.Error() + "."}, notes...), " ")))
	}
	if len(missing) > 0 {
		lacks("check the agents", "Not ready: "+strings.Join(missing, "; ")+".")
	}
	err = m.change(n, func(rec *store.CloudNodeRecord) {
		now := time.Now().UTC()
		rec.Prepared, rec.Node.Missing = true, strings.Join(notes, " ")
		if !strings.Contains(rec.Node.Missing, rec.AccessNote) {
			rec.Node.Missing = joinNotes(rec.Node.Missing, rec.AccessNote)
		}
		if rec.Node.WaitingSince != nil {
			// Nobody could answer while the node was stopped.
			rec.Node.WaitingSince = new(rec.Node.WaitingSince.Add(now.Sub(rec.CheckedAt)))
		}
		rec.Node.Phase, rec.Node.Detail, rec.Node.ReadyAt, rec.Node.IdleSince, rec.CheckedAt = protocol.CloudNodeReady, "", &now, &now, now
	})
	if err == nil {
		m.event(protocol.HookCloudReady, m.record(n).Node, protocol.HookCloud{})
	}
	return err
}

// elsewhere goes on in the next zone after a failure that has to do with the zone or the machine, and otherwise returns err as the end of step.
func (m *Manager) elsewhere(ctx context.Context, n *node, p Provider, step string, err error) error {
	rec := m.record(n)
	full, bad := errors.As(err, new(noCapacityError)), ""
	switch {
	case errors.As(err, new(notStartedError)):
		bad = "a machine that did not start"
	case errors.As(err, new(stuckError)):
		bad = "a machine that did not get its tools"
	}
	// One that was stopped holds work, and a second bad one is no accident of its zone.
	if rec.Zones == "" || !full && (bad == "" || rec.Prepared || rec.ZoneLeft) || ctx.Err() != nil {
		return failedStep(step, err)
	}
	if bad != "" {
		m.o.Logger.Warn("cloud node gives up its machine, so another zone is tried", "node", rec.Node.ID, "zone", rec.Node.Spec.Zone, "error", err)
		m.detail(n, "Removing "+bad+": "+err.Error())
	}
	// Azure says only while the machine is made that the zone has none, and keeps the network that was made for it in that zone.
	if left := m.leaveZone(ctx, n, p, bad); left != nil {
		return failedStep(stepCreate, fmt.Errorf("%w; %w", err, left))
	}
	return m.bringUp(n)
}

// stepCreate is the step in which a cloud makes the machine.
const stepCreate = "create the machine"

// stepError is a failure that ends the setup of a node, with the step it happened in.
type stepError struct {
	step string
	error
}

func (e *stepError) Unwrap() error { return e.error }

func failedStep(step string, err error) error { return &stepError{step, err} }

// event tells OnEvent about a node; more has what the event adds.
func (m *Manager) event(eventType string, n protocol.CloudNode, more protocol.HookCloud) {
	if m.o.OnEvent == nil {
		return
	}
	more.Provider, more.Account, more.NodeID, more.Name, more.Region, more.InstanceType, more.Missing = n.Spec.Provider, n.Spec.Account, n.ID, displayName(n), n.Spec.Region, n.Spec.InstanceType, n.Missing
	more.Price, more.Pool = &n.Price, n.Pool
	if n.Phase == protocol.CloudNodeReady {
		more.HostID = n.HostID
	}
	m.o.OnEvent(eventType, more)
}

// credential reports what a node was given or lost.
func (m *Manager) credential(issued bool, n protocol.CloudNode, c protocol.NodeCredential) {
	if m.o.OnCredential != nil {
		c.Node, c.NodeName, c.Name = hostID(n.ID), displayName(n), tokenName(n.ID)
		m.o.OnCredential(issued, c)
	}
}

// costOf is what a node has cost so far in US dollars, nil when no price is known. The caller must not hold m.mu.
func (m *Manager) costOf(id string) *float64 { return m.Costs()[id] }

// Costs returns what each node that had a price has cost so far in US dollars, by its ID. It reads the whole history, which Status, asked for all the time, does not.
func (m *Manager) Costs() map[string]*float64 {
	spans, err := m.o.Store.ListCloudSpend(time.Unix(0, 0))
	if err != nil {
		m.o.Logger.Warn("read what the cloud nodes cost", "error", err)
		return nil
	}
	out := map[string]*float64{}
	now := time.Now()
	for _, s := range spans {
		end := s.End
		if end.IsZero() {
			end = now
		}
		if out[s.NodeID] == nil {
			out[s.NodeID] = new(float64)
		}
		*out[s.NodeID] += max(end.Sub(s.Start), 0).Hours() * s.HourlyUSD
	}
	return out
}

// detail shows progress; it is not worth failing for.
func (m *Manager) detail(n *node, text string) {
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.Node.Detail = text }); err != nil && !errors.Is(err, errDestroying) {
		m.o.Logger.Warn("save cloud node", "error", err)
	}
}

func (m *Manager) create(ctx context.Context, n *node, p Provider) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	rec := m.record(n)
	req := m.request(rec)
	var err error
	if req.UserData, req.PublicKey, err = userData(m.dir(rec.Node.ID)); err != nil {
		return err
	}
	var machine *Machine
	if !rec.RequestedAt.IsZero() {
		if machine, err = p.Find(ctx, req); err != nil {
			return refused(err)
		}
	}
	if machine == nil {
		// Again and not only with the quote: the configuration may have changed since.
		e, err := lookup(rec.Node.Spec.Provider)
		if err != nil {
			return err
		}
		e, c, _ := m.configured(e, rec.Node.Spec.Account)
		if err := m.checkAccount(ctx, e, p, c); err != nil {
			return err
		}
		// Saved first, so that a machine from a request whose answer is lost is looked for and destroyed.
		if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.RequestedAt = time.Now().UTC() }); err != nil {
			return err
		}
		err = refused(p.Create(ctx, req))
		// Again, because the client retries for minutes and its last try can be the one that arrived: the time for which a machine may be missing from the list counts from then. A node that is to be destroyed meanwhile needs it most.
		saved := m.save(n, func(rec *store.CloudNodeRecord) error {
			rec.RequestedAt = time.Now().UTC()
			return nil
		})
		if saved != nil {
			return errors.Join(err, saved)
		}
		if rec.Zones != "" && errors.As(err, new(noCapacityError)) {
			if err := m.nextZone(n, ""); err != nil {
				return err
			}
			return m.create(ctx, n, p)
		}
		if err != nil {
			return err
		}
	}
	return m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Detail = protocol.CloudNodeBooting, "Waiting for the machine's address"
	})
}

// nextZone has the machine requested in the next zone of the region, because this one is full or gave the bad machine that bad describes. It is saved before the request, so that the machine is looked for and destroyed in the right zone.
func (m *Manager) nextZone(n *node, bad string) error {
	return m.change(n, func(rec *store.CloudNodeRecord) {
		left, why := cmp.Or(rec.Node.Spec.Zone, rec.Node.Spec.Region), " has no machine left"
		if bad != "" {
			rec.ZoneLeft, why = true, " gave "+bad
		}
		rec.Node.Spec.Zone, rec.Zones, _ = strings.Cut(rec.Zones, " ")
		rec.Node.Phase, rec.Node.Detail = protocol.CloudNodeCreating, left+why+", so zone "+rec.Node.Spec.Zone+" is tried"
		// The next machine was not listed yet and has another address.
		rec.Seen, rec.Node.Address = false, ""
		rec.ProvisionAt, rec.Node.InstallingTools = time.Time{}, false
		m.o.Logger.Info("cloud node goes to another zone", "node", rec.Node.ID, "left", left, "badMachine", bad, "next", rec.Node.Spec.Zone)
	})
}

// leaveZone removes what the provider made for a node in a zone that is full or gave the bad machine that bad describes, and turns to the next one.
func (m *Manager) leaveZone(ctx context.Context, n *node, p Provider, bad string) error {
	ctx, cancel := context.WithTimeout(ctx, leaveTimeout)
	defer cancel()
	req := m.request(m.record(n))
	if err := p.Destroy(ctx, req); err != nil {
		return fmt.Errorf("clear up before another zone is tried: %w", refused(err))
	}
	for {
		machine, err := p.Find(ctx, req)
		if err == nil && machine == nil {
			return m.nextZone(n, bad)
		}
		if sleep(ctx, m.o.PollInterval) != nil {
			return cmp.Or(err, errors.New("what was made in the zone before is still being removed"))
		}
	}
}

// stillStarting is the status of readyScript while cloud-init goes on.
const stillStarting = 75

// readyScript waits for cloud-init, which installs the packages the node needs. Status 2 is a recoverable error, such as a mirror that did not answer at first. It ends after a minute with stillStarting and the last line of cloud-init's log, so that a machine that hangs says where.
const readyScript = `timeout 60 cloud-init status --wait >/dev/null 2>&1
code=$?
if [ "$code" -eq 124 ]; then echo "cloud-init still runs: $(sudo -n tail -n 1 /var/log/cloud-init-output.log 2>/dev/null)"; exit 75; fi
if [ "$code" -ne 0 ] && [ "$code" -ne 2 ]; then cloud-init status --long; exit 1; fi
git --version`

// diskScript checks that the root file system has the size of the disk that was ordered, $want in GB, and prints its size and free space in bytes. cloud-init grows it at the first boot, but a failure there does not fail the boot, and the node would go on with the size of its image. A fifth less is what boot partitions and the file system itself may take.
const diskScript = `size() { df -B1 --output=size / | tail -n 1 | tr -d ' '; }
least=$((want * 1000000000 * 4 / 5))
if [ "$(size)" -lt "$least" ]; then
  part=$(findmnt -no SOURCE /)
  name=$(basename "$(readlink -f "$part")")
  disk=$(lsblk -no PKNAME "$part" | head -n 1)
  sudo growpart "/dev/$disk" "$(cat "/sys/class/block/$name/partition")" </dev/null >&2
  if [ "$(findmnt -no FSTYPE /)" = xfs ]; then sudo xfs_growfs / </dev/null >&2; else sudo resize2fs "$part" </dev/null >&2; fi
fi
if [ "$(size)" -lt "$least" ]; then echo "the root file system has $(size) bytes on a disk of $want GB" >&2; exit 1; fi
df -B1 --output=size,avail / | tail -n 1`

// look runs a script on a machine that starts. A connection that hangs ends after limit, and its error says nothing about the machine.
func (m *Manager) look(ctx context.Context, target sshtunnel.Target, script string, limit time.Duration) (out string, hung bool, err error) {
	look, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err = m.o.Run(look, target, script)
	return out, err != nil && look.Err() != nil, err
}

func (m *Manager) boot(ctx context.Context, n *node, p Provider) error {
	rec := m.record(n)
	began, limit := time.Now(), bootTimeout
	// A restart of the daemon must not give a machine that hangs its whole time again.
	if !rec.Prepared && !rec.RequestedAt.IsZero() {
		began = rec.RequestedAt
		limit = max(bootTimeout-time.Since(began), bootGrace)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var last error
	late := func() error {
		if last == nil {
			last = errors.New("it has no public address")
		}
		return notStartedError{fmt.Errorf("the machine was not ready after %s: %w", time.Since(began).Round(time.Second), last)}
	}
	stopped := func(machine *Machine) bool { return machine != nil && machine.Stopped && !rec.Prepared }
	address := ""
	for address == "" {
		machine, err := p.Find(ctx, m.request(rec))
		switch {
		case err != nil:
			if ctx.Err() == nil {
				last = err
			}
		case machine == nil:
			if time.Since(rec.RequestedAt) > listedAfter {
				return errors.New("the provider accepted the request but lists no machine")
			}
		case machine.Full:
			return noCapacityError{errors.New(machine.Failure)}
		case machine.Failure != "":
			return errors.New(machine.Failure)
		case stopped(machine):
			return notStartedError{errors.New("the machine stopped while it started")}
		default:
			address, last = machine.Address, nil
			if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.Seen = true }); err != nil {
				return err
			}
		}
		if address == "" && sleep(ctx, m.o.PollInterval) != nil {
			return late()
		}
	}
	dir := m.dir(rec.Node.ID)
	if err := writeKnownHosts(dir, address); err != nil {
		return err
	}
	target, err := nodeTarget(dir, address)
	if err != nil {
		return err
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Address, rec.Node.Detail = address, "Waiting for the machine to start"
	}); err != nil {
		return err
	}
	last = errors.New("it does not answer over SSH")
	answered, asked := false, time.Now()
	for {
		wait := lookTimeout
		if !answered {
			wait = min(wait, answerTimeout-time.Since(asked))
		}
		_, hung, err := m.look(ctx, target, readyScript, wait)
		if err == nil {
			break
		}
		var script *sshtunnel.ScriptError
		switch {
		case errors.As(err, &script) && script.ExitCode == stillStarting:
			answered = true
			doing, _, _ := strings.Cut(script.Output, "\n")
			last = errors.New(strings.TrimSpace(doing))
		case script != nil:
			return fmt.Errorf("the machine did not start properly: %w", err)
		// While it boots, a machine refuses connections, and then logins until cloud-init has written the keys.
		case !hung && ctx.Err() == nil:
			last = err
		}
		if script == nil && ctx.Err() == nil {
			if machine, err := p.Find(ctx, m.request(rec)); err == nil && stopped(machine) {
				return notStartedError{fmt.Errorf("the machine stopped while it started: %w", last)}
			}
			if !answered && time.Since(asked)+m.o.PollInterval >= answerTimeout {
				return late()
			}
		}
		if sleep(ctx, m.o.PollInterval) != nil {
			return late()
		}
	}
	// One that was stopped holds work, which a small disk is no reason to keep from it.
	for !rec.Prepared {
		out, hung, err := m.look(ctx, target, fmt.Sprintf("want=%d\n", rec.Node.Spec.DiskGB)+diskScript, lookTimeout)
		if err == nil {
			m.o.Logger.Info("cloud node disk", "node", rec.Node.ID, "orderedGB", rec.Node.Spec.DiskGB, "sizeAndFreeBytes", strings.Join(strings.Fields(out), " "))
			break
		}
		if errors.As(err, new(*sshtunnel.ScriptError)) {
			return fmt.Errorf("the machine does not use its whole disk: %w", err)
		}
		if !hung && ctx.Err() == nil {
			last = err
		}
		if sleep(ctx, m.o.PollInterval) != nil {
			return late()
		}
	}
	return m.change(n, func(rec *store.CloudNodeRecord) {
		rec.Node.Phase, rec.Node.Detail = protocol.CloudNodeInstalling, ""
	})
}

// fileScript returns a script that writes content to a file and runs command with it as $f, so that a command in it that reads its input does not swallow the rest. The content is a here-document, because an argument could not hold a script of this size.
func fileScript(content, command string) string {
	return "umask 077\nf=$(mktemp) || exit 1\ntrap 'rm -f \"$f\"' EXIT\nbase64 -d >\"$f\" <<'KAJI_SETUP'\n" + wrap(base64.StdEncoding.EncodeToString([]byte(content))) + "KAJI_SETUP\n" + command + " </dev/null\n"
}

// provision installs the tools that an image would have had.
func (m *Manager) provision(ctx context.Context, n *node, target sshtunnel.Target) error {
	doing := "Installing the tools of the image " + m.record(n).Provision
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		if rec.ProvisionAt.IsZero() {
			rec.ProvisionAt = time.Now().UTC()
		}
		rec.Node.InstallingTools, rec.Node.Detail = true, doing
	}); err != nil {
		return err
	}
	rec := m.record(n)
	limit := max(toolsTimeout-time.Since(rec.ProvisionAt), toolsGrace)
	env, layers := ownHome, provisionLayers(rec.Provision)
	if rec.Node.Spec.BuildsImage {
		env, layers = "", imageLayers(rec.Provision, rec.Node.Arch)
	}
	err := m.installFor(ctx, target, env, limit, func(tool string) {
		m.o.Logger.Info("cloud node installs", "node", rec.Node.ID, "tool", tool)
		m.detail(n, doing+": "+tool)
	}, layers...)
	if err != nil {
		return err
	}
	took := time.Since(rec.ProvisionAt).Round(time.Second)
	m.o.Logger.Info("cloud node has its tools", "node", rec.Node.ID, "image", rec.Provision, "took", took)
	return m.change(n, func(rec *store.CloudNodeRecord) { rec.ProvisionDone, rec.Node.InstallingTools = true, false })
}

// machineFault is the status of provision.sh when a download, a mirror or a step that hangs ended it, which another machine may not have.
const machineFault = 75

// toolLine begins the lines in which provision.sh says what it does next.
const toolLine = "provision: "

// ownHome has provision.sh put what belongs to a user into the home folder of the account that runs it, which exists already.
const ownHome = `KAJI_SEED="$HOME"`

// install puts the tools of image layers on a node within limit, and gives up one that prints nothing for toolsSilence. say hears of each tool; it may be nil.
func (m *Manager) install(ctx context.Context, target sshtunnel.Target, limit time.Duration, say func(tool string), layers ...string) error {
	return m.installFor(ctx, target, ownHome, limit, say, layers...)
}

// installFor is install with the variables of provision.sh in env.
func (m *Manager) installFor(ctx context.Context, target sshtunnel.Target, env string, limit time.Duration, say func(tool string), layers ...string) error {
	run, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var silent atomic.Bool
	watch := time.AfterFunc(toolsSilence, func() { silent.Store(true); cancel() })
	defer watch.Stop()
	var mu sync.Mutex
	doing, last := "", ""
	line := func(text string) {
		if text = strings.TrimSpace(text); text == "" {
			return
		}
		watch.Reset(toolsSilence)
		tool, ok := strings.CutPrefix(text, toolLine)
		mu.Lock()
		last = text
		if ok {
			doing = tool
		}
		mu.Unlock()
		if ok && say != nil && run.Err() == nil {
			say(tool)
		}
	}
	// A run whose connection was lost may go on until it prints something, and the lock keeps the next one from working beside it. curl and apt write to stderr why they wait.
	script := "exec 2>&1\n" + fileScript(provisionScript, `sudo flock /run/kaji-provision.lock env `+env+` bash "$f" install `+strings.Join(layers, " "))
	exec := m.o.RunLines
	if exec == nil {
		exec = func(ctx context.Context, t sshtunnel.Target, script string, _ func(string)) (string, error) {
			return m.o.Run(ctx, t, script)
		}
	}
	began := time.Now()
	out, err := exec(run, target, script, line)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.o.Logger.Warn("tools of a cloud node not installed", "layers", strings.Join(layers, " "), "after", time.Since(began).Round(time.Second), "error", err, "output", out)
	if script := new(sshtunnel.ScriptError); errors.As(err, &script) {
		if script.ExitCode == machineFault {
			return stuckError{err}
		}
		return err // it would fail on another machine too
	}
	mu.Lock()
	defer mu.Unlock()
	at := ""
	if doing != "" {
		at = " at " + doing
	}
	if last != "" && last != toolLine+doing {
		at += ", after it printed: " + last
	}
	if silent.Load() {
		return stuckError{fmt.Errorf("it printed nothing for %s%s", toolsSilence, at)}
	}
	if run.Err() != nil {
		return stuckError{fmt.Errorf("it was not done after %s%s", time.Since(began).Round(time.Second), at)}
	}
	return stuckError{fmt.Errorf("the connection was lost%s: %w", at, err)}
}

// TokenLimit returns what the settings in force let the EveryAPI token of a cloud node spend; ok is false for a node that does not exist.
func (m *Manager) TokenLimit(host string) (limit float64, ok bool) {
	n := m.byHost(host)
	if n == nil {
		return 0, false
	}
	spec := m.record(n).Node.Spec
	c, known := protocol.CloudAccountConfig(m.o.Config(), spec.Provider, spec.Account)
	return c.EveryAPIQuota(), known
}

// tokenName names the EveryAPI token and the deploy keys of a node.
func tokenName(id string) string { return "kaji-node-" + id }

// signIn gives a new node its own EveryAPI token, once. It goes over SSH, because programs on the machine can read the user data at any time, and it is stored on the node only.
func (m *Manager) signIn(ctx context.Context, n *node, target sshtunnel.Target) error {
	rec := m.record(n)
	m.detail(n, "Signing in to EveryAPI")
	ctx, cancel := context.WithTimeout(ctx, tokenTimeout)
	defer cancel()
	// Ends the token of an attempt that was interrupted, and shows that the account can be used: from here on, the node stays listed until its token is revoked.
	if err := m.o.Tokens.Revoke(ctx, tokenName(rec.Node.ID)); err != nil {
		return err
	}
	// Saved first, so that a token from a request whose answer is lost is revoked with the node.
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.TokenRequested = true }); err != nil {
		return err
	}
	if err := m.issued(rec, protocol.NodeCredential{Kind: protocol.NodeCredentialEveryAPI, LimitUSD: rec.TokenQuotaUSD, ExpiresAt: time.Now().UTC().Add(tokenTTL)}); err != nil {
		return err
	}
	token, err := m.o.Tokens.Issue(ctx, tokenName(rec.Node.ID), rec.Node.Address, rec.TokenQuotaUSD)
	if err != nil {
		return err
	}
	m.credential(true, rec.Node, protocol.NodeCredential{Kind: protocol.NodeCredentialEveryAPI, ExpiresAt: time.Now().UTC().Add(tokenTTL)})
	script, err := tokenScript(token)
	if err != nil {
		return err
	}
	if _, err := m.o.Run(ctx, target, script); err != nil {
		// What a tool prints about a key could contain it.
		return errors.New(strings.ReplaceAll(err.Error(), token.Key, "[key]"))
	}
	return m.change(n, func(rec *store.CloudNodeRecord) { rec.TokenDone = true })
}

// issued records a credential of a node before it is created.
func (m *Manager) issued(rec store.CloudNodeRecord, c protocol.NodeCredential) error {
	if m.o.Ledger == nil {
		return nil
	}
	now := time.Now().UTC()
	c.Node, c.NodeName, c.Name, c.InstalledAt = hostID(rec.Node.ID), displayName(rec.Node), tokenName(rec.Node.ID), &now
	return m.o.Ledger.CloudIssued(c)
}

func (m *Manager) revoked(id, kind, scope string) {
	if m.o.Ledger == nil {
		return
	}
	if err := m.o.Ledger.CloudRevoked(hostID(id), kind, scope); err != nil {
		m.o.Logger.Warn("record the end of a cloud node's credential", "node", id, "error", err)
	}
}

// revokeToken ends the EveryAPI token of a node that is to be destroyed.
func (m *Manager) revokeToken(n *node) error {
	rec := m.record(n)
	if !rec.TokenRequested || m.o.Tokens == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.ctx, callTimeout)
	defer cancel()
	if err := m.o.Tokens.Revoke(ctx, tokenName(rec.Node.ID)); err != nil {
		return fmt.Errorf("the EveryAPI token %s could not be revoked: %w", tokenName(rec.Node.ID), err)
	}
	m.revoked(rec.Node.ID, protocol.NodeCredentialEveryAPI, "")
	m.credential(false, rec.Node, protocol.NodeCredential{Kind: protocol.NodeCredentialEveryAPI})
	return m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.TokenRequested = false
		return nil
	})
}

// setup runs the user's script.
func (m *Manager) setup(ctx context.Context, n *node, target sshtunnel.Target) error {
	id := m.record(n).Node.ID
	script, ok, err := m.o.Secrets.GetInternal(setupKey(id))
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("it is no longer there")
	}
	m.detail(n, "Running the setup script")
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	if _, err := m.o.Run(ctx, target, fileScript(script, `bash "$f"`)); err != nil {
		return err
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) { rec.SetupDone = true }); err != nil {
		return err
	}
	return m.o.Secrets.DeleteInternal(setupKey(id))
}

// wrap breaks base64 into lines.
func wrap(s string) string {
	if len(s) == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s) + (len(s)+75)/76)
	for i := 0; i < len(s); i += 76 {
		end := min(i+76, len(s))
		b.WriteString(s[i:end])
		b.WriteByte('\n')
	}
	return b.String()
}

// link waits until the node answers over the connection placement uses.
func (m *Manager) link(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, linkTimeout)
	defer cancel()
	for {
		_, err := m.activity(ctx, id)
		if err == nil {
			return nil
		}
		if sleep(ctx, m.o.PollInterval) != nil {
			return err
		}
	}
}

func (m *Manager) activity(ctx context.Context, id string) (protocol.CloudActivity, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var a protocol.CloudActivity
	return a, m.o.Hosts.Call(ctx, hostID(id), protocol.MsgCloudActivityReq, nil, &a)
}

// deletedOutside is why a node ends whose machine the provider listed no more twice in a row, lostInterval apart.
const deletedOutside = "the provider no longer lists the machine; it was deleted outside Kaji"

// watch destroys a ready node once it was idle for long enough, and notices when its machine is gone.
func (m *Manager) watch(n *node) {
	id := m.record(n).Node.ID
	var askedProvider time.Time
	missing, silences := 0, 0
	for sleep(n.step, checkInterval) == nil {
		a, err := m.activity(n.step, id)
		if n.step.Err() != nil {
			return
		}
		if err != nil {
			// Not idle: it may be working behind a broken connection.
			silent := err
			m.detail(n, "The node does not answer: "+silent.Error())
			// Its sessions may go on, and need the next token. That goes over SSH, without the node's daemon.
			m.keepAccess(n)
			if m.record(n).Node.Pool && m.overBudget(n) {
				if m.hold(n, protocol.CloudActivity{Working: []string{"unknown"}}); m.record(n).Node.Phase != protocol.CloudNodeReady {
					return
				}
			}
			if time.Since(askedProvider) < lostInterval {
				continue
			}
			askedProvider = time.Now()
			rec := m.record(n)
			p, err := m.provider(rec.Node.Spec)
			if err != nil {
				continue
			}
			ctx, cancel := context.WithTimeout(n.step, callTimeout)
			machine, err := p.Find(ctx, m.request(rec))
			cancel()
			if err == nil && machine == nil {
				if missing++; missing > 1 {
					m.mustCondemn(n, deletedOutside)
				}
				continue
			}
			missing = 0
			if err != nil {
				continue // this computer may be the one without a network
			}
			if silences++; m.silent(n, machine.Stopped, silences, silent) {
				return
			}
			continue
		}
		missing, silences = 0, 0
		if m.record(n).Node.Pool && m.overBudget(n) {
			if m.hold(n, a); m.record(n).Node.Phase != protocol.CloudNodeReady {
				return
			}
		}
		m.keepAccess(n)
		if m.lacksAndroid(n) {
			m.keepAndroid(n)
		}
		if !m.record(n).RemoteDesktopDefaulted {
			m.ensureRemoteDesktop(n.step, n)
		}
		m.observe(n, a)
	}
}

// silent deals with a node that gives no answer although its provider has the machine, for the times-th time. It reports whether the node is stopped now.
func (m *Manager) silent(n *node, stopped bool, times int, why error) bool {
	rec := m.record(n)
	if rec.Node.Pool && stopped {
		// Such as by a program on it that shut it down. It costs only its disk, and nothing else would start it.
		m.o.Logger.Warn("cloud node was stopped outside Kaji", "node", rec.Node.ID)
		return m.paused(n, "Its machine was stopped outside Kaji; it goes on when the budget allows") == nil
	}
	if times == silencesToTell {
		state := "its machine runs and costs money"
		if stopped {
			state = "its machine is stopped"
		}
		m.event(protocol.HookCloudStepFailed, rec.Node, protocol.HookCloud{Step: "reach the node", Error: fmt.Sprintf("it does not answer, but %s: %v", state, why), CostUSD: m.costOf(rec.Node.ID)})
	}
	if !rec.Node.Pool || times < silencesToRestart {
		return false
	}
	if err := m.stopMachine(n); err != nil {
		m.o.Logger.Warn("stop cloud node that does not answer", "node", rec.Node.ID, "error", err)
		return false
	}
	m.o.Logger.Warn("cloud node that does not answer is started again", "node", rec.Node.ID, "error", why)
	return m.paused(n, "Stopped to start it again, as it did not answer: "+why.Error()) == nil
}

// diskFull is what a node says about itself while it has less free space than placement keeps.
const diskFull = "its disk is full, so it takes no new work"

// notDestroyed comes before the reason why an idle node is still there.
const notDestroyed = "it is idle for too long, but could not be destroyed: "

// waitingIdle is how long a node is kept for a session that goes on later. Its history exists only on the node, so this is enough for somebody who answers the next day.
const waitingIdle = 24 * time.Hour

// keptForWaiting reports whether a node is still kept for the sessions on it that go on later.
func keptForWaiting(node protocol.CloudNode, a protocol.CloudActivity, now time.Time) bool {
	return len(a.Waiting) > 0 && (node.WaitingSince == nil || now.Sub(*node.WaitingSince) < waitingIdle)
}

// refusalsToTell is after how many failed attempts in a row, one per check, a node that is idle for too long is an event. A single one can meet work that just begins.
const refusalsToTell = 3

// observe updates the idle time of a node with what it answered, and destroys the node when it is due.
func (m *Manager) observe(n *node, a protocol.CloudActivity) {
	now := time.Now().UTC()
	due, unsaved, ran, inspected := false, len(a.Unsaved) > 0, false, false
	err := m.change(n, func(rec *store.CloudNodeRecord) {
		gap := now.Sub(rec.CheckedAt)
		rec.CheckedAt, rec.Node.Detail, rec.Node.OverdueSince = now, "", nil
		inspected = len(a.Working) > 0 && a.OnlyInspecting
		if inspected {
			rec.Node.Detail = "Only looked at, which does not count as work: " + strings.Join(a.Working, ", ")
		} else if len(a.Working) > 0 {
			ran = true
			rec.Node.IdleSince, rec.Node.WaitingSince, rec.Node.Detail = nil, nil, "Working: "+strings.Join(a.Working, ", ")
			if a.DiskFull {
				rec.Node.Detail += "; " + diskFull
			}
			return
		}
		if rec.Node.IdleSince == nil {
			rec.Node.IdleSince = &now
		} else {
			since := *rec.Node.IdleSince
			if gap > staleCheck {
				since = since.Add(gap)
			}
			if last := now.Add(-time.Duration(a.QuietSeconds) * time.Second); last.After(since) {
				since, ran = last, true // something ran between two checks
			}
			rec.Node.IdleSince = &since
			if rec.Node.WaitingSince != nil && gap > staleCheck {
				rec.Node.WaitingSince = new(rec.Node.WaitingSince.Add(gap))
			}
		}
		if ran || len(a.Waiting) == 0 {
			rec.Node.WaitingSince = nil
		}
		if rec.Node.WaitingSince == nil && len(a.Waiting) > 0 {
			rec.Node.WaitingSince = new(*rec.Node.IdleSince)
		}
		limit := time.Duration(rec.Node.Spec.IdleMinutes) * time.Minute
		if unsaved {
			// A full node of the pool takes no work, and what it costs may be what keeps its replacement away.
			if !a.DiskFull || !rec.Node.Pool {
				limit = max(limit, unsavedIdle)
			}
			rec.Node.Detail = "Kept for work that exists nowhere else: " + strings.Join(a.Unsaved, ", ")
			if n.salvageErr != "" {
				rec.Node.Detail += "; it could not be copied here: " + n.salvageErr
			}
		}
		if len(a.Waiting) > 0 {
			limit = max(limit, rec.Node.WaitingSince.Add(waitingIdle).Sub(*rec.Node.IdleSince))
			if keptForWaiting(rec.Node, a, now) {
				rec.Node.Detail = strings.TrimSuffix("Kept for up to a day for sessions that wait: "+strings.Join(a.Waiting, ", ")+"; "+rec.Node.Detail, "; ")
			}
		}
		if a.DiskFull {
			rec.Node.Detail = strings.TrimPrefix(rec.Node.Detail+"; "+diskFull, "; ")
		}
		if rec.Node.Spec.IdleMinutes == protocol.CloudIdleNever || now.Sub(*rec.Node.IdleSince) < limit {
			return
		}
		over := rec.Node.IdleSince.Add(limit)
		// An inspection ends by itself, and the node goes then.
		rec.Node.OverdueSince, due = &over, !inspected
		if !unsaved && n.refusal != "" {
			rec.Node.Detail = strings.TrimPrefix(rec.Node.Detail+"; "+notDestroyed+n.refusal, "; ")
		}
	})
	if err != nil {
		if !errors.Is(err, errDestroying) {
			m.o.Logger.Warn("save cloud node", "error", err)
		}
		return
	}
	if inspected {
		// It did not say what is unsaved, and the pauses between the attempts go on.
		return
	}
	if !unsaved {
		n.salvageErr = ""
	}
	if !unsaved || ran {
		n.salvageAt, n.salvagePause = time.Time{}, 0
	}
	if !due || unsaved {
		n.refusals, n.refusal = 0, ""
	}
	if !due {
		return
	}
	if unsaved {
		m.salvage(n)
		return
	}
	n.quiet.Lock()
	defer n.quiet.Unlock()
	err = m.quiesce(n.step, n, func(a protocol.CloudActivity) error {
		if len(a.Working)+len(a.Unsaved) > 0 || keptForWaiting(m.record(n).Node, a, time.Now()) {
			return errors.New("the node has work again")
		}
		return nil
	})
	if err == nil {
		m.o.Logger.Info("destroying idle cloud node", "node", m.record(n).Node.ID)
		err = m.condemn(n, "")
	}
	if err == nil || n.step.Err() != nil {
		return
	}
	id := m.record(n).Node.ID
	m.o.Logger.Warn("idle cloud node kept", "node", id, "reason", err)
	n.refusal = err.Error()
	if n.refusals++; n.refusals == refusalsToTell {
		m.event(protocol.HookCloudStepFailed, m.record(n).Node, protocol.HookCloud{Step: "destroy the idle node", Error: n.refusal, CostUSD: m.costOf(id)})
	}
}

// destroy deletes the machine and does not give up before the provider no longer lists it.
func (m *Manager) destroy(n *node) {
	rec := m.record(n)
	id := rec.Node.ID
	// First, so that nothing is placed there any more.
	if err := m.o.Hosts.Remove(hostID(id)); err != nil {
		m.o.Logger.Warn("remove cloud node host", "node", id, "error", err)
	}
	tries := 0
	for delay := destroyRetry; ; delay = min(delay*2, destroyRetryMax) {
		// Before the machine, but a token or key that cannot be revoked does not keep the machine and its cost.
		tokenErr := errors.Join(m.revokeToken(n), m.removeDeployKeys(n))
		gone, err := m.destroyOnce(rec)
		if m.ctx.Err() != nil {
			return
		}
		waiting := "Waiting for the provider to delete the machine"
		if rec.Failure != "" {
			// Error is for what keeps it from being destroyed.
			waiting += ", because " + rec.Failure
		}
		if err == nil && gone {
			waiting = "The machine is gone"
			// Without a request there is no machine, so nothing is counted or looked for any more while the keys cannot be revoked.
			err = m.save(n, func(r *store.CloudNodeRecord) error {
				r.RequestedAt, rec.RequestedAt = time.Time{}, time.Time{}
				return nil
			})
			if err == nil && tokenErr == nil {
				err = m.finish(n)
			}
			if err == nil && tokenErr == nil {
				m.event(protocol.HookCloudDestroyed, rec.Node, protocol.HookCloud{CostUSD: m.costOf(id), Error: rec.Failure, Salvaged: rec.Salvaged})
				return
			}
		}
		err = errors.Join(err, tokenErr)
		message := ""
		if err != nil {
			message = err.Error()
			m.o.Logger.Warn("destroy cloud node", "node", id, "error", err)
			if tries++; tries == destroyFailures {
				m.event(protocol.HookCloudDestroyFailed, rec.Node, protocol.HookCloud{CostUSD: m.costOf(id), Error: message})
			}
		}
		if err := m.save(n, func(rec *store.CloudNodeRecord) error {
			rec.Node.Error, rec.Node.Detail = message, waiting
			return nil
		}); err != nil {
			m.o.Logger.Warn("save cloud node", "node", id, "error", err)
		}
		if sleep(m.ctx, delay) != nil {
			return
		}
		m.mu.Lock()
		forgotten := m.nodes[id] != n
		m.mu.Unlock()
		if forgotten {
			return
		}
	}
}

func (m *Manager) destroyOnce(rec store.CloudNodeRecord) (gone bool, err error) {
	if rec.RequestedAt.IsZero() {
		return true, nil
	}
	p, err := m.provider(rec.Node.Spec)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(m.ctx, requestTimeout)
	defer cancel()
	if err := p.Destroy(ctx, m.request(rec)); err != nil {
		return false, refused(err)
	}
	machine, err := p.Find(ctx, m.request(rec))
	if err != nil || machine != nil {
		return false, refused(err)
	}
	return rec.Seen || time.Since(rec.RequestedAt) > listedAfter, nil
}

// finish ends a node whose machine is gone. One that failed stays listed with the reason; forgetFailed ends that for nodes of the pool.
func (m *Manager) finish(n *node) error {
	rec := m.record(n)
	if rec.Failure == "" {
		return m.drop(n)
	}
	m.cleanup(rec.Node.ID)
	return m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.Node.Phase, rec.Node.Error, rec.Node.Detail, rec.Node.HostID = protocol.CloudNodeFailed, rec.Failure, "", ""
		rec.FailedAt = time.Now().UTC()
		return nil
	})
}
