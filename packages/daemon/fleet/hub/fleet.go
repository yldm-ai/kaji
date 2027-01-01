//go:build !js

package hub

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// Note: why the fleet spreads this way is in .agents/notes/implemented/feature/2026-12-26-joining-once-meshes-the-fleet.md.

const (
	// fleetInterval is how often linked daemons compare their fleets even if nothing changed here.
	fleetInterval = 2 * time.Minute
	// fleetSettle lets several changes, such as the links of a starting daemon, go out together.
	fleetSettle      = 300 * time.Millisecond
	fleetCallTimeout = 15 * time.Second
	// fleetRetry is how long an unreachable host is left alone before the addresses others know are tried again.
	fleetRetry      = 5 * time.Minute
	fleetMaxMembers = 1000
	fleetMaxAddrs   = 8
	fleetMaxName    = 200
)

// ErrHostsPrivate refuses an exchange with a daemon that keeps its hosts to itself.
var ErrHostsPrivate = errors.New("this daemon keeps its connected hosts private")

// FleetConfig connects a Fleet to its daemon.
type FleetConfig struct {
	Store    *store.Store
	Links    *LinkManager
	ServerID string
	// Name is what this computer calls itself. The name another daemon gave it goes before.
	Name string
	// Enabled reports whether this daemon shares its hosts.
	Enabled func() bool
	// SelfAddresses lists the URLs under which peer may reach this daemon, the best first.
	SelfAddresses func(ctx context.Context, peer protocol.ConnectedHost) []string
	// ShareAddress returns the URL of a host as another computer can use it, or "" if it must stay here.
	ShareAddress func(ctx context.Context, h protocol.ConnectedHost) string
	// SelfEntry returns where paired devices can reach this daemon, "" when they cannot. ok is false while that is not known.
	SelfEntry func(ctx context.Context) (addresses, key string, ok bool)
	// TakeDevices takes over the paired devices that another daemon of the fleet knows.
	TakeDevices func(devices []protocol.FleetDevice) error
	// ForgetDevices is told when this daemon left the fleet.
	ForgetDevices func()
	// ControlChanged is told when another computer became the control computer, and may be nil.
	ControlChanged func()
	Logger         *slog.Logger
}

// Fleet gives every daemon the same list of hosts. Over each link, whichever side opened it, two daemons exchange the members they know, so adding a host on one daemon makes it known to all.
type Fleet struct {
	cfg    FleetConfig
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{}
	wg     sync.WaitGroup

	// mu makes reading the fleet and applying what another daemon said one step.
	mu     sync.Mutex
	closed bool
	// control is the serverId of the control computer, or "".
	control string
	// pull holds host IDs whose links signaled a host-list change and need a fleet exchange even when local state did not change.
	pull map[string]bool
	// tried is when the addresses of a host were last tried; a zero time means that this is going on.
	tried map[string]time.Time

	failMu sync.Mutex
	// failed is why the last exchange with a host failed, by its ID, so that the log says it once.
	failed map[string]failure
}

// failure is a reason over one connection.
type failure struct {
	cli *client.Client
	why string
}

// noteFailure keeps how the exchange with a host over cli ended and reports whether that is news: a failure that this connection did not have before. What stands in the way of an exchange often does so for as long as the link lasts.
func (f *Fleet) noteFailure(hostID string, cli *client.Client, err error) bool {
	f.failMu.Lock()
	defer f.failMu.Unlock()
	if err == nil {
		delete(f.failed, hostID)
		return false
	}
	now := failure{cli, err.Error()}
	news := f.failed[hostID] != now
	f.failed[hostID] = now
	return news
}

// NewFleet creates a Fleet, which does nothing before Start.
func NewFleet(cfg FleetConfig) *Fleet {
	ctx, cancel := context.WithCancel(context.Background())
	return &Fleet{cfg: cfg, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), pull: map[string]bool{}, tried: map[string]time.Time{}, failed: map[string]failure{}}
}

// ownedByOneDaemon reports whether h is a cloud node. Only the daemon that pays for it has its key and ends it.
func ownedByOneDaemon(h protocol.ConnectedHost) bool { return strings.HasPrefix(h.ID, "cloud-") }

// Start begins to exchange fleets over the links.
func (f *Fleet) Start() { f.wg.Go(f.run) }

