//go:build !js

package cloud

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// poolBubble is a bubble in which the user approved the pool.
func poolBubble(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Enabled = true
			w.pool.Types = map[string]float64{"t3.large": 0.25}
		})
		if err := m.Login(t.Context(), login("me")); err != nil {
			t.Fatal(err)
		}
		fn(t, w, m)
	})
}

func poolNode(t *testing.T, m *Manager) protocol.CloudNode {
	t.Helper()
	q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Repo: testRepo}})
	if err != nil || !q.Covered {
		t.Fatalf("quote = %+v, %v", q, err)
	}
	n, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestPoolCoversWhatTheUserApproved(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		for name, c := range map[string]struct {
			spec protocol.CloudNodeSpec
			set  func()
			want string
		}{
			"covered":    {},
			"type":       {spec: protocol.CloudNodeSpec{InstanceType: "m7i.large"}, want: "cloud_pool.types"},
			"region":     {spec: protocol.CloudNodeSpec{Region: "us-east-1"}, want: "ap-northeast-1 only"},
			"provider":   {spec: protocol.CloudNodeSpec{Provider: "azure"}, want: "aws"},
			"off":        {set: func() { w.pool.Enabled = false }, want: "kaji cloud pool enable"},
			"dearer":     {set: func() { w.pool.Types = map[string]float64{"t3.large": 0.2} }, want: "more than the 0.2"},
			"hourly cap": {set: func() { w.pool.HourlyCapUSD = new(0.2) }, want: "hourly_cap_usd"},
			"daily cap": {set: func() {
				w.config = map[string]protocol.CloudProviderConfig{"aws": {DailyBudgetUSD: new(0.01)}}
			}, want: "daily_budget_usd"},
			"unknown type": {spec: protocol.CloudNodeSpec{InstanceType: "mystery"}, set: func() { w.pool.Types = map[string]float64{"mystery": 0.1} }},
		} {
			before, config := w.pool, w.config
			w.set(func() {
				if c.set != nil {
					c.set()
				}
				if c.spec.Provider == "azure" {
					w.secrets[credentialsKey("azure")] = "{}"
				}
			})
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: c.spec})
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if q.Covered != (c.want == "") || !strings.Contains(q.NotCovered, c.want) {
				t.Errorf("%s: covered = %v, %q", name, q.Covered, q.NotCovered)
			}
			if _, err := m.Approve(protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true}); (err == nil) != q.Covered {
				t.Errorf("%s: approve = %v", name, err)
			}
			w.set(func() { w.pool, w.config = before, config })
			for _, n := range nodesOf(t, m) {
				_ = m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true})
			}
			pass(5 * time.Minute)
		}
	})
}

// TestDailyCapHolds: a day never costs much more than its cap, the idle node goes, the one with work is stopped and goes on the next day. The bubble starts at midnight UTC.
func TestDailyCapHolds(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.DailyAlertUSD = new(0.5)
			w.activity.Working = []string{"1 running session"}
		})
		w.limit("aws", 1)
		events := eventsOf(m)
		n := poolNode(t, m)
		pass(2 * time.Hour)
		if got := events(); got != "approved, created, ready" {
			t.Errorf("events = %s", got)
		}
		w.set(func() {
			if len(w.alerts) != 1 {
				t.Fatalf("alerts = %v", w.alerts)
			}
		})
		pass(3 * time.Hour)
		onlyNode(t, m, protocol.CloudNodePaused)
		if got := events(); got != "paused" {
			t.Errorf("events of the stop = %s", got)
		}
		w.set(func() {
			if !w.stopped[n.ID] || w.destroys != 0 {
				t.Fatalf("stopped = %v, destroys = %d", w.stopped, w.destroys)
			}
		})
		if m.Placeable(n.HostID) {
			t.Error("placement may choose a stopped node")
		}
		if err := m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID}); err == nil {
			t.Error("a stopped node with work was destroyed without force")
		}
		pass(18 * time.Hour)
		if b := providerOf(t, m, "aws").Budget; b.SpentUSD > 1 || b.SpentUSD < 0.8 {
			t.Fatalf("spent %v of 1", b.SpentUSD)
		}
		var scripts int
		w.set(func() { scripts = len(w.scripts) })
		pass(2 * time.Hour)
		onlyNode(t, m, protocol.CloudNodeReady)
		if got := events(); got != "ready" {
			t.Errorf("events of the next day = %s", got)
		}
		w.set(func() {
			if len(w.stopped) != 0 || len(w.scripts) != scripts+2 || !strings.Contains(w.scripts[scripts+1], "KAJI_TOKEN") {
				t.Fatalf("stopped = %v, %d scripts more, want the wait for the start and a token for the new address", w.stopped, len(w.scripts)-scripts)
			}
		})
		// Without work it is destroyed instead.
		w.set(func() { w.activity = protocol.CloudActivity{}; w.quiet = 0 })
		w.limit("aws", 0.1)
		pass(5 * time.Minute)
		if len(nodesOf(t, m)) != 0 {
			t.Fatalf("nodes = %+v", nodesOf(t, m))
		}
	})
}

