//go:build !js

package cloud

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// poolBubble is a bubble in which the user approved the pool.
func poolBubble(t *testing.T, fn func(t *testing.T, w *world, m *Manager)) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Enabled = true
			w.pool.Types = map[string]float64{protocol.DefaultAWSInstanceType: 0.25}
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
			"dearer":     {set: func() { w.pool.Types = map[string]float64{protocol.DefaultAWSInstanceType: 0.2} }, want: "more than the 0.2"},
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

func TestPoolStatusIsNotBlockedWhenItCanCreateANode(t *testing.T) {
	poolBubble(t, func(t *testing.T, _ *world, m *Manager) {
		st, err := m.Status()
		if err != nil {
			t.Fatal(err)
		}
		if st.Pool.Blocked != "" {
			t.Fatalf("pool is reported blocked: %s", st.Pool.Blocked)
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
			if w.alerts != 1 {
				t.Fatalf("%d alerts", w.alerts)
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

// TestStoppedNodeStartsAfterACrash: a daemon that ended between saving that a stopped node starts and asking the provider asks after its restart, unless the budget holds the node by then.
func TestStoppedNodeStartsAfterACrash(t *testing.T) {
	for name, c := range map[string]struct {
		cap    float64
		starts int
		want   protocol.CloudNodePhase
	}{
		"budget left": {cap: 100, starts: 1, want: protocol.CloudNodeReady},
		"no budget":   {cap: 0.01, want: protocol.CloudNodePaused},
	} {
		t.Run(name, func(t *testing.T) {
			poolBubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { w.activity.Working = []string{"1 running session"} })
				w.limit("aws", 1)
				n := poolNode(t, m)
				pass(5 * time.Hour)
				onlyNode(t, m, protocol.CloudNodePaused)

				// What is saved when the provider is asked is all that a crash leaves.
				var saved map[string]store.CloudNodeRecord
				w.set(func() {
					w.onStart = func() error {
						if saved == nil {
							saved = maps.Clone(w.records)
						}
						return errors.New("the daemon ends")
					}
				})
				w.limit("aws", 100)
				pass(2 * time.Minute)
				m.Close()
				if saved[n.ID].Node.Phase != protocol.CloudNodeBooting {
					t.Fatalf("saved before the start: %+v", saved[n.ID].Node)
				}

				starts := 0
				w.set(func() {
					w.records = saved
					w.onStart = func() error { starts++; return nil }
				})
				w.limit("aws", c.cap)
				again := w.manager(t, m.o.Dir)
				defer again.Close()
				pass(3 * time.Minute)
				onlyNode(t, again, c.want)
				w.set(func() {
					if starts != c.starts || w.stopped[n.ID] != (c.want == protocol.CloudNodePaused) || w.destroys != 0 {
						t.Errorf("%d starts, stopped = %v, %d destroyed", starts, w.stopped, w.destroys)
					}
				})
			})
		})
	}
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

// TestALongQueueGetsAllItsNodes: a queue of 60 gets its 30 nodes in about a minute when the daily budget covers them, though they cost more than 3 USD per hour together.
func TestALongQueueGetsAllItsNodes(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.limit("aws", 300)
		w.set(func() { w.createTime = 3 * time.Minute })
		for range 35 {
			for i := range 60 {
				if coming, why := m.Grow(Want{Key: fmt.Sprint(i), Repo: testRepo}); !coming {
					t.Fatalf("nothing comes with %d nodes: %s", len(nodesOf(t, m)), why)
				}
			}
			pass(2 * time.Second)
		}
		if n := len(nodesOf(t, m)); n != 30 {
			t.Fatalf("%d nodes for 60 sessions, want 30", n)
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

// threeClouds is a pool with the default accounts, of which refs are signed in to.
func threeClouds(t *testing.T, refs []string, fn func(t *testing.T, w *world, m *Manager)) {
	bubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool = protocol.CloudPoolConfig{Enabled: true, SessionsPerNode: new(1), HourlyCapUSD: new(10.0)}
			w.pool.Types = map[string]float64{"e2-standard-2": 1, "Standard_D2s_v5": 1, protocol.DefaultAWSInstanceType: 1}
		})
		for _, ref := range refs {
			if err := loginAt(t, m, ref); err != nil {
				t.Fatal(err)
			}
		}
		fn(t, w, m)
	})
}

func providersOf(nodes []protocol.CloudNode, phase protocol.CloudNodePhase) (out []string) {
	for _, n := range nodes {
		if n.Phase == phase {
			out = append(out, n.Spec.Provider)
		}
	}
	return out
}

// TestPoolGrowsAtAWSThenGCPThenAzure: a provider that refuses is left alone for a while, and work goes on to the next one.
func TestPoolGrowsAtAWSThenGCPThenAzure(t *testing.T) {
	threeClouds(t, []string{"aws", "azure", "gcp"}, func(t *testing.T, w *world, m *Manager) {
		var refused []string
		for _, want := range []string{"aws", "gcp", "azure"} {
			w.set(func() { w.refuses = slices.Clone(refused) })
			// Placement asks again and again while the work waits.
			for range len(refused) + 1 {
				if coming, why := m.Grow(Want{Key: "k-" + want, Repo: testRepo}); !coming {
					t.Fatalf("nothing comes at %s: %s", want, why)
				}
				pass(2 * time.Minute)
			}
			if got := providersOf(nodesOf(t, m), protocol.CloudNodeReady); !slices.Contains(got, want) {
				t.Fatalf("ready at %v, want %s", got, want)
			}
			refused = append(refused, "key of "+want)
			for _, n := range nodesOf(t, m) {
				_ = m.Destroy(t.Context(), protocol.CloudDestroyRequest{NodeID: n.ID, Force: true})
			}
			pass(15 * time.Minute)
		}
	})
}

// TestPoolSkipsAccountsWithoutCredentials: they are in the pool by default, and must neither take the place of others nor keep work waiting for a node that never comes.
func TestPoolSkipsAccountsWithoutCredentials(t *testing.T) {
	threeClouds(t, []string{"azure"}, func(t *testing.T, w *world, m *Manager) {
		if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); !coming {
			t.Fatal(why)
		}
		pass(5 * time.Minute)
		if n := onlyNode(t, m, protocol.CloudNodeReady); n.Spec.Provider != "azure" || m.Newest() != n.HostID {
			t.Fatalf("node = %+v, newest %q", n, m.Newest())
		}
	})
	threeClouds(t, nil, func(t *testing.T, w *world, m *Manager) {
		if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); coming || !strings.Contains(why, "kaji cloud login gcp") {
			t.Fatalf("coming = %v, %q", coming, why)
		}
		if m.Newest() != "" {
			t.Error("there is a newest node")
		}
	})
}

