package state

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Usage screen tabs.
const (
	UsageTabQuotas    = "quotas"
	UsageTabHistory   = "history"
	UsageTabResources = "resources"
)

// Resource list sort orders (Orca resource-row-sort).
const (
	ResourceSortMemory = "memory"
	ResourceSortCPU    = "cpu"
	ResourceSortName   = "name"
)

// How long a dismissed host pressure notice stays hidden (T3 Code hostPressureDismissals).
const (
	PressureHideDismiss    = "dismiss"
	PressureHideUntilClear = "clear"
	PressureHideHour       = "hour"
	PressureHideTomorrow   = "tomorrow"
)

// PressureDismissal hides host load warnings on this device.
// Stay keeps warnings dismissed across subsequent episodes and kind changes; a non-zero Until mutes all episodes until that time; otherwise only the matching Kind and Since episode is hidden.
type PressureDismissal struct {
	Kind  string    `json:"kind,omitempty"`
	Since time.Time `json:"since,omitzero"`
	// Until is when the notice returns; zero with Stay keeps it hidden until re-enabled, and zero without Stay hides only the matching episode.
	Until time.Time `json:"until,omitzero"`
	Stay  bool      `json:"stay,omitempty"`
}

// HostMachine is a saved host's machine status as the Hosts settings list shows it.
type HostMachine struct {
	Status *protocol.MachineStatus
	// NeedsUpdate marks a host whose daemon predates machine.status.
	NeedsUpdate bool
}

// ResourcesState holds host status and resource pressure: the active host's pressure notice and its per-device dismissal, the Usage screen's Resources tab, and the machine status of every saved host.
type ResourcesState struct {
	app *AppState

	Pressure       *core.Signal[*protocol.HostPressure]
	Dismissal      *core.Persisted[PressureDismissal]
	HostDismissals *core.Persisted[map[string]PressureDismissal]

	UsageTab *core.Signal[string]
	// History is the Usage screen's History tab.
	History *UsageHistoryState
	// Fleet is which computers the usage page is about.
	Fleet       *UsageFleet
	Snapshot    *core.Signal[*protocol.ResourcesSnapshot]
	SnapshotErr *core.Signal[string]
	Sort        *core.Signal[string]
	// EndTarget is the process tree the End confirmation asks about; nil when closed.
	EndTarget *core.Signal[*protocol.ResourceUsage]
	// endHost is the computer EndTarget runs on, as UsageFleet.Host names it.
	endHost string

	Machines *core.Signal[map[string]HostMachine]
}

func newResourcesState(cx *core.Scope, app *AppState) *ResourcesState {
	return &ResourcesState{
		app:            app,
		Pressure:       core.NewSignal(cx, (*protocol.HostPressure)(nil)),
		Dismissal:      core.NewPersisted(cx, "kaji.hostPressureDismissal", PressureDismissal{}, core.PersistOptions{}),
		HostDismissals: core.NewPersisted(cx, "kaji.hostLoadDismissals", map[string]PressureDismissal{}, core.PersistOptions{}),
		UsageTab:       core.NewSignal(cx, UsageTabQuotas),
		History:        newUsageHistoryState(cx, app),
		Fleet:          newUsageFleet(cx, app),
		Snapshot:       core.NewSignal(cx, (*protocol.ResourcesSnapshot)(nil)),
		SnapshotErr:    core.NewSignal(cx, ""),
		Sort:           core.NewSignal(cx, ResourceSortMemory),
		EndTarget:      core.NewSignal(cx, (*protocol.ResourceUsage)(nil)),
		Machines:       core.NewSignalFunc(cx, map[string]HostMachine(nil), nil),
	}
}

// PressureDismissed reports whether d hides p at now.
func PressureDismissed(d PressureDismissal, p *protocol.HostPressure, now time.Time) bool {
	if p == nil {
		return false
	}
	if d.Stay {
		return true
	}
	if !d.Until.IsZero() {
		return now.Before(d.Until)
	}
	return d.Kind != "" && d.Kind == p.Kind && d.Since.Equal(p.Since)
}

// HostLoadDismissed reports whether a host's dismissal hides load warnings at now, even without a live HostPressure episode.
func HostLoadDismissed(d PressureDismissal, p *protocol.HostPressure, now time.Time) bool {
	if d.Stay {
		return true
	}
	if !d.Until.IsZero() {
		return now.Before(d.Until)
	}
	return p != nil && PressureDismissed(d, p, now)
}

