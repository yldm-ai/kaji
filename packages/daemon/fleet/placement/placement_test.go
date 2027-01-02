//go:build !js

package placement

import (
	"context"
	"errors"
	"maps"
	"math"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func ptr[T any](v T) *T { return &v }

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func idle() Reading {
	return Reading{Cores: 8, MemoryTotal: 32 << 30, CPUPercent: ptr(5.0), MemoryPercent: ptr(20.0), DiskFree: ptr(uint64(100 << 30))}
}

func TestCapsDefaultToTheMachine(t *testing.T) {
	for _, tc := range []struct {
		cores  int
		memory uint64
		want   int
	}{{8, 32 << 30, 8}, {16, 8 << 30, 4}, {4, 16 << 30, 3}, {3, 16 << 30, 3}, {4, 1 << 30, 1}, {2, 8 << 30, 1}, {1, 0, 1}, {0, 0, 1}, {6, 0, 6}} {
		if got := (protocol.PlacementConfig{}).Effective(tc.cores, tc.memory); got.MaxSessions != tc.want || got.MaxCPUPercent != 80 || got.MaxMemoryPercent != 85 || got.MinFreeDiskGB != 10 {
			t.Errorf("%d cores, %d bytes: %+v, want %d sessions", tc.cores, tc.memory, got, tc.want)
		}
	}
	if got := (protocol.PlacementConfig{MaxSessions: 2}).Effective(2, 8<<30); got.MaxSessions != 2 {
		t.Errorf("configured for two sessions: %+v", got)
	}
}

func TestGaugeRefusesAtEveryCap(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Reading, *protocol.PlacementConfig)
		want string
	}{
		{"idle", func(*Reading, *protocol.PlacementConfig) {}, ""},
		{"off", func(_ *Reading, c *protocol.PlacementConfig) { c.Disabled = true }, protocol.PlacementOff},
		{"draining", func(r *Reading, _ *protocol.PlacementConfig) { r.Draining = true }, protocol.PlacementDraining},
		{"sessions", func(r *Reading, c *protocol.PlacementConfig) { r.Running, c.MaxSessions = 2, 2 }, protocol.PlacementSessions},
		{"cpu", func(r *Reading, _ *protocol.PlacementConfig) { r.CPUPercent = ptr(200.0) }, protocol.PlacementCPU},
		{"own cpu cap", func(r *Reading, c *protocol.PlacementConfig) { r.CPUPercent, c.MaxCPUPercent = ptr(45.0), 40 }, protocol.PlacementCPU},
		{"memory", func(r *Reading, _ *protocol.PlacementConfig) { r.MemoryPercent = ptr(90.0) }, protocol.PlacementMemory},
		{"disk", func(r *Reading, _ *protocol.PlacementConfig) { r.DiskFree = ptr(uint64(1 << 30)) }, protocol.PlacementDisk},
		{"no slot below the caps", func(r *Reading, _ *protocol.PlacementConfig) { r.CPUPercent = ptr(75.0) }, protocol.PlacementNoSlot},
		{"a queue for the cores without CPU telemetry", func(r *Reading, _ *protocol.PlacementConfig) {
			r.CPUPercent, r.CPUFromLoad = nil, true
			r.Load1 = ptr(38.0)
		}, protocol.PlacementNoSlot},
		{"a stale load average does not reject measured idle CPU", func(r *Reading, _ *protocol.PlacementConfig) { r.Load1 = ptr(38.0) }, ""},
		{"unknown readings", func(r *Reading, _ *protocol.PlacementConfig) { *r = Reading{Cores: 2} }, ""},
	} {
		r, cfg := idle(), protocol.PlacementConfig{}
		tc.edit(&r, &cfg)
		if l := NewGauge().Load(r, cfg); l.Reason != tc.want || l.Accepting != (tc.want == "") {
			t.Errorf("%s: %q, accepting %v, want %q", tc.name, l.Reason, l.Accepting, tc.want)
		}
	}
}

func TestMemoryCapOfALargeMachine(t *testing.T) {
	for gb, want := range map[uint64]int{8: 85, 16: 85, 53: 85, 64: 87, 128: 93, 512: 98} {
		if got := (protocol.PlacementConfig{}).Effective(8, gb<<30).MaxMemoryPercent; got != want {
			t.Errorf("%d GB: %d%%, want %d%%", gb, got, want)
		}
	}
	if got := (protocol.PlacementConfig{MaxMemoryPercent: 70}).Effective(8, 128<<30).MaxMemoryPercent; got != 70 {
		t.Errorf("a configured cap became %d%%", got)
	}
	// 17 GB are free, which the share of a small machine would have kept.
	if l := NewGauge().Load(machine(20, 128, 10, 87, 1, 3), protocol.PlacementConfig{}); !l.Accepting || *l.Slots != 3 {
		t.Errorf("%q with %d slots", l.Reason, *l.Slots)
	}
}