// TestPoolTakesAnotherTypeWhenOneIsRefused rebuilds 2026-12-28: the credentials of AWS did not allow the default machine type, and the pool never got a node there although others were approved.
func TestPoolTakesAnotherTypeWhenOneIsRefused(t *testing.T) {
	threeClouds(t, []string{"aws"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Types = map[string]float64{"c7i.2xlarge": .4494, "c7i.xlarge": .26, "t3.large": .25, "t3.medium": .0544, "m7i.4xlarge": 1, "e2-standard-2": .3}
			w.config = map[string]protocol.CloudProviderConfig{"aws": {InstanceType: "c7i.2xlarge"}}
			w.refusedTypes = []string{"c7i.2xlarge", "c7i.xlarge"}
		})
		for range 3 {
			if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); !coming {
				t.Fatal(why)
			}
			pass(2 * time.Minute)
		}
		if got := strings.Join(w.types, " "); got != "c7i.2xlarge c7i.xlarge t3.large" {
			t.Fatalf("asked for %s", got)
		}
		if got := providersOf(nodesOf(t, m), protocol.CloudNodeReady); !slices.Equal(got, []string{"aws"}) {
			t.Fatalf("ready at %v", got)
		}
	})
	// The other providers come before a second type, and the work is told when no type is left.
	threeClouds(t, []string{"aws", "gcp"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Types = map[string]float64{"e2-standard-2": .3, "n2-standard-2": .28, "c7i.2xlarge": .3}
			w.refusedTypes = []string{"e2-standard-2", "n2-standard-2", "c7i.2xlarge"}
		})
		for range 3 {
			if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); !coming {
				t.Fatal(why)
			}
			pass(time.Minute)
		}
		if got := strings.Join(w.types, " "); got != "c7i.2xlarge e2-standard-2 n2-standard-2" {
			t.Fatalf("asked for %s", got)
		}
		if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); coming || !strings.Contains(why, "not authorized") {
			t.Fatalf("coming = %v, %q", coming, why)
		}
		if st, err := m.Status(); err != nil || !strings.Contains(st.Pool.Blocked, "not authorized") {
			t.Fatalf("blocked = %q, %v", st.Pool.Blocked, err)
		}
		pass(typeBackoff)
		w.set(func() { w.refusedTypes = nil })
		if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); !coming {
			t.Fatal(why)
		}
	})
}

