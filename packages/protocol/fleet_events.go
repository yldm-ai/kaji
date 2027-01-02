package protocol

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Events that let whoever manages the work follow all hosts without asking: what sessions, swarms, placement, cloud nodes, agents, sign-ins and the daemons themselves do. The other events are in event_webhook.go, pull_request_events.go, rollout_events.go and control_center.go.
const (
	HookSessionCreated    = "session.created"              // a session is new on its host
	HookSessionPhase      = "session.phase"                // the session says that its work is in another phase
	HookSessionPermission = "session.permission_requested" // the session asks for a permission
	HookSessionPromptCut  = "session.prompt_cut"           // a restart of the daemon cut the prompt off that the session worked on, and nothing goes on by itself
	HookSessionArchived   = "session.archived"             // the session was archived or deleted
	HookSessionAnswered   = "session.auto_answered"        // the standing policy answered a session that only asked whether to push, to open a pull request or to go on

	HookSwarmWorkerSpawned  = "swarm.worker_spawned"  // a task of a swarm got a worker
	HookSwarmWorkerFinished = "swarm.worker_finished" // a task of a swarm ended, whichever way
	HookSwarmBudgetHit      = "swarm.budget_hit"      // a swarm used up its budget and stops

	HookPlacementQueued     = "placement.queued"     // new work waits because no host can take it now
	HookPlacementDispatched = "placement.dispatched" // a host was chosen for new work
	HookPlacementFailed     = "placement.failed"     // no host took the work, or the chosen one could not start it

	HookProviderLost  = "host.provider_lost"  // an agent that worked on a host cannot be used any more
	HookProviderReady = "host.provider_ready" // it can be used, or can be used again

	HookCloudApproved      = "cloud.approved"       // somebody accepted the price of a node, or the cloud pool ordered it within its budget
	HookCloudCreated       = "cloud.created"        // the provider made its machine
	HookCloudReady         = "cloud.ready"          // work can go there
	HookCloudStepFailed    = "cloud.step_failed"    // a step of setting the node up failed, an idle node is kept because it or its unsaved work could not be dealt with, or a node does not answer or cannot be stopped
	HookCloudDestroyed     = "cloud.destroyed"      // the machine is gone and costs nothing more
	HookCloudDestroyFailed = "cloud.destroy_failed" // the machine could not be destroyed and goes on costing money
	HookCloudPaused        = "cloud.paused"         // the machine is stopped until the budget allows it to go on
	HookCloudBudget        = "cloud.budget"         // the nodes of an account used up a part of its budget of the day, or cost more than cloud_pool.daily_alert_usd

	HookDaemonUpdateStarted = "daemon.update_started" // the daemon downloads a newer version of itself; rollout.host_rolled or rollout.host_failed says how it ends
	HookDaemonUpdateFailed  = "daemon.update_failed"  // the newer version could not be downloaded or checked
	HookDaemonConfigError   = "daemon.config_error"   // config.yaml has an error: what was changed does not apply, and the daemon does not start with it
	HookDaemonConfigFixed   = "daemon.config_fixed"   // the error is gone

	HookAuthIssued   = "auth.issued"   // a device, a client, a link or a node got a credential
	HookAuthRevoked  = "auth.revoked"  // it was taken back and works no more
	HookAuthExpiring = "auth.expiring" // a sign-in or an access ends soon
	HookAuthExpired  = "auth.expired"  // it ended, or is refused

	HookAuthReduced = "auth.reduced" // a connected host can no longer change something in a repository that it could, and still works there

	HookAuthQuotaLow  = "auth.quota_low"  // the EveryAPI token of a node has a quarter of its quota left, or a tenth, from which on placement keeps new work off the node
	HookAuthQuotaUsed = "auth.quota_used" // nothing is left, so sessions there fail until somebody raises it
)

// FleetEventTypes lists the events of this file that are not about one session.
var FleetEventTypes = []string{
	HookSwarmWorkerSpawned, HookSwarmWorkerFinished, HookSwarmBudgetHit,
	HookPlacementQueued, HookPlacementDispatched, HookPlacementFailed,
	HookProviderLost, HookProviderReady,
	HookCloudApproved, HookCloudCreated, HookCloudReady, HookCloudPaused, HookCloudStepFailed, HookCloudDestroyed, HookCloudDestroyFailed, HookCloudBudget,
	HookDaemonUpdateStarted, HookDaemonUpdateFailed, HookDaemonConfigError, HookDaemonConfigFixed,
	HookAuthIssued, HookAuthRevoked, HookAuthExpiring, HookAuthExpired, HookAuthReduced, HookAuthQuotaLow, HookAuthQuotaUsed,
}

