package protocol

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Placement across hosts: every daemon reports its live load and enforces its own caps, and the control computer of the fleet starts new work on the least loaded of them, itself included. The daemon a client talks to asks it.
const (
	// MsgHostLoadReq reads the live load of the daemon that answers.
	MsgHostLoadReq  = "host.load.get.request"
	MsgHostLoadResp = "host.load.get.response"
	// MsgHostReserveReq asks a daemon to keep room for a workspace that is about to be created there. The daemon refuses when it has reached a cap or cannot do the work.
	MsgHostReserveReq  = "host.load.reserve.request"
	MsgHostReserveResp = "host.load.reserve.response"
	// MsgPlacementStatusReq lists the hosts new work can go to, as the daemon that answers sees them.
	MsgPlacementStatusReq  = "placement.get_status.request"
	MsgPlacementStatusResp = "placement.get_status.response"
	// MsgPlacementPlaceReq has the control computer choose a host for work that another daemon was asked for, and start it there.
	MsgPlacementPlaceReq  = "placement.place.request"
	MsgPlacementPlaceResp = "placement.place.response"
	// MsgPlacementGiveUpReq ends the wait of a MsgPlacementPlaceReq whose sender does not wait any more, as the loss of its connection would.
	MsgPlacementGiveUpReq  = "placement.give_up.request"
	MsgPlacementGiveUpResp = "placement.give_up.response"
	// MsgPlacementRelieveReq has an overloaded daemon move one of its sessions to another host.
	MsgPlacementRelieveReq  = "placement.relieve.request"
	MsgPlacementRelieveResp = "placement.relieve.response"
	// MsgPlacementSetReq changes parts of the PlacementConfig of the daemon that answers with a PlacementChange, and returns the config after it.
	MsgPlacementSetReq  = "placement.set.request"
	MsgPlacementSetResp = "placement.set.response"
)

// Defaults of PlacementConfig.
const (
	DefaultPlacementMaxCPUPercent    = 80
	DefaultPlacementMaxMemoryPercent = 85
	// DefaultPlacementFreeMemoryGB is the most memory that the default cap keeps free. A share alone would leave tens of gigabytes unused on a large machine, whose cap is therefore above DefaultPlacementMaxMemoryPercent.
	DefaultPlacementFreeMemoryGB  = 8
	DefaultPlacementMinFreeDiskGB = 10
	// What one more session is expected to use, by which the room that a machine has left is counted.
	DefaultPlacementSessionCores    = 1.0
	DefaultPlacementSessionMemoryGB = 2.0
	DefaultPlacementSessionDiskGB   = 2.0
	// What a session takes whose builds run elsewhere. Claude Code with its launcher was measured at 0.25 GB and below 0.01 cores over four hours on 2027-01-01; the rest is for the tools it runs beside the builds, such as git and searches.
	BrainSessionCores    = 0.25
	BrainSessionMemoryGB = 0.75
	// SmallHostCores is the most cores of a machine that is too small for builds: it runs one session at once unless its configuration says otherwise, and gets placed work only while no larger host has room.
	SmallHostCores = 2
	// A machine with up to StandardHostCores runs at most StandardHostSessions at once, unless its configuration says otherwise.
	StandardHostCores    = 4
	StandardHostSessions = 3
)

// PlacementConfig caps what automatic placement may start on this machine, so that the other work on it keeps its share. It does not limit what a user starts on this host by choosing it. A zero cap means its default.
type PlacementConfig struct {
	// Disabled keeps automatically placed work off this machine.
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	// MaxSessions is how many sessions may run at once, however idle the machine is; 0 allows one per core, at most one per 2 GB of memory, one in all with SmallHostCores or fewer, and StandardHostSessions with up to StandardHostCores. How many can start now depends on what else runs on the machine, see HostLoad.Slots.
	MaxSessions int `json:"maxSessions,omitempty" yaml:"max_sessions,omitempty"`
	// MaxCPUPercent and MaxMemoryPercent are how busy the whole machine may be, whatever keeps it busy.
	MaxCPUPercent    int `json:"maxCpuPercent,omitempty" yaml:"max_cpu_percent,omitempty"`
	MaxMemoryPercent int `json:"maxMemoryPercent,omitempty" yaml:"max_memory_percent,omitempty"`
	// MinFreeDiskGB is the free space that must be left on every volume with workspaces and on the one new worktrees go to.
	MinFreeDiskGB int `json:"minFreeDiskGb,omitempty" yaml:"min_free_disk_gb,omitempty"`
	// SessionCores, SessionMemoryGB and SessionDiskGB are what one more session is expected to take. Divided into the room that is left below the caps, they give the number of sessions that can start now.
	// 0 is the default, or half of what the caps allow on a machine too small for that.
	// They are sent when they are 0 too, for the reason that Labels are.
	SessionCores    float64 `json:"sessionCores" yaml:"session_cores,omitempty"`
	SessionMemoryGB float64 `json:"sessionMemoryGb" yaml:"session_memory_gb,omitempty"`
	SessionDiskGB   float64 `json:"sessionDiskGb" yaml:"session_disk_gb,omitempty"`
	// Labels describe the machine to work that needs a certain kind, such as gpu=yes. They come on top of HostLabelOS and HostLabelArch and win over them, but not over HostLabelHost.
	// Labels and Taints are sent when they are empty too: a config that leaves them out comes from a client that does not know them and must not clear them.
	Labels map[string]string `json:"labels" yaml:"labels,omitempty"`
	// Taints, each key or key=value, keep off all placed work that does not tolerate them. Work a user starts here by choosing the host ignores them.
	Taints []string `json:"taints" yaml:"taints,omitempty"`
	// Role is what the machine does in its fleet: HostRoleControl, HostRoleWorker, or empty for both. It is sent when it is empty too, like Labels.
	Role string `json:"role" yaml:"role,omitempty"`
	// Standby has the machine take over as the control computer when that is gone and most of the fleet agrees.
	Standby bool `json:"standby" yaml:"standby,omitempty"`
	// KeepSessions leaves the sessions at work on this machine when it is overloaded, instead of moving some to other hosts. It is sent when it is false too, like Labels.
	KeepSessions bool `json:"keepSessions" yaml:"keep_sessions,omitempty"`
	// BuildsElsewhere says that the sessions of this machine build and test in sandboxes on cloud nodes (see SandboxJob). What is left of a session here is its agent, which mostly waits for the model, so the defaults of MaxSessions, SessionCores and SessionMemoryGB follow BrainSession*. It is sent when it is false too, like Labels.
	BuildsElsewhere bool `json:"buildsElsewhere" yaml:"builds_elsewhere,omitempty"`
}