// TestSmallTypesComeLast: while the default type is refused, one with four cores goes before a dearer one with two.
func TestSmallTypesComeLast(t *testing.T) {
	threeClouds(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Types = map[string]float64{"e2-standard-4": .3, "n2-standard-4": .26, "n2-standard-2": .28}
			w.refusedTypes = []string{"e2-standard-4", "n2-standard-4"}
		})
		for range 3 {
			if coming, why := m.Grow(Want{Key: "a", Repo: testRepo}); !coming {
				t.Fatal(why)
			}
			pass(2 * time.Minute)
		}
		if got := strings.Join(w.types, " "); got != "e2-standard-4 n2-standard-4 n2-standard-2" {
			t.Fatalf("asked for %s", got)
		}
	})
}

// TestSmallNodesTakeOnePieceOfWork: a node with two cores runs one session, so two pieces of work get two of them, and one with four cores is enough for both.
func TestSmallNodesTakeOnePieceOfWork(t *testing.T) {
	for machineType, want := range map[string]int{"e2-standard-2": 2, "e2-standard-4": 1} {
		threeClouds(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { w.pool.SessionsPerNode, w.pool.Types = new(2), map[string]float64{machineType: .3} })
			growFor(t, m, "a", "b")
			if got := len(nodesOf(t, m)); got != want {
				t.Errorf("%s: %d nodes, want %d", machineType, got, want)
			}
		})
	}
}

// threeTiers is a pool with the default machine types of all tiers, at prices that cover those of the fake provider.
func threeTiers(t *testing.T, refs []string, fn func(t *testing.T, w *world, m *Manager)) {
	threeClouds(t, refs, func(t *testing.T, w *world, m *Manager) {
		w.set(func() {
			w.pool.Types, w.pool.SessionsPerNode = map[string]float64{}, nil
			for _, name := range []string{"Standard_B2als_v2", "Standard_D4s_v5", "Standard_D8s_v5", "e2-standard-2", "e2-standard-4", "e2-standard-8", "t3.medium", "m7i.xlarge", "c7i.2xlarge"} {
				w.pool.Types[name] = 1
			}
		})
		fn(t, w, m)
	})
}

// TestGrowGoesByTheTier: each tier gets its machine and disk, all at the preferred provider.
func TestGrowGoesByTheTier(t *testing.T) {
	for tier, want := range map[protocol.TaskTier]protocol.CloudNodeSpec{
		"":                        {Provider: "aws", InstanceType: "m7i.xlarge", DiskGB: 100, Tier: protocol.TaskTierStandard},
		protocol.TaskTierLight:    {Provider: "aws", InstanceType: "t3.medium", DiskGB: 100, Tier: protocol.TaskTierLight},
		protocol.TaskTierStandard: {Provider: "aws", InstanceType: "m7i.xlarge", DiskGB: 100, Tier: protocol.TaskTierStandard},
		protocol.TaskTierHeavy:    {Provider: "aws", InstanceType: "c7i.2xlarge", DiskGB: 160, Tier: protocol.TaskTierHeavy},
	} {
		threeTiers(t, []string{"aws", "azure", "gcp"}, func(t *testing.T, w *world, m *Manager) {
			if coming, why := m.Grow(Want{Key: "a", Repo: testRepo, Tier: tier}); !coming {
				t.Fatal(why)
			}
			pass(5 * time.Second)
			nodes := nodesOf(t, m)
			if len(nodes) != 1 {
				t.Fatalf("%q: nodes = %+v", tier, nodes)
			}
			if s := nodes[0].Spec; s.Provider != want.Provider || s.InstanceType != want.InstanceType || s.DiskGB != want.DiskGB || s.Tier != want.Tier {
				t.Errorf("%q: %+v, want %+v", tier, s, want)
			}
		})
	}
}

// TestTiersWaitForNodesOfTheirOwn: a small node on its way is no room for a build, and two builds share a large one.
func TestTiersWaitForNodesOfTheirOwn(t *testing.T) {
	threeTiers(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.createTime = time.Minute })
		for range 6 {
			for key, tier := range map[string]protocol.TaskTier{"l1": protocol.TaskTierLight, "l2": protocol.TaskTierLight, "s1": protocol.TaskTierStandard, "s2": protocol.TaskTierStandard, "h1": protocol.TaskTierHeavy, "h2": protocol.TaskTierHeavy} {
				if coming, why := m.Grow(Want{Key: key, Repo: testRepo, Tier: tier}); !coming {
					t.Fatal(why)
				}
				pass(time.Second)
			}
		}
		got := map[string]int{}
		for _, n := range nodesOf(t, m) {
			got[n.Spec.InstanceType]++
		}
		if want := map[string]int{"e2-standard-2": 2, "e2-standard-4": 1, "e2-standard-8": 1}; !maps.Equal(got, want) {
			t.Errorf("nodes = %v, want %v", got, want)
		}
	})
}