// CloudBudgetSteps are the parts of an account's daily budget, in percent, that cloud.budget is sent for, once a day each.
var CloudBudgetSteps = []int{50, 80, 100}

// HookSwarm is the task or the swarm of an event.
type HookSwarm struct {
	SwarmID string `json:"swarmId"`
	// LeadSessionID is the session that started the swarm.
	LeadSessionID string `json:"leadSessionId,omitempty"`
	TaskID        string `json:"taskId,omitempty"`
	Title         string `json:"title,omitempty"`
	// WorkerSessionID is the worker's session, and WorkerHost the name of its host when that is another than the one that leads the swarm.
	WorkerSessionID string `json:"workerSessionId,omitempty"`
	WorkerHost      string `json:"workerHost,omitempty"`
	// Outcome is finished, failed, canceled or stopped, on swarm.worker_finished.
	Outcome SwarmEventKind `json:"outcome,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	// Budget is the limit that was reached, on swarm.budget_hit.
	Budget *TurnLimit `json:"budget,omitempty"`
}

// HookPlacement is new work for which the daemon chooses the host.
type HookPlacement struct {
	// Key is the idempotency key of the request, which for a registered task is that of the control center.
	Key      string `json:"key,omitempty"`
	Title    string `json:"title,omitempty"`
	Provider string `json:"provider,omitempty"`
	// QueuedAt is since when the work waits, and Reasons says of each host why it does not get it.
	QueuedAt *time.Time `json:"queuedAt,omitempty"`
	Reasons  []string   `json:"reasons,omitempty"`
	// ChosenHost is the name of the host that got the work, and Why the reason for it.
	ChosenHost  string                  `json:"chosenHost,omitempty"`
	Why         string                  `json:"why,omitempty"`
	Tier        *PlacementTierTelemetry `json:"tier,omitempty"`
	Jev         *PlacementJevTelemetry  `json:"jev,omitempty"`
	SessionID   string                  `json:"sessionId,omitempty"`
	WorkspaceID string                  `json:"workspaceId,omitempty"`
	Error       string                  `json:"error,omitempty"`
}

// HookProvider is an agent on a host.
type HookProvider struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Ready bool   `json:"ready"`
	// Error says why it cannot be used.
	Error string `json:"error,omitempty"`
}

// HookCloud is a cloud node, or on cloud.budget an account that has them.
type HookCloud struct {
	Provider string `json:"provider"`
	// Account is the named account at the provider; it is left out for the default one.
	Account      string `json:"account,omitempty"`
	NodeID       string `json:"nodeId,omitempty"`
	Name         string `json:"name,omitempty"`
	Region       string `json:"region,omitempty"`
	InstanceType string `json:"instanceType,omitempty"`
	// HostID is the connected host that the node is once it is ready.
	HostID string      `json:"hostId,omitempty"`
	Price  *CloudPrice `json:"price,omitempty"`
	// Step names what failed, and Fatal says that the node is destroyed because of it. Otherwise it comes up without that part.
	Step  string `json:"step,omitempty"`
	Fatal bool   `json:"fatal,omitempty"`
	Error string `json:"error,omitempty"`
	// CostUSD is what the node has cost so far, on cloud.paused, cloud.destroyed and cloud.destroy_failed, and on cloud.step_failed when an idle node is kept. It is left out when no price is known.
	CostUSD *float64 `json:"costUsd,omitempty"`
	// Salvaged is the archive on the daemon's computer with the unsaved work of a destroyed node.
	Salvaged string `json:"salvaged,omitempty"`
	// Missing is what a ready node lacks of what it was meant to have.
	Missing string `json:"missing,omitempty"`
	// Pool says that the daemon ordered the node by itself, within the budget of the cloud pool.
	Pool bool `json:"pool,omitempty"`
	// Budget is the account's, and Percent the step of CloudBudgetSteps that was crossed. Without it, cloud_pool.daily_alert_usd was.
	Budget  *CloudBudget `json:"budget,omitempty"`
	Percent int          `json:"percent,omitempty"`
}

// HookDaemon is the daemon of an event about itself.
type HookDaemon struct {
	Version string `json:"version,omitempty"`
	// NextVersion is the version it updates to.
	NextVersion string `json:"nextVersion,omitempty"`
	Error       string `json:"error,omitempty"`
}

// HookAuth is a sign-in or an access that begins or ends. It never has the credential itself.
type HookAuth struct {
	// Kind is AuthGitHub, AuthDevice, AuthNode or AuthCloud.
	Kind      string     `json:"kind"`
	ID        string     `json:"id,omitempty"`
	Name      string     `json:"name"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Error     string     `json:"error,omitempty"`
	// LimitUSD is the quota of a token and LeftUSD what is left of it, on auth.quota_low and auth.quota_used.
	LimitUSD float64  `json:"limitUsd,omitempty"`
	LeftUSD  *float64 `json:"leftUsd,omitempty"`
}