// NewPressureDismissal builds a dismissal for the chosen span starting at now; tomorrow means the next local midnight.
// p may be nil for sticky or timed dismissals.
func NewPressureDismissal(p *protocol.HostPressure, span string, now time.Time) PressureDismissal {
	var d PressureDismissal
	if p != nil {
		d.Kind, d.Since = p.Kind, p.Since
	}
	switch span {
	case PressureHideDismiss:
		d.Stay = true
	case PressureHideHour:
		d.Until = now.Add(time.Hour)
	case PressureHideTomorrow:
		y, m, day := now.Date()
		d.Until = time.Date(y, m, day+1, 0, 0, 0, 0, now.Location())
	}
	return d
}

// Notice returns the pressure notice the sidebar shows, nil when the host is fine or the user hid it. Reactive; while pressure lasts the daemon pushes it every sample, which re-evaluates a timed dismissal.
func (r *ResourcesState) Notice() *protocol.HostPressure {
	p := r.Pressure.Get()
	if p == nil {
		return nil
	}
	if PressureDismissed(r.dismissalOf(r.app.ActiveHostID.Get()), p, time.Now()) {
		return nil
	}
	return p
}

// dismissalOf is what the user chose for the warnings of hostID (tracked). Dismissal is only for a daemon that is not in the list of computers: it does not say which one it was for, so it must not hide what a known computer warns of.
func (r *ResourcesState) dismissalOf(hostID string) PressureDismissal {
	if hostID == "" {
		return r.Dismissal.Get()
	}
	return r.HostDismissals.Get()[hostID]
}

// HostDismissed reports whether load warnings for hostID are dismissed on this device (tracked).
func (r *ResourcesState) HostDismissed(hostID string) bool {
	active := r.app.ActiveHostID.Get()
	hostID = cmp.Or(hostID, active)
	var p *protocol.HostPressure
	if hostID == active {
		p = r.Pressure.Get()
	}
	return HostLoadDismissed(r.dismissalOf(hostID), p, time.Now())
}

// DismissHost hides load warnings for hostID on this device for span (PressureHideDismiss stays dismissed).
func (r *ResourcesState) DismissHost(hostID, span string) {
	if r == nil {
		return
	}
	active := ""
	if r.app != nil && r.app.ActiveHostID != nil {
		active = r.app.ActiveHostID.GetUntracked()
	}
	if hostID == "" {
		hostID = active
	}
	var p *protocol.HostPressure
	if hostID == "" || hostID == active {
		p = r.Pressure.GetUntracked()
	}
	if p == nil && span == PressureHideUntilClear {
		span = PressureHideDismiss
	}
	d := NewPressureDismissal(p, span, time.Now())
	if hostID != "" {
		next := make(map[string]PressureDismissal, len(r.HostDismissals.GetUntracked())+1)
		for k, v := range r.HostDismissals.GetUntracked() {
			next[k] = v
		}
		next[hostID] = d
		if err := r.HostDismissals.Set(next); err != nil {
			r.app.NotifyError(err.Error())
		}
		return
	}
	if err := r.Dismissal.Set(d); err != nil {
		r.app.NotifyError(err.Error())
	}
}

// ClearHostDismissals clears saved load warning dismissals on this device.
func (r *ResourcesState) ClearHostDismissals() {
	if r == nil {
		return
	}
	if r.Dismissal != nil {
		_ = r.Dismissal.Set(PressureDismissal{})
	}
	if r.HostDismissals != nil {
		_ = r.HostDismissals.Set(map[string]PressureDismissal{})
	}
}

// DismissNotice hides the current pressure warning on this device.
func (r *ResourcesState) DismissNotice(span string) {
	if r == nil {
		return
	}
	if r.Pressure.GetUntracked() == nil && span == PressureHideUntilClear {
		return
	}
	active := ""
	if r.app != nil && r.app.ActiveHostID != nil {
		active = r.app.ActiveHostID.GetUntracked()
	}
	r.DismissHost(active, span)
}

// applyPressureEvent stores a host.pressure push (runs on the UI goroutine).
func (r *ResourcesState) applyPressureEvent(ev protocol.HostPressureEvent) {
	r.Pressure.Set(ev.Pressure)
}

// loadPressure reads the active host's current pressure after connecting, since host.pressure is only pushed on the next sample.
func (r *ResourcesState) loadPressure(cl *client.Client) {
	r.app.Scope.Post(func() { r.Pressure.Set(nil) })
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		snap, err := cl.ResourcesSnapshot(ctx)
		if err != nil {
			return
		}
		r.app.Scope.Post(func() {
			if r.app.Client() == cl {
				r.Pressure.Set(snap.Pressure)
			}
		})
	}()
}

