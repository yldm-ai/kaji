//go:build !js && !ios && !android

package rollout

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// The release channels. There are no others: a version is out as a canary until it was accepted on a new cloud host, and as a release from then on. At GitHub a canary is a prerelease, which no updater, installer or website takes, and the promotion changes that mark and no file.
const (
	ChannelCanary  = "canary"
	ChannelRelease = "release"
)

// The checks of an Acceptance, in their order.
const (
	CheckHost      = "cloud host"
	CheckInstall   = "install"
	CheckOnline    = "hosts online"
	CheckProviders = "providers"
	CheckModes     = "modes"
	CheckSession   = "session"
	CheckHook      = "hook"
)

// AcceptanceChecks are the checks that all have to pass before a canary becomes a release.
//
// A check looks only at what the canary does on the new node, never at code of the control computer. That still runs the release before, so a defect there would fail every canary, also the one that repairs it.
var AcceptanceChecks = []string{CheckHost, CheckInstall, CheckOnline, CheckProviders, CheckModes, CheckSession, CheckHook}

// recordedAgents are asked before and after the update, each in a session that lives through it. What comes of it is in Acceptance.Recorded, which decides nothing. To require one, have it added to the Checks and its name to AcceptanceChecks.
// Note: see .agents/notes/implemented/process/2026-12-30-two-release-channels.md.
var recordedAgents = []string{protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID}

// Check is the result of one check, with what was seen.
type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	// Skipped says that nothing could be learned about the canary.
	Skipped bool      `json:"skipped,omitempty"`
	Detail  string    `json:"detail,omitempty"`
	At      time.Time `json:"at"`
}

// Acceptance is how a canary did on a cloud host that was created for it.
type Acceptance struct {
	Version string `json:"version"`
	// Node is the ID of the cloud node, and Host its name.
	Node      string    `json:"node,omitempty"`
	Host      string    `json:"host,omitempty"`
	StartedAt time.Time `json:"startedAt"`
	Checks    []Check   `json:"checks,omitempty"`
	// Recorded are results that do not count, one for each of recordedAgents. They are there once every check passed.
	Recorded []Check `json:"recorded,omitempty"`
}

// Lines says each result in a line, in the order in which they came.
func (a *Acceptance) Lines() []string {
	var out []string
	for _, c := range a.Checks {
		out = append(out, c.String())
	}
	for _, c := range a.Recorded {
		out = append(out, "recorded, not required: "+c.String())
	}
	return out
}

// Accepts reports whether every check passed for version. One that is missing did not.
func (a *Acceptance) Accepts(version string) bool {
	return a != nil && a.Version == version && !slices.ContainsFunc(AcceptanceChecks, func(name string) bool {
		return !slices.ContainsFunc(a.Checks, func(c Check) bool { return c.Name == name && c.Passed })
	})
}

// hostMissing reports whether there was no cloud host to try the canary on, which says nothing about the canary: the host did not get it yet.
func (a *Acceptance) hostMissing() bool {
	return a != nil && len(a.Checks) == 1 && a.Checks[0].Name == CheckHost && !a.Checks[0].Passed
}

// Failure names the check that failed and why.
func (a *Acceptance) Failure() string {
	if a != nil {
		for _, c := range a.Checks {
			if !c.Passed {
				return c.Name + ": " + c.Detail
			}
		}
	}
	return "not every check ran"
}