func TestGaugeReopensOnlyClearlyBelowTheCap(t *testing.T) {
	type step struct {
		memory float64
		want   bool
	}
	for _, tc := range []struct {
		name    string
		gb      uint64
		running int
		session float64
		steps   []step
	}{
		{"a share of the memory", 16, 1, .1, []step{{84, true}, {85, false}, {84, false}, {83.8, false}, {83.7, true}, {84, true}}},
		{"ten points at most", 16, 1, 1, []step{{78, true}, {85, false}, {78, false}, {76, false}, {75, true}, {78, true}}},
		{"room for two sessions", 128, 1, 2, []step{{83, true}, {85, false}, {83, false}, {82, false}, {81.8, true}, {83, true}}},
		{"nothing runs here", 16, 0, 2, []step{{76, true}, {85, false}, {76, true}, {85, false}, {84, true}}},
	} {
		g := NewGauge()
		for i, s := range tc.steps {
			r := idle()
			r.MemoryTotal, r.MemoryPercent, r.Running = tc.gb<<30, &s.memory, tc.running
			if l := g.Load(r, protocol.PlacementConfig{MaxMemoryPercent: 85, SessionMemoryGB: tc.session}); (l.Reason != protocol.PlacementMemory) != s.want {
				t.Errorf("%s, step %d at %v%%: closed by %q, want open %v", tc.name, i, s.memory, l.Reason, s.want)
			}
		}
	}
}

func TestGaugeSmoothsCPU(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	load := func(cpu float64) protocol.HostLoad {
		r := idle()
		r.CPUPercent = &cpu
		return g.Load(r, protocol.PlacementConfig{})
	}
	load(10)
	c.t = c.t.Add(2 * time.Second)
	if l := load(100); !l.Accepting || *l.CPUPercent > 30 {
		t.Errorf("a short burst reads %v%%, accepting %v", *l.CPUPercent, l.Accepting)
	}
	for range 15 {
		c.t = c.t.Add(2 * time.Second)
		load(100)
	}
	if l := load(100); l.Accepting {
		t.Errorf("half a minute at full load still accepts work at %v%%", *l.CPUPercent)
	}
	for range 5 {
		c.t = c.t.Add(2 * time.Second)
		load(5)
	}
	if l := load(5); !l.Accepting {
		t.Errorf("ten idle seconds after the load the host is still closed at %v%%", *l.CPUPercent)
	}
	c.t = c.t.Add(2 * time.Minute)
	if l := load(10); *l.CPUPercent != 10 {
		t.Errorf("an old reading still counts: %v%%", *l.CPUPercent)
	}
}

func TestGaugeRidesOutAShortBuild(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	r := idle()
	r.Cores, r.CPUPercent = 16, ptr(40.0)
	g.Load(r, protocol.PlacementConfig{})
	r.CPUPercent = ptr(100.0)
	for range 5 {
		c.t = c.t.Add(3 * time.Second)
		if l := g.Load(r, protocol.PlacementConfig{}); !l.Accepting {
			t.Fatalf("a build of 15 seconds closed the host at %v%%", *l.CPUPercent)
		}
	}
	for range 60 {
		c.t = c.t.Add(3 * time.Second)
		g.Load(r, protocol.PlacementConfig{MaxCPUPercent: 100})
	}
	if l := g.Load(r, protocol.PlacementConfig{MaxCPUPercent: 100}); l.Accepting {
		t.Errorf("a cap of 100 is never reached: %v%%", *l.CPUPercent)
	}
}

func TestReservationsHoldTheirRoom(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 2}
	var mu sync.Mutex
	var ids []string
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if id, _ := g.Reserve(idle(), cfg); id != "" {
				mu.Lock()
				ids = append(ids, id)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(ids) != 2 {
		t.Fatalf("%d reservations for 2 sessions", len(ids))
	}
	g.Release(ids[0])
	id, load := g.Reserve(idle(), cfg)
	if id == "" || load.Reserved != 2 || load.Score != 1 {
		t.Errorf("after a release: %q, %+v", id, load)
	}
	c.t = c.t.Add(reservationTTL + time.Second)
	if l := g.Load(idle(), cfg); l.Reserved != 0 || !l.Accepting {
		t.Errorf("abandoned reservations stay: %+v", l)
	}
}

// A reservation whose work is being created lasts longer than one that nobody uses, whether there are few or many.
func TestAHeldReservationOutlastsTheOthers(t *testing.T) {
	for _, n := range []int{2, 12} {
		c := &clock{time.Unix(1000, 0)}
		g := NewGauge()
		g.now = c.now
		cfg, r := protocol.PlacementConfig{MaxSessions: 20}, idle()
		r.Cores, r.MemoryTotal = 32, 128<<30
		var ids []string
		for range n {
			id, _ := g.Reserve(r, cfg)
			ids = append(ids, id)
		}
		g.Hold(ids[1], 10*time.Minute)
		c.t = c.t.Add(9 * time.Minute)
		if l := g.Load(r, cfg); l.Reserved != 1 {
			t.Errorf("%d of %d reservations are left after 9 minutes, want the held one", l.Reserved, n)
		}
		g.Release(ids[1])
		if l := g.Load(r, cfg); l.Reserved != 0 {
			t.Errorf("%d reservations are left after the release", l.Reserved)
		}
		id, _ := g.Reserve(r, cfg)
		g.Hold(id, 10*time.Minute)
		c.t = c.t.Add(11 * time.Minute)
		if l := g.Load(r, cfg); l.Reserved != 0 {
			t.Error("a held reservation never ends")
		}
	}
}