// Kinds of HookAuth.
const (
	AuthGitHub = "github" // the daemon's sign-in to GitHub
	AuthDevice = "device" // the access of a paired device, an MCP client or a link to the control pages
	AuthNode   = "node"   // a token, deploy key or other credential of a connected host or cloud node
	AuthCloud  = "cloud"  // the credentials of a cloud account
)

const (
	// MsgControlHostReq asks a daemon what goes on on its host besides its sessions. The control center asks its hosts when its own state is read.
	MsgControlHostReq  = "control.host.request"
	MsgControlHostResp = "control.host.response"
)

// HostDetails is what a daemon knows of its host besides the sessions: the state behind the fleet events.
type HostDetails struct {
	// Providers are the agents that are switched on.
	Providers []HookProvider `json:"providers"`
	// CloudNodes are the nodes that this daemon created, and CloudBudgets those of the accounts that have or had nodes today.
	CloudNodes   []CloudNode `json:"cloudNodes,omitempty"`
	CloudBudgets []HookCloud `json:"cloudBudgets,omitempty"`
	// Queue is the new work that waits for a host, the oldest first.
	Queue  []HookPlacement `json:"queue,omitempty"`
	Swarms []SwarmSummary  `json:"swarms,omitempty"`
	// Update is what the updater does; nil for a daemon that does not update itself.
	Update *AutoUpdateStatus `json:"update,omitempty"`
	// ConfigError is what is wrong with config.yaml.
	ConfigError string `json:"configError,omitempty"`
	// Auth are the sign-ins and accesses that end soon or are refused.
	Auth []HookAuth `json:"auth,omitempty"`
}

// SwarmSummary is a swarm at work.
type SwarmSummary struct {
	SwarmID       string `json:"swarmId"`
	LeadSessionID string `json:"leadSessionId"`
	Queued        int    `json:"queued"`
	Running       int    `json:"running"`
	Done          int    `json:"done"`
	// Waiting says why the next task has no worker yet.
	Waiting string      `json:"waiting,omitempty"`
	Budget  SwarmBudget `json:"budget"`
}

// HasPayload reports whether an event of FleetEventTypes says what it is about.
func (ev *HookEvent) HasPayload() bool {
	switch kind, _, _ := strings.Cut(ev.Type, "."); kind {
	case "swarm":
		return ev.Swarm != nil
	case "placement":
		return ev.Placement != nil
	case "host":
		return ev.Provider != nil
	case "cloud":
		// A daemon that predates Cloud sends cloud.budget with Budget alone.
		return ev.Cloud != nil || ev.Type == HookCloudBudget && ev.Budget != nil
	case "daemon":
		return ev.Daemon != nil
	case "auth":
		return ev.Auth != nil
	}
	return false
}

// Describe says the event in one plain line.
func (ev *HookEvent) Describe() string {
	if ev.Digest != nil {
		return oneLine(ev.describe(), maxDigestSummary)
	}
	return oneLine(ev.describe(), maxEventSummary)
}

const (
	maxEventSummary = 1000
	// maxDigestSummary has room for what dozens of sessions wait for.
	maxDigestSummary = 16000
	maxEventError    = 300
)