// Roles of a host. Which host is the control computer at the moment is a matter of the fleet, see FleetControl.
const (
	// HostRoleControl keeps all placed work off the host, whatever it tolerates.
	HostRoleControl = "control"
	// HostRoleWorker keeps the host from becoming the control computer by promotion or as a standby.
	HostRoleWorker = "worker"
)

// ValidateHostRole checks the role and whether the host can be a standby with it.
func ValidateHostRole(role string, standby bool) error {
	switch role {
	case "", HostRoleControl:
	case HostRoleWorker:
		if standby {
			return errors.New("a host with the role worker cannot be a standby for the control computer")
		}
	default:
		return fmt.Errorf("unknown role %q: use %s, %s or nothing for both", role, HostRoleControl, HostRoleWorker)
	}
	return nil
}

// CheckLimits refuses a cap or an estimate that cannot be meant and would be used as another value. One that is the same in prior passes: an older version accepted it, and it must not keep other settings from being saved.
func (c PlacementConfig) CheckLimits(prior PlacementConfig) error {
	percents := []struct {
		key        string
		value, was int
	}{{"max_cpu_percent", c.MaxCPUPercent, prior.MaxCPUPercent}, {"max_memory_percent", c.MaxMemoryPercent, prior.MaxMemoryPercent}}
	for _, p := range percents {
		if p.value != p.was && (p.value < 0 || p.value > 100) {
			return fmt.Errorf("placement.%s must be between 0 and 100, got %d", p.key, p.value)
		}
	}
	amounts := []struct {
		key        string
		value, was float64
	}{
		{"max_sessions", float64(c.MaxSessions), float64(prior.MaxSessions)}, {"min_free_disk_gb", float64(c.MinFreeDiskGB), float64(prior.MinFreeDiskGB)},
		{"session_cores", c.SessionCores, prior.SessionCores}, {"session_memory_gb", c.SessionMemoryGB, prior.SessionMemoryGB}, {"session_disk_gb", c.SessionDiskGB, prior.SessionDiskGB},
	}
	for _, a := range amounts {
		// NaN is in no range.
		if a.value != a.was && !(a.value >= 0 && a.value <= 1<<20) {
			return fmt.Errorf("placement.%s must be between 0 and %d, got %v", a.key, 1<<20, a.value)
		}
	}
	return nil
}

// PlacementChange changes parts of a PlacementConfig. What is nil or empty stays as it is.
type PlacementChange struct {
	Role *string `json:"role,omitempty"`
	// Cordon is PlacementConfig.Disabled.
	Cordon  *bool `json:"cordon,omitempty"`
	Standby *bool `json:"standby,omitempty"`
	// SetLabels adds labels or gives them another value, after RemoveLabels took away the ones with these keys.
	SetLabels    map[string]string `json:"setLabels,omitempty"`
	RemoveLabels []string          `json:"removeLabels,omitempty"`
	// AddTaints come after RemoveTaints, which takes away a taint by "key=value", or all with a key by "key".
	AddTaints    []string `json:"addTaints,omitempty"`
	RemoveTaints []string `json:"removeTaints,omitempty"`
}

