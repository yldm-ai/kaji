package protocol

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Events of a rollout: how a merge gets from the branch to every host. `kaji rollout` reports what it does, a daemon that its own update failed, and the control center which version its hosts run, whichever way they got it.
const (
	HookRolloutBuildStarted = "rollout.build_started" // the build of a commit started
	HookRolloutBuildFailed  = "rollout.build_failed"  // it failed, so no host gets the commit
	HookReleasePublished    = "release.published"     // a version is out as an official release, to which daemons update themselves
	HookRolloutHostRolled   = "rollout.host_rolled"   // a host runs another version
	HookRolloutHostFailed   = "rollout.host_failed"   // a host could not update itself, or went back to the version before
	HookRolloutWaiting      = "rollout.waiting"       // the rollout did what it could; some hosts are busy or out of reach and get the version later
	HookRolloutDone         = "rollout.done"          // every host that takes the version has it
	HookRolloutFailed       = "rollout.failed"        // a host failed, so the rest do not get the version
)

// RolloutEventTypes lists the events of a rollout.
var RolloutEventTypes = []string{HookRolloutBuildStarted, HookRolloutBuildFailed, HookReleasePublished, HookRolloutHostRolled, HookRolloutHostFailed, HookRolloutWaiting, HookRolloutDone, HookRolloutFailed}

// States of a RolloutHost.
const (
	RolloutHostLive    = "live"    // runs the version, or one that is known to include its commits
	RolloutHostWaiting = "waiting" // busy or out of reach; gets it later
	RolloutHostBehind  = "behind"  // runs a version without these commits
	RolloutHostSkipped = "skipped" // takes no builds from this rollout, which Reason explains
	RolloutHostFailed  = "failed"  // the version does not work there
	RolloutHostUnknown = "unknown" // it is not known what its version includes
)

