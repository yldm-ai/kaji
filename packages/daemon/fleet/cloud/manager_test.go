//go:build !js

package cloud

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-github/v94/github"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
	"go.yaml.in/yaml/v3"
)

// world is everything around a manager: a provider, its machines, their daemons and the daemon's own store. Tests run in a synctest bubble, so the minutes pass at once.
type world struct {
	read                   []string // the repositories of each token that only reads
	readErr, readScriptErr error
	mu                     sync.Mutex

	account    string // the credentials' account; machines belong to one
	machines   map[string]string
	creates    int
	destroys   int
	userData   string
	createErr  error
	zones      string   // what an offer says when the zone was left open: the first one is the choice
	full       []string // zones without a machine
	asked      []string // the zones machines were requested in
	destroyErr error
	failure    string // reported by the provider
	createTime time.Duration
	unlisted   bool // the provider does not list its machines yet

	config  map[string]protocol.CloudProviderConfig
	records map[string]store.CloudNodeRecord
	saveErr error
	secrets map[string]string

	// fullLater are zones that take a request and say only then that they have no machine.
	fullLater []string
	// stopsIn are zones whose machines stop as soon as they were made.
	stopsIn []string
	// refuses are the accounts that create no machine.
	refuses []string
	// refusedTypes are the machine types that no account may have.
	refusedTypes []string
	// overQuota are the machine types that have more cores than the accounts may use, and unpriced those that no provider quotes.
	overQuota, unpriced []string
	types               []string // asked for
	hosts               map[string]string
	nodeConfig          map[string]protocol.DaemonConfig
	configSets          int
	activity            protocol.CloudActivity
	holdErr             error  // refuses to hold new work
	quiet               int64  // seconds since a session last changed
	onHold              func() // runs when a node is asked to take no new work
	held                bool
	released            int
	callErr             error
	// packed is the archive with the unsaved work of the node, fetched what of it arrives, and packErr why there is none.
	packed, fetched string
	packErr         error
	// state names the files of the node now, and packedState those that were packed.
	state, packedState string
	onFetch            func()
	events             []string
	last               protocol.HookCloud
	cloned             []string

	rates     []store.CloudSpend
	ledgerErr error
	stopped   map[string]bool
	stops     int
	stopErr   error
	findErr   error
	// onStart runs when the provider is asked to start a stopped machine, whose start fails with what it returns.
	onStart  func() error
	alerts   int
	refusals []string // what OnRefused heard

	scripts    []string
	androidErr error
	runErr     error
	// onRun answers a script in place of runErr, and may take its time.
	onRun      func(ctx context.Context, script string) (string, error)
	installErr error

	project string // the folder of the project that nodes are for
	tokens  map[string]string
	// tokenErr fails requests for tokens, signInErr the script that uses one.
	tokenErr   error
	unready    map[string]string // providers that do not work on a node, with the reason
	deployKeys map[string]string
	addingKey  func(context.Context) // runs before a deploy key is added
	gitHubErr  error
	foreign    []string // repositories that the account does not administer
	looked     []string // repositories that were asked about
	pool       protocol.CloudPoolConfig
	signInErr  error
	// issued are the GitHub tokens in order, by their value, with the repositories they are for.
	issued   []string
	ended    []string
	appErr   error
	appLacks string
	// appOwners are the accounts that the app is installed on, and ownersAsked how often they were listed.
	appOwners   []string
	ownersAsked int
	// appReads has the app read contents only.
	appReads bool
	// pushes are the tokens of Git in order, as issued has those of gh, and keysAdded counts the deploy keys so far.
	pushes    []string
	keysAdded int
	identity  [2]string
}

func newWorld() *world {
	return &world{machines: map[string]string{}, records: map[string]store.CloudNodeRecord{}, secrets: map[string]string{}, hosts: map[string]string{}, nodeConfig: map[string]protocol.DaemonConfig{}, tokens: map[string]string{}, unready: map[string]string{}, deployKeys: map[string]string{}, identity: [2]string{"Ada O'Neil", "ada@example.com"}, quiet: 1 << 30, stopped: map[string]bool{}}
}

func (w *world) lock() func() { w.mu.Lock(); return w.mu.Unlock }

// limit sets the daily budget of a provider.
func (w *world) limit(provider string, usd float64) {
	w.set(func() { w.config = map[string]protocol.CloudProviderConfig{provider: {DailyBudgetUSD: &usd}} })
}

// set changes the world while a manager uses it.
func (w *world) set(fn func()) {
	defer w.lock()()
	fn()
}

type fakeProvider struct {
	w       *world
	account string
}

func (p fakeProvider) AccountID(context.Context) (string, error) { return p.account, nil }

func (p fakeProvider) Offer(_ context.Context, s protocol.CloudNodeSpec) (Offer, error) {
	price := protocol.CloudPrice{Known: true, Hourly: 0.25, Currency: "USD"}
	if s.InstanceType == "mystery" {
		price = protocol.CloudPrice{Note: "unknown"}
	}
	if slices.Contains(p.w.unpriced, s.InstanceType) {
		return Offer{}, errors.New("no price for " + s.InstanceType)
	}
	zones := ""
	if s.Zone == "" {
		s.Zone, zones, _ = strings.Cut(p.w.zones, " ")
	}
	return Offer{Spec: s, Arch: amd64, Image: "ubuntu", Price: price, Zones: zones}, nil
}

func (p fakeProvider) Create(ctx context.Context, r Request) error {
	if err := sleep(ctx, p.w.createTime); err != nil {
		return err
	}
	defer p.w.lock()()
	p.w.creates++
	p.w.asked = append(p.w.asked, r.Spec.Zone)
	p.w.types = append(p.w.types, r.Spec.InstanceType)
	if slices.Contains(p.w.refusedTypes, r.Spec.InstanceType) {
		return typeRefusedError{errors.New("not authorized")}
	}
	if slices.Contains(p.w.full, r.Spec.Zone) {
		return noCapacityError{errors.New(r.Spec.Zone + " is full")}
	}
	if slices.Contains(p.w.refuses, p.account) || slices.Contains(p.w.overQuota, r.Spec.InstanceType) {
		return errors.New("quota exceeded")
	}
	if p.w.createErr != nil {
		return p.w.createErr
	}
	p.w.machines[r.NodeID], p.w.userData = p.account, r.UserData
	return nil
}

func (p fakeProvider) Find(_ context.Context, r Request) (*Machine, error) {
	defer p.w.lock()()
	if p.w.findErr != nil {
		return nil, p.w.findErr
	}
	if p.w.machines[r.NodeID] != p.account || p.w.unlisted {
		return nil, nil
	}
	if slices.Contains(p.w.fullLater, r.Spec.Zone) {
		return &Machine{Failure: r.Spec.Zone + " is full", Full: true}, nil
	}
	return &Machine{Address: testAddress, Failure: p.w.failure, Stopped: p.w.stopped[r.NodeID] || slices.Contains(p.w.stopsIn, r.Spec.Zone)}, nil
}

func (p fakeProvider) Stop(_ context.Context, r Request) error {
	defer p.w.lock()()
	p.w.stops++
	if p.w.stopErr != nil {
		return p.w.stopErr
	}
	p.w.stopped[r.NodeID] = true
	return nil
}