type fakeSource struct {
	mu    sync.Mutex
	hosts []Host
	loads map[string]protocol.HostLoad
	errs  map[string]error
}

func (f *fakeSource) Hosts() []Host { return f.hosts }

func (f *fakeSource) Load(_ context.Context, id string) (protocol.HostLoad, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loads[id], f.errs[id]
}

func (f *fakeSource) set(id string, score float64, reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loads[id] = protocol.HostLoad{Score: score, Reason: reason, Accepting: reason == ""}
}

func newFake(c *clock, ids ...string) (*fakeSource, *Placer) {
	f := &fakeSource{loads: map[string]protocol.HostLoad{}, errs: map[string]error{}}
	for _, id := range ids {
		f.hosts = append(f.hosts, Host{ID: id, Name: "host " + id, Online: true})
	}
	p := NewPlacer(f)
	p.now = c.now
	return f, p
}

// A host that was just added is there for the next command, which names it, and not only after the next round.
func TestStatusHasAHostThatWasJustAdded(t *testing.T) {
	f, p := newFake(&clock{time.Unix(1000, 0)}, "")
	f.set("", .5, "")
	p.Status(t.Context())
	f.set("bee", .1, "")
	f.hosts = append(slices.Clone(f.hosts), Host{ID: "bee", Name: "Bee", Online: true})
	st := p.Status(t.Context()).Hosts
	if len(st) != 2 || st[1].Name != "Bee" || st[1].Load == nil || !st[1].Next {
		t.Errorf("right after the host was added the status has %+v", st)
	}
}

func TestPlacerFollowsTheLoad(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "a", "b")
	next := func() string {
		t.Helper()
		c.t = c.t.Add(Interval)
		order := p.Order(t.Context(), anyWork)
		for _, h := range p.Status(t.Context()).Hosts {
			if h.Next != (len(order) > 0 && h.ID == order[0].ID) {
				t.Errorf("status says that next is %v for %q, and the order is %+v", h.Next, h.ID, order)
			}
		}
		if len(order) == 0 {
			return "none"
		}
		return order[0].ID
	}
	for _, step := range []struct {
		here, a, b float64
		want       string
	}{
		{.5, .2, .3, "a"},
		{.5, .3, .2, "b"}, // a small lead counts, whoever was next before
		{.5, .204, .201, "a"},
		{.2, .2, .2, ""},
	} {
		f.set("", step.here, "")
		f.set("a", step.a, "")
		f.set("b", step.b, "")
		if got := next(); got != step.want {
			t.Errorf("%+v: %q is next", step, got)
		}
	}
	f.set("", .5, "")
	f.set("a", .6, "")
	f.set("b", .1, protocol.PlacementMemory)
	if got := next(); got != "" {
		t.Errorf("a full host keeps the choice: %q", got)
	}
	f.set("", 1, protocol.PlacementCPU)
	f.set("a", 1, protocol.PlacementCPU)
	if got := next(); got != "none" {
		t.Errorf("work goes to %q while all are full", got)
	}
	// A daemon from before PlacementNoSlot accepts work without a free slot.
	f.loads["a"] = protocol.HostLoad{Score: 4.76, Accepting: true, Slots: new(0)}
	if got := next(); got != "none" {
		t.Errorf("work goes to %q, which has no free slot", got)
	}
	if h := p.Status(t.Context()).Hosts[1]; h.Reason != protocol.PlacementNoSlot {
		t.Errorf("the reason of a host without a free slot is %q", h.Reason)
	}
}

func TestPlacerRotatesEqualLoadAfterReservation(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "a", "b")
	for _, id := range []string{"", "a", "b"} {
		f.set(id, 0, "")
	}
	p.Refresh(t.Context())
	checkNext := func(step, want string) {
		t.Helper()
		if got := p.Order(t.Context(), anyWork)[0].ID; got != want {
			t.Fatalf("%s: Order()[0] = %q, want %q", step, got, want)
		}
		for _, h := range p.Status(t.Context()).Hosts {
			if h.Next != (h.ID == want) {
				t.Fatalf("%s: Status() Next=%v for %q, want Next only on %q", step, h.Next, h.ID, want)
			}
		}
	}
	checkNext("first tie winner", "")
	p.NoteChosen("")
	checkNext("after first reservation", "a")
	p.NoteChosen("a")
	checkNext("after second reservation", "b")
	p.NoteChosen("b")
	checkNext("after third reservation", "")
}