// Control returns the serverId of the control computer. A daemon that shares no hosts, or knows of no choice, is its own.
func (f *Fleet) Control() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.control == "" || !f.cfg.Enabled() {
		return f.cfg.ServerID
	}
	return f.control
}

// Load reads which computer is the control computer. With claim, this one becomes it when nobody was chosen.
func (f *Fleet) Load(claim bool) error {
	f.mu.Lock()
	known, err := f.cfg.Store.FleetMembersReadOnly()
	if err == nil && claim && protocol.FleetControl(known) == "" {
		if err = f.cfg.Store.SetFleetControl(f.cfg.ServerID); err == nil {
			known, err = f.cfg.Store.FleetMembersReadOnly()
		}
	}
	if err != nil {
		f.mu.Unlock()
		return err
	}
	changed := f.setControl(known)
	f.mu.Unlock()
	f.controlChanged(changed)
	return nil
}

// Promote makes this computer the control computer. The others learn of it over the links, and one that was it before steps down.
func (f *Fleet) Promote() error {
	if err := f.cfg.Store.SetFleetControl(f.cfg.ServerID); err != nil {
		return err
	}
	return f.Load(false)
}

// setControl takes over the choice in known. The caller holds mu and calls controlChanged without it.
func (f *Fleet) setControl(known map[string]protocol.FleetMember) bool {
	c := protocol.FleetControl(known)
	if known[f.cfg.ServerID].Left() {
		c = ""
	}
	changed := c != f.control
	f.control = c
	return changed
}

func (f *Fleet) controlChanged(changed bool) {
	if !changed {
		return
	}
	f.cfg.Logger.Info("the control computer of the fleet", "serverId", f.Control())
	f.cfg.Links.Sync()
	if f.cfg.ControlChanged != nil {
		f.cfg.ControlChanged()
	}
	f.Wake()
}

// Standing reports whether this daemon keeps a link to h: the control computer to every host, and the others to the control computer. A host that the control computer does not reach, or has not told of yet, is this daemon's own to look after.
func (f *Fleet) Standing(h protocol.ConnectedHost) bool {
	control := f.Control()
	return control == f.cfg.ServerID || h.ServerID == "" || h.ServerID == control || ownedByOneDaemon(h) || !f.cfg.Links.Reachable(h.ServerID)
}

// Close ends all exchanges.
func (f *Fleet) Close() {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.cancel()
	f.wg.Wait()
}

// Wake makes the fleet look for news to tell. It never blocks.
func (f *Fleet) Wake() {
	if f == nil {
		return
	}
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// Pull schedules a fleet exchange with hostID even if this daemon's own state did not change, so updates such as new cloud nodes on the control computer arrive without waiting for fleetInterval.
func (f *Fleet) Pull(hostID string) {
	if f == nil || hostID == "" {
		return
	}
	f.mu.Lock()
	if !f.closed {
		if f.pull == nil {
			f.pull = map[string]bool{}
		}
		f.pull[hostID] = true
	}
	f.mu.Unlock()
	f.Wake()
}

func (f *Fleet) takePull() map[string]bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pull) == 0 {
		return nil
	}
	out := f.pull
	f.pull = map[string]bool{}
	return out
}

// Exchange talks to every linked daemon now, whether or not there is news.
func (f *Fleet) Exchange() { f.round(nil, true, nil) }

// told is what a linked daemon last heard from this one.
type told struct {
	cli  *client.Client
	what [sha256.Size]byte
}

func (f *Fleet) run() {
	heard := map[string]told{}
	tick := time.NewTicker(fleetInterval)
	defer tick.Stop()
	for {
		all := false
		select {
		case <-f.ctx.Done():
			return
		case <-tick.C:
			all = true
		case <-f.wake:
			select {
			case <-f.ctx.Done():
				return
			case <-time.After(fleetSettle):
			}
			// Wakes during the pause are covered by the round below.
			select {
			case <-f.wake:
			default:
			}
		}
		pull := f.takePull()
		if f.cfg.Enabled() {
			heard = f.round(heard, all, pull)
		}
	}
}