func (ev *HookEvent) describe() string {
	host := cmp.Or(ev.HostName, "This computer")
	switch {
	case ev.Type == HookControlTest:
		return "This is a test of the control center's webhook."
	case ev.Type == HookControlMoved:
		to := "another computer"
		if ev.Control != nil && ev.Control.Name != "" {
			to = ev.Control.Name
		}
		return fmt.Sprintf("The control moved to %s. %s was the control computer and sends no more events of the fleet here: read them with `kaji control follow` without --file, or where the webhook of %s sends them.", to, host, to)
	case ev.Backlog != nil:
		return ev.Backlog.describe()
	case ev.Digest != nil:
		return ev.Digest.describe()
	case ev.Rollout != nil:
		return ev.Rollout.Summary
	case ev.PullRequest != nil:
		return ev.describePull()
	case ev.Swarm != nil:
		return ev.Swarm.describe(ev.Type)
	case ev.Placement != nil:
		return ev.Placement.describe(ev.Type)
	case ev.GC != nil:
		return fmt.Sprintf("%s freed %.1f GB of disk space and has %.1f GB free.", host, float64(ev.GC.FreedBytes)/1e9, float64(ev.GC.DiskFree)/1e9)
	case ev.Cleanup != nil:
		return ev.Cleanup.describe(host)
	case ev.Provider != nil:
		name := cmp.Or(ev.Provider.Name, ev.Provider.ID)
		if ev.Provider.Ready {
			return fmt.Sprintf("%s: %s can be used now.", host, name)
		}
		return fmt.Sprintf("%s: %s cannot be used any more.%s", host, name, because(ev.Provider.Error))
	case ev.Cloud != nil:
		return ev.Cloud.describe(ev.Type)
	case ev.Budget != nil:
		return fmt.Sprintf("%s: its cloud nodes cost %.2f of %.2f USD today.", host, ev.Budget.SpentUSD, ev.Budget.DailyUSD)
	case ev.Daemon != nil:
		return ev.Daemon.describe(ev.Type, host)
	case ev.Auth != nil:
		return ev.Auth.describe(ev.Type, ev.Time, host)
	case ev.Brain != nil:
		return "The brain leaves this to you: " + oneLine(ev.Brain.Subject, 200) + "." + because(ev.Brain.Why)
	case ev.Session != nil:
		return ev.describeSession()
	}
	switch ev.Type {
	case HookHostOffline:
		return host + " is offline." + because(ev.Error)
	case HookHostOnline:
		return host + " is online again."
	case HookHostPressure:
		return host + " " + ev.Host.describe()
	}
	return ev.Type
}

func (h *HookHost) describe() string {
	if h == nil || h.Level == PressureNone {
		return "is no longer short of anything."
	}
	short, free := "resources", ""
	if h.Pressure != nil {
		short = h.Pressure.Kind
	}
	if d, ok := h.Machine.LowestDiskFree(); ok && short == PressureDisk {
		free = fmt.Sprintf(": %.1f of %.0f GB are free", float64(d.Free)/1e9, float64(d.Total)/1e9)
		if len(h.DiskUse) > 0 {
			free += "; the most is in " + h.DiskUse[0].describe()
		}
	}
	if h.Level == PressureSevere {
		return "is very short of " + short + free + "."
	}
	return "is getting short of " + short + free + "."
}

func (u HookDiskUse) describe() string {
	size := fmt.Sprintf("%.1f GB", float64(u.Bytes)/1e9)
	if u.Partial {
		size = "over " + size
	}
	if u.Title != "" {
		return fmt.Sprintf("%s (%s, %q)", u.Path, size, oneLine(u.Title, 80))
	}
	return fmt.Sprintf("%s (%s)", u.Path, size)
}

func (c *HookCleanup) describe(host string) string {
	what := fmt.Sprintf("%s: the worktree of %q, whose pull request is merged,", host, cmp.Or(oneLine(c.Title, 80), c.Branch, c.WorkspaceID))
	switch c.Outcome {
	case CleanupRemoved:
		return what + " was removed."
	case CleanupKept:
		return what + " stays." + because(c.Why)
	}
	return what + " could not be removed." + because(c.Why)
}