func (p fakeProvider) Start(_ context.Context, r Request) error {
	defer p.w.lock()()
	if p.w.onStart != nil {
		if err := p.w.onStart(); err != nil {
			return err
		}
	}
	delete(p.w.stopped, r.NodeID)
	return nil
}

func (p fakeProvider) Destroy(_ context.Context, r Request) error {
	defer p.w.lock()()
	p.w.destroys++
	if p.w.destroyErr != nil {
		return p.w.destroyErr
	}
	delete(p.w.machines, r.NodeID)
	return nil
}

func (w *world) SetCloudRate(node, account string, at time.Time, hourly float64) error {
	defer w.lock()()
	if w.ledgerErr != nil {
		return w.ledgerErr
	}
	for i := range w.rates {
		if s := &w.rates[i]; s.NodeID == node && s.End.IsZero() {
			if s.HourlyUSD == hourly {
				return nil
			}
			s.End = at
		}
	}
	if hourly > 0 {
		w.rates = append(w.rates, store.CloudSpend{NodeID: node, Account: account, Start: at, HourlyUSD: hourly})
	}
	return nil
}

func (w *world) ListCloudSpend(since time.Time) ([]store.CloudSpend, error) {
	defer w.lock()()
	if w.ledgerErr != nil {
		return nil, w.ledgerErr
	}
	var out []store.CloudSpend
	for _, s := range w.rates {
		if s.End.IsZero() || s.End.After(since) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (w *world) SaveCloudNode(rec store.CloudNodeRecord) error {
	defer w.lock()()
	if w.saveErr != nil {
		return w.saveErr
	}
	w.records[rec.Node.ID] = rec
	return nil
}

func (w *world) DeleteCloudNode(id string) error {
	defer w.lock()()
	delete(w.records, id)
	return nil
}

func (w *world) ListCloudNodes() ([]store.CloudNodeRecord, error) {
	defer w.lock()()
	return slices.Collect(maps.Values(w.records)), nil
}

func (w *world) GetInternal(key string) (string, bool, error) {
	defer w.lock()()
	v, ok := w.secrets[key]
	return v, ok, nil
}

func (w *world) SetInternal(key, value string) error {
	defer w.lock()()
	w.secrets[key] = value
	return nil
}

func (w *world) DeleteInternal(key string) error {
	defer w.lock()()
	delete(w.secrets, key)
	return nil
}

func (w *world) Add(id, _, url string) error {
	defer w.lock()()
	w.hosts[id] = url
	return nil
}

func (w *world) Remove(id string) error {
	defer w.lock()()
	delete(w.hosts, id)
	return nil
}

func (w *world) CloudHosts() ([]string, error) {
	defer w.lock()()
	return slices.Collect(maps.Keys(w.hosts)), nil
}

func (w *world) Call(_ context.Context, id, msgType string, req, out any) error {
	defer w.lock()()
	if w.hosts[id] == "" {
		return errors.New("no such host")
	}
	if w.callErr != nil {
		return w.callErr
	}
	switch msgType {
	case protocol.MsgCloudActivityReq:
		a := w.activity
		a.QuietSeconds = w.quiet
		*out.(*protocol.CloudActivity) = a
	case protocol.MsgDaemonPrepareRestartReq:
		if w.holdErr != nil {
			return w.holdErr
		}
		if w.held = true; w.onHold != nil {
			w.onHold()
		}
		out.(*protocol.DaemonPrepareRestartResponse).Ready = true
	case protocol.MsgDaemonPrepareRestartCancelReq:
		w.held = false
		w.released++
	case protocol.MsgCloudSalvageReq:
		if w.packErr != nil {
			return w.packErr
		}
		sum := sha256.Sum256([]byte(w.packed))
		*out.(*protocol.CloudSalvage) = protocol.CloudSalvage{Path: "/node/work.tar.gz", Size: int64(len(w.packed)), SHA256: hex.EncodeToString(sum[:]), State: w.packedState}
	case protocol.MsgCloudSalvageStateReq:
		*out.(*protocol.CloudSalvage) = protocol.CloudSalvage{State: w.state}
	case protocol.MsgProjectListReq:
		list := []protocol.Project{}
		for _, repo := range w.cloned {
			list = append(list, protocol.Project{RemoteURL: repo})
		}
		*out.(*[]protocol.Project) = list
	case protocol.MsgProvidersListReq:
		var list []protocol.ProviderSnapshotEntry
		for _, id := range []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID, protocol.EveryAPIPiProviderID, protocol.EveryAPIOpenCodeProviderID} {
			p := protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady}
			if why := w.unready[id]; why != "" {
				p.Status, p.Error = protocol.ProviderStatusUnavailable, why
			}
			list = append(list, p)
		}
		*out.(*[]protocol.ProviderSnapshotEntry) = list
	case protocol.MsgDaemonConfigGetReq:
		*out.(*protocol.DaemonConfig) = w.nodeConfig[id]
	case protocol.MsgDaemonConfigSetReq:
		cfg := req.(protocol.DaemonConfig)
		w.nodeConfig[id] = cfg
		w.configSets++
		if out != nil {
			*out.(*protocol.DaemonConfig) = cfg
		}
	case protocol.MsgGitCloneReq:
		w.cloned = append(w.cloned, req.(map[string]string)["repo"])
	default:
		return errors.New("unexpected call " + msgType)
	}
	return nil
}

func (w *world) Administers(_ context.Context, repo string) (bool, error) {
	defer w.lock()()
	w.looked = append(w.looked, repo)
	return !slices.Contains(w.foreign, repo), w.gitHubErr
}

func (w *world) AddKey(ctx context.Context, repo, title, publicKey string) error {
	if w.addingKey != nil {
		w.addingKey(ctx)
	}
	defer w.lock()()
	w.keysAdded++
	if w.gitHubErr == nil {
		w.deployKeys[repo+" "+title] = publicKey
	}
	return w.gitHubErr
}

func (w *world) RemoveKey(_ context.Context, repo, title string) error {
	defer w.lock()()
	if w.gitHubErr == nil {
		delete(w.deployKeys, repo+" "+title)
	}
	return w.gitHubErr
}

const testKey = "sk-everyapi-n0de"

func (w *world) Issue(_ context.Context, name, address string, quotaUSD float64) (Token, error) {
	defer w.lock()()
	if w.tokenErr != nil {
		return Token{}, w.tokenErr
	}
	w.tokens[name] = fmt.Sprintf("%s %v", address, quotaUSD)
	return Token{Key: testKey, Gateway: "https://gateway.example"}, nil
}

func (w *world) Revoke(_ context.Context, name string) error {
	defer w.lock()()
	if w.tokenErr != nil {
		return w.tokenErr
	}
	delete(w.tokens, name)
	return nil
}

func (w *world) Owners(context.Context, protocol.CloudGitHubApp) ([]string, error) {
	defer w.lock()()
	w.ownersAsked++
	return w.appOwners, w.appErr
}