// TestTierFallsBack: without a large machine a build gets a standard one, unless a smaller host would take it now.
func TestTierFallsBack(t *testing.T) {
	threeTiers(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.Types = map[string]float64{"e2-standard-4": 1} })
		heavy := Want{Key: "a", Repo: testRepo, Tier: protocol.TaskTierHeavy, Suits: true}
		if coming, why := m.Grow(heavy); coming || !strings.Contains(why, "8 or more cores") {
			t.Fatalf("coming = %v, %q", coming, why)
		}
		if len(m.waiting) != 0 {
			t.Error("work that goes to a smaller host still waits for a node")
		}
		heavy.Suits = false
		if coming, why := m.Grow(heavy); !coming {
			t.Fatal(why)
		}
		pass(5 * time.Second)
		if nodes := nodesOf(t, m); len(nodes) != 1 || nodes[0].Spec.InstanceType != "e2-standard-4" || nodes[0].Spec.Tier != protocol.TaskTierHeavy {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
	// A large machine that the hourly cap forbids holds back neither the account nor the work.
	threeTiers(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.pool.HourlyCapUSD = new(0.28) }) // the larger disk does not fit
		for range 3 {
			m.Grow(Want{Key: "a", Repo: testRepo, Tier: protocol.TaskTierHeavy})
			pass(5 * time.Second)
		}
		if nodes := nodesOf(t, m); len(nodes) != 1 || nodes[0].Spec.InstanceType != "e2-standard-4" {
			t.Fatalf("nodes = %+v", nodes)
		}
	})
}

// TestTierTypeThatCannotBeHadHoldsOnlyItself: a large machine that the account has no quota or price for keeps neither standard work waiting nor the heavy work, which gets a standard one.
func TestTierTypeThatCannotBeHadHoldsOnlyItself(t *testing.T) {
	for name, without := range map[string]func(w *world){
		"quota": func(w *world) { w.overQuota = []string{"e2-standard-8"} },
		"price": func(w *world) { w.unpriced = []string{"e2-standard-8"} },
	} {
		threeTiers(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
			w.set(func() { without(w) })
			m.Grow(Want{Key: "a", Repo: testRepo, Tier: protocol.TaskTierHeavy})
			pass(5 * time.Second)
			if coming, why := m.Grow(Want{Key: "b", Repo: testRepo}); !coming {
				t.Errorf("%s: standard work gets no node: %s", name, why)
			}
			pass(5 * time.Second)
			if coming, why := m.Grow(Want{Key: "a", Repo: testRepo, Tier: protocol.TaskTierHeavy}); !coming {
				t.Errorf("%s: heavy work gets no node: %s", name, why)
			}
			pass(5 * time.Second)
			var tiers []string
			for _, n := range nodesOf(t, m) {
				if n.Phase != protocol.CloudNodeFailed && n.Spec.InstanceType == "e2-standard-4" {
					tiers = append(tiers, string(n.Spec.Tier))
				}
			}
			if slices.Sort(tiers); !slices.Equal(tiers, []string{"heavy", "standard"}) {
				t.Errorf("%s: standard machines for %v", name, tiers)
			}
		})
	}
	// An account that makes no machine at all is left alone after its standard type failed too.
	threeTiers(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.refuses = []string{"key of gcp"} })
		for range 5 {
			m.Grow(Want{Key: "a", Repo: testRepo, Tier: protocol.TaskTierHeavy})
			pass(5 * time.Second)
		}
		if got := strings.Join(w.types, " "); got != "e2-standard-8 e2-standard-4" {
			t.Errorf("asked for %s", got)
		}
	})
}