func TestCompareBreaksTies(t *testing.T) {
	load := func(score float64, slots *int, running int) *protocol.HostLoad {
		return &protocol.HostLoad{Score: score, Slots: slots, Running: running}
	}
	cores := func(n int, l *protocol.HostLoad) *protocol.HostLoad { l.Cores = n; return l }
	for _, tc := range []struct {
		name string
		a, b *protocol.HostLoad
		by   Advantage
	}{
		{"room before a lower load", load(.7, new(6), 5), load(.65, new(0), 0), AdvantageRoom},
		{"four cores before two that are idle", cores(4, load(.6, new(1), 1)), cores(2, load(0, new(1), 0)), AdvantageCores},
		{"two cores with room before four without", cores(2, load(.1, new(1), 0)), cores(4, load(.6, new(0), 3)), AdvantageRoom},
		{"unknown cores are not small", load(.2, new(1), 0), cores(4, load(.6, new(1), 0)), AdvantageLoad},
		{"load before slots", load(.2, new(3), 1), load(.6, new(9), 0), AdvantageLoad},
		{"slots within a percent", load(.204, new(8), 1), load(.201, new(3), 0), AdvantageSlots},
		{"sessions", load(.2, new(3), 0), load(.2, new(3), 1), AdvantageSessions},
		{"a daemon that does not tell its slots has one", load(.2, new(2), 1), load(.2, nil, 0), AdvantageSlots},
	} {
		if c, by := Compare(tc.a, tc.b); c >= 0 || by != tc.by {
			t.Errorf("%s: %d by %q", tc.name, c, by)
		}
		if c, by := Compare(tc.b, tc.a); c <= 0 || by != tc.by {
			t.Errorf("%s, the other way round: %d by %q", tc.name, c, by)
		}
	}
	if c, by := Compare(load(.2, nil, 0), load(.2, nil, 0)); c != 0 || by != AdvantageNone {
		t.Errorf("equal hosts: %d by %q", c, by)
	}
}

// machine is a host of the fleet of 2026-12-26, with measured CPU and load-average readings.
func machine(cores int, gb uint64, cpu, memory, load1 float64, running int) Reading {
	return Reading{Cores: cores, MemoryTotal: gb << 30, CPUPercent: &cpu, MemoryPercent: &memory, Load1: &load1, DiskFree: ptr(uint64(200 << 30)), Running: running}
}

func TestFreeSlotsComeFromTheLoadNow(t *testing.T) {
	for _, tc := range []struct {
		name  string
		r     Reading
		cfg   protocol.PlacementConfig
		slots int
	}{
		{"oracle, idle", machine(4, 24, 3, 17, .2, 0), protocol.PlacementConfig{}, 3},
		{"macbook-air, 51% CPU", machine(8, 16, 51, 60, 5, 3), protocol.PlacementConfig{}, 2},
		{"macbook-pro, 68% CPU", machine(12, 32, 68, 60, 9, 2), protocol.PlacementConfig{}, 1},
		{"other work fills the CPU", machine(20, 128, 79, 40, 18, 0), protocol.PlacementConfig{}, 0},
		{"other work fills the memory", machine(20, 64, 5, 86, 1, 0), protocol.PlacementConfig{}, 0},
		{"an idle laptop whose system fills the memory", machine(8, 16, 4, 77, 1, 0), protocol.PlacementConfig{}, 1},
		{"the same with a session", machine(8, 16, 4, 77, 1, 1), protocol.PlacementConfig{}, 0},
		{"an idle laptop without room for half a session", machine(8, 16, 4, 80, 1, 0), protocol.PlacementConfig{}, 0},
		{"a measured CPU wins over a queued load average", machine(20, 128, 45, 40, 47, 1), protocol.PlacementConfig{}, 7},
		{"over a cap", machine(20, 128, 99, 40, 47, 1), protocol.PlacementConfig{}, 0},
		{"the cap of sessions is only a limit", machine(20, 128, 5, 10, 1, 1), protocol.PlacementConfig{MaxSessions: 4}, 3},
		{"turned off", machine(20, 128, 5, 10, 1, 0), protocol.PlacementConfig{Disabled: true}, 0},
		{"heavier sessions by the config", machine(8, 32, 5, 20, .2, 0), protocol.PlacementConfig{SessionMemoryGB: 10}, 2},
		{"lighter sessions by the config", machine(4, 24, 0, 17, .2, 0), protocol.PlacementConfig{SessionCores: .5, MaxSessions: 9}, 6},
		{"one idle core", machine(1, 2, 5, 40, .1, 0), protocol.PlacementConfig{}, 1},
		{"two cores, at half of the CPU limit", machine(2, 4, 40, 40, 1, 0), protocol.PlacementConfig{}, 1},
		{"unknown readings leave the cap", Reading{Cores: 4, Running: 1}, protocol.PlacementConfig{}, 2},
	} {
		if l := NewGauge().Load(tc.r, tc.cfg); l.Slots == nil || *l.Slots != tc.slots {
			t.Errorf("%s: %v free slots, want %d", tc.name, *l.Slots, tc.slots)
		}
	}
	// The hosts of 2026-12-30, when work went to pve3 beside an idle cloud node.
	for _, tc := range []struct {
		name  string
		r     Reading
		disk  float64
		slots int
	}{
		{"pve3, at 91% of its memory cap", machine(20, 62, 36, 79, 8, 2), 20, 0},
		{"the same without sessions", machine(20, 62, 36, 79, 8, 0), 20, 0},
		{"pve3 with memory to spare", machine(20, 62, 36, 70, 8, 2), 20, 5},
		{"a CPU at 91% of its cap", machine(24, 64, 73, 40, 8, 2), 200, 0},
		{"the idle cloud node with 1.6 GB of disk to spare", machine(2, 8, 4, 11, 0, 0), 11.59, 1},
		{"the same with a session", machine(2, 8, 4, 11, 0, 1), 11.59, 0},
		{"an idle node without room for half a session", machine(2, 8, 4, 11, 0, 0), 10.9, 0},
		{"an idle node without its reserve", machine(4, 16, 1, 6, 0, 0), 2, 0},
	} {
		tc.r.DiskFree = ptr(uint64(tc.disk * (1 << 30)))
		if l := NewGauge().Load(tc.r, protocol.PlacementConfig{}); *l.Slots != tc.slots || l.Accepting != (tc.slots > 0) {
			t.Errorf("%s: %d free slots, accepting %v (%s), want %d", tc.name, *l.Slots, l.Accepting, l.Reason, tc.slots)
		}
	}
	full := machine(8, 64, 5, 10, 1, 0)
	full.DiskFree = ptr(uint64(13 << 30))
	if l := NewGauge().Load(full, protocol.PlacementConfig{}); *l.Slots != 1 {
		t.Errorf("3 GB above the disk minimum leave %d slots", *l.Slots)
	}
	// Reserved work is not in the readings yet.
	g, four := NewGauge(), protocol.PlacementConfig{MaxSessions: 4}
	for want := 2; want >= 0; want-- {
		if _, l := g.Reserve(machine(4, 24, 3, 17, .2, 0), four); *l.Slots != want {
			t.Errorf("%d slots after a reservation, want %d", *l.Slots, want)
		}
	}
	if l := g.Load(machine(4, 24, 3, 17, .2, 0), four); *l.Slots != 0 {
		t.Errorf("%d slots beside three reservations", *l.Slots)
	}
	if id, l := g.Reserve(machine(4, 24, 3, 17, .2, 0), four); id != "" || l.Reason != protocol.PlacementNoSlot {
		t.Errorf("a fourth reservation %q for three slots, %+v", id, l)
	}
}

