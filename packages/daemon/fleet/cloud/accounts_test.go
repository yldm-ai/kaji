//go:build !js

package cloud

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func loginAt(t *testing.T, m *Manager, ref string) error {
	t.Helper()
	provider, account, err := protocol.SplitCloudAccount(ref)
	if err != nil {
		t.Fatal(err)
	}
	credentials := map[string]string{"serviceAccount": "key of " + ref}
	switch provider {
	case "aws":
		credentials = map[string]string{"accessKeyId": "key of " + ref, "secretAccessKey": "s3cret"}
	case "azure":
		credentials = map[string]string{"tenantId": "key of " + ref, "clientId": "c", "clientSecret": "s3cret", "subscriptionId": "sub"}
	}
	return m.Login(t.Context(), protocol.CloudLoginRequest{Provider: provider, Account: account, Credentials: credentials})
}

func budgetAt(t *testing.T, m *Manager, ref string) protocol.CloudBudget {
	t.Helper()
	st, err := m.Status()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range st.Providers {
		if p.Ref() == ref && p.Budget != nil {
			return *p.Budget
		}
	}
	t.Fatalf("no budget of %s", ref)
	return protocol.CloudBudget{}
}

// twoGCP configures two named accounts at Google Cloud beside the default ones.
func twoGCP(work, private float64) map[string]protocol.CloudProviderConfig {
	return map[string]protocol.CloudProviderConfig{"gcp": {Accounts: map[string]protocol.CloudProviderConfig{
		"work": {DailyBudgetUSD: &work, Region: "europe-west4"}, "private": {DailyBudgetUSD: &private},
	}}}
}

// TestAccountsAreSeparate: each account has credentials, a region and a budget of its own, and keeps its machines when it leaves the configuration.
func TestAccountsAreSeparate(t *testing.T) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.DiskGBMonthUSD, w.pool.AddressHourUSD = new(0.0), new(0.0) })
		if err := loginAt(t, m, "gcp/work"); err == nil || !strings.Contains(err.Error(), "cloud.gcp.accounts.work.daily_budget_usd") {
			t.Fatalf("a sign-in to an account without a budget: %v", err)
		}
		w.set(func() { w.config = twoGCP(7, 13) })
		work, private := atGCP, atGCP
		work.Account, private.Account = "work", "private"
		if err := loginAt(t, m, "gcp/work"); err != nil {
			t.Fatal(err)
		}
		if _, err := buy(t, m, private); err == nil || !strings.Contains(err.Error(), "kaji cloud login gcp/private") {
			t.Fatalf("a node with the credentials of another account: %v", err)
		}
		if err := loginAt(t, m, "gcp/private"); err != nil {
			t.Fatal(err)
		}
		n, err := buy(t, m, work)
		if err != nil || n.Spec.Region != "europe-west4" {
			t.Fatalf("node = %+v, %v", n, err)
		}
		if _, err := buy(t, m, work); err == nil || !strings.Contains(err.Error(), "Google Cloud (work) is 7.00 USD") || !strings.Contains(err.Error(), "cloud.gcp.accounts.work.daily_budget_usd") {
			t.Fatalf("a second node over the budget of the account: %v", err)
		}
		other, err := buy(t, m, private)
		if err != nil || other.Spec.Region != protocol.DefaultGCPRegion {
			t.Fatalf("node = %+v, %v", other, err)
		}
		if _, err := buy(t, m, private); err != nil {
			t.Fatal(err)
		}
		pass(4 * time.Hour)
		if w.machines[n.ID] != "key of gcp/work" || w.machines[other.ID] != "key of gcp/private" {
			t.Fatalf("machines = %v", w.machines)
		}
		for ref, want := range map[string]float64{"gcp/work": 1, "gcp/private": 2, "gcp": 0, "aws": 0} {
			if got := budgetAt(t, m, ref).SpentUSD; got < want-0.01 || got > want+0.01 {
				t.Errorf("%s spent %v, want %v", ref, got, want)
			}
		}
		var reported []string
		for _, b := range m.Budgets(time.Now()) {
			reported = append(reported, b.Ref())
		}
		if got := strings.Join(reported, " "); got != "gcp/private gcp/work" {
			t.Errorf("budgets of %s", got)
		}
		if err := loginAt(t, m, "gcp/work"); err != nil {
			t.Fatal(err)
		}
		if err := m.Login(t.Context(), protocol.CloudLoginRequest{Provider: "gcp", Account: "work", Credentials: map[string]string{"serviceAccount": "another"}}); err == nil {
			t.Error("credentials that do not show the machine were taken")
		}

		w.set(func() { w.config = nil })
		if b := budgetAt(t, m, "gcp/work"); b.DailyUSD != 0 || b.SpentUSD < 0.99 {
			t.Errorf("budget of a removed account = %+v", b)
		}
		if _, err := buy(t, m, work); err == nil || !strings.Contains(err.Error(), "there is no cloud account") {
			t.Errorf("a node in a removed account: %v", err)
		}
		logout := protocol.CloudLogoutRequest{Provider: "gcp", Account: "work"}
		if err := m.Logout(logout); err == nil || !strings.Contains(err.Error(), "still needs") {
			t.Errorf("logout with a machine: %v", err)
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true}); err != nil {
			t.Fatal(err)
		}
		pass(5 * time.Minute)
		if _, ok := w.machines[n.ID]; ok {
			t.Error("the machine of a removed account is left")
		}
		if err := m.Logout(logout); err != nil {
			t.Error(err)
		}
		if err := m.Logout(logout); err == nil {
			t.Error("logout from an account that nobody knows")
		}
	})
}