func TestQuoteTellsTheCostOfASession(t *testing.T) {
	threeTiers(t, []string{"gcp"}, func(t *testing.T, w *world, m *Manager) {
		q, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "gcp", Repo: testRepo, Tier: protocol.TaskTierHeavy}})
		if err != nil {
			t.Fatal(err)
		}
		pool := m.o.Pool()
		if hourly := nodeHourly(pool, q.Spec, q.Price); q.Spec.InstanceType != "e2-standard-8" || q.Sessions != 2 || q.SessionHourlyUSD != hourly/2 || hourly <= q.Price.Hourly {
			t.Errorf("quote = %+v", q)
		}
		if _, err := m.Quote(t.Context(), protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: "gcp", Tier: "huge"}}); err == nil {
			t.Error("an unknown tier got a quote")
		}
		st, err := m.Status()
		if err != nil || len(st.Pool.Tiers) != 9 || st.Pool.Tiers[0].InstanceType != "t3.medium" || st.Pool.Tiers[0].Sessions != 1 {
			t.Errorf("tiers = %+v, %v", st.Pool.Tiers, err)
		}
	})
}

// TestStoppedNodeWhoseMachineWasDeleted: the providers start a machine that is gone without an error, so nothing but the list tells that a stopped node has none any more.
func TestStoppedNodeWhoseMachineWasDeleted(t *testing.T) {
	for name, limit := range map[string]float64{"without budget": 1, "with budget": 100} {
		t.Run(name, func(t *testing.T) {
			poolBubble(t, func(t *testing.T, w *world, m *Manager) {
				w.set(func() { w.activity.Working = []string{"1 running session"} })
				w.limit("aws", 1)
				n := poolNode(t, m)
				pass(5 * time.Hour)
				onlyNode(t, m, protocol.CloudNodePaused)

				// A list that lacks the machine once ends nothing, and nothing is started meanwhile.
				w.set(func() { w.unlisted = true })
				w.limit("aws", limit)
				pass(5 * time.Minute)
				if got := onlyNode(t, m, protocol.CloudNodePaused); !w.stopped[n.ID] {
					t.Fatalf("started without a machine: %+v", got)
				}
				w.set(func() {
					w.unlisted = false
					w.activity = protocol.CloudActivity{Working: []string{"1 running session"}}
				})
				pass(6 * time.Minute)
				if want := map[float64]protocol.CloudNodePhase{1: protocol.CloudNodePaused, 100: protocol.CloudNodeReady}[limit]; onlyNode(t, m, want).ID != n.ID {
					t.Fatal("another node")
				}

				w.limit("aws", 1)
				pass(2 * time.Minute)
				onlyNode(t, m, protocol.CloudNodePaused)
				w.set(func() { clear(w.machines) })
				w.limit("aws", limit)
				pass(15 * time.Minute)
				if got := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(got.Error, "outside Kaji") {
					t.Fatalf("node = %+v", got)
				}
				if b := providerOf(t, m, "aws").Budget; b.HourlyUSD != 0 {
					t.Errorf("a machine that is gone costs %v an hour", b.HourlyUSD)
				}
			})
		})
	}
}

// TestDeletedMachineIsNotStartedAfterACrash: a daemon that ended while it started a node again finds no machine, and does not count one that runs.
func TestDeletedMachineIsNotStartedAfterACrash(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		n := poolNode(t, m)
		pass(time.Minute)
		m.Close()
		w.set(func() {
			rec := w.records[n.ID]
			rec.Node.Phase = protocol.CloudNodeBooting
			w.records[n.ID] = rec
			clear(w.machines)
		})
		again := w.manager(t, m.o.Dir)
		defer again.Close()
		pass(time.Second)
		onlyNode(t, again, protocol.CloudNodePaused)
		pass(15 * time.Minute)
		onlyNode(t, again, protocol.CloudNodeFailed)
	})
}

// TestMachineDeletedWhileItStartsEnds: a node that does not come up again rests stopped, and is looked for there.
func TestMachineDeletedWhileItStartsEnds(t *testing.T) {
	poolBubble(t, func(t *testing.T, w *world, m *Manager) {
		w.set(func() { w.activity.Working = []string{"1 running session"} })
		w.limit("aws", 1)
		poolNode(t, m)
		pass(5 * time.Hour)
		onlyNode(t, m, protocol.CloudNodePaused)
		w.set(func() {
			w.onStart = func() error { clear(w.machines); return nil }
		})
		w.limit("aws", 100)
		pass(time.Hour)
		if got := onlyNode(t, m, protocol.CloudNodeFailed); !strings.Contains(got.Error, "outside Kaji") {
			t.Fatalf("node = %+v", got)
		}
		if b := providerOf(t, m, "aws").Budget; b.HourlyUSD != 0 {
			t.Errorf("a machine that is gone costs %v an hour", b.HourlyUSD)
		}
	})
}