func (ev *HookEvent) describeSession() string {
	s := ev.Session
	who := fmt.Sprintf("%q", cmp.Or(oneLine(s.Title, 80), s.ID))
	if s.Title != "" {
		who += " (" + s.ID + ")"
	}
	if ev.HostName != "" {
		who += " on " + ev.HostName
	}
	needs := ""
	for _, n := range ev.Needs {
		needs += fmt.Sprintf(" It needs %s, asked %s ago: %s.", needWords(n.Kind), PlainAge(time.Duration(n.AgeSeconds)*time.Second), strings.TrimRight(oneLine(n.Text, maxEventError), "."))
		if n.Code != "" && !strings.Contains(oneLine(n.Text, maxEventError), n.Code) {
			needs += " The code to confirm is " + n.Code + "."
		}
	}
	switch ev.Type {
	case HookSessionCreated:
		out := who + " was created with " + s.Provider
		if s.Repository != "" {
			out += " for " + s.Repository
		}
		return out + "."
	case HookSessionStarted:
		return who + " started a turn."
	case HookSessionFinished:
		out := who + " finished a turn"
		if ev.Turn != nil && ev.Turn.Outcome == HookTurnCanceled {
			out = who + " was stopped"
		}
		if ev.Turn != nil && ev.Turn.Continues {
			out += " and goes on"
		}
		return out + "."
	case HookSessionFailed:
		why := ev.Error
		if ev.Turn != nil {
			why = cmp.Or(ev.Turn.Error, why)
		}
		return who + " failed." + because(why)
	case HookSessionIdle:
		out := who + " is done and has nothing left to do."
		if r := ev.Result; r != nil {
			if text := strings.TrimRight(oneLine(r.Summary, maxEventError), "."); text != "" {
				out += " Result: " + text + "."
			}
			if len(r.PullRequests) > 0 {
				out += " Pull request: " + strings.Join(r.PullRequests, ", ") + " ."
			}
		}
		return out
	case HookSessionPromptCut:
		out := who + ": a restart of the daemon cut its prompt off."
		if ev.Cut != nil && ev.Cut.Queued > 0 {
			out += " Behind it wait " + plural(ev.Cut.Queued, "prompt") + "."
		}
		return out + " It goes on when somebody writes to it."
	case HookSessionArchived:
		return who + " was archived."
	case HookSessionPhase:
		out := who + " is now in the phase " + phaseWord(ev.Progress)
		if ev.PreviousPhase != "" {
			out += ", before " + ev.PreviousPhase
		}
		return out + ev.progressWords() + "."
	case HookSessionProgress:
		return who + " reports: " + phaseWord(ev.Progress) + ev.progressWords() + "."
	case HookSessionPermission:
		return who + " asks for a permission." + needs
	case HookSessionAnswered:
		asked := ""
		for _, n := range ev.Needs {
			asked += fmt.Sprintf(" It asked: %q.", oneLine(n.Text, maxEventError))
		}
		return who + " was told to go on by the standing policy." + asked
	case HookSessionQuestion:
		if ev.State == HookStateWaitingInput {
			return who + " stopped and goes on only when somebody says so."
		}
		if ev.State == HookStateBlocked {
			return who + " is blocked and goes on when somebody writes to it." + needs
		}
		return who + " waits for an answer." + needs
	case HookSessionResolved:
		out := who + " no longer waits for an answer"
		if ev.NeedsInputSince != nil {
			out += ", after " + PlainAge(ev.Time.Sub(*ev.NeedsInputSince))
		}
		out += "; it is " + strings.ToLower(cmp.Or(plainStates[ev.State], ev.State)) + "."
		for _, n := range ev.Needs {
			out += fmt.Sprintf(" It asked: %q.", oneLine(n.Text, maxEventError))
		}
		return out
	case HookSessionStuck:
		out := who + " is stuck."
		if ev.Stuck != nil {
			out += " " + ev.Stuck.Text
		}
		return out + needs
	}
	state := strings.ToLower(cmp.Or(plainStates[ev.State], ev.State))
	switch ev.State {
	case HookStateDone:
		state = "done"
	case HookStateArchived:
		return who + " was archived."
	}
	return who + ": " + cmp.Or(state, ev.Type) + "." + because(ev.Error) + needs
}

func phaseWord(p *SessionProgress) string {
	if p == nil || p.Phase == "" {
		return "working"
	}
	return p.Phase
}

// progressWords is how far the session is and what it does, with what goes before it.
func (ev *HookEvent) progressWords() string {
	activity, percent, step, steps := ev.Progress.Now()
	r := ControlSessionReport{Percent: percent, Step: step, Steps: steps}
	out := ""
	if how := r.ProgressText(); how != "" {
		out += ", " + how
	}
	if activity != "" {
		out += ": " + strings.TrimRight(activity, ".")
	}
	return out
}