// Apply returns c with the change. The labels and taints of c are not written to.
func (p PlacementChange) Apply(c PlacementConfig) (PlacementConfig, error) {
	if p.Role != nil {
		c.Role = *p.Role
	}
	if p.Cordon != nil {
		c.Disabled = *p.Cordon
	}
	if p.Standby != nil {
		c.Standby = *p.Standby
	}
	labels := maps.Clone(c.Labels)
	for _, k := range p.RemoveLabels {
		delete(labels, k)
	}
	if labels == nil && len(p.SetLabels) > 0 {
		labels = map[string]string{}
	}
	maps.Copy(labels, p.SetLabels)
	c.Labels = labels
	taints := slices.DeleteFunc(slices.Clone(c.Taints), func(t string) bool {
		key, _, _ := strings.Cut(t, "=")
		return slices.Contains(p.RemoveTaints, t) || slices.Contains(p.RemoveTaints, key)
	})
	for _, t := range p.AddTaints {
		if !slices.Contains(taints, t) {
			taints = append(taints, t)
		}
	}
	c.Taints = taints
	return c, errors.Join(ValidateHostRole(c.Role, c.Standby), ValidateHostLabels(c.Labels), ValidateHostTaints(c.Taints))
}

// Effective is the config with its defaults filled in and its caps in range, for a machine with that many cores and bytes of memory.
func (c PlacementConfig) Effective(cores int, memoryTotal uint64) PlacementConfig {
	if c.MaxSessions <= 0 && c.BuildsElsewhere {
		c.MaxSessions = max(int(float64(cores)/BrainSessionCores), 1)
		if memoryTotal > 0 {
			c.MaxSessions = max(min(c.MaxSessions, int(float64(memoryTotal)/(BrainSessionMemoryGB*(1<<30)))), 1)
		}
	}
	if c.MaxSessions <= 0 {
		c.MaxSessions = max(cores, 1)
		switch {
		case cores <= SmallHostCores:
			c.MaxSessions = 1
		case cores <= StandardHostCores:
			c.MaxSessions = min(cores, StandardHostSessions)
		}
		if memoryTotal > 0 {
			c.MaxSessions = max(min(c.MaxSessions, int(memoryTotal/(DefaultPlacementSessionMemoryGB*(1<<30)))), 1)
		}
	}
	percent := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return min(v, 100)
	}
	c.MaxCPUPercent = percent(c.MaxCPUPercent, DefaultPlacementMaxCPUPercent)
	maxMemory := DefaultPlacementMaxMemoryPercent
	if memoryTotal > 0 {
		maxMemory = max(maxMemory, int(100-100*DefaultPlacementFreeMemoryGB/(float64(memoryTotal)/(1<<30))))
	}
	c.MaxMemoryPercent = percent(c.MaxMemoryPercent, maxMemory)
	if c.MinFreeDiskGB <= 0 {
		c.MinFreeDiskGB = DefaultPlacementMinFreeDiskGB
	}
	estimate := func(v, def float64) float64 {
		if v > 0 {
			return v
		}
		return def
	}
	// A small machine would have no room for a session of the default size even while it is idle.
	sessionCores, sessionMemoryGB := DefaultPlacementSessionCores, DefaultPlacementSessionMemoryGB
	if c.BuildsElsewhere {
		sessionCores, sessionMemoryGB = BrainSessionCores, BrainSessionMemoryGB
	}
	if cores > 0 {
		sessionCores = min(sessionCores, float64(cores)*float64(c.MaxCPUPercent)/100/2)
	}
	if memoryTotal > 0 {
		sessionMemoryGB = min(sessionMemoryGB, float64(memoryTotal)/(1<<30)*float64(c.MaxMemoryPercent)/100/2)
	}
	c.SessionCores = estimate(c.SessionCores, sessionCores)
	c.SessionMemoryGB = estimate(c.SessionMemoryGB, sessionMemoryGB)
	c.SessionDiskGB = estimate(c.SessionDiskGB, DefaultPlacementSessionDiskGB)
	return c
}

// PlacementReopenDisk is how far above its minimum the free disk space must be before a machine at work that reached the minimum accepts work again, as a factor of it.
const PlacementReopenDisk = 1.2

// ParseHostLabels reads labels written as key=value in a comma-separated list. An empty list gives nil.
func ParseHostLabels(list string) (labels map[string]string, err error) {
	for rest := list; rest != ""; {
		var item string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			item, rest = rest[:idx], rest[idx+1:]
		} else {
			item, rest = rest, ""
		}
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return nil, fmt.Errorf("label %q: write it as key=value", item)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if old, dup := labels[k]; dup && old != v {
			return nil, fmt.Errorf("label %q has two values, %q and %q", k, old, v)
		}
		if labels == nil {
			labels = make(map[string]string, strings.Count(list, ",")+1)
		}
		labels[k] = v
	}
	return labels, ValidateHostLabels(labels)
}

// FormatHostLabels writes labels in the form ParseHostLabels reads, in the order of their keys.
func FormatHostLabels(labels map[string]string) string {
	if len(labels) == 0 {
		return ""
	}
	keys := make([]string, 0, len(labels))
	total := len(labels) - 1
	for k, v := range labels {
		keys = append(keys, k)
		total += len(k) + 1 + len(v)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.Grow(total)
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(labels[k])
	}
	return b.String()
}