// CanaryFleet is what the acceptance of a canary needs of the fleet. Hosts are named by their ID at the control computer.
type CanaryFleet interface {
	Status(ctx context.Context) (protocol.ControlStatus, error)
	Cloud(ctx context.Context) (protocol.CloudStatus, error)
	// Create creates a cloud node within the budget of the cloud pool, and fails when that does not cover it. account is one of the pool's; without one the control computer chooses.
	Create(ctx context.Context, name, account string) (protocol.CloudNode, error)
	// Destroy destroys a cloud node with everything on it.
	Destroy(ctx context.Context, id string) error
	// Install lets the host download b from the canary channel and replace its daemon by it.
	Install(ctx context.Context, host string, b Build) Result
	Providers(ctx context.Context, host string) ([]protocol.ProviderSnapshotEntry, error)
	// StartMode creates a session without a prompt on the host, as a client of the type as does, deletes it again and returns the mode it had. An empty mode names none.
	StartMode(ctx context.Context, host string, as protocol.ClientType, provider, mode string) (string, error)
	// Ask runs one turn in a new session on the host and returns the session's ID and its answer. The ID is there also when the turn failed or did not end.
	Ask(ctx context.Context, host, provider, prompt string) (session, answer string, err error)
	// Again runs another turn in a session of the host and returns its answer.
	Again(ctx context.Context, host, session, prompt string) (string, error)
	// Stop ends what runs in a session of the host. One that is not there is no error.
	Stop(ctx context.Context, host, session string) error
	Events(ctx context.Context, req protocol.ControlEventsRequest) (protocol.ControlEventsResponse, error)
}

const (
	canaryPoll = 5 * time.Second
	// createTimeout covers a machine that boots, gets its tools and joins the fleet.
	createTimeout = 30 * time.Minute
	// startTimeout is the part of it in which the machine has to start. The control computer gives one up sooner and tries a second zone, which both fit in; this is for one that does not.
	startTimeout   = 20 * time.Minute
	installTimeout = 15 * time.Minute
	settleTimeout  = 5 * time.Minute
	// modesTimeout is for each agent, since a slow connection makes the looks at all of them long.
	modesTimeout = 2 * time.Minute
	askTimeout   = 10 * time.Minute
	hookTimeout  = 2 * time.Minute
	// turnTimeout is how long one of recordedAgents has for an answer, and recordTimeout how long all of them have after the update, with a second try after recordPause.
	turnTimeout   = 90 * time.Second
	recordTimeout = 3 * time.Minute
	recordPause   = 15 * time.Second
	stopTimeout   = 2 * time.Minute
	// clearTimeout is how long the node of an earlier acceptance may take to go. Until then it counts against the quota of its account.
	clearTimeout = 5 * time.Minute
	// A canary whose cloud host did not come up gets another one after hostRetry, hostTries times in all, which outlasts most outages of a provider or gateway. Each host costs money while it starts.
	hostRetry      = 20 * time.Minute
	hostTries      = 18
	destroyTimeout = 2 * time.Minute
)

// canaryNode matches the names that acceptances give their nodes.
var canaryNode = regexp.MustCompile(`^canary-\d+-\d+-\d+-\d+$`)

func canaryNodeName(version string) string { return "canary-" + strings.ReplaceAll(version, ".", "-") }

// IsCanaryHost reports whether h is the cloud node of an acceptance, which gets no build from a rollout.
func IsCanaryHost(h protocol.ConnectedHost) bool {
	return strings.HasPrefix(h.ID, cloudPrefix) && canaryNode.MatchString(h.Name)
}

// Accept tries the canary b on a cloud node that it creates and destroys. It stops at the first check that fails, and note gets the result after each.
func Accept(ctx context.Context, f CanaryFleet, b Build, note func(Acceptance)) Acceptance {
	t := &trialRun{f: f, b: b, a: Acceptance{Version: b.Version, StartedAt: time.Now().UTC()}}
	defer t.destroy(ctx, note)
	for i, check := range []func(context.Context) (string, error){t.create, t.install, t.online, t.providers, t.modes, t.session, t.hook} {
		detail, err := check(ctx)
		if err != nil {
			detail = err.Error()
		}
		t.a.Checks = append(t.a.Checks, Check{Name: AcceptanceChecks[i], Passed: err == nil, Detail: detail, At: time.Now().UTC()})
		note(t.a)
		if err != nil {
			return t.a
		}
	}
	// One that was cut off says nothing about the agents.
	if recorded := t.record(ctx); ctx.Err() == nil {
		t.a.Recorded = recorded
		note(t.a)
	}
	return t.a
}