// round tells each linked daemon about the fleet that has not heard the current state, or every one (or those requested by pull), and applies the answers.
func (f *Fleet) round(heard map[string]told, all bool, pull map[string]bool) map[string]told {
	err := f.noteEntry(f.ctx)
	var members []protocol.FleetMember
	if err == nil {
		members, err = f.members(f.ctx)
	}
	var devices []protocol.FleetDevice
	if err == nil && !slices.ContainsFunc(members, func(m protocol.FleetMember) bool { return m.ServerID == f.cfg.ServerID && m.Left() }) {
		devices, err = f.cfg.Store.FleetDevices()
	}
	if err != nil {
		f.cfg.Logger.Warn("read the fleet", "error", err)
		return heard
	}
	others := f.others()
	raw, _ := jsonv2.Marshal(protocol.FleetSync{Members: members, Others: others, Devices: devices})
	what := sha256.Sum256(raw)
	next := map[string]told{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	added, asked := false, 0
	for _, o := range f.cfg.Links.online() {
		if ownedByOneDaemon(o.host) || !o.cli.ServerInfo().Features.FleetSync {
			continue
		}
		asked++
		now := told{cli: o.cli, what: what}
		if !all && !pull[o.host.ID] && heard[o.host.ID] == now {
			mu.Lock()
			next[o.host.ID] = now
			mu.Unlock()
			continue
		}
		// A computer that did not give this one the right would refuse, and log that, at every round. The link wakes the fleet when its rights change.
		if access := o.cli.ServerInfo().Access; access != nil && !access.Allows(protocol.PermTunnelManage) {
			if err := fmt.Errorf("that computer did not give this one the right %s", protocol.PermTunnelManage); f.noteFailure(o.host.ID, o.cli, err) {
				f.cfg.Logger.Warn("exchange the fleet", "host", o.host.Name, "error", err)
			}
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(f.ctx, fleetCallTimeout)
			defer cancel()
			req := protocol.FleetSync{ServerID: f.cfg.ServerID, Members: slices.Clone(members), Others: others, Devices: devices}
			for i := range req.Members {
				if req.Members[i].ServerID == f.cfg.ServerID {
					req.Members[i].Addresses = f.cfg.SelfAddresses(ctx, o.host)
				}
			}
			var res protocol.FleetSync
			err := o.cli.Call(ctx, protocol.MsgHubFleetSyncReq, req, &res)
			if err == nil && res.ServerID != o.cli.ServerInfo().ServerID {
				err = errors.New("the answer came from another daemon")
			}
			if err == nil {
				err = f.apply(res)
			}
			if err != nil {
				// The next tick tries again.
				if f.ctx.Err() == nil && f.noteFailure(o.host.ID, o.cli, err) {
					f.cfg.Logger.Warn("exchange the fleet", "host", o.host.Name, "error", err)
				}
				return
			}
			f.noteFailure(o.host.ID, o.cli, nil)
			mu.Lock()
			next[o.host.ID] = now
			added = added || !o.host.FromFleet
			mu.Unlock()
		})
	}
	wg.Wait()
	// Whoever adds the first host of a fleet is its control computer. By now every other daemon would have named one.
	if added && len(next) == asked {
		if err := f.Load(true); err != nil {
			f.cfg.Logger.Warn("choose the control computer", "error", err)
		}
	}
	return next
}

// noteEntry records where paired devices can reach this daemon, if that changed.
func (f *Fleet) noteEntry(ctx context.Context) error {
	if f.cfg.SelfEntry == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addresses, key, ok := f.cfg.SelfEntry(ctx)
	if !ok {
		return nil
	}
	known, err := f.cfg.Store.FleetMembers()
	self := known[f.cfg.ServerID]
	if err != nil || self.EntryAddresses == addresses && self.EntryKey == key {
		return err
	}
	return f.cfg.Store.MergeFleetMember(protocol.FleetMember{ServerID: f.cfg.ServerID, EntryAddresses: addresses, EntryKey: key, EntryAt: max(time.Now().UnixMilli(), self.EntryAt+1)})
}