func (w *world) FindAccess(_ context.Context, app protocol.CloudGitHubApp, repos []string) (GitHubAccess, error) {
	defer w.lock()()
	if w.appErr != nil {
		return GitHubAccess{}, w.appErr
	}
	if len(repos) == 1 {
		w.looked = append(w.looked, repos[0])
		if slices.Contains(w.foreign, repos[0]) {
			return GitHubAccess{}, appRefusal("the GitHub App is not installed on " + repos[0])
		}
	}
	contents, write := "write", "write"
	if w.appReads {
		contents = "read"
	}
	repos = slices.DeleteFunc(slices.Clone(repos), func(r string) bool { return r == w.appLacks || !sameGitHubOwner(r, repos[0]) })
	return GitHubAccess{Installation: 1, Login: fmt.Sprintf("app-%d[bot]", app.ID), Repos: repos, Permissions: &github.InstallationPermissions{Contents: &contents, PullRequests: &write}}, nil
}

func (w *world) IssueToken(_ context.Context, _ protocol.CloudGitHubApp, access GitHubAccess) (GitHubToken, error) {
	defer w.lock()()
	t := GitHubToken{GitHubAccess: access, Value: fmt.Sprintf("ghs_%d", len(w.issued)), ExpiresAt: time.Now().Add(time.Hour)}
	if access.Permissions.PullRequests == nil {
		t.Value = fmt.Sprintf("ghs_push_%d", len(w.pushes))
		w.pushes = append(w.pushes, strings.Join(access.Repos, " "))
		return t, nil
	}
	w.issued = append(w.issued, strings.Join(access.Repos, " "))
	return t, nil
}

func (w *world) ReadToken(_ context.Context, _ protocol.CloudGitHubApp, repos []string) (GitHubToken, error) {
	defer w.lock()()
	if w.readErr != nil {
		return GitHubToken{}, w.readErr
	}
	t := GitHubToken{GitHubAccess: GitHubAccess{Repos: repos}, Value: fmt.Sprintf("ghs_read_%d", len(w.read)), ExpiresAt: time.Now().Add(time.Hour)}
	w.read = append(w.read, strings.Join(repos, " "))
	return t, nil
}

func (w *world) RevokeToken(_ context.Context, token string) error {
	defer w.lock()()
	w.ended = append(w.ended, token)
	return nil
}

func (w *world) manager(t *testing.T, dir string) *Manager {
	t.Helper()
	m := NewManager(Options{
		Config: func() map[string]protocol.CloudProviderConfig { defer w.lock()(); return w.config },
		Store:  w, Secrets: w, Hosts: w, Dir: dir, SalvageDir: dir + "-salvage", OnChange: func() {}, Logger: slog.New(slog.DiscardHandler),
		Open: func(_ string, credentials map[string]string) (Provider, error) {
			return fakeProvider{w, cmp.Or(credentials["accessKeyId"], credentials["serviceAccount"], credentials["tenantId"])}, nil
		},
		Tokens:       w,
		DeployKeys:   w,
		GitHubTokens: w,
		GitIdentity: func(context.Context) (string, string) {
			defer w.lock()()
			return w.identity[0], w.identity[1]
		},
		Pool: func() protocol.CloudPool {
			defer w.lock()()
			p, _, err := w.pool.Resolve(w.config)
			if err != nil {
				panic(err)
			}
			return p
		},
		Project:     func(string, string) (string, error) { return w.project, nil },
		Installable: func(string) error { return nil },
		Install: func(context.Context, sshtunnel.Target, func(string)) error {
			defer w.lock()()
			return w.installErr
		},
		Run: func(ctx context.Context, _ sshtunnel.Target, script string) (string, error) {
			if w.onRun != nil {
				return w.onRun(ctx, script)
			}
			defer w.lock()()
			w.scripts = append(w.scripts, script)
			if w.readScriptErr != nil && strings.Contains(script, "ghs_read_") {
				return "", w.readScriptErr
			}
			if w.signInErr != nil && strings.Contains(script, "KAJI_TOKEN") {
				return "", w.signInErr
			}
			if w.androidErr != nil && strings.HasSuffix(script, " install android </dev/null\n") {
				return "", w.androidErr
			}
			if strings.Contains(script, "ssh-keygen") {
				return "ssh-ed25519 AAAA node\n", w.runErr
			}
			return "", w.runErr
		},
		Fetch: func(_ context.Context, _ sshtunnel.Target, path string, to io.Writer) error {
			defer w.lock()()
			if path != "/node/work.tar.gz" {
				return errors.New("no such file")
			}
			if w.onFetch != nil {
				w.onFetch()
			}
			_, err := io.WriteString(to, w.fetched)
			return err
		},
		OnEvent: func(eventType string, c protocol.HookCloud) {
			defer w.lock()()
			w.events, w.last = append(w.events, eventType), c
		},
		OnAlert: func(protocol.HookCloud) {
			defer w.lock()()
			w.alerts++
		},
		OnRefused: func(ref, _ string, err error) {
			defer w.lock()()
			w.refusals = append(w.refusals, ref+": "+err.Error())
		},
	})
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	return m
}

func login(account string) protocol.CloudLoginRequest {
	return protocol.CloudLoginRequest{Provider: "aws", Credentials: map[string]string{"accessKeyId": account, "secretAccessKey": "s3cret"}}
}

// order approves a node and returns it.
func order(t *testing.T, m *Manager, spec protocol.CloudNodeSpec, setup string) protocol.CloudNode {
	t.Helper()
	spec.Provider = "aws"
	// Plain Ubuntu keeps the other steps out of tests that are not about them.
	spec.Image = cmp.Or(spec.Image, protocol.CloudStockImage)
	if err := m.Login(t.Context(), login("me")); err != nil {
		t.Fatal(err)
	}
	q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: spec, Setup: setup})
	if err != nil {
		t.Fatal(err)
	}
	n, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: q.Price.Hourly, Currency: q.Price.Currency})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func nodesOf(t *testing.T, m *Manager) []protocol.CloudNode {
	t.Helper()
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	return st.Nodes
}

// onlyNode returns the single node, which has to be in a phase.
func onlyNode(t *testing.T, m *Manager, phase protocol.CloudNodePhase) protocol.CloudNode {
	t.Helper()
	nodes := nodesOf(t, m)
	if len(nodes) != 1 || nodes[0].Phase != phase {
		t.Fatalf("nodes = %+v, want one that is %s", nodes, phase)
	}
	return nodes[0]
}

func pass(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// bubble runs a test with a manager in fake time.
func bubble(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		m := w.manager(t, dir)
		defer m.Close()
		fn(t, w, m)
	})
}