func TestMeasuredCPUWinsOverLoadAverage(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "air", "oracle", "pve3")
	// The laptop that dispatches is listed first, and pve3 has by far the most cores.
	for id, r := range map[string]Reading{
		"": machine(12, 32, 68, 60, 9, 2), "air": machine(8, 16, 51, 60, 5, 3),
		"oracle": machine(4, 24, 3, 17, .2, 0), "pve3": machine(20, 128, 45, 40, 47, 1),
	} {
		f.loads[id] = NewGauge().Load(r, protocol.PlacementConfig{})
	}
	var got []string
	for _, h := range p.Order(t.Context(), anyWork) {
		got = append(got, h.ID)
	}
	if !slices.Equal(got, []string{"oracle", "pve3", "air", ""}) {
		t.Errorf("order %q", got)
	}
}

func TestPlacerSkipsHostsItCannotJudge(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "gone", "old", "silent")
	f.hosts[1].Online = false
	f.errs["old"] = errors.New(`unsupported RPC "host.load.get.request"`)
	for _, id := range []string{"gone", "old", "silent"} {
		f.set(id, 0, "")
	}
	f.set("", .9, "")
	p.Refresh(t.Context())
	f.mu.Lock()
	f.errs["silent"] = context.DeadlineExceeded
	f.mu.Unlock()
	for range 4 {
		c.t = c.t.Add(Interval)
		p.Refresh(t.Context())
	}
	want := map[string]string{"": "", "gone": protocol.PlacementOffline, "old": protocol.PlacementOutdated, "silent": protocol.PlacementNoAnswer}
	for _, h := range p.Status(t.Context()).Hosts {
		if h.Reason != want[h.ID] || h.Next != (h.ID == "") {
			t.Errorf("%q: reason %q, next %v", h.ID, h.Reason, h.Next)
		}
	}
	if order := p.Order(t.Context(), anyWork); len(order) != 1 || order[0].ID != "" {
		t.Errorf("order %+v", order)
	}
}