// ParseHostTaints reads taints written as key or key=value in a comma-separated list. An empty list gives nil.
func ParseHostTaints(list string) (taints []string, err error) {
	for rest := list; rest != ""; {
		var item string
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			item, rest = rest[:idx], rest[idx+1:]
		} else {
			item, rest = rest, ""
		}
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !slices.Contains(taints, item) {
			taints = append(taints, item)
		}
	}
	return taints, ValidateHostTaints(taints)
}

// Reasons why a host takes no automatically placed work.
const (
	PlacementOff = "off" // PlacementConfig.Disabled
	// PlacementControlOnly is a host with HostRoleControl.
	PlacementControlOnly  = "control_only"
	PlacementDraining     = "draining" // the daemon is about to be replaced
	PlacementSessions     = "sessions"
	PlacementCPU          = "cpu"
	PlacementMemory       = "memory"
	PlacementDisk         = "disk"
	PlacementNoSlot       = "no_slot" // below every cap, but one more session does not fit
	PlacementOffline      = "offline"
	PlacementOutdated     = "outdated" // the daemon predates placement
	PlacementNoAnswer     = "no_answer"
	PlacementNoAgents     = "no_agents"      // no provider is ready
	PlacementNoGit        = "no_git"         // without git the host can neither clone a project nor make a worktree
	PlacementNoRepoAccess = "no_repo_access" // the host cannot read the repository needed by the work
	PlacementNoTools      = "no_tools"       // one or more tools required by the work are missing
	PlacementNoKubeconfig = "no_kubeconfig"  // the work needs Kubernetes credentials the host does not have
	// These depend on the work, so no host has them for all of it.
	PlacementNoProject  = "no_project"
	PlacementNoProvider = "no_provider"
	PlacementOtherBase  = "other_base"
	PlacementNotKnown   = "not_known"
	PlacementLabels     = "labels"     // the host lacks a label the work needs
	PlacementTaint      = "taint"      // the work does not tolerate a taint of the host
	PlacementConstraint = "constraint" // a task locality constraint excludes this host (e.g. cloud node for local credentials/files/Windows/iOS/Gitea)
)

// PlacementClosed reports whether a user closed the host to placed work, which does not pass by itself.
func PlacementClosed(reason string) bool {
	return reason == PlacementOff || reason == PlacementControlOnly
}

// HostLoad is how busy a machine is, measured against its caps.
type HostLoad struct {
	Cores int `json:"cores"`
	// CPUPercent is the busy share of all cores, smoothed over some seconds. Only where that is unknown is it the one-minute load average per core, which may be above 100.
	CPUPercent *float64 `json:"cpuPercent"`
	// CPUFromLoad reports that CPUPercent came from Load1 because measured CPU was unavailable.
	CPUFromLoad bool `json:"cpuFromLoad,omitempty"`
	// CPUStolenPercent is the share of its cores that the machine lately did not get from the computer or cloud it runs on. It fades within about half an hour, as CPU credits take that long to come back.
	CPUStolenPercent *float64 `json:"cpuStolenPercent,omitempty"`
	// Load1 is the one-minute load average, nil where the system keeps none or the daemon does not tell.
	Load1         *float64 `json:"load1,omitempty"`
	MemoryPercent *float64 `json:"memoryPercent"`
	// DiskFree is the free space of the fullest volume with workspaces.
	DiskFree *uint64 `json:"diskFree"`
	// Running counts the sessions at work and Reserved the ones that are about to start.
	Running  int `json:"running"`
	Reserved int `json:"reserved"`
	// Starting is how many of Running began their turn just now. The readings do not show them yet, so Slots counts what they are expected to take.
	Starting int `json:"starting,omitempty"`
	// Workers counts the processes that hold session sessions, idle ones included.
	Workers int `json:"workers"`
	// Queued counts the messages and schedule runs that wait for their turn.
	Queued int `json:"queued"`
	// SandboxJobs counts the commands that run or wait here for workspaces of other hosts, see SandboxJob.
	SandboxJobs int `json:"sandboxJobs,omitempty"`
	// Caps are the caps in effect, with all labels and taints of the host.
	Caps PlacementConfig `json:"caps"`
	// Slots is how many more sessions fit into what the machine has left now of its caps, whatever uses the rest. Caps.MaxSessions is only its upper limit. It is 0 for a machine that does not accept work and nil from a daemon that predates it.
	Slots *int `json:"slots,omitempty"`
	// NearCap is PlacementCPU or PlacementMemory while that is so close to its cap that the machine has no slot, whatever a session takes.
	NearCap string `json:"nearCap,omitempty"`
	// Score is the share of its caps that the machine uses, by the cap that is closest: 1 is full. More processes at work or waiting than there are cores raise it to their number per core. New work goes to the lowest score among the machines with a free slot.
	Score     float64 `json:"score"`
	Accepting bool    `json:"accepting"`
	// Reason says why the machine does not accept work.
	Reason      string    `json:"reason,omitempty"`
	CollectedAt time.Time `json:"collectedAt"`
}