func TestGrowMakesOneNodeForSeveralSessions(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createTime = time.Minute })
		ask := func(keys ...string) {
			t.Helper()
			for range 5 {
				for _, key := range keys {
					if coming, why := m.Grow(Want{Key: key, Repo: testRepo, Provider: protocol.EveryAPIClaudeProviderID}); !coming {
						t.Fatalf("nothing comes: %s", why)
					}
				}
				pass(2 * time.Second)
			}
		}
		ask("a", "b")
		if nodes := nodesOf(t, m); len(nodes) != 1 || !nodes[0].Pool || nodes[0].Spec.Repo != testRepo || m.Placeable(nodes[0].HostID) {
			t.Fatalf("nodes = %+v", nodes)
		}
		ask("a", "b", "c")
		if nodes := nodesOf(t, m); len(nodes) != 2 || m.Coming() == "" {
			t.Fatalf("%d nodes for 3 sessions", len(nodes))
		}
		if coming, why := m.Grow(Want{Key: "x", Provider: "cursor"}); coming || !strings.Contains(why, "cloud_pool.providers") {
			t.Fatalf("grow for another provider = %v %q", coming, why)
		}
		w.set(func() { w.pool.Enabled = false })
		if coming, why := m.Grow(Want{Key: "a"}); coming || why != "" {
			t.Fatalf("the pool is off: %v %q", coming, why)
		}
	})
}

// TestGrowWaitsForANodeThatJustBecameReady: placement learns a moment later that the node takes work, and a second node for the same work would only cost money.
func TestGrowWaitsForANodeThatJustBecameReady(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		ask := func() bool { coming, _ := m.Grow(Want{Key: "a", Repo: testRepo}); return coming }
		ask()
		for range 60 {
			if pass(time.Second); nodesOf(t, m)[0].Phase == protocol.CloudNodeReady {
				break
			}
		}
		onlyNode(t, m, protocol.CloudNodeReady)
		if !ask() {
			t.Fatal("the node that just became ready is not on its way")
		}
		pass(time.Second)
		onlyNode(t, m, protocol.CloudNodeReady)
		pass(settling)
		ask()
		pass(time.Second)
		if n := len(nodesOf(t, m)); n != 2 {
			t.Fatalf("%d nodes, want another for work that the first one does not take", n)
		}
	})
}

// twoClouds is a bubble in which the pool covers both clouds. A usual node costs 0.25 USD per hour at either, where Google Cloud is the cheaper one by its price list.
func twoClouds(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		signIn(t, w, m)
		w.set(func() {
			w.pool.Enabled, w.pool.Clouds = true, []string{"aws", "gcp"}
			w.pool.Types, w.pool.GCP.Types = map[string]float64{"t3.large": 0.26}, map[string]float64{"e2-standard-2": 0.25}
		})
		fn(t, w, m)
	})
}