func TestNodeComesUpAndIsDestroyedWhenIdle(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{Name: "builder", Repo: "https://example.com/acme/app.git"}, "echo 'install agents'")
		pass(time.Second)
		ready := onlyNode(t, m, protocol.CloudNodeReady)
		if w.creates != 1 || ready.Address != testAddress || !m.OwnsHost(n.HostID) || m.OwnsHost("other") {
			t.Fatalf("node = %+v, creates = %d", ready, w.creates)
		}
		if uri := w.hosts[n.HostID]; !strings.HasPrefix(uri, "ssh://kaji@"+testAddress) {
			t.Fatalf("registered as %q", uri)
		}
		if !slices.Equal(w.cloned, []string{"https://example.com/acme/app.git"}) {
			t.Fatalf("cloned %v", w.cloned)
		}
		if len(w.scripts) != 4 || w.scripts[0] != readyScript || w.scripts[1] != "want=100\n"+diskScript || !strings.Contains(w.scripts[2], "user.name") || !strings.Contains(w.scripts[3], "KAJI_SETUP") {
			t.Fatalf("scripts = %q", w.scripts)
		}
		if _, ok := w.secrets[setupKey(n.ID)]; ok {
			t.Error("the setup script is kept after it ran")
		}

		// Work keeps it, however long it takes.
		w.set(func() { w.activity = protocol.CloudActivity{Working: []string{"1 running session"}} })
		pass(3 * time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeReady); n.IdleSince != nil || !strings.Contains(n.Detail, "1 running session") {
			t.Fatalf("working node = %+v", n)
		}
		w.set(func() { w.activity = protocol.CloudActivity{} })
		pass(29 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		pass(10 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 || len(w.machines) != 0 || len(w.hosts) != 0 || len(w.records) != 0 {
			t.Fatalf("left over: %+v %v %v", nodes, w.machines, w.hosts)
		}
		if !w.held {
			t.Error("the node was destroyed without holding new work first")
		}
		if entries, err := os.ReadDir(m.o.Dir); err != nil || len(entries) != 0 {
			t.Errorf("keys left behind: %v %v", entries, err)
		}
	})
}

func TestIdleNodeIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		spec     protocol.CloudNodeSpec
		activity protocol.CloudActivity
		callErr  error
	}{
		"for unsaved work that nothing may end": {spec: protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}, activity: protocol.CloudActivity{Unsaved: []string{"commits on no remote in /home/kaji/app"}}},
		"when it never expires":                 {spec: protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}},
		"when it cannot answer":                 {callErr: errors.New("link down")},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				order(t, m, c.spec, "")
				pass(time.Second)
				onlyNode(t, m, protocol.CloudNodeReady)
				w.set(func() { w.activity, w.callErr = c.activity, c.callErr })
				pass(24 * time.Hour)
				onlyNode(t, m, protocol.CloudNodeReady)
				if w.destroys != 0 {
					t.Fatal("the machine was destroyed")
				}
			})
		})
	}
}

func TestShortWorkBetweenChecksCounts(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(25 * time.Minute)
		// A turn ran and ended unseen just before this check.
		w.set(func() { w.quiet = 10 })
		pass(time.Minute)
		w.set(func() { w.quiet = 1 << 30 })
		pass(20 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		pass(15 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}

// TestIdleTimeSurvivesAGap: while the owner is away, as in an update of Kaji, a node is not seen to be idle, but what it was idle before still counts.
func TestIdleTimeSurvivesAGap(t *testing.T) {
	for name, c := range map[string]struct {
		quiet      int64 // seconds since a turn, at the first check after the gap
		kept, gone time.Duration
	}{
		"nothing ran":           {1 << 30, 3 * time.Minute, 8 * time.Minute},
		"a turn ran in the gap": {60, 25 * time.Minute, 32 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { w.quiet = 1 << 30 })
				order(t, m, protocol.CloudNodeSpec{}, "")
				pass(25 * time.Minute)
				onlyNode(t, m, protocol.CloudNodeReady)
				m.Close()
				pass(10 * time.Minute)
				w.set(func() { w.quiet = c.quiet })
				again := w.manager(t, m.o.Dir)
				defer again.Close()
				pass(90 * time.Second)
				w.set(func() { w.quiet = 1 << 30 })
				pass(c.kept - 90*time.Second)
				onlyNode(t, again, protocol.CloudNodeReady)
				pass(c.gone - c.kept)
				if nodes := nodesOf(t, again); len(nodes) != 0 {
					t.Fatalf("nodes = %+v", nodes)
				}
			})
		})
	}
}

// TestInspectionDoesNotKeepAnIdleNode: a session that only looks at the node holds it while it runs, and the node goes right after.
func TestInspectionDoesNotKeepAnIdleNode(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		w.set(func() { w.activity = protocol.CloudActivity{Working: []string{"1 running session turn"}} })
		pass(time.Hour)
		// The work ends while the inspection already runs.
		w.set(func() { w.activity.OnlyInspecting = true })
		pass(41 * time.Minute)
		n := onlyNode(t, m, protocol.CloudNodeReady)
		if n.IdleSince == nil || time.Since(*n.IdleSince) < 39*time.Minute || n.OverdueSince == nil || !strings.Contains(n.Detail, "Only looked at") || w.destroys != 0 {
			t.Fatalf("node = %+v", n)
		}
		w.set(func() { w.activity = protocol.CloudActivity{} })
		pass(3 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}

// TestIdleNodeThatCannotBeDestroyedIsReported: what keeps it is in the list with the cost, and is an event once.
func TestIdleNodeThatCannotBeDestroyedIsReported(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		w.set(func() { w.holdErr = errors.New("no answer") })
		pass(2 * time.Hour)
		n := onlyNode(t, m, protocol.CloudNodeReady)
		if n.OverdueSince == nil || time.Since(*n.OverdueSince) < 80*time.Minute || m.costOf(n.ID) == nil || *m.costOf(n.ID) <= 0 || !strings.Contains(n.Detail, "could not be destroyed: ") || !strings.Contains(n.Detail, "no answer") {
			t.Fatalf("node = %+v", n)
		}
		told := 0
		for _, e := range w.events {
			if e == protocol.HookCloudStepFailed {
				told++
			}
		}
		if told != 1 || w.last.CostUSD == nil || w.last.Step != "destroy the idle node" {
			t.Fatalf("told %d times, last = %+v", told, w.last)
		}
		w.set(func() { w.holdErr = nil })
		pass(3 * time.Minute)
		if nodes := nodesOf(t, m); len(nodes) != 0 {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}

func TestWorkThatArrivesDuringTheLastCheckSavesTheNode(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{IdleMinutes: 5}, "")
		w.set(func() { w.onHold = func() { w.activity.Working = []string{"1 session about to start"} } })
		pass(20 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		if w.destroys != 0 || w.held || w.released == 0 {
			t.Fatalf("destroys = %d, held = %v, released = %d", w.destroys, w.held, w.released)
		}
	})
}