type trialRun struct {
	f CanaryFleet
	b Build
	a Acceptance
	// before are the hosts that were online before the node was created, by ID.
	before map[string]string
	host   string
	// ready are the agents that worked on the node before it got the canary, and after are those that do since.
	ready, after []string
	cursor       protocol.ControlEventsRequest
	sessionID    string
	talks        []talk
}

// talk is the session of one of recordedAgents from before the update.
type talk struct {
	agent, session string
	took           time.Duration
	// err is why the agent gave no answer, which the canary has nothing to do with.
	err error
}

// until calls look every few seconds until it is done, fails for good or limit is over. What it says last is why it took too long.
func until(ctx context.Context, limit time.Duration, look func(context.Context) (done bool, waiting string, err error)) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	last := "no answer"
	for {
		done, waiting, err := look(ctx)
		if done || err != nil {
			return err
		}
		// A look that the end of the time cut off says less than the one before.
		if ctx.Err() == nil {
			last = cmp.Or(waiting, last)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("not after %s: %s", limit, last)
		case <-time.After(canaryPoll):
		}
	}
}

func (t *trialRun) create(ctx context.Context) (string, error) {
	st, err := t.f.Status(ctx)
	if err != nil {
		return "", fmt.Errorf("the control computer does not say which hosts are online: %w", err)
	}
	t.before = map[string]string{}
	for _, h := range st.Hosts {
		// The node of an acceptance that was cut off goes away below.
		if h.Online && !IsCanaryHost(protocol.ConnectedHost{ID: h.HostID, Name: h.Name}) {
			t.before[h.HostID] = h.Name
		}
	}
	cloud, err := t.f.Cloud(ctx)
	if err != nil {
		return "", err
	}
	old := false
	for _, n := range cloud.Nodes {
		if !canaryNode.MatchString(n.Spec.Name) {
			continue
		}
		old = true
		if n.Phase != protocol.CloudNodeDestroying {
			if err := t.f.Destroy(ctx, n.ID); err != nil {
				return "", fmt.Errorf("%s of an earlier acceptance could not be destroyed: %w", n.Spec.Name, err)
			}
		}
	}
	if old {
		// One that stays is no reason to give up: the quota may have room for both.
		_ = until(ctx, clearTimeout, func(ctx context.Context) (bool, string, error) {
			st, err := t.f.Cloud(ctx)
			return err == nil && !slices.ContainsFunc(st.Nodes, func(n protocol.CloudNode) bool {
				return canaryNode.MatchString(n.Spec.Name) && n.Phase != protocol.CloudNodeFailed
			}), "", nil
		})
	}
	n, err := t.start(ctx, canaryAccounts(cloud))
	if err != nil {
		return "", err
	}
	t.host = n.HostID
	if t.ready, err = t.readyProviders(ctx, nil); err != nil {
		return "", fmt.Errorf("before the canary: %w", err)
	}
	t.askBefore(ctx)
	return fmt.Sprintf("%s, a new %s in %s", n.ID, n.Spec.InstanceType, cmp.Or(n.Spec.Zone, n.Spec.Region, n.Spec.Provider)), nil
}

// canaryAccounts lists the accounts of the pool that have credentials in the order in which they are tried: Google Cloud first, then as the pool prefers. A control computer that names none chooses by itself.
func canaryAccounts(st protocol.CloudStatus) []string {
	var out []string
	add := func(ref string) {
		if !slices.Contains(out, ref) && slices.ContainsFunc(st.Providers, func(p protocol.CloudProvider) bool { return p.Ref() == ref && p.Configured }) {
			out = append(out, ref)
		}
	}
	for _, t := range st.Pool.Tiers {
		if t.Tier == protocol.TaskTierStandard {
			add(t.Account)
		}
	}
	for _, ref := range st.Pool.Accounts {
		add(ref)
	}
	if len(out) == 0 {
		return []string{""}
	}
	google := func(ref string) int {
		if provider, _, _ := strings.Cut(ref, "/"); provider == "gcp" {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(google(a), google(b)) })
	return out
}