// Receive applies what another daemon said and answers with the fleet as this one knows it. owner says that the other daemon is connected as the owner of this one. Only then its devices count: they get rights here, which it could not give them otherwise.
func (f *Fleet) Receive(ctx context.Context, in protocol.FleetSync, owner bool) (protocol.FleetSync, error) {
	if !f.cfg.Enabled() {
		return protocol.FleetSync{}, ErrHostsPrivate
	}
	if in.ServerID == "" || in.ServerID == f.cfg.ServerID {
		return protocol.FleetSync{}, errors.New("a fleet exchange needs the serverId of another daemon")
	}
	if owner {
		if err := f.apply(in); err != nil {
			return protocol.FleetSync{}, err
		}
	}
	members, err := f.members(ctx)
	if err != nil {
		return protocol.FleetSync{}, err
	}
	if owner && len(in.Devices) > 0 && f.cfg.TakeDevices != nil && !slices.ContainsFunc(members, func(m protocol.FleetMember) bool {
		return m.Left() && (m.ServerID == in.ServerID || m.ServerID == f.cfg.ServerID)
	}) {
		if err := f.cfg.TakeDevices(in.Devices); err != nil {
			return protocol.FleetSync{}, err
		}
		f.Wake()
	}
	for _, m := range members {
		if m.ServerID == in.ServerID && m.Left() {
			// A removed daemon only learns that it was removed.
			m.Addresses = nil
			members = []protocol.FleetMember{m}
			break
		}
	}
	res := protocol.FleetSync{ServerID: f.cfg.ServerID, Members: members}
	if len(members) > 1 || members[0].ServerID != in.ServerID {
		res.Others = f.others()
	}
	return res, nil
}

// others are the hosts of the control computer that are no members, as only it can sign in to them.
func (f *Fleet) others() (out []protocol.FleetMember) {
	if f.Control() != f.cfg.ServerID {
		return nil
	}
	hosts, err := f.cfg.Store.ListConnectedHosts()
	if err != nil {
		return nil
	}
	for _, h := range f.cfg.Links.Overlay(hosts) {
		if h.ServerID != "" && !h.Disabled && ownedByOneDaemon(h) {
			out = append(out, protocol.FleetMember{ServerID: h.ServerID, Name: h.Name, Online: h.Status == LinkOnline, Version: h.Version})
		}
	}
	return out
}

func needsFleetMerge(known map[string]protocol.FleetMember, want protocol.FleetMember) bool {
	cur, exists := known[want.ServerID]
	if !exists {
		return true
	}
	return (want.Name != "" && want.Name != cur.Name) || want.JoinedAt > cur.JoinedAt || want.RemovedAt > cur.RemovedAt || want.ControlAt > cur.ControlAt || want.EntryAt > cur.EntryAt
}

func applyFleetMergeLocal(known map[string]protocol.FleetMember, want protocol.FleetMember) {
	cur, exists := known[want.ServerID]
	if !exists {
		known[want.ServerID] = want
		return
	}
	if want.Name != "" {
		cur.Name = want.Name
	}
	if want.JoinedAt > cur.JoinedAt {
		cur.JoinedAt = want.JoinedAt
	}
	if want.RemovedAt > cur.RemovedAt {
		cur.RemovedAt = want.RemovedAt
	}
	if want.ControlAt > cur.ControlAt {
		cur.ControlAt = want.ControlAt
	}
	if want.EntryAt > cur.EntryAt {
		cur.EntryAddresses, cur.EntryKey, cur.EntryAt = want.EntryAddresses, want.EntryKey, want.EntryAt
	}
	known[want.ServerID] = cur
}

// members returns every daemon this one knows of in the order of their IDs, this one without addresses.
func (f *Fleet) members(ctx context.Context) ([]protocol.FleetMember, error) {
	out, hosts, byServer, err := f.readMembers()
	if err != nil {
		return nil, err
	}
	// ShareAddress runs ssh, which takes seconds on a busy computer. Every session that is passed on to another host asks for the control computer and so needs mu, which must not be held meanwhile.
	type shareJob struct {
		idx     int
		hostIdx int
	}
	jobs := make([]shareJob, 0, len(byServer))
	for i := range out {
		hIdx, ok := byServer[out[i].ServerID]
		if !ok || out[i].Left() {
			continue
		}
		jobs = append(jobs, shareJob{idx: i, hostIdx: hIdx})
	}
	if len(jobs) == 1 {
		if u := f.cfg.ShareAddress(ctx, hosts[jobs[0].hostIdx]); u != "" {
			out[jobs[0].idx].Addresses = []string{u}
		}
		return out, nil
	}
	if len(jobs) > 1 {
		const maxShareWorkers = 8
		workers := min(len(jobs), maxShareWorkers)
		addrBacking := make([]string, len(jobs))
		var next atomic.Int32
		var wg sync.WaitGroup
		run := func() {
			for {
				j := int(next.Add(1) - 1)
				if j >= len(jobs) {
					return
				}
				job := jobs[j]
				if u := f.cfg.ShareAddress(ctx, hosts[job.hostIdx]); u != "" {
					addrBacking[j] = u
					out[job.idx].Addresses = addrBacking[j : j+1 : j+1]
				}
			}
		}
		wg.Add(workers - 1)
		for w := 1; w < workers; w++ {
			go func() {
				defer wg.Done()
				run()
			}()
		}
		run()
		wg.Wait()
	}
	return out, nil
}