func (ev *HookEvent) describePull() string {
	p := ev.PullRequest
	what := "The pull request " + p.Label()
	if p.Title != "" {
		what += fmt.Sprintf(" (%s)", oneLine(p.Title, 100))
	}
	switch ev.Type {
	case HookPROpened:
		what += " is open."
	case HookPRMerged:
		what += " is merged."
	case HookPRClosed:
		what += " was closed without being merged."
	case HookPRReviewRequested:
		what += " waits for a review by " + cmp.Or(strings.Join(p.Reviewers, ", "), "somebody") + "."
	case HookPRChecksFailed:
		var names []string
		for _, c := range p.FailedChecks {
			names = append(names, c.Name)
		}
		what += " has failed checks: " + cmp.Or(strings.Join(names, ", "), "not known which") + "."
	case HookPRChecksPassed:
		what += " passed all checks."
	case HookPRConflict:
		what += " conflicts with " + cmp.Or(p.BaseBranch, "its base branch") + "."
	case HookPRConflictSolved:
		what += " no longer conflicts with " + cmp.Or(p.BaseBranch, "its base branch") + "."
	case HookPRReady:
		what += " is no longer a draft and is ready for review."
	case HookPRReviewComment:
		what += describeComments(p.Comments)
	case HookPRBehind:
		what += fmt.Sprintf(" is behind %s by %s.", cmp.Or(p.BaseBranch, "its base branch"), plural(p.BehindBy, "commit"))
	}
	if ev.Session != nil {
		what += fmt.Sprintf(" It belongs to %q", cmp.Or(oneLine(ev.Session.Title, 80), ev.Session.ID))
		if ev.HostName != "" {
			what += " on " + ev.HostName
		}
		what += "."
	}
	return what
}