// start brings up a node in the first account that can. Only a machine that cannot be had, does not start or does not get its tools leads to the next account, which may have an image with them: what else fails on one that runs, such as its agents, would fail there too.
func (t *trialRun) start(ctx context.Context, accounts []string) (protocol.CloudNode, error) {
	var failed []error
	for i, account := range accounts {
		n, err := t.f.Create(ctx, canaryNodeName(t.b.Version), account)
		elsewhere := true
		if err == nil {
			t.a.Node, t.a.Host = n.ID, n.Spec.Name
			if n, elsewhere, err = t.await(ctx, n); err == nil {
				return n, nil
			}
		}
		if account != "" {
			err = fmt.Errorf("%s: %w", account, err)
		}
		failed = append(failed, err)
		if !elsewhere || ctx.Err() != nil || i == len(accounts)-1 {
			break
		}
		if t.a.Node != "" {
			// The next acceptance removes one that stays.
			if err := t.f.Destroy(ctx, t.a.Node); err != nil {
				failed = append(failed, fmt.Errorf("%s could not be destroyed: %w", t.a.Node, err))
			}
			t.a.Node, t.a.Host = "", ""
		}
	}
	texts := make([]string, len(failed))
	for i, err := range failed {
		texts[i] = err.Error()
	}
	return protocol.CloudNode{}, errors.New(strings.Join(texts, "; "))
}

// await waits until a new node is ready. elsewhere reports that its machine did not start or did not get its tools.
func (t *trialRun) await(ctx context.Context, n protocol.CloudNode) (_ protocol.CloudNode, elsewhere bool, err error) {
	began, elsewhere := time.Now(), true
	err = until(ctx, createTimeout, func(ctx context.Context) (bool, string, error) {
		st, err := t.f.Cloud(ctx)
		if err != nil {
			return false, err.Error(), nil
		}
		i := slices.IndexFunc(st.Nodes, func(o protocol.CloudNode) bool { return o.ID == n.ID })
		if i < 0 {
			return false, "", errors.New("the node is gone")
		}
		n = st.Nodes[i]
		starting := n.Phase == protocol.CloudNodeCreating || n.Phase == protocol.CloudNodeBooting
		if starting || n.Phase == protocol.CloudNodeInstalling || n.InstallingTools {
			elsewhere = starting || n.InstallingTools
		}
		switch n.Phase {
		case protocol.CloudNodeReady:
			return true, "", nil
		case protocol.CloudNodeDestroying:
			// Its error can be that something of it could not be removed.
			return false, "", fmt.Errorf("the node is %s: %s", n.Phase, cmp.Or(n.Detail, n.Error, "no reason given"))
		case protocol.CloudNodeFailed, protocol.CloudNodePaused:
			return false, "", fmt.Errorf("the node is %s: %s", n.Phase, cmp.Or(n.Error, n.Detail, "no reason given"))
		}
		waiting := string(n.Phase) + ": " + n.Detail
		if starting && time.Since(began) >= startTimeout {
			return false, "", fmt.Errorf("the machine did not start within %s: %s", startTimeout, waiting)
		}
		return false, waiting, nil
	})
	return n, elsewhere, err
}

func (t *trialRun) install(ctx context.Context) (string, error) {
	var res Result
	err := until(ctx, installTimeout, func(ctx context.Context) (bool, string, error) {
		res = t.f.Install(ctx, t.host, t.b)
		switch {
		case res.Outcome == Waiting:
			return false, res.Detail, nil
		case (res.Outcome == Rolled || res.Outcome == Current) && res.Version == t.b.Version:
			return true, "", nil
		}
		return false, "", errors.New(Describe(res))
	})
	return Describe(res), err
}