// budgets sets the daily budgets of both clouds.
func (w *world) budgets(aws, gcp float64) {
	w.set(func() {
		w.config = map[string]protocol.CloudProviderConfig{"aws": {DailyBudgetUSD: &aws}, "gcp": {DailyBudgetUSD: &gcp}}
	})
}

// growOne asks for a node for work of its own and returns the cloud it is made at, or why there is none.
func growOne(t *testing.T, m *Manager, key string) string {
	t.Helper()
	known := map[string]bool{}
	for _, n := range nodesOf(t, m) {
		known[n.ID] = true
	}
	m.Grow(Want{Key: key, Repo: testRepo})
	pass(time.Second)
	for _, n := range nodesOf(t, m) {
		if !known[n.ID] {
			return n.Spec.Provider
		}
	}
	_, why := m.Grow(Want{Key: key, Repo: testRepo})
	return why
}

// TestPoolTakesTheOtherCloudWhenOneIsFull: the budgets are separate, so what one cloud has left is used when the other has nothing.
func TestPoolTakesTheOtherCloudWhenOneIsFull(t *testing.T) {
	twoClouds(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.SessionsPerNode = new(1) })
		w.budgets(0.6, 0.3) // room for two nodes for an hour, and for one
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		for i, want := range []string{"gcp", "aws", "aws"} {
			if got := growOne(t, m, string(rune('a'+i))); got != want {
				t.Fatalf("node %d is at %q, want %s", i, got, want)
			}
			pass(settling + time.Second)
		}
		why := growOne(t, m, "d")
		if !strings.Contains(why, "Google Cloud: today's budget is used up") || !strings.Contains(why, "AWS: today's budget is used up") {
			t.Fatalf("why = %q", why)
		}
		st, err := m.Status()
		if err != nil || len(st.Pool.Clouds) != 2 || st.Pool.Blocked == "" || !strings.Contains(st.Pool.Clouds[1].Blocked, "cloud.gcp.daily_budget_usd") {
			t.Fatalf("status = %+v, %v", st.Pool, err)
		}
	})
}

// TestFullCloudStopsItsOwnNodesOnly: the budget of one cloud ends its nodes and leaves those of the other running.
func TestFullCloudStopsItsOwnNodesOnly(t *testing.T) {
	twoClouds(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.SessionsPerNode, w.pool.DailyAlertUSD = new(1), new(0.4)
			w.activity.Working = []string{"1 running session"}
		})
		w.budgets(20, 0.5)
		if at := growOne(t, m, "a"); at != "gcp" {
			t.Fatal(at)
		}
		w.set(func() { w.pool.GCP.Types = map[string]float64{"e2-standard-2": 0.27} }) // now AWS is the cheaper one
		pass(settling + time.Second)
		if at := growOne(t, m, "b"); at != "aws" {
			t.Fatal(at)
		}
		pass(3 * time.Hour)
		phases := map[string]protocol.CloudNodePhase{}
		for _, n := range nodesOf(t, m) {
			phases[n.Spec.Provider] = n.Phase
		}
		if phases["gcp"] != protocol.CloudNodePaused || phases["aws"] != protocol.CloudNodeReady {
			t.Fatalf("phases = %v, want only the node at Google Cloud to stop", phases)
		}
		if gcp := providerOf(t, m, "gcp").Budget; gcp.SpentUSD > 0.5 {
			t.Errorf("Google Cloud spent %v of 0.5", gcp.SpentUSD)
		}
		w.set(func() {
			if len(w.alerts) != 2 || w.alerts[0] == w.alerts[1] {
				t.Errorf("alerts = %v, want one for each cloud", w.alerts)
			}
		})
		pass(22 * time.Hour)
		for _, n := range nodesOf(t, m) {
			if n.Spec.Provider == "gcp" && n.Phase != protocol.CloudNodeReady {
				t.Errorf("the node at Google Cloud is %s on the next day", n.Phase)
			}
		}
	})
}