// readMembers returns the members without addresses, and the hosts among them indexed by serverId.
func (f *Fleet) readMembers() ([]protocol.FleetMember, []protocol.ConnectedHost, map[string]int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	hosts, err := f.cfg.Store.ListConnectedHosts()
	if err != nil {
		return nil, nil, nil, err
	}
	known, err := f.cfg.Store.FleetMembersReadOnly()
	if err != nil {
		return nil, nil, nil, err
	}
	self := protocol.FleetMember{ServerID: f.cfg.ServerID}
	dirty := false
	cloned := false
	for i := range hosts {
		h := &hosts[i]
		if h.ServerID == "" || h.FromFleet || ownedByOneDaemon(*h) {
			continue
		}
		// Hosts from before there was a fleet have no times yet. Whoever added a host also put this daemon into the fleet.
		added := h.CreatedAt.UnixMilli()
		self.JoinedAt = max(self.JoinedAt, added)
		want := protocol.FleetMember{ServerID: h.ServerID, JoinedAt: added}
		if needsFleetMerge(known, want) {
			if err := f.cfg.Store.MergeFleetMember(want); err != nil {
				return nil, nil, nil, err
			}
			if !cloned {
				known = maps.Clone(known)
				cloned = true
			}
			applyFleetMergeLocal(known, want)
			dirty = true
		}
	}
	if needsFleetMerge(known, self) {
		if err := f.cfg.Store.MergeFleetMember(self); err != nil {
			return nil, nil, nil, err
		}
		if !cloned {
			known = maps.Clone(known)
			cloned = true
		}
		applyFleetMergeLocal(known, self)
		dirty = true
	}
	if dirty {
		known, err = f.cfg.Store.FleetMembersReadOnly()
		if err != nil {
			return nil, nil, nil, err
		}
	}
	byServer := make(map[string]int, len(hosts))
	for i := range hosts {
		if hosts[i].ServerID != "" && !ownedByOneDaemon(hosts[i]) {
			byServer[hosts[i].ServerID] = i
		}
	}
	var online map[string]string
	if protocol.FleetControl(known) == f.cfg.ServerID {
		online = f.cfg.Links.reportedOnline()
		// The control computer has no link to itself, but it is online by definition.
		// Include it so every other daemon gets the same answer for the control host.
		if online == nil {
			online = make(map[string]string)
		}
		online[f.cfg.ServerID] = ""
	}
	out := make([]protocol.FleetMember, 0, len(known))
	for id, m := range known {
		v, ok := online[id]
		m.Version, m.Online = v, ok
		if hIdx, ok := byServer[id]; ok && !m.Left() {
			m.Name = hosts[hIdx].Name
		}
		if id == f.cfg.ServerID && m.Name == "" {
			m.Name = f.cfg.Name
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b protocol.FleetMember) int { return strings.Compare(a.ServerID, b.ServerID) })
	return out, hosts, byServer, nil
}

// apply takes over what another daemon said: it adds the hosts that are new here, removes those that left and looks for a better address of learned hosts that do not answer.
func (f *Fleet) apply(in protocol.FleetSync) error {
	if len(in.Members) > fleetMaxMembers {
		return errors.New("the fleet of the other daemon is too large")
	}
	f.mu.Lock()
	before, err := f.cfg.Store.FleetMembersReadOnly()
	if err != nil {
		f.mu.Unlock()
		return err
	}
	changed, membersChanged, after, err := f.applyLocked(in, before)
	control := f.control
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if membersChanged {
		if self := f.cfg.ServerID; !before[self].Left() && after[self].Left() && f.cfg.ForgetDevices != nil {
			f.cfg.ForgetDevices()
		}
		if f.cfg.Links.onChange != nil && !maps.EqualFunc(before, after, func(a, b protocol.FleetMember) bool { return a.EntryAt == b.EntryAt }) {
			f.cfg.Links.onChange()
		}
	}
	f.controlChanged(changed)
	if in.ServerID == control {
		f.cfg.Links.Report(in.ServerID, slices.Concat(in.Members, in.Others))
	}
	return nil
}