func describeComments(list []HookReviewComment) string {
	if len(list) == 0 {
		return " has a new review comment."
	}
	// A review says more than the comments that came with it.
	c := list[0]
	for _, o := range list {
		if o.Verdict != "" && (c.Verdict == "" || o.Verdict != "commented") {
			c = o
		}
	}
	out := " has a comment by "
	switch c.Verdict {
	case "approved":
		out = " was approved by "
	case "changes_requested":
		out = " needs changes, says "
	case "commented":
		out = " was reviewed by "
	}
	out += c.Author
	if c.Path != "" {
		out += " on " + c.Path
	}
	if c.Text != "" {
		out += fmt.Sprintf(": %q", c.Text)
	}
	out += "."
	if n := len(list) - 1; n > 0 {
		out += fmt.Sprintf(" There %s more.", map[bool]string{true: "is 1", false: fmt.Sprintf("are %d", n)}[n == 1])
	}
	return out
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func (s *HookSwarm) describe(eventType string) string {
	task := fmt.Sprintf("The swarm task %q", cmp.Or(oneLine(s.Title, 80), s.TaskID))
	switch eventType {
	case HookSwarmWorkerSpawned:
		out := task + " got a worker"
		if s.WorkerSessionID != "" {
			out += ", " + s.WorkerSessionID
		}
		if s.WorkerHost != "" {
			out += ", on " + s.WorkerHost
		}
		return out + "."
	case HookSwarmBudgetHit:
		return "The swarm " + s.SwarmID + " used up its budget, so its workers stop." + because(s.Detail)
	}
	out := task + " " + string(s.Outcome) + "."
	switch s.Outcome {
	case SwarmTaskFinished:
		return out
	case SwarmTaskCanceled, SwarmTaskStopped:
		out = task + " was " + string(s.Outcome) + "."
	}
	return out + because(s.Detail)
}

func (p *HookPlacement) describe(eventType string) string {
	what := "New work"
	if name := cmp.Or(oneLine(p.Title, 80), p.Key); name != "" {
		what = fmt.Sprintf("The work %q", name)
	}
	switch eventType {
	case HookPlacementQueued:
		return what + " waits for a host. " + strings.Join(p.Reasons, "; ") + "."
	case HookPlacementDispatched:
		return what + " went to " + p.ChosenHost + "." + because(p.Why)
	}
	if p.ChosenHost != "" {
		return what + " could not be started on " + p.ChosenHost + "." + because(p.Error)
	}
	return what + " got no host." + because(p.Error)
}

// Ref names the account; see CloudAccountRef.
func (c *HookCloud) Ref() string { return CloudAccountRef(c.Provider, c.Account) }

func (c *HookCloud) describe(eventType string) string {
	node := fmt.Sprintf("The cloud node %s at %s", cmp.Or(c.Name, c.NodeID), c.Ref())
	switch eventType {
	case HookCloudApproved:
		how := "was approved"
		if c.Pool {
			how = "was ordered by the cloud pool"
		}
		out := fmt.Sprintf("%s %s: %s in %s", node, how, c.InstanceType, c.Region)
		if c.Price != nil && c.Price.Known {
			return fmt.Sprintf("%s for %.4g %s per hour.", out, c.Price.Hourly, c.Price.Currency)
		}
		return out + ", at a price that is not known."
	case HookCloudCreated:
		return node + " has its machine and is being set up."
	case HookCloudReady:
		out := node + " is ready for work."
		if c.Missing != "" {
			out += " It lacks something: " + c.Missing
		}
		return out
	case HookCloudPaused:
		return node + " is stopped, because the budget of today is used up. It keeps its disk and goes on when the budget allows." + c.cost()
	case HookCloudStepFailed:
		out := fmt.Sprintf("%s: the step %q failed", node, c.Step)
		if c.Fatal {
			out += ", so the machine is destroyed"
		} else {
			out += "; the node is kept"
		}
		return out + "." + c.cost() + because(c.Error)
	case HookCloudDestroyed:
		out := node + " is destroyed and costs nothing more." + c.cost()
		if c.Salvaged != "" {
			out += " Its unsaved work is in " + c.Salvaged + "."
		}
		return out + because(c.Error)
	case HookCloudDestroyFailed:
		return node + " could not be destroyed and may go on costing money." + c.cost() + because(c.Error)
	}
	if c.Budget == nil {
		return "The cloud nodes at " + c.Ref() + " used a part of their budget."
	}
	if c.Percent == 0 {
		return fmt.Sprintf("The cloud nodes at %s cost more than the daily alert allows: %.2f of %.2f USD today.", c.Ref(), c.Budget.SpentUSD, c.Budget.DailyUSD)
	}
	return fmt.Sprintf("The cloud nodes at %s have used %d%% of the budget of today: %.2f of %.2f USD.", c.Ref(), c.Percent, c.Budget.SpentUSD, c.Budget.DailyUSD)
}

func (c *HookCloud) cost() string {
	if c.CostUSD == nil {
		return ""
	}
	return fmt.Sprintf(" It has cost %.2f USD.", *c.CostUSD)
}

func (d *HookDaemon) describe(eventType, host string) string {
	switch eventType {
	case HookDaemonUpdateStarted:
		return fmt.Sprintf("%s updates Kaji from %s to %s.", host, d.Version, d.NextVersion)
	case HookDaemonUpdateFailed:
		return fmt.Sprintf("%s could not get Kaji %s and still runs %s.%s", host, d.NextVersion, d.Version, because(d.Error))
	case HookDaemonConfigError:
		return host + " has an error in its config.yaml. What was changed does not apply, and the daemon will not start with it." + because(d.Error)
	}
	return host + " has a config.yaml without errors again."
}

func (a *HookAuth) describe(eventType string, now time.Time, host string) string {
	switch eventType {
	case HookAuthIssued:
		out := fmt.Sprintf("%s: %s was issued", host, a.Name)
		if a.ExpiresAt != nil {
			out += " and ends on " + a.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")
		}
		return out + "."
	case HookAuthRevoked:
		return fmt.Sprintf("%s: %s was revoked and works no more.", host, a.Name)
	case HookAuthReduced:
		return fmt.Sprintf("%s: %s may do less than before, so what sessions there push or comment can be refused.%s", host, a.Name, because(a.Error))
	}
	switch {
	case eventType == HookAuthQuotaLow && a.LeftUSD != nil:
		out := fmt.Sprintf("%s: %s has %.2f of its %s USD left.", host, a.Name, *a.LeftUSD, FormatUSD(a.LimitUSD))
		if NodeQuotaWorse(NodeQuotaLow, NodeQuotaOf(*a.LeftUSD, a.LimitUSD)) {
			out += " The computer gets no new work."
		}
		return out
	case eventType == HookAuthQuotaUsed && a.LimitUSD <= 0:
		// Kaji set no limit, so somebody did in the account.
		return fmt.Sprintf("%s: %s has spent the quota it was given in the EveryAPI account. Sessions there fail and the computer gets no new work until you raise it there.", host, a.Name)
	case eventType == HookAuthQuotaUsed:
		return fmt.Sprintf("%s: %s has spent its %s USD. Sessions there fail and the computer gets no new work until you raise the quota in the EveryAPI account.", host, a.Name, FormatUSD(a.LimitUSD))
	}
	if eventType == HookAuthExpiring && a.ExpiresAt != nil {
		return fmt.Sprintf("%s: %s ends in %s.", host, a.Name, PlainAge(max(0, a.ExpiresAt.Sub(now))))
	}
	return fmt.Sprintf("%s: %s has ended or is refused.%s", host, a.Name, because(a.Error))
}

func (d *ControlDigest) describe() string {
	counts := map[string]int{}
	online := 0
	for _, h := range d.Hosts {
		if h.Online {
			online++
		}
		for state, n := range h.Sessions {
			counts[state] += n
		}
	}
	out := fmt.Sprintf("%d of %d hosts are online, %d sessions work, %d wait for an answer, %d are blocked, %d failed.", online, len(d.Hosts), counts[HookStateRunning]+counts[HookStateWaiting], len(d.NeedsInput), len(d.Blocked), counts[HookStateFailed])
	if in := d.Inbox; in != nil {
		out += fmt.Sprintf(" The inbox of the control page has %d: %d of those that wait for an answer and %d for other reasons.", in.Total, in.NeedsInput, in.Total-in.NeedsInput)
	}
	if l := d.TaskLedger; l != nil && l.Total > 0 {
		out += fmt.Sprintf(" %d of %d tasks in the task ledger have not ended.", l.Open(), l.Total)
		if l.Board != nil {
			out += l.Board.describe()
		}
	}
	return out + waits(d.NeedsInput, "has waited") + waits(d.Blocked, "has been blocked for") + d.failures()
}

// waits says what each session of list needs, the one that has waited longest first.
func waits(list []ControlNeedsInput, verb string) string {
	all := slices.Clone(list)
	slices.SortStableFunc(all, func(a, b ControlNeedsInput) int { return a.Since.Compare(b.Since) })
	out := ""
	for _, w := range all {
		who := fmt.Sprintf("%q", cmp.Or(oneLine(w.Session.Title, 60), w.Session.ID))
		if w.Session.Title != "" {
			who += " (" + w.Session.ID + ")"
		}
		if w.HostName != "" {
			who += " on " + w.HostName
		}
		out += fmt.Sprintf(" %s %s %s: %s.", who, verb, PlainAge(time.Duration(w.AgeSeconds)*time.Second), strings.TrimRight(oneLine(w.WaitsFor(), maxEventError), "."))
	}
	return out
}

// WaitsFor is everything the session waits for in one line, each with what kind of answer it takes.
func (w ControlNeedsInput) WaitsFor() string {
	if len(w.Needs) == 0 {
		return "its computer does not tell what for; update Kaji there"
	}
	out := make([]string, len(w.Needs))
	for i, n := range w.Needs {
		out[i] = needWords(n.Kind) + ": " + n.Text
	}
	return strings.Join(out, "; ")
}

// maxDigestFailures is how many failed sessions the summary of a digest names.
const maxDigestFailures = 3

// failures says which sessions failed and why, the last ones first.
func (d *ControlDigest) failures() string {
	var failed []*ControlSessionReport
	for i := range d.Sessions {
		if r := &d.Sessions[i]; r.State == HookStateFailed && r.Error != "" {
			failed = append(failed, r)
		}
	}
	at := func(r *ControlSessionReport) time.Time {
		if t := cmp.Or(r.UpdatedAt, r.ProgressAt); t != nil {
			return *t
		}
		return time.Time{}
	}
	slices.SortStableFunc(failed, func(a, b *ControlSessionReport) int { return at(b).Compare(at(a)) })
	out := ""
	for _, r := range failed[:min(len(failed), maxDigestFailures)] {
		who := fmt.Sprintf("%q", cmp.Or(oneLine(r.Title, 60), r.SessionID))
		if r.HostName != "" {
			who += " on " + r.HostName
		}
		out += fmt.Sprintf(" %s failed: %s.", who, strings.TrimRight(oneLine(r.Error, 220), "."))
	}
	return out
}

// AllNeeds is everything that the session waits for, the oldest first: its open requests, and what it said that it needs.
func (s ControlSession) AllNeeds() []ControlNeed {
	nReq := len(s.Requests)
	nProg := 0
	if s.Progress != nil {
		nProg = len(s.Progress.Needs)
	}
	if nReq == 0 && nProg == 0 {
		return nil
	}
	out := make([]ControlNeed, 0, nReq+nProg)
	out = append(out, s.Requests...)
	if nProg > 0 {
		for _, n := range s.Progress.Needs {
			out = append(out, ControlNeed{SessionNeed: n})
		}
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b ControlNeed) int { return a.Since.Compare(b.Since) })
	}
	return out
}

// WithAges returns needs with the age that each has at now.
func WithAges(needs []ControlNeed, now time.Time) []ControlNeed {
	if len(needs) == 0 {
		return slices.Clone(needs)
	}
	out := slices.Clone(needs)
	for i := range out {
		out[i].AgeSeconds = ageSecondsVal(now, out[i].Since)
	}
	return out
}