// RefreshSnapshot loads what runs on the computer that the usage page is about for the Resources tab, or how busy each is when it is about all of them.
func (r *ResourcesState) RefreshSnapshot() {
	host := core.Untracked(r.app.Scope, r.Fleet.Shown)
	if host == UsageAllHosts {
		r.Fleet.refreshMachines()
		return
	}
	sources, _ := r.app.usageSources(host)
	if len(sources) == 0 {
		return
	}
	cl := r.app.Client()
	go func() {
		var snap protocol.ResourcesSnapshot
		err := sources[0].call(15*time.Second, func(ctx context.Context, cl *client.Client) (err error) {
			snap, err = cl.ResourcesSnapshot(ctx)
			return err
		})
		r.app.Scope.Post(func() {
			if r.app.Client() != cl || r.Fleet.Shown() != host {
				return
			}
			if err != nil {
				r.SnapshotErr.Set(r.app.UserError(err))
				return
			}
			r.SnapshotErr.Set("")
			r.Snapshot.Set(&snap)
			if host == "" {
				r.Pressure.Set(snap.Pressure)
			}
		})
	}()
}

// ConfirmEnd asks before ending a process tree of the active computer.
func (r *ResourcesState) ConfirmEnd(u protocol.ResourceUsage) {
	r.ConfirmEndOn("", u)
}

// ConfirmEndOn asks before ending a process tree of host, which UsageFleet.Host describes.
func (r *ResourcesState) ConfirmEndOn(host string, u protocol.ResourceUsage) {
	r.endHost = host
	r.EndTarget.Set(&u)
}

// EndHost returns the host ID targeted by the current EndTarget confirmation ("" for the active host).
func (r *ResourcesState) EndHost() string {
	return r.endHost
}

// End stops the confirmed process tree through the daemon's own kill path and refreshes the list.
func (r *ResourcesState) End() {
	u := r.EndTarget.GetUntracked()
	r.EndTarget.Set(nil)
	sources, _ := r.app.usageSources(r.endHost)
	if u == nil || len(sources) == 0 {
		return
	}
	go func() {
		err := sources[0].call(15*time.Second, func(ctx context.Context, cl *client.Client) error { return cl.EndResource(ctx, *u) })
		r.app.Scope.Post(func() {
			if err != nil {
				r.app.NotifyError(err.Error())
			}
		})
		r.app.Scope.Post(r.RefreshSnapshot)
	}()
}

// ResourceGroup is the process trees of one workspace, labeled with its project.
type ResourceGroup struct {
	Key     string
	Project string
	Title   string
	Usage   []protocol.ResourceUsage
	Memory  uint64
}

// compareConcat compares a1+a2 with b1+b2 lexicographically without allocating concatenated strings.
func compareConcat(a1, a2, b1, b2 string) int {
	la, lb := len(a1)+len(a2), len(b1)+len(b2)
	n := min(la, lb)
	for i := 0; i < n; i++ {
		var ca, cb byte
		if i < len(a1) {
			ca = a1[i]
		} else {
			ca = a2[i-len(a1)]
		}
		if i < len(b1) {
			cb = b1[i]
		} else {
			cb = b2[i-len(b1)]
		}
		if ca != cb {
			if ca < cb {
				return -1
			}
			return 1
		}
	}
	return cmp.Compare(la, lb)
}

type resourceGroupScratch struct {
	projectName map[string]string
	wsByID      map[string]int
	byKey       map[string]int
}

var resourceGroupScratchPool = sync.Pool{
	New: func() any {
		return &resourceGroupScratch{
			projectName: make(map[string]string, 32),
			wsByID:      make(map[string]int, 128),
			byKey:       make(map[string]int, 64),
		}
	},
}

