//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/release/rollout"
	"github.com/yldm-ai/kaji/packages/daemon/release/rolloutlog"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// rolloutHosts lists the hosts with their logins and the ID of the local daemon. They are read again each time, so that new ones take part.
func rolloutHosts(dir string, log func(string, ...any)) func(context.Context) ([]protocol.ConnectedHost, string, error) {
	cloud := &rollout.CloudNodes{Dir: dir, Log: log}
	return func(ctx context.Context) (hosts []protocol.ConnectedHost, self string, err error) {
		control := ""
		err = cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			self = cl.ServerInfo().ServerID
			if hosts, err = cl.ListHubHosts(ctx); err != nil {
				return err
			}
			// Without an answer the hosts are the ones this daemon has.
			if st, err := cl.PlacementStatus(ctx); err == nil && st.Control != nil {
				control = st.Control.ServerID
			}
			return nil
		})
		if err != nil {
			return nil, "", err
		}
		return cloud.Merge(ctx, hosts, self, control), self, nil
	}
}

// acceptCanary returns Runner.Accept for fleet. One acceptance runs at a time, since each removes the node that an earlier one left behind.
func acceptCanary(dir string, fleet rollout.CanaryFleet) func(context.Context, rollout.Build, func(rollout.Acceptance)) rollout.Acceptance {
	return func(ctx context.Context, b rollout.Build, note func(rollout.Acceptance)) rollout.Acceptance {
		lock, err := config.LockFile(filepath.Join(dir, "canary.lock"), 5*time.Second)
		if err != nil {
			return rollout.Acceptance{Version: b.Version, StartedAt: time.Now().UTC(), Checks: []rollout.Check{{Name: rollout.CheckHost, Detail: "another canary is being tried: " + err.Error(), At: time.Now().UTC()}}}
		}
		defer lock.Release()
		return rollout.Accept(ctx, fleet, b, note)
	}
}

// newRolloutPromoteCmd is the way from the canary to the release channel for a version that the release workflow published.
func newRolloutPromoteCmd(f *rolloutFlags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "promote VERSION",
		Short: "Try a published canary on a new cloud host, and make it the release when it passes",
		Long:  "Install the canary VERSION, which the release workflow or a rollout published, on a cloud host that is created for it within the budget of the cloud pool. When the hosts stay online and the agents, a real session and its event work there, the canary becomes the latest release and every daemon with automatic updates installs it. When anything fails, the command stops, says why and leaves the version a canary. The cloud host is destroyed either way. Nothing skips a check.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseRemoteHost("kaji rollout promote"); err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			dir, err := rolloutDir(f.dir)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			home, err := config.ResolveHomeDir(cmdutil.FlagHome)
			if err != nil {
				return err
			}
			target, err := rollout.ReleaseChannels()
			if err != nil {
				return err
			}
			log := func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }
			fleet := canaryFleet{hosts: rolloutHosts(dir, log), opts: rollout.NodeOptions{Home: cmdutil.FlagHome, Soak: f.soak, Target: target}}
			tell := func(eventType string, r protocol.HookRollout) {
				if err := rolloutlog.Append(home, eventType, r); err != nil {
					log("the event %s could not be recorded: %v", eventType, err)
				}
			}
			a, err := rollout.PromoteCanary(ctx, target, strings.TrimPrefix(args[0], "v"), acceptCanary(dir, fleet), log, tell)
			if len(a.Checks) > 0 {
				cmdutil.PrintOutput(a, func() {
					if err == nil {
						fmt.Printf("%s is the release now.\n", a.Version)
					}
				})
			}
			return err
		},
	}
	cmd.Flags().DurationVar(&f.soak, "soak", 30*time.Second, "How long the canary has to stay healthy on the cloud host before it is tried")
	return cmd
}

// canaryFleet tries canaries on cloud nodes of the control computer, which has the credentials for them and hears the events of every host. It connects anew for each request, since an acceptance takes many minutes and must outlive a connection that breaks off.
type canaryFleet struct {
	// hosts lists the hosts with what it takes to sign in to them, the cloud nodes of the control computer among them.
	hosts func(ctx context.Context) ([]protocol.ConnectedHost, string, error)
	opts  rollout.NodeOptions
	// dial connects to the local daemon; nil is cmdutil.DialClient.
	dial func(ctx context.Context) (*client.Client, error)
}