func TestNothingIsCreatedWithoutTheRightApproval(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		quote := func(machine string) protocol.CloudQuote {
			t.Helper()
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws", InstanceType: machine}})
			if err != nil {
				t.Fatal(err)
			}
			return q
		}
		if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "aws"}}); err == nil {
			t.Fatal("a quote without credentials")
		}
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		q, mystery := quote(""), quote("mystery")
		for name, req := range map[string]protocol.CloudApproveRequest{
			"no price":        {QuoteID: q.ID},
			"another price":   {QuoteID: q.ID, Hourly: 0.2, Currency: "USD"},
			"other currency":  {QuoteID: q.ID, Hourly: 0.25, Currency: "CNY"},
			"unknown instead": {QuoteID: q.ID, AcceptUnknownPrice: true},
			"unknown price":   {QuoteID: mystery.ID},
			"no such quote":   {QuoteID: "x", Hourly: 0.25, Currency: "USD"},
		} {
			if _, err := m.Approve(req); err == nil {
				t.Errorf("%s was approved", name)
			}
		}
		pass(quoteTTL + time.Second)
		if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: 0.25, Currency: "USD"}); err == nil {
			t.Error("an expired quote was approved")
		}
		if w.creates != 0 || len(w.records) != 0 {
			t.Fatalf("%d machines, %d records", w.creates, len(w.records))
		}
		q = quote("")
		approve := protocol.CloudApproveRequest{QuoteID: q.ID, Hourly: 0.25, Currency: "USD"}
		if _, err := m.Approve(approve); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Approve(approve); err == nil {
			t.Error("one quote was approved twice")
		}
		pass(time.Second)
		if w.creates != 1 {
			t.Fatalf("%d machines", w.creates)
		}
	})
}

// eventsOf collects what a manager says about its nodes.
func eventsOf(m *Manager) func() string {
	var mu sync.Mutex
	var got []string
	m.o.OnEvent = func(typ string, c protocol.HookCloud) {
		mu.Lock()
		defer mu.Unlock()
		s := strings.TrimPrefix(typ, "cloud.")
		if c.Error != "" {
			s += "(" + c.Error + ")"
		}
		if c.NodeID == "" || c.Provider != "aws" {
			s += " of no node"
		}
		got = append(got, s)
	}
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		defer func() { got = nil }()
		return strings.Join(got, ", ")
	}
}

func TestNodeEvents(t *testing.T) {
	check := func(t *testing.T, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("events = %s; want %s", got, want)
		}
	}
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		events := eventsOf(m)
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		check(t, events(), "approved, created, ready")
		pass(2 * time.Hour)
		check(t, events(), "destroyed")
	})
	t.Run("stuck", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			events := eventsOf(m)
			n := order(t, m, protocol.CloudNodeSpec{}, "")
			pass(time.Second)
			events()
			w.set(func() { w.destroyErr = errors.New("denied") })
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
				t.Fatal(err)
			}
			pass(5 * time.Hour)
			check(t, events(), "destroy_failed(denied)")
			if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Forget: true}); err != nil {
				t.Fatal(err)
			}
			check(t, events(), "destroy_failed(It was forgotten before the provider said that its machine is gone: denied)")
		})
	})
	for name, c := range map[string]struct {
		set  func(*world)
		want string
	}{
		"create":  {func(w *world) { w.createErr = errors.New("no capacity") }, "no capacity"},
		"install": {func(w *world) { w.installErr = errors.New("no space left") }, "no space left"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				events := eventsOf(m)
				w.set(func() { c.set(w) })
				order(t, m, protocol.CloudNodeSpec{}, "")
				pass(time.Hour)
				got := events()
				if strings.Count(got, "step_failed(") != 1 || !strings.Contains(got, c.want) || strings.Contains(got, "ready") {
					t.Errorf("events = %s", got)
				}
			})
		})
	}
}

// TestFullZoneLeadsToTheNext: the first zone of a region can have no machines for days while the others do.
func TestFullZoneLeadsToTheNext(t *testing.T) {
	for name, c := range map[string]struct {
		zone, err string
		full      []string
		asked     string
	}{
		"next":   {full: []string{"r-a"}, asked: "r-a r-b"},
		"last":   {full: []string{"r-a", "r-b"}, asked: "r-a r-b r-c"},
		"none":   {full: []string{"r-a", "r-b", "r-c"}, asked: "r-a r-b r-c", err: "r-c is full"},
		"chosen": {zone: "r-a", full: []string{"r-a"}, asked: "r-a", err: "r-a is full"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { w.zones, w.full = "r-a r-b r-c", c.full })
				order(t, m, protocol.CloudNodeSpec{Zone: c.zone}, "")
				pass(time.Minute)
				if got := strings.Join(w.asked, " "); got != c.asked {
					t.Fatalf("asked in %s, want %s", got, c.asked)
				}
				if c.err != "" {
					pass(time.Hour) // until its destruction is certain
					if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, c.err) {
						t.Fatalf("error = %q, want %q in it", n.Error, c.err)
					}
					return
				}
				if n := onlyNode(t, m, protocol.CloudNodeReady); n.Spec.Zone != w.asked[len(w.asked)-1] {
					t.Fatalf("the node is said to be in %s", n.Spec.Zone)
				}
			})
		})
	}
}

// TestZoneThatIsFullLaterIsCleared: Azure takes the request first, and what it made for the machine stands in the way of the next zone.
func TestZoneThatIsFullLaterIsCleared(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.zones, w.fullLater = "1 2 3", []string{"1", "2"} })
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(5 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeReady); n.Spec.Zone != "3" || strings.Join(w.asked, " ") != "1 2 3" || w.destroys != 2 {
			t.Fatalf("the node is in zone %s after %v and %d removals", n.Spec.Zone, w.asked, w.destroys)
		}
	})
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.zones, w.fullLater = "1 2", []string{"1", "2"} })
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "2 is full") {
			t.Fatalf("error = %q", n.Error)
		}
	})
}

func TestFailedNodeCostsNothing(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(*world)
		want string
	}{
		"create":  {func(w *world) { w.createErr = errors.New("no capacity") }, "no capacity"},
		"machine": {func(w *world) { w.failure = "launch failed" }, "launch failed"},
		"boot":    {func(w *world) { w.runErr = errors.New("connection refused") }, "connection refused"},
		"script":  {func(w *world) { w.runErr = &sshtunnel.ScriptError{ExitCode: 1, Output: "broken image"} }, "broken image"},
		"install": {func(w *world) { w.installErr = errors.New("no space left") }, "no space left"},
		"daemon":  {func(w *world) { w.callErr = errors.New("not listening") }, "not listening"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { c.set(w) })
				n := order(t, m, protocol.CloudNodeSpec{}, "")
				pass(time.Hour)
				if failed := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(failed.Error, c.want) {
					t.Fatalf("error = %q, want %q in it", failed.Error, c.want)
				}
				if len(w.machines) != 0 || len(w.hosts) != 0 || w.destroys == 0 {
					t.Fatalf("machines = %v, hosts = %v, destroys = %d", w.machines, w.hosts, w.destroys)
				}
				if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID}); err != nil || len(nodesOf(t, m)) != 0 {
					t.Fatalf("dismissing it: %v", err)
				}
			})
		})
	}
}

// Whoever waits for a node, such as the acceptance of a canary, sees it only for the moment before its machine is gone.
func TestAFailedNodeSaysWhyWhileItIsDestroyed(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.runErr, w.destroyErr = errors.New("connection refused"), errors.New("denied") })
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeDestroying); !strings.Contains(n.Detail, "connection refused") || n.Error != "denied" {
			t.Fatalf("detail = %q, error = %q", n.Detail, n.Error)
		}
	})
}

