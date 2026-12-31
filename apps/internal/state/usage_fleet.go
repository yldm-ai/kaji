package state

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// UsageAllHosts is the UsageFleet.Host that stands for every computer together.
const UsageAllHosts = "all"

// usageResetSlack is how far apart two computers can read the reset of one window: providers round it, or count it from now.
const usageResetSlack = 2 * time.Minute

// UsageFleet holds which computers the usage page is about, and what those besides the active one say. The quotas of the active one are AppState.UsageSnapshots.
type UsageFleet struct {
	app *AppState
	// Host is "" for the active computer, the ID of a RemoteHost, or UsageAllHosts. SetHost changes it.
	Host *core.Signal[string]
	// Unread names the computers whose quotas are missing because they do not answer.
	Unread *core.Signal[[]string]
	// Machines are the computers of the Resources tab by the ID of their RemoteHost, "" for the active one.
	Machines  *core.Signal[map[string]HostMachine]
	snapshots *core.Signal[map[string][]protocol.UsageSnapshot]
	// asked numbers the reads of the quotas, so a late answer to an older one is dropped. UI thread only.
	asked int
}

func newUsageFleet(cx *core.Scope, app *AppState) *UsageFleet {
	return &UsageFleet{
		app:       app,
		Host:      core.NewSignal(cx, ""),
		Unread:    core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
		Machines:  core.NewSignalFunc(cx, map[string]HostMachine(nil), nil),
		snapshots: core.NewSignalFunc(cx, map[string][]protocol.UsageSnapshot(nil), nil),
	}
}

// Shown is Host, with the active computer in place of all of them while there is no other one (tracked).
func (f *UsageFleet) Shown() string {
	if host := f.Host.Get(); host != UsageAllHosts || len(f.app.RemoteHosts()) > 0 {
		return host
	}
	return ""
}

// SetHost shows the usage of host, which Host describes, and reads what the open tab shows of it.
func (f *UsageFleet) SetHost(host string) {
	r := f.app.Resources
	f.Host.Set(host)
	r.History.clear()
	r.Snapshot.Set(nil)
	r.SnapshotErr.Set("")
	r.RefreshTab(false)
}

// RefreshTab reads what the open tab of the usage page shows again. force has the quotas asked of their providers in place of what the daemons remember.
func (r *ResourcesState) RefreshTab(force bool) {
	switch r.UsageTab.GetUntracked() {
	case UsageTabResources:
		r.RefreshSnapshot()
	case UsageTabHistory:
		r.History.Refresh()
	default:
		r.app.RefreshUsage(force)
		r.Fleet.Refresh(force)
	}
}

// usageSource is a computer that usage is read from: ID is "" for the active one, else that of its RemoteHost.
type usageSource struct {
	ID, Name string
	call     func(time.Duration, func(context.Context, *client.Client) error) error
}

// usageSources are the computers that host stands for, which UsageFleet.Host describes, and the names of those among them that do not answer.
func (s *AppState) usageSources(host string) (sources []usageSource, silent []string) {
	s.Scope.Untrack(func() {
		if host == "" || host == UsageAllHosts {
			if cl := s.Client(); cl != nil {
				sources = append(sources, usageSource{Name: s.ActiveHostName(), call: func(window time.Duration, fn func(context.Context, *client.Client) error) error {
					ctx, cancel := context.WithTimeout(context.Background(), window)
					defer cancel()
					return fn(ctx, cl)
				}})
			}
		}
		if host == "" {
			return
		}
		for _, h := range s.RemoteHosts() {
			switch {
			case host != UsageAllHosts && h.ID != host:
			case h.Status == RemoteOffline:
				silent = append(silent, h.Name)
			case !s.asks(h):
			default:
				sources = append(sources, usageSource{ID: h.ID, Name: h.Name, call: func(window time.Duration, fn func(context.Context, *client.Client) error) error {
					return s.callElsewhere(h, window, fn)
				}})
			}
		}
	})
	return sources, silent
}

// Refresh reads the quotas of the computers besides the active one, which AppState.RefreshUsage reads.
func (f *UsageFleet) Refresh(force bool) {
	sources, silent := f.app.usageSources(f.Host.GetUntracked())
	f.asked++
	asked := f.asked
	f.Unread.Set(silent)
	for _, src := range sources {
		if src.ID == "" {
			continue
		}
		go func() {
			var snaps []protocol.UsageSnapshot
			err := src.call(12*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
				snaps, err = cl.UsageSnapshot(ctx, force)
				return err
			})
			f.app.Scope.Post(func() {
				_, counted := f.snapshots.GetUntracked()[src.ID]
				switch {
				case asked != f.asked:
				case err != nil && counted:
					// Cards goes on with what the computer said before.
				case err != nil:
					f.Unread.Set(append(slices.Clone(f.Unread.GetUntracked()), src.Name))
				default:
					next := maps.Clone(f.snapshots.GetUntracked())
					if next == nil {
						next = map[string][]protocol.UsageSnapshot{}
					}
					next[src.ID] = snaps
					f.snapshots.Set(next)
				}
			})
		}()
	}
}