// poolOf lets the pool use three accounts, all signed in.
func poolOf(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.config = twoGCP(30, 30)
			w.pool = protocol.CloudPoolConfig{Enabled: true, Accounts: []string{"gcp/work", "gcp/private", "aws"}, SessionsPerNode: new(1), Types: map[string]float64{protocol.DefaultAWSInstanceType: 0.25, protocol.DefaultGCPInstanceType: 0.25}}
		})
		for _, ref := range []string{"gcp/work", "gcp/private", "aws"} {
			if err := loginAt(t, m, ref); err != nil {
				t.Fatal(err)
			}
		}
		fn(t, w, m)
	})
}

func accountsOf(t *testing.T, m *Manager) string {
	t.Helper()
	var out []string
	for _, n := range nodesOf(t, m) {
		out = append(out, n.Spec.AccountRef())
	}
	return strings.Join(out, " ")
}

func growFor(t *testing.T, m *Manager, keys ...string) {
	t.Helper()
	for range len(keys) + 1 {
		for _, key := range keys {
			if coming, why := m.Grow(Want{Key: key, Repo: testRepo}); !coming {
				t.Fatalf("nothing comes: %s", why)
			}
			pass(time.Second)
		}
	}
}

// TestPoolPrefersProviders: AWS goes first. With another order the accounts of Google Cloud share the nodes until neither can have one, then comes the next provider.
func TestPoolPrefersProviders(t *testing.T) {
	for name, tc := range map[string]struct {
		prefer *[]string
		want   string
	}{
		"by default": {nil, "aws aws aws"},
		"configured": {&[]string{"gcp", "aws"}, "gcp/work gcp/private aws"},
		"Azure next": {&[]string{"gcp", "azure"}, "gcp/work gcp/private azure"},
	} {
		t.Run(name, func(t *testing.T) {
			poolOf(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() {
					w.createTime = time.Minute
					w.config = twoGCP(0.4, 0.4) // room for one node each
					w.pool.Prefer, w.pool.DiskGBMonthUSD, w.pool.AddressHourUSD = tc.prefer, new(0.0), new(0.0)
					w.pool.Accounts = append(w.pool.Accounts, "azure")
					w.pool.Types[protocol.DefaultAzureInstanceType] = 0.25
				})
				if err := loginAt(t, m, "azure"); err != nil {
					t.Fatal(err)
				}
				growFor(t, m, "a", "b", "c")
				if got := accountsOf(t, m); got != tc.want {
					t.Fatalf("nodes in %q, want %q", got, tc.want)
				}
			})
		})
	}
}

// TestStoppedAzureNodeKeepsItsAddress: what goes on after a stop is kept free in the budget.
func TestStoppedAzureNodeKeepsItsAddress(t *testing.T) {
	pool, _, err := protocol.CloudPoolConfig{}.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for provider, want := range map[string]float64{"azure": 128*0.075/730 + 0.005, "aws": 100 * 0.096 / 730} {
		rec := store.CloudNodeRecord{RequestedAt: now, Node: protocol.CloudNode{Phase: protocol.CloudNodePaused, Spec: protocol.CloudNodeSpec{Provider: provider, DiskGB: 100}}}
		if got := rate(pool, rec); math.Abs(got-want) > 1e-9 {
			t.Errorf("a stopped node at %s costs %v, want %v", provider, got, want)
		}
	}
}