func TestDestroyAsksTheNodeFirst(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{Name: "builder"}, "")
		pass(time.Second)
		destroy := func(force bool) error {
			return m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: "builder", Force: force})
		}
		for want, set := range map[string]func(){
			"1 terminal":      func() { w.activity.Working = []string{"1 terminal"} },
			"a stash":         func() { w.activity.Unsaved = []string{"a stash in /x"} },
			"cannot be asked": func() { w.callErr = errors.New("link down") },
		} {
			w.set(func() { w.activity, w.callErr = protocol.CloudActivity{}, nil })
			w.set(set)
			if err := destroy(false); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("destroy = %v, want %q", err, want)
			}
		}
		if w.destroys != 0 {
			t.Fatal("a refused request destroyed the machine")
		}
		if err := destroy(true); err != nil {
			t.Fatal(err)
		}
		pass(time.Second)
		if len(nodesOf(t, m)) != 0 || len(w.machines) != 0 {
			t.Fatalf("left over: %v", w.machines)
		}
	})
}

func TestDestructionIsRepeatedUntilTheMachineIsGone(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { w.destroyErr = errors.New("denied") })
		req := protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Forget: true}); err == nil {
			t.Fatal("a working node was forgotten")
		}
		if err := m.Destroy(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		pass(time.Hour)
		if stuck := onlyNode(t, m, protocol.CloudNodeDestroying); stuck.Error != "denied" || w.destroys < 5 {
			t.Fatalf("node = %+v after %d attempts", stuck, w.destroys)
		}
		if err := m.Logout(protocol.CloudLogoutRequest{Provider: "aws"}); err == nil {
			t.Fatal("the credentials for an existing machine were dropped")
		}
		w.set(func() { w.destroyErr = nil })
		pass(destroyRetryMax)
		if len(nodesOf(t, m)) != 0 || len(w.machines) != 0 {
			t.Fatalf("left over: %v", w.machines)
		}
		if err := m.Logout(protocol.CloudLogoutRequest{Provider: "aws"}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestStuckNodeCanBeForgotten(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { w.destroyErr = errors.New("denied") })
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(time.Minute)
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Forget: true}); err != nil {
			t.Fatal(err)
		}
		attempts := w.destroys
		pass(time.Hour)
		if len(nodesOf(t, m)) != 0 || w.destroys > attempts+1 {
			t.Fatalf("still trying: %d after %d", w.destroys, attempts)
		}
	})
}

func TestMachineDeletedOutsideKaji(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { clear(w.machines) })
		w.set(func() { w.callErr = errors.New("link down") })
		pass(time.Hour)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, "outside Kaji") || len(w.hosts) != 0 {
			t.Fatalf("node = %+v, hosts = %v", n, w.hosts)
		}
	})
}

func TestNewCredentialsMustShowTheMachines(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		if err := m.Login(t.Context(), login("someone else")); err == nil {
			t.Fatal("the credentials of another account were accepted")
		}
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		st, err := m.Status()
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(st); strings.Contains(string(b), "s3cret") {
			t.Fatal("the status shows a secret")
		}
	})
}

// TestRestartTakesUpANode stops the manager in each phase and expects one machine in the end.
func TestRestartTakesUpANode(t *testing.T) {
	for name, stop := range map[string]func(*world){
		"booting":    func(w *world) { w.runErr = errors.New("connection refused") },
		"installing": func(w *world) { w.callErr = errors.New("not listening") },
		"ready":      func(*world) {},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { stop(w) })
				order(t, m, protocol.CloudNodeSpec{}, "true")
				pass(30 * time.Second)
				onlyNode(t, m, protocol.CloudNodePhase(name))
				m.Close()
				if len(w.machines) != 1 {
					t.Fatal("stopping the daemon destroyed the machine")
				}
				// Off for longer than the idle time: nobody saw what the node did.
				pass(2 * time.Hour)
				w.set(func() { w.runErr, w.callErr = nil, nil })
				again := w.manager(t, m.o.Dir)
				defer again.Close()
				pass(20 * time.Minute)
				onlyNode(t, again, protocol.CloudNodeReady)
				if w.creates != 1 {
					t.Fatalf("%d machines were requested", w.creates)
				}
				pass(15 * time.Minute)
				if len(nodesOf(t, again)) != 0 || len(w.machines) != 0 {
					t.Fatal("the idle node outlived the restart")
				}
			})
		})
	}
}

// TestLostAnswerLeavesNoMachine: the request reached the provider, but its answer did not come back.
func TestLostAnswerLeavesNoMachine(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createErr = errors.New("connection reset") })
		n := order(t, m, protocol.CloudNodeSpec{}, "")
		pass(time.Second)
		w.set(func() { w.machines[n.ID] = "me" }) // appears in the provider's list later
		pass(time.Hour)
		onlyNode(t, m, protocol.CloudNodeFailed)
		if len(w.machines) != 0 {
			t.Fatal("the machine was left running")
		}
	})
}

// TestSlowRequest: a request that is retried for minutes can reach the provider with its last try, whose machine is listed only a while after that.
func TestSlowRequest(t *testing.T) {
	const slow, listed = 4 * time.Minute, 30 * time.Second
	t.Run("answered", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.createTime, w.unlisted = slow, true })
			order(t, m, protocol.CloudNodeSpec{}, "")
			pass(slow + listed)
			w.set(func() { w.unlisted = false })
			pass(5 * time.Minute)
			onlyNode(t, m, protocol.CloudNodeReady)
		})
	})
	t.Run("answer lost", func(t *testing.T) {
		bubble(t, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.createTime, w.createErr = slow, errors.New("connection reset") })
			n := order(t, m, protocol.CloudNodeSpec{}, "")
			pass(slow + listed)
			w.set(func() { w.machines[n.ID] = "me" })
			pass(time.Hour)
			onlyNode(t, m, protocol.CloudNodeFailed)
			if len(w.machines) != 0 {
				t.Fatal("the machine was left running")
			}
		})
	})
}