// TestPoolTakesTheOtherCloudWhenOneFails: a cloud without credentials or without machines does not hold up the work.
func TestPoolTakesTheOtherCloudWhenOneFails(t *testing.T) {
	twoClouds(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createErrAt = map[string]error{"gcp": errors.New("the zone has no capacity")} })
		if at := growOne(t, m, "a"); at != "gcp" {
			t.Fatal(at)
		}
		pass(5 * time.Second)
		if at := growOne(t, m, "a"); at != "aws" {
			t.Fatalf("after the failure the node is at %q", at)
		}
		st, _ := m.Status()
		if st.Pool.Blocked != "" || !strings.Contains(st.Pool.Clouds[1].Blocked, "no capacity") {
			t.Fatalf("status = %+v", st.Pool)
		}
	})
	twoClouds(t, func(t *testing.T, w *world, m *Manager) {
		if err := m.Logout(protocol.CloudLogoutRequest{Provider: "gcp"}); err != nil {
			t.Fatal(err)
		}
		if at := growOne(t, m, "a"); at != "aws" {
			t.Fatalf("without credentials for Google Cloud the node is at %q", at)
		}
		st, _ := m.Status()
		if st.Pool.Blocked != "" || !strings.Contains(st.Pool.Clouds[1].Blocked, "kaji cloud login gcp") {
			t.Fatalf("status = %+v", st.Pool)
		}
		if err := m.Login(t.Context(), protocol.CloudLoginRequest{Provider: "gcp", Credentials: map[string]string{"serviceAccount": "key"}}); err != nil {
			t.Fatal(err)
		}
		pass(settling + 5*time.Second)
		if at := growOne(t, m, "b"); at != "gcp" {
			t.Fatalf("after the login the node is at %q", at)
		}
	})
}

// TestOlderApprovalStaysAtAWS: an approval from before the pool worked with Google Cloud spends nothing there.
func TestOlderApprovalStaysAtAWS(t *testing.T) {
	twoClouds(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.Clouds = nil })
		w.budgets(0, 30)
		if why := growOne(t, m, "a"); !strings.Contains(why, "cloud.aws.daily_budget_usd") {
			t.Fatalf("why = %q", why)
		}
		q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: atGCP})
		if err != nil || q.Covered || !strings.Contains(q.NotCovered, "kaji cloud pool enable gcp") {
			t.Fatalf("quote = %+v, %v", q, err)
		}
	})
}

func TestQuoteWithoutAProviderPicksOne(t *testing.T) {
	twoClouds(t, func(t *testing.T, w *world, m *Manager) {
		at := func(spec protocol.CloudNodeSpec) string {
			t.Helper()
			q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: spec})
			if err != nil {
				t.Fatal(err)
			}
			return q.Spec.Provider
		}
		for want, specs := range map[string][]protocol.CloudNodeSpec{
			"gcp": {{}, {InstanceType: "e2-standard-2"}, {Region: "asia-northeast1"}, {Image: "go"}},
			"aws": {{InstanceType: "t3.large"}, {InstanceType: "m7i.large"}, {Region: "ap-northeast-1"}, {Subnet: "subnet-1"}},
		} {
			for _, spec := range specs {
				if got := at(spec); got != want {
					t.Errorf("%+v is at %s, want %s", spec, got, want)
				}
			}
		}
		w.budgets(30, 0)
		if got := at(protocol.CloudNodeSpec{}); got != "aws" {
			t.Errorf("without a budget at Google Cloud the node is at %s", got)
		}
		w.budgets(30, 30)
		w.set(func() { w.pool.Enabled = false })
		if got := at(protocol.CloudNodeSpec{}); got != "aws" {
			t.Errorf("with the pool off the node is at %s", got)
		}
	})
}