// HasRoom reports whether a session fits now, as far as the machine tells.
func (l *HostLoad) HasRoom() bool { return l.Slots == nil || *l.Slots > 0 }

// LoadPerCore is the one-minute load average per core, 0 when it is not known.
func (l *HostLoad) LoadPerCore() float64 {
	if l.Load1 == nil || l.Cores <= 0 {
		return 0
	}
	return *l.Load1 / float64(l.Cores)
}

// idleLimit is how many sessions the machine could run if nothing else used it. Idle hosts have their CPU and memory back, but not what fills their disk.
func (l *HostLoad) idleLimit() int {
	taken := l.Running + l.Reserved
	if l.DiskFree == nil || l.Caps.SessionDiskGB <= 0 {
		return max(l.Caps.MaxSessions, taken)
	}
	more := (float64(*l.DiskFree)/(1<<30) - float64(l.Caps.MinFreeDiskGB)) / l.Caps.SessionDiskGB
	return max(min(l.Caps.MaxSessions, taken+int(max(more, 0))), taken)
}

// LoadLimited reports whether a high one-minute load average limits this host:
// when CPU came from load average, measured CPU is absent, or an older daemon scored the host by load average.
func (l *HostLoad) LoadLimited() bool {
	q := l.LoadPerCore()
	return q > 1 && (l.CPUFromLoad || l.CPUPercent == nil || l.Score >= q-1e-6)
}

// HostReserveRequest describes the work a host is asked to keep room for.
type HostReserveRequest struct {
	// RemoteURL finds the host's own checkout of the project.
	RemoteURL string `json:"remoteUrl,omitempty"`
	// BaseBranch and BaseCommit are where the new worktree starts. A host whose worktree would start elsewhere refuses, so that work never starts without commits that were not pushed.
	BaseBranch string `json:"baseBranch,omitempty"`
	BaseCommit string `json:"baseCommit,omitempty"`
	// ChangeRequest is the number of the pull request whose head the worktree starts from. Every host fetches that from the remote, so BaseCommit does not count. A host that predates it still compares BaseCommit.
	ChangeRequest int `json:"changeRequest,omitempty"`
	// Provider is the provider the session needs, or empty.
	Provider string `json:"provider,omitempty"`
	// RequiredTools are executables the session will use on the host, such as kubectl.
	RequiredTools     []string `json:"requiredTools,omitempty"`
	RequireKubeconfig bool     `json:"requireKubeconfig,omitempty"`
	// Tier is how large a machine the work needs; empty leaves it to the rules of the daemon.
	Tier TaskTier `json:"tier,omitempty"`
	HostRules
}

// HostReserveResponse is a reservation, or the reason why there is none.
type HostReserveResponse struct {
	ID string `json:"id,omitempty"`
	// ProjectID is the host's project for the requested remote.
	ProjectID string   `json:"projectId,omitempty"`
	Reason    string   `json:"reason,omitempty"`
	Load      HostLoad `json:"load"`
}

// PlacementRequest asks the daemon to choose the host of a new workspace. Only a new worktree of a project with an origin, on a new branch or a pull request, can leave the daemon's own host. A chosen host without the project clones it first, see PlacedWorktreeTimeout.
type PlacementRequest struct {
	// Provider is the provider the workspace is for, when the request has no InitialSession that names it.
	Provider string `json:"provider,omitempty"`
	// RequiredTools are executables the session will use on the host, such as kubectl.
	RequiredTools     []string `json:"requiredTools,omitempty"`
	RequireKubeconfig bool     `json:"requireKubeconfig,omitempty"`
	// Tier is how large a machine the work needs; empty leaves it to the rules of the daemon.
	Tier TaskTier `json:"tier,omitempty"`
	HostRules
}

// PlacedHost is the connected host a workspace was created on.
type PlacedHost struct {
	ID       string `json:"id"`
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
}

// PlacementHost is a host new work can go to.
type PlacementHost struct {
	// ID is the connected host's ID, or empty for the daemon that answers.
	ID       string `json:"id"`
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	// Load is the last reading, nil before the first and for a host that is out of reach.
	Load *HostLoad `json:"load,omitempty"`
	// Reason says why the host gets no work now; empty means that it can.
	Reason string `json:"reason,omitempty"`
	// Overflow marks a host that gets sessions only while no other one has a free slot, see CloudPoolConfig.OverflowOnly.
	Overflow bool `json:"overflow,omitempty"`
	// Cloud marks a cloud node of the control computer. Only there its ID says so; the other computers reach it under its server ID.
	Cloud bool `json:"cloud,omitempty"`
	// Next marks the host that gets the next work.
	Next bool `json:"next,omitempty"`
}