// Several daemons that place work at the same moment, each with its own view, must fill a fleet to its caps and not beyond.
func TestIndependentPlacersRespectTheCaps(t *testing.T) {
	const hosts, placers, work = 4, 5, 12
	c := &clock{time.Unix(1000, 0)}
	cfg := protocol.PlacementConfig{MaxSessions: 3}
	gauges := map[string]*Gauge{}
	var ids []string
	for i := range hosts {
		id := string(rune('a' + i))
		ids, gauges[id] = append(ids, id), NewGauge()
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	placed := map[string]int{}
	for range placers {
		src := &gaugeSource{ids: ids, gauges: gauges, cfg: cfg}
		p := NewPlacer(src)
		p.now = c.now
		p.Refresh(t.Context())
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range work {
				for _, h := range p.Order(context.Background(), anyWork) {
					id, load := gauges[h.ID].Reserve(idle(), cfg)
					p.Note(h.ID, load)
					if id != "" {
						mu.Lock()
						placed[h.ID]++
						mu.Unlock()
						break
					}
				}
			}
		}()
	}
	wg.Wait()
	for _, id := range ids {
		if placed[id] != cfg.MaxSessions {
			t.Errorf("host %s runs %d sessions, its cap is %d", id, placed[id], cfg.MaxSessions)
		}
	}
}

type gaugeSource struct {
	ids    []string
	gauges map[string]*Gauge
	cfg    protocol.PlacementConfig
}

func (s *gaugeSource) Hosts() (out []Host) {
	for _, id := range s.ids {
		out = append(out, Host{ID: id, Online: true})
	}
	return out
}

func (s *gaugeSource) Load(_ context.Context, id string) (protocol.HostLoad, error) {
	return s.gauges[id].Load(idle(), s.cfg), nil
}

func TestScoreIsTheTightestCap(t *testing.T) {
	r := idle()
	r.Running, r.Queued, r.CPUPercent, r.MemoryPercent = 1, 1, ptr(20.0), ptr(68.0)
	if l := NewGauge().Load(r, protocol.PlacementConfig{MaxSessions: 4}); math.Abs(l.Score-.8) > 1e-9 {
		t.Errorf("score %v, want memory's 68/85", l.Score)
	}
}

func TestGaugeStaggeredReservationExpiry(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 3}

	id1, l1 := g.Reserve(idle(), cfg)
	if id1 == "" || l1.Reserved != 1 || !l1.Accepting {
		t.Fatalf("first reserve: %q %+v", id1, l1)
	}
	c.t = c.t.Add(time.Minute)
	id2, l2 := g.Reserve(idle(), cfg)
	if id2 == "" || l2.Reserved != 2 || !l2.Accepting {
		t.Fatalf("second reserve: %q %+v", id2, l2)
	}
	// Advance past first reservation TTL but before second reservation TTL.
	c.t = c.t.Add(time.Minute + 5*time.Second)
	l3 := g.Load(idle(), cfg)
	if l3.Reserved != 1 || !l3.Accepting {
		t.Fatalf("after first expiry: %+v, want Reserved=1", l3)
	}
	// Advance past second reservation TTL.
	c.t = c.t.Add(time.Minute + 5*time.Second)
	l4 := g.Load(idle(), cfg)
	if l4.Reserved != 0 || !l4.Accepting {
		t.Fatalf("after second expiry: %+v, want Reserved=0", l4)
	}
}

func TestPlacerPrunesRemovedHosts(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "a", "b")
	f.set("", 0.5, "")
	f.set("a", 0.2, "")
	f.set("b", 0.3, "")
	p.Refresh(t.Context())
	if len(p.Order(t.Context(), anyWork)) != 3 {
		t.Fatalf("expected 3 hosts")
	}
	// Remove host "a" from source.
	f.hosts = []Host{f.hosts[0], f.hosts[2]}
	c.t = c.t.Add(Interval)
	p.Refresh(t.Context())
	order := p.Order(t.Context(), anyWork)
	if len(order) != 2 || order[0].ID != "b" {
		t.Fatalf("unexpected order after removal: %+v", order)
	}
	if _, still := p.readings["a"]; still {
		t.Fatal("removed host reading was not pruned")
	}
}

func TestGaugeReservationIDsUnique(t *testing.T) {
	g := NewGauge()
	cfg := protocol.PlacementConfig{MaxSessions: 2000}
	const workers, perWorker = 8, 64
	var mu sync.Mutex
	seen := make(map[string]struct{}, workers*perWorker)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range perWorker {
				// A reading of a machine would allow only as many reservations at once as fit on it.
				id, _ := g.Reserve(Reading{}, cfg)
				if id == "" {
					t.Errorf("expected reservation ID")
					return
				}
				mu.Lock()
				if _, dup := seen[id]; dup {
					t.Errorf("duplicate reservation ID %q", id)
				}
				seen[id] = struct{}{}
				mu.Unlock()
				g.Release(id)
			}
		}()
	}
	wg.Wait()
	if len(seen) != workers*perWorker {
		t.Fatalf("got %d unique IDs, want %d", len(seen), workers*perWorker)
	}
}