// GroupResourceUsage groups usage by workspace in sort order, heaviest group first; rows without a known workspace share one group with an empty Title. Ported from Orca resource-chat-row-groups and resource-row-sort.
func GroupResourceUsage(usage []protocol.ResourceUsage, workspaces []protocol.Workspace, projects []protocol.Project, sortBy string) []ResourceGroup {
	if len(usage) == 0 {
		return nil
	}
	sc := resourceGroupScratchPool.Get().(*resourceGroupScratch)
	defer func() {
		clear(sc.projectName)
		clear(sc.wsByID)
		clear(sc.byKey)
		resourceGroupScratchPool.Put(sc)
	}()
	projectName := sc.projectName
	for i := range projects {
		projectName[projects[i].ID] = projects[i].Name
	}
	wsByID := sc.wsByID
	for i := range workspaces {
		wsByID[workspaces[i].ID] = i
	}
	cmpUsage := func(a, b protocol.ResourceUsage) int {
		switch sortBy {
		case ResourceSortCPU:
			if a.CPUPercent != b.CPUPercent {
				if a.CPUPercent > b.CPUPercent {
					return -1
				}
				return 1
			}
		case ResourceSortName:
			if c := cmp.Compare(a.Name, b.Name); c != 0 {
				return c
			}
		}
		if a.MemoryBytes != b.MemoryBytes {
			if a.MemoryBytes > b.MemoryBytes {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	}
	capHint := min(len(usage), len(workspaces)+1)
	byKey := sc.byKey
	out := make([]ResourceGroup, 0, capHint)
	var stackGroupIdx [128]int
	var groupIdx []int
	if len(usage) <= len(stackGroupIdx) {
		groupIdx = stackGroupIdx[:len(usage)]
	} else {
		groupIdx = make([]int, len(usage))
	}
	var stackCounts [128]int
	counts := stackCounts[:0]
	for i := range usage {
		u := &usage[i]
		key := u.WorkspaceID
		wi, known := wsByID[key]
		if !known {
			key = ""
		}
		gi, ok := byKey[key]
		if !ok {
			gi = len(out)
			byKey[key] = gi
			g := ResourceGroup{Key: key}
			if known {
				w := &workspaces[wi]
				g.Title, g.Project = w.Title, projectName[w.ProjectID]
			}
			out = append(out, g)
			counts = append(counts, 0)
		}
		groupIdx[i] = gi
		counts[gi]++
		out[gi].Memory += u.MemoryBytes
	}
	// Allocate one flat slab for all groups' Usage slices instead of one slice allocation per group.
	usageSlab := make([]protocol.ResourceUsage, len(usage))
	off := 0
	for gi, cnt := range counts {
		out[gi].Usage = usageSlab[off : off : off+cnt]
		off += cnt
	}
	for i := range usage {
		gi := groupIdx[i]
		out[gi].Usage = append(out[gi].Usage, usage[i])
	}
	for i := range out {
		u := out[i].Usage
		if len(u) > 1 {
			slices.SortStableFunc(u, cmpUsage)
		}
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b ResourceGroup) int {
			// The group of rows without a workspace goes last.
			if (a.Key == "") != (b.Key == "") {
				if b.Key == "" {
					return -1
				}
				return 1
			}
			if sortBy == ResourceSortName {
				return compareConcat(a.Project, a.Title, b.Project, b.Title)
			}
			return cmpUsage(a.Usage[0], b.Usage[0])
		})
	}
	return out
}

// RefreshHostMachines asks every connected saved host for its machine status; the Hosts settings list calls it when shown and as hosts connect. The active host answers through the app's client, the others through their background sessions. A host that is no longer connected, or fails to answer, loses its status rather than keep a stale one. Runs on the UI goroutine.
func (r *ResourcesState) RefreshHostMachines() {
	clients := map[string]*client.Client{}
	if cl := r.app.Client(); cl != nil {
		clients[r.app.ActiveHostID.GetUntracked()] = cl
	}
	r.app.hostExt.mu.Lock()
	for id, b := range r.app.hostExt.bg {
		if b.cli != nil {
			clients[id] = b.cli
		}
	}
	r.app.hostExt.mu.Unlock()
	r.setHostMachines(func(m map[string]HostMachine) {
		for id := range m {
			if clients[id] == nil {
				delete(m, id)
			}
		}
	})
	for id, cl := range clients {
		go func(id string, cl *client.Client) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			st, err := cl.MachineStatus(ctx)
			var hm HostMachine
			switch {
			case err == nil:
				hm.Status = &st
			case protocol.IsUnsupportedRPCError(err):
				hm.NeedsUpdate = true
			}
			r.app.Scope.Post(func() {
				r.setHostMachines(func(m map[string]HostMachine) {
					if hm.Status == nil && !hm.NeedsUpdate {
						delete(m, id)
						return
					}
					m[id] = hm
				})
			})
		}(id, cl)
	}
}

// setHostMachines applies edit to a copy of the host machine statuses and publishes it.
func (r *ResourcesState) setHostMachines(edit func(map[string]HostMachine)) {
	next := map[string]HostMachine{}
	for k, v := range r.Machines.GetUntracked() {
		next[k] = v
	}
	edit(next)
	r.Machines.Set(next)
}

// FormatBytes renders a byte count with binary units, as memory and disk sizes are shown.
func FormatBytes(n uint64) string { return protocol.FormatBytes(n) }

// SetHostPressureWarnings turns the active daemon's host pressure sampler on or off through its config.
func (s *AppState) SetHostPressureWarnings(on bool) {
	if s.Resources != nil {
		if on {
			s.Resources.ClearHostDismissals()
		} else {
			active := ""
			if s.ActiveHostID != nil {
				active = s.ActiveHostID.GetUntracked()
			}
			s.Resources.DismissHost(active, PressureHideDismiss)
		}
	}
	if s.Client() == nil {
		return
	}
	s.UpdateDaemonConfig(func(cfg *protocol.DaemonConfig) { cfg.HostPressureWarnings = on }, nil)
}