func TestUserData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "node")
	if err := createKeys(dir); err != nil {
		t.Fatal(err)
	}
	doc, public, err := userData(dir)
	if err != nil {
		t.Fatal(err)
	}
	var conf cloudConfig
	if !strings.HasPrefix(doc, "#cloud-config\n") || yaml.Unmarshal([]byte(doc), &conf) != nil {
		t.Fatalf("user data = %s", doc)
	}
	if len(conf.Users) != 1 || !slices.Equal(conf.Users[0].Keys, []string{public}) || conf.SSHPwauth || !conf.DisableRoot || !conf.ResizeRootFS {
		t.Fatalf("user data = %+v", conf)
	}
	// sshtunnel.Bootstrap links ~/.kaji/bin/kaji, which is on no PATH.
	if !slices.ContainsFunc(conf.RunCmd, func(cmd []string) bool {
		return slices.Equal(cmd, []string{"ln", "-sfn", "/home/kaji/.kaji/bin/kaji", "/usr/local/bin/kaji"})
	}) {
		t.Errorf("kaji is not on the PATH: %q", conf.RunCmd)
	}
	// Root keeps memory for everything above the systemd of the node's user.
	if !slices.ContainsFunc(conf.RunCmd, func(cmd []string) bool { return slices.Equal(cmd, []string{"sh", "-c", reserveScript}) }) {
		t.Errorf("the node keeps no memory for its daemon: %q", conf.RunCmd)
	}
	out, err := exec.Command("sh", "-c", "awk() { echo 1048576; }; id() { echo 1000; }; systemctl() { echo \"$*\"; }\n"+reserveScript).Output()
	if want := "set-property user.slice MemoryMin=1048576K\nset-property user-1000.slice MemoryMin=1048576K\nset-property user@1000.service MemoryMin=1048576K\n"; err != nil || string(out) != want {
		t.Errorf("it runs %q, %v, want %q", out, err, want)
	}
	identity, err := os.ReadFile(filepath.Join(dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc, strings.Split(string(identity), "\n")[2]) {
		t.Fatal("the daemon's own key is in the user data")
	}
	if len(doc) > 16<<10 {
		t.Fatalf("%d bytes are more than AWS takes", len(doc))
	}
	if err := writeKnownHosts(dir, testAddress); err != nil {
		t.Fatal(err)
	}
	known, err := os.ReadFile(filepath.Join(dir, knownHostsFile))
	if err != nil || string(known) != testAddress+" "+conf.SSHKeys["ed25519_public"]+"\n" {
		t.Fatalf("known hosts = %q %v", known, err)
	}
	for _, name := range []string{identityFile, hostKeyFile} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", name, info.Mode(), err)
		}
	}
}

func TestStartClosesOrphanedSpendSpans(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		live := order(t, m, protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}, "")
		pass(2 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		m.Close()

		// Seed an open spend span for a node that is no longer in cloud_nodes.
		orphanStart := time.Now().Add(-time.Hour)
		if err := w.SetCloudRate("orphan-node", "aws", orphanStart, 0.5); err != nil {
			t.Fatal(err)
		}

		again := w.manager(t, m.o.Dir)
		defer again.Close()
		restartedAt := time.Now()

		spans, err := w.ListCloudSpend(orphanStart.Add(-time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		var sawOrphan, sawLive bool
		for _, s := range spans {
			switch s.NodeID {
			case "orphan-node":
				sawOrphan = true
				if s.End.IsZero() || s.End.Before(restartedAt) {
					t.Fatalf("orphan spend span not closed at restart: %+v (restarted %s)", s, restartedAt)
				}
			case live.ID:
				sawLive = true
				if !s.End.IsZero() {
					t.Fatalf("live node spend span was closed unexpectedly: %+v", s)
				}
			}
		}
		if !sawOrphan || !sawLive {
			t.Fatalf("expected both orphan and live spans, got %+v", spans)
		}

		// After advancing into the next UTC day, only the live node accrues spend; the closed orphan span contributes nothing.
		pass(25 * time.Hour)
		st, err := again.Status()
		if err != nil {
			t.Fatal(err)
		}
		var awsBudget *protocol.CloudBudget
		for _, p := range st.Providers {
			if p.ID == "aws" {
				awsBudget = p.Budget
			}
		}
		if awsBudget == nil {
			t.Fatal("missing aws budget")
		}
		today := time.Now().UTC().Truncate(day)
		wantSpent := time.Now().UTC().Sub(today).Hours() * awsBudget.HourlyUSD
		if diff := awsBudget.SpentUSD - wantSpent; diff < -1e-3 || diff > 1e-3 {
			t.Fatalf("spent = %v, want %v (live node only at %v USD/h)", awsBudget.SpentUSD, wantSpent, awsBudget.HourlyUSD)
		}
	})
}

// A host without a node is one that the daemon had no time to remove.
func TestStartRemovesHostsWithoutANode(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		live := order(t, m, protocol.CloudNodeSpec{IdleMinutes: protocol.CloudIdleNever}, "")
		pass(2 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
		m.Close()
		if err := w.Add(hostID("gone"), "gone", "ssh://kaji@192.0.2.1"); err != nil {
			t.Fatal(err)
		}

		again := w.manager(t, m.o.Dir)
		defer again.Close()
		pass(time.Minute)
		if hosts, _ := w.CloudHosts(); !slices.Equal(hosts, []string{hostID(live.ID)}) {
			t.Fatalf("hosts = %v, want that of the live node only", hosts)
		}
	})
}

// A machine that never gets ready says what it was doing, not what was wrong before that.
func TestSlowStartSaysWhy(t *testing.T) {
	hangs := func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() }
	for name, tc := range map[string]struct {
		run  func(ctx context.Context, try int) (string, error)
		want string
	}{
		"no login": {func(ctx context.Context, _ int) (string, error) { return hangs(ctx) }, "the machine was not ready after 4m0s: it does not answer over SSH"},
		"cloud-init": {func(ctx context.Context, try int) (string, error) {
			switch try {
			case 1:
				return "", errors.New("connection refused")
			case 2:
				return "", &sshtunnel.ScriptError{ExitCode: stillStarting, Output: "cloud-init still runs: Get:1 noble InRelease\nsome warning"}
			}
			return hangs(ctx)
		}, "the machine was not ready after 8m0s: cloud-init still runs: Get:1 noble InRelease"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				tries := 0
				w.onRun = func(ctx context.Context, script string) (string, error) {
					if script != readyScript {
						return "", nil
					}
					tries++
					return tc.run(ctx, tries)
				}
				order(t, m, protocol.CloudNodeSpec{}, "")
				pass(bootTimeout + time.Minute)
				if got := w.last.Error; !strings.HasSuffix(got, tc.want) {
					t.Fatalf("error = %q, want the cause %q", got, tc.want)
				}
			})
		})
	}
}

// TestMachineThatDoesNotStartIsTriedInAnotherZone: once, and only while the node holds nothing.
func TestMachineThatDoesNotStartIsTriedInAnotherZone(t *testing.T) {
	refused := errors.New("connection refused")
	for name, c := range map[string]struct {
		bad     []string // zones whose machines do not start
		stops   bool     // they stop instead of giving no answer
		zone    string
		asked   string
		within  time.Duration
		failure string
	}{
		"no answer": {bad: []string{"a"}, asked: "a b", within: 5 * time.Minute},
		"stopped":   {bad: []string{"a"}, stops: true, asked: "a b", within: time.Minute},
		"twice":     {bad: []string{"a", "b"}, asked: "a b", within: 9 * time.Minute, failure: "connection refused"},
		"chosen":    {bad: []string{"a"}, zone: "a", asked: "a", within: 5 * time.Minute, failure: "connection refused"},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.zones = "a b c"
				if c.stops {
					w.stopsIn = c.bad
				}
				w.onRun = func(context.Context, string) (string, error) {
					defer w.lock()()
					if slices.Contains(c.bad, w.asked[len(w.asked)-1]) {
						return "", refused
					}
					return "", nil
				}
				order(t, m, protocol.CloudNodeSpec{Zone: c.zone}, "")
				pass(c.within)
				if got := strings.Join(w.asked, " "); got != c.asked {
					t.Fatalf("asked in %s, want %s", got, c.asked)
				}
				if c.failure == "" {
					if n := onlyNode(t, m, protocol.CloudNodeReady); n.Spec.Zone != "b" || w.destroys != 1 {
						t.Fatalf("the node is in %s after %d removals", n.Spec.Zone, w.destroys)
					}
					return
				}
				pass(5 * time.Minute)
				if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, c.failure) || len(w.machines) != 0 {
					t.Fatalf("error = %q, machines %v", n.Error, w.machines)
				}
			})
		})
	}
}