// PlacementStatus lists the hosts, the daemon that answers first.
type PlacementStatus struct {
	Hosts []PlacementHost `json:"hosts"`
	// Why says in one line why the next host is next, or why none is.
	Why string `json:"why,omitempty"`
	// Last is the last work that was placed, nil before the first since the control computer started.
	Last *PlacementDecision `json:"last,omitempty"`
	// Control is the computer that places new work, nil for a daemon without other hosts.
	Control *PlacementControl `json:"control,omitempty"`
	// TierStats summarizes task tier classification outcomes on this daemon (no prompts or credentials).
	TierStats *PlacementTierStats `json:"tierStats,omitempty"`
	// JevStats summarizes TypeSafe Jev placement decisions and rule fallbacks on this daemon (no prompts or credentials).
	JevStats *PlacementJevStats `json:"jevStats,omitempty"`
}

// PlacementControl is the control computer as the daemon that answers sees it.
type PlacementControl struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	Online   bool   `json:"online"`
}

// PlacementPlaceRequest is work that may run on any host.
type PlacementPlaceRequest struct {
	// ServerID is the daemon that was asked for the work and asks for a host.
	ServerID  string                 `json:"serverId"`
	Workspace CreateWorkspaceRequest `json:"workspace"`
	Want      HostReserveRequest     `json:"want"`
	// Hosts are the serverIds of the hosts that the asking daemon knows. The work only goes to one of them, because whoever asked follows it from there.
	Hosts []string `json:"hosts,omitempty"`
	// Pushed says that the base commit is on the remote, so that a clone has it.
	Pushed bool `json:"pushed,omitempty"`
	// OpenRepos is CreateWorkspaceRequest.OpenRepos.
	OpenRepos bool `json:"openRepos,omitempty"`
	// TierDecision carries the asking daemon's tier classification telemetry (no prompt or credential) so the control computer can include it in the placement reason and status without reclassifying.
	TierDecision *PlacementTierTelemetry `json:"tierDecision,omitempty"`
}

// PlacementRelieveRequest lists the serverIds of the hosts with room, the best first.
type PlacementRelieveRequest struct {
	Hosts []string `json:"hosts"`
}