func TestLoadCarriesLabelsAndTaints(t *testing.T) {
	g := NewGauge()
	if l := g.Load(idle(), protocol.PlacementConfig{}); !maps.Equal(l.Caps.Labels, map[string]string{"os": runtime.GOOS, "arch": runtime.GOARCH}) || len(l.Caps.Taints) != 0 {
		t.Errorf("without a config: %+v", l.Caps)
	}
	cfg := protocol.PlacementConfig{Labels: map[string]string{"gpu": "yes", "os": "nixos"}, Taints: []string{"ci"}}
	first := g.Load(idle(), cfg)
	want := map[string]string{"os": "nixos", "arch": runtime.GOARCH, "gpu": "yes"}
	if !maps.Equal(first.Caps.Labels, want) || !slices.Equal(first.Caps.Taints, []string{"ci"}) {
		t.Errorf("configured: %+v", first.Caps)
	}
	if !first.Accepting {
		t.Error("a taint closes the host for all work")
	}
	if len(cfg.Labels) != 2 {
		t.Errorf("the config now has %v", cfg.Labels)
	}
	// Changes to the config, even in its own memory, reach the next load and not the ones handed out.
	cfg.Labels["gpu"], cfg.Taints[0] = "no", "slow"
	_, second := g.Reserve(idle(), cfg)
	if second.Caps.Labels["gpu"] != "no" || second.Caps.Taints[0] != "slow" {
		t.Errorf("changed: %+v", second.Caps)
	}
	if !maps.Equal(first.Caps.Labels, want) || first.Caps.Taints[0] != "ci" {
		t.Errorf("an earlier load changed to %+v", first.Caps)
	}
	if l := g.Load(idle(), protocol.PlacementConfig{}); len(l.Caps.Labels) != 2 || l.Caps.Labels["os"] != runtime.GOOS || len(l.Caps.Taints) != 0 {
		t.Errorf("cleared: %+v", l.Caps)
	}
}