// HookRollout says how far a commit is on its way to the hosts.
type HookRollout struct {
	// Summary says the event in plain sentences.
	Summary string `json:"summary"`
	// Repository is the GitHub repository as owner/name; empty for one elsewhere.
	Repository string `json:"repository,omitempty"`
	Commit     string `json:"commit,omitempty"`
	Version    string `json:"version,omitempty"`
	// URL is the page of the release.
	URL string `json:"url,omitempty"`
	// PullRequests are those the commit brings: merged since the last rollout that reached every host, or, for a host that changed its version by itself, since the version it had. Commits counts all commits, also those without a pull request.
	PullRequests []RolloutPullRequest `json:"pullRequests,omitempty"`
	Commits      int                  `json:"commits,omitempty"`
	// LostPullRequests are those that the version before had and this one has not, although its number may be higher.
	LostPullRequests []RolloutPullRequest `json:"lostPullRequests,omitempty"`
	// Host is the host that the event is about.
	Host *RolloutHost `json:"host,omitempty"`
	// Hosts are all hosts as far as the sender knows them, and LiveEverywhere says that the commit is live on each of them.
	Hosts          []RolloutHost `json:"hosts,omitempty"`
	LiveEverywhere bool          `json:"liveEverywhere"`
	// Error says why something failed, or what the rollout waits for.
	Error      string     `json:"error,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Nodes are what `kaji rollout` did on each of its nodes, in that order. Only the end of a rollout has them; Hosts says more about where the version is live.
	Nodes []HookRolloutNode `json:"nodes,omitempty"`
	// Client identifies a client rollout (for example "ios") rather than a server daemon rollout.
	Client string `json:"client,omitempty"`
	// BuildNumber is the monotonic store build number of a client rollout.
	BuildNumber int `json:"buildNumber,omitempty"`
	// ProcessingState is the App Store Connect build processing state (for example "VALID").
	ProcessingState string `json:"processingState,omitempty"`
	// TestFlightState is the TestFlight distribution state (for example "IN_BETA_TESTING").
	TestFlightState string `json:"testFlightState,omitempty"`
	// DryRun reports that the rollout stopped after its gates without building or uploading a store package.
	DryRun bool `json:"dryRun,omitempty"`
}

// RolloutPullRequest is a merged pull request.
type RolloutPullRequest struct {
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
}

// RolloutHost is a host in a rollout.
type RolloutHost struct {
	ServerID string `json:"serverId,omitempty"`
	Name     string `json:"name"`
	// State is a RolloutHost constant.
	State string `json:"state"`
	// Version runs now, if known, and PreviousVersion ran before.
	Version         string `json:"version,omitempty"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	// RolledBack says that the host runs the version before again.
	RolledBack bool   `json:"rolledBack,omitempty"`
	Offline    bool   `json:"offline,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// RolloutReached reports whether the version is live on every one of hosts.
func RolloutReached(hosts []RolloutHost) bool {
	return len(hosts) > 0 && !slices.ContainsFunc(hosts, func(h RolloutHost) bool { return h.State != RolloutHostLive })
}

// Describe sets LiveEverywhere and Summary for an event of type eventType.
func (r *HookRollout) Describe(eventType string) {
	if r.Client != "" {
		r.LiveEverywhere = false
		r.Summary = r.describeClient(eventType)
		return
	}
	r.LiveEverywhere = RolloutReached(r.Hosts)
	what := r.what()
	host := RolloutHost{Name: "A host"}
	if r.Host != nil {
		host = *r.Host
	}
	var s string
	switch eventType {
	case HookRolloutBuildStarted:
		s = "Building " + what + with(r.PullRequests) + "."
	case HookRolloutBuildFailed:
		s = "The build of " + what + " failed, so no host gets it" + with(r.PullRequests) + "." + because(r.Error)
	case HookReleasePublished:
		s = what + " is published as a release" + with(r.PullRequests) + "."
		if len(r.LostPullRequests) > 0 {
			s += " It does not have " + names(r.LostPullRequests) + ", which the release before has."
		}
		s += r.reach()
	case HookRolloutHostRolled:
		s = host.Name + " runs " + cmp.Or(host.Version, what)
		if host.PreviousVersion != "" {
			s += ", before " + host.PreviousVersion
		}
		s += with(r.PullRequests) + "."
		if len(r.LostPullRequests) > 0 {
			s += " It no longer has " + names(r.LostPullRequests) + ": the version is built from an older commit."
		}
		s += r.reach()
	case HookRolloutHostFailed:
		s = host.Name + " could not take " + what
		switch {
		case host.RolledBack:
			s = host.Name + " went back from " + what + " to " + cmp.Or(host.Version, "the version before")
		case host.Version != "":
			s += " and still runs " + host.Version
		}
		s += "." + because(cmp.Or(r.Error, host.Reason)) + r.reach()
	case HookRolloutWaiting:
		s = what + with(r.PullRequests) + " waits." + because(r.Error) + r.reach()
	case HookRolloutDone:
		s = "The rollout of " + what + with(r.PullRequests) + " is done." + r.reach()
	case HookRolloutFailed:
		s = "The rollout of " + what + with(r.PullRequests) + " stopped"
		if r.Host != nil {
			s += " at " + host.Name
			if host.RolledBack {
				s += ", which went back to " + cmp.Or(host.Version, "the version before")
			}
		}
		s += "." + because(r.Error) + r.reach()
	}
	r.Summary = s
}

// what names the version, or the commit before it has one.
func (r *HookRollout) what() string {
	switch {
	case r.Version != "":
		return r.Version
	case r.Commit != "":
		return r.Commit[:min(len(r.Commit), 8)]
	}
	return "the newest commit"
}

func (r *HookRollout) describeClient(eventType string) string {
	label := r.Client + " client"
	switch strings.ToLower(r.Client) {
	case "ios":
		label = "iOS phone client"
	case "desktop":
		label = "desktop app"
	case "studio", "muse", "ops":
		label = "Kaji " + strings.ToUpper(r.Client[:1]) + strings.ToLower(r.Client[1:])
	}
	what := r.what()
	if r.BuildNumber > 0 && !strings.Contains(what, fmt.Sprintf("(%d)", r.BuildNumber)) {
		if r.Version != "" {
			what = fmt.Sprintf("%s (%d)", r.Version, r.BuildNumber)
		} else {
			what = fmt.Sprintf("build %d", r.BuildNumber)
		}
	}
	var states []string
	if r.ProcessingState != "" {
		states = append(states, r.ProcessingState)
	}
	if r.TestFlightState != "" {
		states = append(states, r.TestFlightState)
	}
	stateSuffix := ""
	if len(states) > 0 {
		stateSuffix = " (" + strings.Join(states, ", ") + ")"
	}
	switch eventType {
	case HookRolloutBuildStarted:
		if r.DryRun {
			return "Checking " + label + " " + what + with(r.PullRequests) + " (dry run)."
		}
		return "Building " + label + " " + what + with(r.PullRequests) + "."
	case HookRolloutBuildFailed:
		return "The " + label + " rollout of " + what + " stopped before upload" + with(r.PullRequests) + "." + because(r.Error)
	case HookReleasePublished, HookRolloutDone:
		if r.DryRun {
			return "Dry run passed for " + label + " " + what + with(r.PullRequests) + "; upload skipped."
		}
		if len(states) > 0 {
			return label + " " + what + " is on TestFlight" + stateSuffix + with(r.PullRequests) + "."
		}
		return "The " + label + " rollout of " + what + with(r.PullRequests) + " is done."
	case HookRolloutWaiting:
		return label + " " + what + with(r.PullRequests) + " waits." + because(r.Error)
	case HookRolloutFailed:
		return "The " + label + " rollout of " + what + with(r.PullRequests) + " failed" + stateSuffix + "." + because(r.Error)
	default:
		return label + " " + what + stateSuffix + with(r.PullRequests) + "." + because(r.Error)
	}
}

// reach says on how many hosts the version is live, and what is with the others.
func (r *HookRollout) reach() string {
	if len(r.Hosts) == 0 {
		return ""
	}
	if r.LiveEverywhere {
		if len(r.Hosts) == 1 {
			return " It is live on the only host."
		}
		return fmt.Sprintf(" It is live on all %d hosts.", len(r.Hosts))
	}
	live, rest := 0, []string{}
	for _, h := range r.Hosts {
		if h.State == RolloutHostLive {
			live++
			continue
		}
		text := h.Name + " is " + h.State
		if h.State == RolloutHostUnknown {
			text = "it is not known for " + h.Name
		}
		var more []string
		if h.Version != "" {
			more = append(more, "runs "+h.Version)
		}
		if h.Reason != "" {
			more = append(more, oneLine(h.Reason, 160))
		}
		if len(more) > 0 {
			text += " (" + strings.Join(more, "; ") + ")"
		}
		rest = append(rest, text)
	}
	return fmt.Sprintf(" It is live on %d of %d hosts: %s.", live, len(r.Hosts), strings.Join(rest, ", "))
}

func because(reason string) string {
	if reason == "" {
		return ""
	}
	return " Reason: " + strings.TrimRight(oneLine(reason, 300), ".") + "."
}

func with(pulls []RolloutPullRequest) string {
	if len(pulls) == 0 {
		return ""
	}
	return " with " + names(pulls)
}

// names lists the numbers of pulls, the first ten of them.
func names(pulls []RolloutPullRequest) string {
	var out []string
	for _, p := range pulls[:min(len(pulls), 10)] {
		out = append(out, fmt.Sprintf("#%d", p.Number))
	}
	if n := len(pulls) - len(out); n > 0 {
		out = append(out, fmt.Sprintf("%d more", n))
	}
	return strings.Join(out, ", ")
}