// TestPoolSpreadsOverAccounts: without a preferred provider each new node goes where the most budget is left, across providers.
func TestPoolSpreadsOverAccounts(t *testing.T) {
	poolOf(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createTime, w.pool.Prefer = time.Minute, &[]string{} })
		growFor(t, m, "a", "b", "c")
		if got := accountsOf(t, m); got != "gcp/work gcp/private aws" {
			t.Fatalf("nodes in %q", got)
		}
		for _, n := range nodesOf(t, m) {
			if want := map[string]string{"gcp": protocol.DefaultGCPInstanceType, "aws": protocol.DefaultAWSInstanceType}[n.Spec.Provider]; n.Spec.InstanceType != want || n.Spec.Account == "work" && n.Spec.Region != "europe-west4" {
				t.Errorf("node = %+v", n.Spec)
			}
		}
		// Without a provider the pool chooses, among the accounts that have the machine type. The node in gcp/work is the older one and has cost more.
		for machineType, want := range map[string]string{protocol.DefaultAWSInstanceType: "aws", protocol.DefaultGCPInstanceType: "gcp/private"} {
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{InstanceType: machineType}})
			if err != nil || !q.Covered || q.Spec.AccountRef() != want {
				t.Errorf("%s: %+v, %v", machineType, q, err)
			}
		}
		// All accounts together stay below the hourly cap.
		w.set(func() { w.pool.HourlyCapUSD = new(0.9) })
		if q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{}}); err != nil || q.Covered || !strings.Contains(q.NotCovered, "hourly_cap_usd") {
			t.Errorf("over the cap: %+v, %v", q, err)
		}
	})
}

// TestPoolGoesOnInAnotherAccount when one has no budget, no credentials or no machine.
func TestPoolGoesOnInAnotherAccount(t *testing.T) {
	poolOf(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.config = twoGCP(40, 0)
			delete(w.secrets, credentialsKey("gcp/work"))
		})
		growFor(t, m, "a")
		if got := accountsOf(t, m); got != "aws" {
			t.Fatalf("nodes in %q", got)
		}
		w.limit("aws", 0)
		w.set(func() {
			w.pool.Accounts = []string{"gcp", "aws"}
			w.config["gcp"] = protocol.CloudProviderConfig{DailyBudgetUSD: new(0.0)}
		})
		st, err := m.Status()
		if err != nil || !strings.Contains(st.Pool.Blocked, "gcp: there are no credentials; run `kaji cloud login gcp`") || !strings.Contains(st.Pool.Blocked, "aws: today's budget is used up") {
			t.Fatalf("pool = %+v, %v", st.Pool, err)
		}
	})
}

// TestAccountOfAFailedNodeWaits: the next node for the same work is made in another account at once.
func TestAccountOfAFailedNodeWaits(t *testing.T) {
	poolOf(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.failure = "no capacity" })
		m.Grow(Want{Key: "a"})
		pass(3 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeFailed); n.Spec.AccountRef() != "aws" {
			t.Fatalf("node = %+v", n)
		}
		w.set(func() { w.failure = "" })
		if coming, why := m.Grow(Want{Key: "a"}); !coming {
			t.Fatalf("nothing comes: %s", why)
		}
		pass(time.Second)
		if got := accountsOf(t, m); got != "aws gcp/work" {
			t.Fatalf("nodes in %q", got)
		}
	})
}

// TestBudgetOfOneAccountStopsItsNodesOnly also when the pool no longer uses that account.
func TestBudgetOfOneAccountStopsItsNodesOnly(t *testing.T) {
	poolOf(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.config = twoGCP(1, 30)
			w.pool.DailyAlertUSD = new(0.5)
			w.activity.Working = []string{"1 running session"}
		})
		for _, spec := range []protocol.CloudNodeSpec{{Provider: "gcp", Account: "work"}, {Provider: "gcp", Account: "private"}, {Provider: "aws"}} {
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: spec})
			if err != nil || !q.Covered {
				t.Fatalf("quote = %+v, %v", q, err)
			}
			if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true}); err != nil {
				t.Fatal(err)
			}
		}
		w.set(func() { w.pool.Accounts = []string{"gcp/private", "aws"} })
		pass(5 * time.Hour)
		for _, n := range nodesOf(t, m) {
			want := protocol.CloudNodeReady
			if n.Spec.Account == "work" {
				want = protocol.CloudNodePaused
			}
			if n.Phase != want {
				t.Errorf("%s is %s, want %s", n.Spec.AccountRef(), n.Phase, want)
			}
		}
		if w.alerts != 2 {
			t.Errorf("%d alerts, want one for each account of the pool", w.alerts)
		}
	})
}