func TestPlacerFollowsHostRules(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	f, p := newFake(c, "", "ci", "gpu", "old")
	set := func(id string, score float64, caps protocol.PlacementConfig) {
		f.loads[id] = protocol.HostLoad{Score: score, Accepting: true, Caps: caps}
	}
	set("", .9, protocol.PlacementConfig{Labels: map[string]string{"os": "linux"}})
	set("ci", .1, protocol.PlacementConfig{Labels: map[string]string{"os": "linux"}, Taints: []string{"ci"}})
	set("gpu", .5, protocol.PlacementConfig{Labels: map[string]string{"os": "linux", "gpu": "yes"}})
	// A daemon that predates labels reports none.
	set("old", .6, protocol.PlacementConfig{})
	gpu := map[string]string{"gpu": "yes"}
	for _, tc := range []struct {
		name  string
		rules protocol.HostRules
		want  []string
	}{
		{"no rules", protocol.HostRules{}, []string{"gpu", "old", ""}},
		{"tolerated taint", protocol.HostRules{Tolerations: []string{"ci"}}, []string{"ci", "gpu", "old", ""}},
		{"label", protocol.HostRules{NodeSelector: gpu}, []string{"gpu"}},
		{"label everyone but the old host has", protocol.HostRules{NodeSelector: map[string]string{"os": "linux"}}, []string{"gpu", ""}},
		{"label nobody has", protocol.HostRules{NodeSelector: map[string]string{"gpu": "no"}}, nil},
		{"no rules again", protocol.HostRules{}, []string{"gpu", "old", ""}},
	} {
		var got []string
		for _, h := range p.Order(t.Context(), tc.rules) {
			got = append(got, h.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
		// Work with rules does not move the host that gets the next work without any.
		for _, h := range p.Status(t.Context()).Hosts {
			if h.Next != (h.ID == "gpu") {
				t.Errorf("%s: next of %q is %v", tc.name, h.ID, h.Next)
			}
		}
	}

	f.hosts[1].Online = false
	c.t = c.t.Add(Interval)
	reasons := func(st protocol.PlacementStatus) map[string]string {
		out := map[string]string{}
		for _, h := range st.Hosts {
			out[h.ID] = h.Reason
		}
		return out
	}
	if got, want := reasons(p.Status(t.Context())), map[string]string{"": "", "ci": protocol.PlacementOffline, "gpu": "", "old": ""}; !maps.Equal(got, want) {
		t.Errorf("status %v, want %v", got, want)
	}
	if got, want := reasons(p.StatusFor(protocol.HostRules{NodeSelector: gpu})), map[string]string{"": protocol.PlacementLabels, "ci": protocol.PlacementLabels, "gpu": "", "old": protocol.PlacementLabels}; !maps.Equal(got, want) {
		t.Errorf("status for the gpu %v, want %v", got, want)
	}
	if got := reasons(p.StatusFor(protocol.HostRules{Tolerations: []string{"ci"}})); got["ci"] != protocol.PlacementOffline {
		t.Errorf("a host that may come back says %q", got["ci"])
	}
}

// TestGaugeNeedsGitAndAnAgent: a host on which no session can start takes no work, however idle it is.
func TestGaugeNeedsGitAndAnAgent(t *testing.T) {
	noAgents, noGit := idle(), idle()
	noAgents.NoAgents, noGit.NoGit = true, true
	for want, r := range map[string]Reading{protocol.PlacementNoAgents: noAgents, protocol.PlacementNoGit: noGit} {
		if l := NewGauge().Load(r, protocol.PlacementConfig{}); l.Accepting || l.Reason != want || *l.Slots != 0 {
			t.Errorf("reason %q, accepting %v, %d slots; want %q", l.Reason, l.Accepting, *l.Slots, want)
		}
	}
}

// A user who chooses a host names it by its serverId. Only that host takes the work, whatever its taints say, and no label of its own can pass it off as another one.
func TestWorkForOneHost(t *testing.T) {
	cfg := protocol.PlacementConfig{Labels: map[string]string{protocol.HostLabelHost: "kaji-other", "host": "studio", "gpu": "yes"}, Taints: []string{"dedicated=ci"}}
	caps := NewHostGauge("kaji-studio").Load(idle(), cfg).Caps
	if reason, detail := protocol.OnlyOn("kaji-studio").Mismatch(caps.Labels, caps.Taints); reason != "" {
		t.Errorf("the chosen host is refused: %s, %s", reason, detail)
	}
	if reason, _ := protocol.OnlyOn("kaji-other").Mismatch(caps.Labels, caps.Taints); reason != protocol.PlacementLabels {
		t.Errorf("another host takes the work: %q", reason)
	}
	// A label "host" of the user is one like any other.
	own := protocol.HostRules{NodeSelector: map[string]string{"host": "studio"}, Tolerations: []string{protocol.TolerateAll}}
	if reason, detail := own.Mismatch(caps.Labels, caps.Taints); reason != "" {
		t.Errorf("the user's own label is lost: %s, %s", reason, detail)
	}
}

// A cloud machine out of CPU credits gets a third of its cores. Once its build ends it looks idle, but takes work only after a while.
func TestAThrottledMachineTakesNoWorkUntilItRecovers(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	g := NewGauge()
	g.now = c.now
	r := Reading{Cores: 2, MemoryTotal: 8 << 30, CPUPercent: ptr(100.0), CPUStolen: ptr(70.0), MemoryPercent: ptr(30.0), DiskFree: ptr(uint64(100 << 30))}
	load := func(d time.Duration) protocol.HostLoad {
		var l protocol.HostLoad
		for end := c.t.Add(d); c.t.Before(end); {
			c.t = c.t.Add(3 * time.Second)
			l = g.Load(r, protocol.PlacementConfig{})
		}
		return l
	}
	if l := load(time.Minute); l.Reason != protocol.PlacementCPU {
		t.Fatalf("while it is throttled: %q", l.Reason)
	}
	r.CPUPercent, r.CPUStolen = ptr(2.0), ptr(0.0)
	l := load(2 * time.Minute)
	if l.Reason != protocol.PlacementNoSlot || !strings.Contains(protocol.PlacementReasonText(l.Reason, &l, anyWork), "held back 6") {
		t.Fatalf("soon after: %q, %s", l.Reason, protocol.PlacementReasonText(l.Reason, &l, anyWork))
	}
	if l := load(30 * time.Minute); !l.Accepting || *l.Slots != 1 {
		t.Fatalf("half an hour later: %q with %d slots", l.Reason, *l.Slots)
	}
	// A short theft of one reading changes nothing.
	g = NewGauge()
	g.now = c.now
	load(time.Minute)
	r.CPUStolen = ptr(50.0)
	load(3 * time.Second)
	r.CPUStolen = ptr(0.0)
	if l := load(3 * time.Second); !l.Accepting {
		t.Fatalf("after a short theft: %q", l.Reason)
	}
}

func TestABusyHostDoesNotAnswer(t *testing.T) {
	if got := reasonFor(Host{Busy: true}, nil, time.Now(), anyWork); got != protocol.PlacementNoAnswer {
		t.Errorf("busy: %q", got)
	}
	if got := reasonFor(Host{}, nil, time.Now(), anyWork); got != protocol.PlacementOffline {
		t.Errorf("away: %q", got)
	}
}

// Taking the taint of a host that is closed to work away would not help, so what closes it is what it says.
func TestAClosedHostSaysSoBeforeItsTaint(t *testing.T) {
	now := time.Now()
	for _, closed := range []string{protocol.PlacementOff, protocol.PlacementControlOnly} {
		r := &reading{at: now, load: protocol.HostLoad{Reason: closed, Caps: protocol.PlacementConfig{Taints: []string{"ci"}}}}
		if got := reasonFor(Host{Online: true}, r, now, anyWork); got != closed {
			t.Errorf("a host with a taint that is closed as %q says %q", closed, got)
		}
	}
	full := &reading{at: now, load: protocol.HostLoad{Reason: protocol.PlacementNoSlot, Caps: protocol.PlacementConfig{Taints: []string{"ci"}}}}
	if got := reasonFor(Host{Online: true}, full, now, anyWork); got == protocol.PlacementNoSlot || got == "" {
		t.Errorf("a full host with a taint says %q", got)
	}
}