// provisions has a manager's nodes print through run while they get their tools.
func provisions(m *Manager, run func(ctx context.Context, line func(string)) error) {
	m.o.RunLines = func(ctx context.Context, _ sshtunnel.Target, script string, line func(string)) (string, error) {
		if !strings.HasSuffix(script, " install base </dev/null\n") {
			return "", nil
		}
		return "", run(ctx, line)
	}
}

// TestToolsThatHangAreGivenUp: a machine on which the installation hangs is replaced once, in the next zone, and what fails by itself is not.
func TestToolsThatHangAreGivenUp(t *testing.T) {
	hangs := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	for name, c := range map[string]struct {
		bad     string // zones in which run is what happens
		run     func(ctx context.Context, line func(string)) error
		asked   string
		within  time.Duration
		failure string
	}{
		"silent": {"a", func(ctx context.Context, _ func(string)) error { return hangs(ctx) }, "a b", 6 * time.Minute, ""},
		"silent twice": {"a b", func(ctx context.Context, line func(string)) error {
			line("provision: codex 1.2.3")
			line("curl: (28) Connection timed out")
			return hangs(ctx)
		}, "a b", 12 * time.Minute, "it printed nothing for 5m0s at codex 1.2.3, after it printed: curl: (28) Connection timed out"},
		"endless": {"a b", func(ctx context.Context, line func(string)) error {
			for sleep(ctx, time.Minute) == nil {
				line("still at it")
			}
			return ctx.Err()
		}, "a b", 26 * time.Minute, "it was not done after 12m0s"},
		"connection lost": {"a", func(context.Context, func(string)) error { return errors.New("broken pipe") }, "a b", time.Minute, ""},
		"refused": {"a", func(context.Context, func(string)) error {
			return &sshtunnel.ScriptError{ExitCode: 1, Output: "provision: no checksum"}
		}, "a", time.Minute, "no checksum"},
		"download stalled": {"a", func(context.Context, func(string)) error {
			return &sshtunnel.ScriptError{ExitCode: machineFault, Output: "curl: (28) Operation too slow"}
		}, "a b", time.Minute, ""},
	} {
		t.Run(name, func(t *testing.T) {
			bubble(t, func(t *testing.T, w *world, m *Manager) {
				w.zones = "a b c"
				provisions(m, func(ctx context.Context, line func(string)) error {
					w.mu.Lock()
					zone := w.asked[len(w.asked)-1]
					w.mu.Unlock()
					if !strings.Contains(c.bad, zone) {
						return nil
					}
					return c.run(ctx, line)
				})
				order(t, m, protocol.CloudNodeSpec{Image: "base"}, "")
				pass(c.within)
				if got := strings.Join(w.asked, " "); got != c.asked {
					t.Fatalf("asked in %s, want %s", got, c.asked)
				}
				if c.failure == "" {
					if n := onlyNode(t, m, protocol.CloudNodeReady); n.Spec.Zone != "b" || n.InstallingTools || w.destroys != 1 {
						t.Fatalf("node %+v after %d removals", n, w.destroys)
					}
					return
				}
				pass(5 * time.Minute)
				if n := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(n.Error, c.failure) || !n.InstallingTools || len(w.machines) != 0 {
					t.Fatalf("node %+v, machines %v", n, w.machines)
				}
			})
		})
	}
}

// TestToolsSayHowFarTheyAre: the node shows the tool, and a restart of the daemon does not start the time again.
func TestToolsSayHowFarTheyAre(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		slow := func(ctx context.Context, line func(string)) error {
			line("provision: codex 1.2.3")
			for sleep(ctx, time.Minute) == nil {
				line("still at it")
			}
			return ctx.Err()
		}
		provisions(m, slow)
		order(t, m, protocol.CloudNodeSpec{Image: "base"}, "")
		pass(10 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeInstalling); n.Detail != "Installing the tools of the image base: codex 1.2.3" || !n.InstallingTools {
			t.Fatalf("node = %+v", n)
		}
		m.Close()
		again := w.manager(t, m.o.Dir)
		provisions(again, slow)
		if err := again.Start(); err != nil {
			t.Fatal(err)
		}
		defer again.Close()
		pass(toolsGrace + 5*time.Minute)
		if n := onlyNode(t, again, protocol.CloudNodeFailed); !strings.Contains(n.Error, "it was not done after 5m0s at codex 1.2.3") {
			t.Fatalf("error = %q", n.Error)
		}
	})
}

// TestBootLimitCountsAcrossRestarts: a daemon that is updated while a machine hangs does not wait for it all over again.
func TestBootLimitCountsAcrossRestarts(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.onRun = func(context.Context, string) (string, error) {
			return "", &sshtunnel.ScriptError{ExitCode: stillStarting, Output: "cloud-init still runs: "}
		}
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(5 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeBooting)
		m.Close()
		again := w.manager(t, m.o.Dir)
		defer again.Close()
		pass(2 * time.Minute)
		onlyNode(t, again, protocol.CloudNodeBooting)
		pass(3 * time.Minute)
		if n := onlyNode(t, again, protocol.CloudNodeFailed); !strings.Contains(n.Error, "not ready after 8m0s") {
			t.Fatalf("error = %q", n.Error)
		}
	})
}

// TestHungConnectionIsReplaced: the first connection never ends, as when the machine's network starts over, and the next one works.
func TestHungConnectionIsReplaced(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		tries := 0
		w.onRun = func(ctx context.Context, _ string) (string, error) {
			if tries++; tries == 1 {
				<-ctx.Done()
				return "", ctx.Err()
			}
			return "", nil
		}
		order(t, m, protocol.CloudNodeSpec{}, "")
		pass(2 * time.Minute)
		onlyNode(t, m, protocol.CloudNodeReady)
	})
}

// The script tells a cloud-init that goes on from one that failed.
func TestReadyScript(t *testing.T) {
	for name, tc := range map[string]struct {
		wait string
		code int
		want string
	}{
		"done":        {"exit 0", 0, "git version"},
		"recoverable": {"exit 2", 0, "git version"},
		"failed":      {"exit 1", 1, "status: error"},
		"goes on":     {"exit 124", stillStarting, "cloud-init still runs: Setting up git"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			for tool, body := range map[string]string{
				"timeout":    "shift; exec \"$@\"",
				"cloud-init": "case \"$*\" in *--wait*) " + tc.wait + " ;; esac; echo 'status: error'",
				"sudo":       "echo 'Setting up git'",
				"git":        "echo 'git version 2'",
			} {
				if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "-c", readyScript)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"))
			out, _ := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() != tc.code || !strings.Contains(string(out), tc.want) {
				t.Fatalf("status %d: %s", cmd.ProcessState.ExitCode(), out)
			}
		})
	}
}