// refreshMachines reads how busy every computer is.
func (f *UsageFleet) refreshMachines() {
	sources, _ := f.app.usageSources(UsageAllHosts)
	for _, src := range sources {
		go func() {
			var st protocol.MachineStatus
			err := src.call(15*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
				st, err = cl.MachineStatus(ctx)
				return err
			})
			f.app.Scope.Post(func() {
				next := maps.Clone(f.Machines.GetUntracked())
				if next == nil {
					next = map[string]HostMachine{}
				}
				delete(next, src.ID)
				if err == nil {
					next[src.ID] = HostMachine{Status: &st}
				} else if protocol.IsUnsupportedRPCError(err) {
					next[src.ID] = HostMachine{NeedsUpdate: true}
				}
				f.Machines.Set(next)
			})
		}()
	}
}

// UsageCard is what one account of a provider used, on every computer that is signed in to it.
type UsageCard struct {
	// Key is the provider, and which of its accounts when there are several.
	Key string
	protocol.UsageSnapshot
	// Hosts names the computers of the account while others use another one.
	Hosts []string
	// Here says that the active computer is one of them.
	Here bool
}

// Cards are the accounts that the chosen computers use, in the order the computers report them (tracked).
func (f *UsageFleet) Cards() []UsageCard {
	host := f.Shown()
	var cards []UsageCard
	add := func(name string, here bool, snaps []protocol.UsageSnapshot) {
		for _, snap := range snaps {
			if i := slices.IndexFunc(cards, func(c UsageCard) bool { return sameAccount(c.UsageSnapshot, snap) }); i >= 0 {
				c := &cards[i]
				c.UsageSnapshot, c.Hosts, c.Here = joinUsage(c.UsageSnapshot, snap), append(c.Hosts, name), c.Here || here
				continue
			}
			cards = append(cards, UsageCard{UsageSnapshot: snap, Hosts: []string{name}, Here: here})
		}
	}
	if host == "" || host == UsageAllHosts {
		add(f.app.ActiveHostName(), true, f.app.UsageSnapshots.Get())
	}
	if host != "" {
		snaps := f.snapshots.Get()
		for _, h := range f.app.RemoteHosts() {
			if h.Status != RemoteOffline && (host == UsageAllHosts || host == h.ID) {
				add(h.Name, false, snaps[h.ID])
			}
		}
	}
	accounts := map[string]int{}
	for _, c := range cards {
		accounts[c.Provider]++
	}
	for i := range cards {
		c := &cards[i]
		c.Key = c.Provider
		if accounts[c.Provider] == 1 {
			c.Hosts = nil
		} else if first := slices.IndexFunc(cards, func(x UsageCard) bool { return x.Provider == c.Provider }); first < i {
			c.Key += "@" + c.Hosts[0]
		}
	}
	return cards
}

// sameAccount reports whether two computers read the quota of one account of a provider. Nothing in a reading names the account, but its windows start over at the same times. A window that was over before the other computer read says nothing: a reading that was kept still has it, and the newer one has the window after it.
func sameAccount(a, b protocol.UsageSnapshot) bool {
	if a.Provider != b.Provider {
		return false
	}
	for _, x := range a.Metrics {
		for _, y := range b.Metrics {
			if x.ID == "" || x.ID != y.ID {
				continue
			}
			at, err := time.Parse(time.RFC3339, x.ResetAt)
			other, err2 := time.Parse(time.RFC3339, y.ResetAt)
			if err != nil || err2 != nil || at.Before(b.FetchedAt) || other.Before(a.FetchedAt) {
				continue
			}
			if at.Sub(other).Abs() > usageResetSlack {
				return false
			}
		}
	}
	return true
}

// joinUsage is the reading of an account that two computers use: the newest quota, and what the sessions of both used.
func joinUsage(a, b protocol.UsageSnapshot) protocol.UsageSnapshot {
	out, other := a, b
	// A quota that was read says more than one kept from before a failed reading, that more than the history of a computer that is not signed in, and that more than an error.
	rank := func(u protocol.UsageSnapshot) int {
		switch {
		case UsageKept(u):
			return 2
		case u.Status != "ok":
			return 0
		case u.Plan == protocol.UsagePlanLocalHistory:
			return 1
		}
		return 3
	}
	if d := rank(b) - rank(a); d > 0 || d == 0 && b.FetchedAt.After(a.FetchedAt) {
		out, other = b, a
	}
	out.Sessions += other.Sessions
	out.InputTokens += other.InputTokens
	out.OutputToken += other.OutputToken
	// What the provider charged the account covers every computer.
	if !out.AccountCost {
		out.CostUSD += other.CostUSD
		out.CostUnknown = out.CostUnknown || other.CostUnknown
	}
	if out.Plan == protocol.UsagePlanLocalHistory && other.Plan == protocol.UsagePlanLocalHistory {
		out.Metrics = joinLocalMetrics(out.Metrics, other.Metrics)
	}
	return out
}

// joinLocalMetrics adds up the counters of two histories.
func joinLocalMetrics(a, b []protocol.UsageMetric) []protocol.UsageMetric {
	out := slices.Clone(a)
	for _, m := range b {
		if i := slices.IndexFunc(out, func(x protocol.UsageMetric) bool { return x.Label == m.Label && x.Unit == m.Unit }); i >= 0 {
			out[i].Used += m.Used
			out[i].CostUnknown = out[i].CostUnknown || m.CostUnknown
		} else {
			out = append(out, m)
		}
	}
	return out
}

// CardSnapshots are the readings of cards.
func CardSnapshots(cards []UsageCard) []protocol.UsageSnapshot {
	out := make([]protocol.UsageSnapshot, len(cards))
	for i, c := range cards {
		out[i] = c.UsageSnapshot
	}
	return out
}