// via opens a connection to a host through the daemon that parent is connected to. The host takes it for a client of the type as.
func via(ctx context.Context, parent *client.Client, host string, as protocol.ClientType) (*client.Client, error) {
	cl := client.New(client.Options{Dialer: client.RouteDialer(parent, host), ClientType: as}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		_ = cl.Close()
		return nil, err
	}
	return cl, nil
}

// control calls fn with a connection to the control computer.
func (f canaryFleet) control(ctx context.Context, timeout time.Duration, fn func(context.Context, *client.Client) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dial := f.dial
	if dial == nil {
		dial = func(ctx context.Context) (*client.Client, error) {
			return cmdutil.DialClient(ctx, client.EventHandlers{})
		}
	}
	cl, err := dial(ctx)
	if err != nil {
		return err
	}
	defer cl.Close()
	st, err := cl.PlacementStatus(ctx)
	if err != nil {
		return err
	}
	if st.Control == nil || st.Control.ServerID == "" || st.Control.ServerID == cl.ServerInfo().ServerID {
		return fn(ctx, cl)
	}
	hosts, err := cl.ListHubHosts(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ServerID == st.Control.ServerID })
	if i < 0 {
		return fmt.Errorf("the control computer %s is not among the hosts of this one", st.Control.Name)
	}
	control, err := via(ctx, cl, hosts[i].ID, protocol.ClientCLI)
	if err != nil {
		return fmt.Errorf("connect to the control computer %s: %w", hosts[i].Name, err)
	}
	defer control.Close()
	return fn(ctx, control)
}

// on calls fn with a connection to a host of the control computer, as a client of the type as.
func (f canaryFleet) on(ctx context.Context, timeout time.Duration, host string, as protocol.ClientType, fn func(context.Context, *client.Client) error) error {
	return f.control(ctx, timeout, func(ctx context.Context, control *client.Client) error {
		cl, err := via(ctx, control, host, as)
		if err != nil {
			return err
		}
		defer cl.Close()
		return fn(ctx, cl)
	})
}

func (f canaryFleet) Status(ctx context.Context) (st protocol.ControlStatus, err error) {
	err = f.control(ctx, cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		st, err = cl.ControlStatus(ctx)
		return err
	})
	return st, err
}

func (f canaryFleet) Cloud(ctx context.Context) (st protocol.CloudStatus, err error) {
	err = f.control(ctx, cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		st, err = cl.CloudStatus(ctx)
		return err
	})
	return st, err
}

// canaryIdleMinutes destroys a node whose acceptance was cut off. It is longer than any step in which nothing runs there.
const canaryIdleMinutes = 60

// Create never accepts a price: only a person does that, by enabling the pool.
func (f canaryFleet) Create(ctx context.Context, name, account string) (n protocol.CloudNode, err error) {
	provider, account, _ := strings.Cut(account, "/")
	err = f.control(ctx, cloudTimeout, func(ctx context.Context, cl *client.Client) error {
		q, err := cl.CloudQuote(ctx, protocol.CloudQuoteRequest{Spec: protocol.CloudNodeSpec{Provider: provider, Account: account, Name: name, Exclusive: true, IdleMinutes: canaryIdleMinutes}})
		if err != nil {
			return err
		}
		if !q.Covered {
			return fmt.Errorf("the cloud pool does not pay for the host: %s; see `kaji cloud pool` on the control computer", cmp.Or(q.NotCovered, "no reason given"))
		}
		n, err = cl.CloudApprove(ctx, protocol.CloudApproveRequest{QuoteID: q.ID, WithinBudget: true})
		return err
	})
	return n, err
}

func (f canaryFleet) Destroy(ctx context.Context, id string) error {
	return f.control(ctx, cloudTimeout, func(ctx context.Context, cl *client.Client) error {
		return cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: id, Force: true})
	})
}

func (f canaryFleet) Install(ctx context.Context, host string, b rollout.Build) rollout.Result {
	waiting := func(err error) rollout.Result {
		return rollout.Result{Outcome: rollout.Waiting, Detail: err.Error()}
	}
	hosts, _, err := f.hosts(ctx)
	if err != nil {
		return waiting(err)
	}
	i := slices.IndexFunc(hosts, func(h protocol.ConnectedHost) bool { return h.ID == host })
	if i < 0 {
		return waiting(errors.New("this computer cannot sign in to the node yet"))
	}
	return rollout.CanaryNode(hosts[i], f.opts).Roll(ctx, b, true, true)
}