// applyLocked is apply under mu. It reports whether the control computer is another one now, whether members changed, and returns the resulting members map without redundant store reads in steady state.
func (f *Fleet) applyLocked(in protocol.FleetSync, before map[string]protocol.FleetMember) (newControl bool, membersChanged bool, after map[string]protocol.FleetMember, err error) {
	if f.closed {
		return false, false, before, context.Canceled
	}
	st := f.cfg.Store
	known := before
	cloned := false
	merge := func(m protocol.FleetMember) (bool, error) {
		want := protocol.FleetMember{ServerID: m.ServerID, JoinedAt: m.JoinedAt, RemovedAt: m.RemovedAt, ControlAt: m.ControlAt}
		// A daemon knows its own entry best.
		if m.ServerID != f.cfg.ServerID {
			want.EntryAddresses, want.EntryKey, want.EntryAt = m.EntryAddresses, m.EntryKey, m.EntryAt
		}
		if m.ServerID == f.cfg.ServerID {
			// This computer then introduces itself with the name its user gave it on the other one. The first name stays, so that the others do not take turns, until the control computer gives it another.
			if want.Name = fleetName(m.Name); known[m.ServerID].Name != "" && in.ServerID != f.control {
				want.Name = ""
			}
		}
		if !needsFleetMerge(known, want) {
			return false, nil
		}
		if err := st.MergeFleetMember(want); err != nil {
			return false, err
		}
		if !cloned {
			known = maps.Clone(known)
			cloned = true
		}
		applyFleetMergeLocal(known, want)
		return true, nil
	}
	// The sender first: one that was removed has no say about the others, only about having joined again.
	senderDirty := false
	for _, m := range in.Members {
		if m.ServerID == in.ServerID {
			wrote, err := merge(m)
			if err != nil {
				return false, senderDirty, known, err
			}
			if wrote {
				senderDirty = true
			}
		}
	}
	if senderDirty {
		if known, err = st.FleetMembersReadOnly(); err != nil {
			return false, false, before, err
		}
		cloned = false
	}
	if known[in.ServerID].Left() {
		return false, senderDirty, known, nil
	}
	otherDirty := false
	for _, m := range in.Members {
		if m.ServerID != "" && m.ServerID != in.ServerID {
			wrote, err := merge(m)
			if err != nil {
				return false, senderDirty || otherDirty, known, err
			}
			if wrote {
				otherDirty = true
			}
		}
	}
	if otherDirty {
		if known, err = st.FleetMembersReadOnly(); err != nil {
			return false, false, before, err
		}
		cloned = false
	}
	membersChanged = senderDirty || otherDirty
	newControl = f.setControl(known)
	hosts, err := st.ListConnectedHosts()
	if err != nil {
		return false, membersChanged, known, err
	}
	selfLeft := known[f.cfg.ServerID].Left()
	changed := false
	here := make(map[string]int, len(hosts))
	kept := hosts[:0]
	for i := range hosts {
		h := hosts[i]
		if h.ServerID != "" && !ownedByOneDaemon(h) && (known[h.ServerID].Left() || selfLeft && h.FromFleet) {
			if err := st.DeleteConnectedHost(h.ID); err != nil {
				return false, membersChanged, known, err
			}
			changed = true
			continue
		}
		idx := len(kept)
		kept = append(kept, h)
		if h.ServerID != "" {
			here[h.ServerID] = idx
		}
	}
	var taken map[string]bool
	ensureTaken := func() map[string]bool {
		if taken == nil {
			taken = make(map[string]bool, len(kept)*2)
			for i := range kept {
				taken[kept[i].ID], taken[kept[i].URL] = true, true
			}
		}
		return taken
	}
	for _, m := range in.Members {
		if selfLeft || m.ServerID == "" || m.ServerID == f.cfg.ServerID || known[m.ServerID].Left() {
			continue
		}
		if len(m.Addresses) == 0 {
			continue
		}
		if hIdx, ok := here[m.ServerID]; ok {
			h := kept[hIdx]
			if h.FromFleet && !h.Disabled {
				st := f.cfg.Links.hostStatus(h)
				if st == LinkOffline || st == LinkError {
					addrs := fleetAddresses(m.Addresses)
					if len(addrs) > 0 && (len(addrs) > 1 || addrs[0] != h.URL) {
						f.findAddress(h, addrs, m.ServerID == in.ServerID)
					}
				}
			}
			continue
		}
		addrs := fleetAddresses(m.Addresses)
		if len(addrs) == 0 {
			continue
		}
		tk := ensureTaken()
		if slices.ContainsFunc(addrs, func(u string) bool { return tk[u] }) {
			// The user added this host here, and it has not answered yet.
			continue
		}
		h := protocol.ConnectedHost{ID: "host-" + strings.TrimPrefix(m.ServerID, "kaji-"), Name: fleetName(m.Name), URL: addrs[0], ServerID: m.ServerID, Status: "unknown", FromFleet: true}
		if h.Name == "" {
			h.Name = anytls.Redact(h.URL)
		}
		if tk[h.ID] {
			h.ID = "host-" + uuid.NewString()[:8]
		}
		if h, err = st.SaveConnectedHost(h); err != nil {
			return false, membersChanged, known, err
		}
		f.cfg.Logger.Info("learned of a host", "host", h.Name, "serverId", h.ServerID, "from", in.ServerID)
		idx := len(kept)
		kept = append(kept, h)
		tk[h.ID], tk[h.URL], here[h.ServerID] = true, true, idx
		changed = true
		if len(addrs) > 1 {
			f.findAddress(h, addrs, true)
		}
	}
	if changed {
		// Sync asks Standing, which needs mu.
		go f.cfg.Links.Sync()
		f.Wake()
	}
	return newControl, membersChanged, known, nil
}