// online checks that the control computer sees the node with the canary, and every host that it saw before. A cloud node that is gone from the fleet is not missing, since the pool destroys those without work at any time.
//
// One single host that is away at the end of the time does not fail a canary while others stayed: a laptop was closed or a free machine stopped. The canary runs on the new node only, so what it breaks for the others goes through the control computer and takes more than one of them along.
func (t *trialRun) online(ctx context.Context) (string, error) {
	count, total := 0, 0
	var away []string // those of before that the last answer did not show, once the node itself is there
	err := until(ctx, settleTimeout, func(ctx context.Context) (bool, string, error) {
		st, err := t.f.Status(ctx)
		if err != nil {
			if ctx.Err() == nil {
				away = nil
			}
			return false, err.Error(), nil
		}
		count, total = 0, len(st.Hosts)
		online, listed := map[string]string{}, map[string]bool{}
		for _, h := range st.Hosts {
			listed[h.HostID] = true
			if h.Online {
				online[h.HostID] = h.Version
				count++
			}
		}
		var missing []string
		for id, name := range t.before {
			if _, ok := online[id]; !ok && (listed[id] || !strings.HasPrefix(id, cloudPrefix)) {
				missing = append(missing, name)
			}
		}
		away = missing
		if online[t.host] != t.b.Version {
			away = nil
			missing = append(missing, fmt.Sprintf("%s (runs %s)", t.a.Host, cmp.Or(online[t.host], "nothing that answers")))
		}
		slices.Sort(missing)
		return len(missing) == 0, fmt.Sprintf("%d of %d hosts are online, %d were before the canary; missing %s", count, total, len(t.before), strings.Join(missing, ", ")), nil
	})
	detail := fmt.Sprintf("%d of %d hosts are online, %d were before the canary", count, total, len(t.before))
	if err != nil && ctx.Err() == nil && len(away) == 1 && len(t.before) > 3 {
		return detail + "; " + away[0] + " went offline meanwhile", nil
	}
	return detail, err
}

// readyProviders returns the agents that can work on the node, once each of want can and none is still being looked at.
func (t *trialRun) readyProviders(ctx context.Context, want []string) (ready []string, err error) {
	err = until(ctx, settleTimeout, func(ctx context.Context) (bool, string, error) {
		list, err := t.f.Providers(ctx, t.host)
		if err != nil {
			return false, err.Error(), nil
		}
		ready = nil
		state := map[string]string{}
		loading := false
		for _, p := range list {
			state[p.Provider] = strings.TrimSpace(string(p.Status) + " " + p.Error)
			loading = loading || p.Enabled && p.Status == protocol.ProviderStatusLoading
			// The demo agent works without any account and so proves nothing.
			if p.Enabled && p.Status == protocol.ProviderStatusReady && p.Provider != "demo" {
				ready = append(ready, p.Provider)
			}
		}
		var missing []string
		for _, p := range want {
			if !slices.Contains(ready, p) {
				missing = append(missing, p+" ("+cmp.Or(state[p], "unknown")+")")
			}
		}
		switch {
		case len(missing) > 0:
			return false, "these worked before and do not now: " + strings.Join(missing, ", "), nil
		case len(ready) == 0:
			return false, "no agent works on the node", nil
		}
		return !loading, "the agents are still being looked at", nil
	})
	return ready, err
}

func (t *trialRun) providers(ctx context.Context) (string, error) {
	var err error
	t.after, err = t.readyProviders(ctx, t.ready)
	return fmt.Sprintf("%d ready: %s", len(t.after), strings.Join(t.after, ", ")), err
}

// startModes are the modes that each agent is started in by the app and by a command line. Both have to be tried, because the daemon treats them apart: 0.2.5.122 ignored only the mode that the app chose, and passed every other check.
var startModes = []struct {
	as   protocol.ClientType
	mode string
}{{protocol.ClientDesktop, protocol.SessionModeDefault}, {protocol.ClientDesktop, ""}, {protocol.ClientCLI, protocol.SessionModeDefault}, {protocol.ClientCLI, ""}}