// PlacementRelieveResponse names the session that moves and the serverId of its new host, or says why none does.
type PlacementRelieveResponse struct {
	SessionID string `json:"sessionId,omitempty"`
	ServerID  string `json:"serverId,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// PlacementGiveUpRequest names a PlacementPlaceRequest by its sender and the idempotency key of its workspace.
type PlacementGiveUpRequest struct {
	ServerID       string `json:"serverId"`
	IdempotencyKey string `json:"idempotencyKey"`
}

// ControlMovedText is the error of a daemon that is asked to place work and is not the control computer any more. It says that the daemon has started nothing for that work.
const ControlMovedText = "this daemon is not the control computer any more and has not started the work"

// PlacementPlaceResponse is the workspace that was created. With Here, none was: the daemon that asked has to create it itself, with Reservation.
type PlacementPlaceResponse struct {
	CreateWorkspaceResponse
	Here        bool   `json:"here,omitempty"`
	Reservation string `json:"reservation,omitempty"`
}

// PlacementDecision is where work was placed and why. The host that Next marks may have refused it, for example because it could not clone the project.
type PlacementDecision struct {
	At   time.Time `json:"at"`
	Host string    `json:"host"`
	// Why names the hosts that were passed over too, in one line.
	Why string `json:"why"`
	// Tier records the tier classification telemetry (no prompt or credential).
	Tier *PlacementTierTelemetry `json:"tier,omitempty"`
	// Jev records the TypeSafe Jev host-placement decision or rule-fallback telemetry (no prompt or credential).
	Jev *PlacementJevTelemetry `json:"jev,omitempty"`
}

// TaskConstraint is a machine locality constraint identified for automatic placement.
// Any constraint other than TaskConstraintNone forbids cloud nodes and pins the task to a matching local host.
type TaskConstraint string

const (
	TaskConstraintNone          TaskConstraint = "none"
	TaskConstraintBWCredentials TaskConstraint = "bw_credentials"
	TaskConstraintLocalFiles    TaskConstraint = "local_files"
	TaskConstraintWindows       TaskConstraint = "windows"
	TaskConstraintIOSSimulator  TaskConstraint = "ios_simulator"
	TaskConstraintGiteaIntranet TaskConstraint = "gitea_intranet"
)

// TaskConstraints lists every supported machine locality constraint.
var TaskConstraints = []TaskConstraint{
	TaskConstraintNone,
	TaskConstraintBWCredentials,
	TaskConstraintLocalFiles,
	TaskConstraintWindows,
	TaskConstraintIOSSimulator,
	TaskConstraintGiteaIntranet,
}

// Validate reports whether c is a supported TaskConstraint (or empty).
func (c TaskConstraint) Validate() error {
	if c == "" || slices.Contains(TaskConstraints, c) {
		return nil
	}
	return fmt.Errorf("unknown task constraint %q", string(c))
}

// AllowsCloud reports whether work with constraint c may run on an ephemeral cloud node.
func (c TaskConstraint) AllowsCloud() bool {
	return c == "" || c == TaskConstraintNone
}

// PlacementJevTelemetry records how automatic placement decided the host and constraints.
// It never contains the prompt or any credential.
type PlacementJevTelemetry struct {
	Source               string         `json:"source"` // "jev" or "rules"
	Model                string         `json:"model,omitempty"`
	ChosenHost           string         `json:"chosenHost,omitempty"`
	HostConfidence       float64        `json:"hostConfidence,omitempty"`
	Constraint           TaskConstraint `json:"constraint,omitempty"`
	ConstraintConfidence float64        `json:"constraintConfidence,omitempty"`
	Tier                 TaskTier       `json:"tier,omitempty"`
	TierConfidence       float64        `json:"tierConfidence,omitempty"`
	LatencyMs            int64          `json:"latencyMs"`
	Cached               bool           `json:"cached,omitempty"`
	Fallback             string         `json:"fallback,omitempty"`
	FallbackDetail       string         `json:"fallbackDetail,omitempty"`
	Reason               string         `json:"reason,omitempty"`
}

// PlacementJevStats aggregates TypeSafe Jev placement decisions since daemon startup.
type PlacementJevStats struct {
	Total             int64            `json:"total"`
	JevAccepted       int64            `json:"jevAccepted"`
	JevCacheHits      int64            `json:"jevCacheHits"`
	RulesFallbacks    int64            `json:"rulesFallbacks"`
	FallbacksByReason map[string]int64 `json:"fallbacksByReason,omitempty"`
	ByConstraint      map[string]int64 `json:"byConstraint,omitempty"`
}

// PlacementTierTelemetry describes how a task's tier was classified for placement.
// It never contains the prompt or any credential.
type PlacementTierTelemetry struct {
	Tier       TaskTier `json:"tier"`
	RuleTier   TaskTier `json:"ruleTier,omitempty"`
	Source     string   `json:"source"` // "jev" or "rules"
	Confidence float64  `json:"confidence,omitempty"`
	LatencyMs  int64    `json:"latencyMs"`
	Cached     bool     `json:"cached,omitempty"`
	Ambiguous  bool     `json:"ambiguous,omitempty"`
	Fallback   string   `json:"fallback,omitempty"`
	Reason     string   `json:"reason,omitempty"`
}

// PlacementTierStats aggregates task tier classification outcomes since daemon startup.
type PlacementTierStats struct {
	Total             int64            `json:"total"`
	RulesDirect       int64            `json:"rulesDirect"`
	JevAccepted       int64            `json:"jevAccepted"`
	JevChangedTier    int64            `json:"jevChangedTier"`
	JevConfirmedTier  int64            `json:"jevConfirmedTier"`
	JevCacheHits      int64            `json:"jevCacheHits"`
	JevFallbacks      int64            `json:"jevFallbacks"`
	FallbacksByReason map[string]int64 `json:"fallbacksByReason,omitempty"`
}

// PlacementReasonText says in plain words why a host gets no work, with the numbers behind it as far as load has them. rules are those of the work, or none.
func PlacementReasonText(reason string, load *HostLoad, rules HostRules) string {
	var l HostLoad
	if load != nil {
		l = *load
	}
	caps := l.Caps
	switch reason {
	case PlacementLabels:
		_, detail := rules.Mismatch(caps.Labels, caps.Taints)
		return "lacks the label " + detail
	case PlacementTaint:
		_, detail := rules.Mismatch(caps.Labels, caps.Taints)
		return "has the taint " + detail + ", which the work does not tolerate"
	case PlacementConstraint:
		return "excluded by the task locality constraint"
	case PlacementOff:
		return "takes no automatic work (placement.disabled)"
	case PlacementControlOnly:
		return "is a control host and takes no placed work (placement.role)"
	case PlacementDraining:
		return "its daemon is being replaced"
	case PlacementSessions:
		var buf [48]byte
		b := append(buf[:0], "runs "...)
		b = strconv.AppendInt(b, int64(caps.MaxSessions), 10)
		b = append(b, " sessions, its cap"...)
		return string(b)
	case PlacementCPU:
		return overCap("CPU", l.CPUPercent, caps.MaxCPUPercent)
	case PlacementMemory:
		return overCap("memory", l.MemoryPercent, caps.MaxMemoryPercent)
	case PlacementDisk:
		if l.DiskFree == nil {
			return "too little disk space is free"
		}
		var buf [80]byte
		b := strconv.AppendUint(buf[:0], *l.DiskFree>>30, 10)
		b = append(b, " GB of disk space is free, and "...)
		b = strconv.AppendInt(b, int64(caps.MinFreeDiskGB), 10)
		b = append(b, " GB must stay free"...)
		return string(b)
	case PlacementNoSlot:
		return appendSlotShortage("has no free slot", &l)
	case PlacementOffline:
		return "offline"
	case PlacementOutdated:
		return "its daemon is too old; update it"
	case PlacementNoProject:
		return "does not have the project"
	case PlacementNoRepoAccess:
		return "cannot access the repository needed by the work"
	case PlacementNoTools:
		return "is missing a tool required by the work"
	case PlacementNoKubeconfig:
		return "has no kubeconfig for the work"
	case PlacementNoGit:
		return "git is not installed, so it cannot get a project"
	case PlacementNoProvider:
		return "the agent this work needs is not ready there; install it or sign in"
	case PlacementNoAgents:
		return "no agent is ready; install one or sign in"
	case PlacementNotKnown:
		return "the computer that asks cannot reach it; ask on the control computer"
	case PlacementOtherBase:
		return "the base branch is at another commit there, for example because commits were not pushed"
	}
	return "did not answer"
}

// appendSlotShortage appends the readings that leave no room for one more session onto prefix.
func appendSlotShortage(prefix string, l *HostLoad) string {
	if l.LoadLimited() {
		var buf [96]byte
		b := append(buf[:0], prefix...)
		b = append(b, ": its load average is "...)
		b = strconv.AppendFloat(b, *l.Load1, 'f', 0, 64)
		b = append(b, " on "...)
		b = strconv.AppendInt(b, int64(l.Cores), 10)
		b = append(b, " cores"...)
		return string(b)
	}
	if l.CPUPercent == nil && l.MemoryPercent == nil && l.DiskFree == nil && l.Reserved <= 0 {
		return prefix
	}
	var buf [256]byte
	b := append(buf[:0], prefix...)
	switch l.NearCap {
	case PlacementCPU:
		b = append(b, ": its CPU is too close to its cap for new work ("...)
	case PlacementMemory:
		b = append(b, ": its memory is too close to its cap for new work ("...)
	default:
		b = append(b, ": what is left below its caps is too little for one more session ("...)
	}
	first := true
	if l.CPUPercent != nil {
		b = append(b, "CPU "...)
		b = strconv.AppendFloat(b, *l.CPUPercent, 'f', 0, 64)
		b = append(b, "% of "...)
		b = strconv.AppendInt(b, int64(l.Caps.MaxCPUPercent), 10)
		b = append(b, '%')
		if l.CPUStolenPercent != nil && *l.CPUStolenPercent >= 1 {
			b = append(b, " while its cloud or host held back "...)
			b = strconv.AppendFloat(b, *l.CPUStolenPercent, 'f', 0, 64)
			b = append(b, "% of the CPU lately"...)
		}
		first = false
	}
	if l.MemoryPercent != nil {
		if !first {
			b = append(b, ", "...)
		}
		b = append(b, "memory "...)
		b = strconv.AppendFloat(b, *l.MemoryPercent, 'f', 0, 64)
		b = append(b, "% of "...)
		b = strconv.AppendInt(b, int64(l.Caps.MaxMemoryPercent), 10)
		b = append(b, '%')
		first = false
	}
	if l.DiskFree != nil {
		if !first {
			b = append(b, ", "...)
		}
		b = strconv.AppendUint(b, *l.DiskFree>>30, 10)
		b = append(b, " GB of disk space free, of which "...)
		b = strconv.AppendInt(b, int64(l.Caps.MinFreeDiskGB), 10)
		b = append(b, " GB must stay free"...)
		first = false
	}
	if l.Reserved > 0 {
		if !first {
			b = append(b, ", "...)
		}
		b = strconv.AppendInt(b, int64(l.Reserved), 10)
		b = append(b, " about to start"...)
		first = false
	}
	if l.Starting > 0 {
		if !first {
			b = append(b, ", "...)
		}
		b = strconv.AppendInt(b, int64(l.Starting), 10)
		b = append(b, " just started"...)
	}
	b = append(b, ')')
	return string(b)
}

// overCap names a reading that reached its cap. The host stays closed until the reading is clearly below it, so it may be under the cap again.
func overCap(what string, used *float64, limit int) string {
	var buf [128]byte
	b := append(buf[:0], what...)
	if used == nil {
		b = append(b, " reached its cap of "...)
		b = strconv.AppendInt(b, int64(limit), 10)
		b = append(b, '%')
		return string(b)
	}
	b = append(b, " is "...)
	b = strconv.AppendFloat(b, *used, 'f', 0, 64)
	b = append(b, "% used and its cap is "...)
	b = strconv.AppendInt(b, int64(limit), 10)
	b = append(b, '%')
	if *used < float64(limit) {
		b = append(b, ", which it reached a moment ago"...)
	}
	return string(b)
}

// PlacementCapacity adds up what the hosts can do: the sessions that run, those that can start now, and the most that could run if every host were idle.
func PlacementCapacity(hosts []PlacementHost) (running, slots, limit int) {
	for _, h := range hosts {
		if h.Load == nil {
			continue
		}
		running += h.Load.Running + h.Load.Reserved
		if !PlacementClosed(h.Reason) {
			limit += h.Load.idleLimit()
		}
		if h.Reason == "" && h.Load.Slots != nil {
			slots += *h.Load.Slots
		}
	}
	return running, slots, limit
}