// findAddress tries the addresses of a learned host in the background and saves the first in order at which that very daemon answers. The caller holds mu.
func (f *Fleet) findAddress(h protocol.ConnectedHost, addrs []string, now bool) {
	if at, ok := f.tried[h.ServerID]; ok && (at.IsZero() || !now && time.Since(at) < fleetRetry) {
		return
	}
	f.tried[h.ServerID] = time.Time{}
	f.wg.Go(func() {
		answered := make([]bool, len(addrs))
		var wg sync.WaitGroup
		for i, u := range addrs {
			wg.Go(func() { answered[i] = f.cfg.Links.answers(f.ctx, u, h.ServerID) })
		}
		wg.Wait()
		f.mu.Lock()
		defer f.mu.Unlock()
		f.tried[h.ServerID] = time.Now()
		best := slices.Index(answered, true)
		if best < 0 || f.closed {
			return
		}
		// What was saved meanwhile wins: the host may be gone, or the user may have changed it.
		_, updated, err := f.cfg.Store.UpdateConnectedHost(h.ID, func(cur *protocol.ConnectedHost) bool {
			if !cur.FromFleet || cur.ServerID != h.ServerID || cur.URL != h.URL || cur.URL == addrs[best] {
				return false
			}
			cur.URL = addrs[best]
			return true
		})
		if err != nil {
			f.cfg.Logger.Warn("save the address of a host", "host", h.Name, "error", err)
		}
		if !updated {
			return
		}
		go f.cfg.Links.Sync()
		f.Wake()
	})
}

// fleetAddresses keeps the addresses that name a daemon and nothing else. One with a credential or a key file does not belong in an exchange.
func fleetAddresses(in []string) []string {
	var out []string
	for _, raw := range in {
		u, err := hostURL(raw)
		if err != nil || anytls.IsURI(u) || slices.Contains(out, u) {
			continue
		}
		if t, err := sshtunnel.ParseURI(u); strings.HasPrefix(u, "ssh://") && (err != nil || t.IdentityFile != "") {
			continue
		}
		if out = append(out, u); len(out) == fleetMaxAddrs {
			break
		}
	}
	return out
}

func fleetName(name string) string {
	name = strings.TrimSpace(name)
	if strings.Contains(name, "://") {
		// A host that nobody named is listed by its address, which is no name for it elsewhere.
		return ""
	}
	if len(name) <= fleetMaxName {
		return name
	}
	n := 0
	for i := range name {
		if n == fleetMaxName {
			return name[:i]
		}
		n++
	}
	return name
}