// modes checks in which mode sessions start. What it expects is a promise to the user, not what the code happens to do: who chooses the mode that asks is asked, and who chooses none gets the agent's own default, whatever the canary says that this is. The check is the one of the version that runs the rollout, so a canary that changes this promise passes only after that was updated by hand.
func (t *trialRun) modes(ctx context.Context) (string, error) {
	defaults := make([]string, 0, len(t.after))
	for _, provider := range t.after {
		own := ""
		err := until(ctx, modesTimeout, func(ctx context.Context) (bool, string, error) {
			// The list is read each time, because an agent can report its modes late.
			list, err := t.f.Providers(ctx, t.host)
			if err != nil {
				return false, err.Error(), nil
			}
			i := slices.IndexFunc(list, func(p protocol.ProviderSnapshotEntry) bool { return p.Provider == provider })
			if i < 0 {
				return false, provider + " is no longer listed", nil
			}
			asks := protocol.ResolveSessionMode(list[i].Modes, protocol.SessionModeDefault)
			// named gives the mode that asks one name, since agents have their own for it, such as OpenCode's "build".
			named := func(mode string) string {
				if mode == "" || mode == asks {
					return protocol.SessionModeDefault
				}
				return mode
			}
			own = named(list[i].DefaultModeID)
			for _, s := range startModes {
				want, asked := own, "without a mode"
				if s.mode != "" {
					want, asked = s.mode, "in the mode "+s.mode
				}
				got, err := t.f.StartMode(ctx, t.host, s.as, provider, s.mode)
				if err != nil {
					return false, fmt.Sprintf("%s, started %s by the client %s: %v", provider, asked, s.as, err), nil
				}
				if named(got) != want {
					wrong := fmt.Sprintf("%s, started %s by the client %s, runs in the mode %q, not %q", provider, asked, s.as, got, want)
					if s.mode != "" && asks != "" {
						// A start that ignores the choice once has run without asking, so a second look would hide the defect. Before the agent reports its modes, this can still be its own name for the one that asks.
						return false, "", errors.New(wrong)
					}
					return false, wrong, nil
				}
			}
			return true, "", nil
		})
		if err != nil {
			return "", err
		}
		defaults = append(defaults, provider+" "+own)
	}
	return "a chosen mode is kept, and without one they start in their own: " + strings.Join(defaults, ", "), nil
}

// session lets a real agent answer once. The word is a new one each time, so that no earlier answer passes for it.
func (t *trialRun) session(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	// The position before the session, from which hook reads.
	pos, err := t.f.Events(ctx, protocol.ControlEventsRequest{})
	if err != nil {
		return "", fmt.Errorf("the control computer gives no events: %w", err)
	}
	t.cursor = protocol.ControlEventsRequest{Stream: pos.Stream, After: pos.After, Since: pos.At}
	provider, word := t.after[0], "kaji-"+strings.ToLower(rand.Text()[:10])
	id, answer, err := t.f.Ask(ctx, t.host, provider, "Reply with this word and nothing else: "+word)
	if err != nil {
		return "", fmt.Errorf("%s: %w", provider, err)
	}
	if !strings.Contains(answer, word) {
		return "", fmt.Errorf("%s answered %q in %s, not %s", provider, firstLine(answer), id, word)
	}
	t.sessionID = id
	return fmt.Sprintf("%s answered in %s", provider, id), nil
}

// hook waits for the event of the control computer that says that the session ended.
func (t *trialRun) hook(ctx context.Context) (detail string, err error) {
	err = until(ctx, hookTimeout, func(ctx context.Context) (bool, string, error) {
		res, err := t.f.Events(ctx, t.cursor)
		if err != nil {
			return false, err.Error(), nil
		}
		t.cursor = protocol.ControlEventsRequest{Stream: res.Stream, After: res.After, Since: res.At}
		for _, e := range res.Events {
			var ev protocol.HookEvent
			if jsonv2.Unmarshal(e.Event, &ev, rolloutJSONUnmarshalOpts) != nil || ev.Session == nil || ev.Session.ID != t.sessionID {
				continue
			}
			if ev.Type == protocol.HookSessionIdle || ev.Type == protocol.HookSessionFinished {
				detail = fmt.Sprintf("%s of %s reached the control computer %s after it happened", ev.Type, t.sessionID, max(0, e.At.Sub(ev.Time)).Round(time.Millisecond))
				return true, "", nil
			}
		}
		return false, "the control computer told of no end of " + t.sessionID, nil
	})
	return detail, err
}