func (f canaryFleet) Providers(ctx context.Context, host string) (list []protocol.ProviderSnapshotEntry, err error) {
	err = f.on(ctx, cmdutil.RequestTimeout, host, protocol.ClientCLI, func(ctx context.Context, cl *client.Client) error {
		list, err = cl.ListProviders(ctx)
		return err
	})
	return list, err
}

func (f canaryFleet) Events(ctx context.Context, req protocol.ControlEventsRequest) (res protocol.ControlEventsResponse, err error) {
	err = f.control(ctx, cmdutil.RequestTimeout+protocol.ControlEventsWait, func(ctx context.Context, cl *client.Client) error {
		res, err = cl.ControlEvents(ctx, req)
		return err
	})
	return res, err
}

// canaryLabels keep the sessions of a canary off the task board: nobody waits for what they do.
var canaryLabels = map[string]string{protocol.LabelDispatchedBy: protocol.TaskDispatcher{Kind: protocol.TaskByCanary}.Label()}

func (f canaryFleet) StartMode(ctx context.Context, host string, as protocol.ClientType, provider, mode string) (got string, err error) {
	err = f.on(ctx, cmdutil.RequestTimeout, host, as, func(ctx context.Context, cl *client.Client) error {
		s, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: "/tmp", Config: protocol.SessionConfig{Provider: provider, Mode: mode, Title: "Canary acceptance", Labels: canaryLabels}})
		if err != nil {
			return err
		}
		got = s.Mode
		// One that stays does nothing, and it goes away with the host.
		_ = cl.DeleteSession(ctx, s.ID)
		return nil
	})
	return got, err
}

// askTimeout is how long an agent has to answer one question.
const askTimeout = 5 * time.Minute

func (f canaryFleet) Ask(ctx context.Context, host, provider, prompt string) (id, answer string, err error) {
	// Chosen here, so that it is known also when the host starts the session and its answer does not arrive.
	id = "se-" + uuid.NewString()[:8]
	err = f.on(ctx, askTimeout+cmdutil.RequestTimeout, host, protocol.ClientCLI, func(ctx context.Context, cl *client.Client) error {
		if _, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{SessionID: id, Cwd: "/tmp", Prompt: prompt, Config: protocol.SessionConfig{Provider: provider, Title: "Canary acceptance", Labels: canaryLabels}}); err != nil {
			return err
		}
		answer, err = answerOf(ctx, cl, id)
		return err
	})
	return id, answer, err
}

func (f canaryFleet) Again(ctx context.Context, host, session, prompt string) (answer string, err error) {
	err = f.on(ctx, askTimeout+cmdutil.RequestTimeout, host, protocol.ClientCLI, func(ctx context.Context, cl *client.Client) error {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: session, Text: prompt}); err != nil {
			return err
		}
		answer, err = answerOf(ctx, cl, session)
		return err
	})
	return answer, err
}

// answerOf waits for the end of the turn that runs in a session and returns what the agent said last.
func answerOf(ctx context.Context, cl *client.Client, id string) (string, error) {
	res, err := cl.WaitForFinish(ctx, id, int(askTimeout/time.Millisecond))
	switch {
	case err != nil:
		return "", err
	case res.TimedOut:
		return "", fmt.Errorf("%s did not end within %s", id, askTimeout)
	case res.Canceled:
		return "", fmt.Errorf("%s was stopped", id)
	case res.Session.Status == protocol.SessionStatusError || res.Session.LastError != "":
		return "", fmt.Errorf("%s failed: %s", id, res.Session.LastError)
	}
	return res.LastMessage, nil
}

func (f canaryFleet) Stop(ctx context.Context, host, session string) error {
	return f.on(ctx, cmdutil.RequestTimeout, host, protocol.ClientCLI, func(ctx context.Context, cl *client.Client) error {
		list, err := cl.ListSessions(ctx, "", true)
		if err != nil || !slices.ContainsFunc(list, func(s protocol.SessionSnapshot) bool { return s.ID == session }) {
			return err
		}
		return cl.AbortSession(ctx, session)
	})
}