// repeat has an agent repeat a new word and returns how long that took.
func repeat(ctx context.Context, ask func(ctx context.Context, prompt string) (string, error)) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, turnTimeout)
	defer cancel()
	began, word := time.Now(), "kaji-"+strings.ToLower(rand.Text()[:10])
	answer, err := ask(ctx, "Reply with this word and nothing else: "+word)
	took := time.Since(began).Round(time.Second)
	switch {
	case err != nil && ctx.Err() != nil:
		return took, fmt.Errorf("no answer within %s", took)
	case err != nil:
		return took, err
	case !strings.Contains(answer, word):
		return took, fmt.Errorf("the answer was %q, not %s", firstLine(answer), word)
	}
	return took, nil
}

// ask has an agent answer in a new session.
func (t *trialRun) ask(ctx context.Context, agent string) talk {
	n := talk{agent: agent}
	n.took, n.err = repeat(ctx, func(ctx context.Context, prompt string) (answer string, err error) {
		n.session, answer, err = t.f.Ask(ctx, t.host, agent, prompt)
		return answer, err
	})
	return n
}

// askBefore has each of recordedAgents that is ready answer once before the update. The release before runs there, so nothing that goes wrong fails the canary.
func (t *trialRun) askBefore(ctx context.Context) {
	t.talks = make([]talk, len(recordedAgents))
	var all sync.WaitGroup
	for i, agent := range recordedAgents {
		if !slices.Contains(t.ready, agent) {
			t.talks[i] = talk{agent: agent, err: errors.New("it was not ready")}
			continue
		}
		all.Go(func() {
			n := t.ask(ctx, agent)
			if n.err != nil && n.session != "" {
				// A turn that no agent worker has taken keeps the daemon from being replaced, and then the install would fail because of it. One in a worker would go on into the canary.
				_ = until(ctx, stopTimeout, func(ctx context.Context) (bool, string, error) {
					return t.f.Stop(ctx, t.host, n.session) == nil, "", nil
				})
			}
			t.talks[i] = n
		})
	}
	all.Wait()
}

// record has the agents that answered before the update go on with the same session.
func (t *trialRun) record(ctx context.Context) []Check {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	checks := make([]Check, len(t.talks))
	var all sync.WaitGroup
	for i, before := range t.talks {
		all.Go(func() {
			checks[i] = t.goOn(ctx, before)
			checks[i].Name, checks[i].At = before.agent, time.Now().UTC()
		})
	}
	all.Wait()
	return checks
}

// goOn asks an agent in the session from before the update and, when that fails, once more in a new one.
func (t *trialRun) goOn(ctx context.Context, before talk) Check {
	if before.err != nil {
		return Check{Skipped: true, Detail: "before the update: " + before.err.Error()}
	}
	took, err := repeat(ctx, func(ctx context.Context, prompt string) (string, error) {
		return t.f.Again(ctx, t.host, before.session, prompt)
	})
	if err == nil {
		return Check{Passed: true, Detail: fmt.Sprintf("%s answered in %s before the update and in %s after it", before.session, before.took, took)}
	}
	// An agent or its gateway can fail once.
	select {
	case <-ctx.Done():
	case <-time.After(recordPause):
	}
	detail := fmt.Sprintf("%s answered in %s before the update and not after it: %v", before.session, before.took, err)
	after := t.ask(ctx, before.agent)
	if after.err != nil {
		return Check{Detail: detail + "; nor did a new session: " + after.err.Error()}
	}
	return Check{Passed: true, Detail: fmt.Sprintf("%s; %s, a new session, answered in %s", detail, after.session, after.took)}
}

// destroy ends the node, also when ctx is over. One that stays destroys itself once it was idle, and the next acceptance removes it.
func (t *trialRun) destroy(ctx context.Context, note func(Acceptance)) {
	if t.a.Node == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), destroyTimeout)
	defer cancel()
	if err := t.f.Destroy(ctx, t.a.Node); err != nil && len(t.a.Checks) > 0 {
		last := &t.a.Checks[len(t.a.Checks)-1]
		last.Detail += "; " + t.a.Node + " could not be destroyed: " + err.Error()
		note(t.a)
	}
}
