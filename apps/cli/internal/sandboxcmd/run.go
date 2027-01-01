//go:build !js

package sandboxcmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	redialEvery = 2 * time.Second
	// stepTimeout bounds a request that runs Git on a whole repository there.
	stepTimeout = 15 * time.Minute
	// affinityFile, in the folder that Git keeps for the checkout, names the host with the results of its last build.
	affinityFile = "kaji-sandbox-host"
)

// patience is how long a run waits for a host that is out of reach. The command goes on there meanwhile, so it is long enough for a train ride. Time in which this computer sleeps hardly counts, as the first try after it starts the clock.
var patience = 30 * time.Minute

type runOptions struct {
	on, dir string
	detach  bool
	request protocol.SandboxStartRequest
}

func say(format string, args ...any) { fmt.Fprintf(os.Stderr, "sandbox: "+format+"\n", args...) }

// remote is the connection to the host of a command, which is made again whenever it ends.
type remote struct {
	host string
	cl   *client.Client
	// lost is set once the connection has ended, and reached once there was one.
	lost    *atomic.Bool
	reached bool
	// since is when the host went out of reach, zero while it answers.
	since time.Time
}

func (r *remote) close() {
	if r.cl != nil {
		_ = r.cl.Close()
		r.cl = nil
	}
}

// call runs fn with a connection, and again over a new one when it ends before the answer. fn has to be a request that may be sent twice.
func (r *remote) call(ctx context.Context, fn func(context.Context, *client.Client) error) error {
	for {
		err := r.dial(ctx)
		if err == nil {
			if err = fn(ctx, r.cl); err == nil || !r.broken(err) {
				if !r.since.IsZero() {
					say("%s is back after %s", r.host, time.Since(r.since).Round(time.Second))
					r.since = time.Time{}
				}
				return err
			}
			r.close()
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// A host that never answered may not exist, and nothing runs there yet.
		if !r.reached || errors.As(err, new(*protocol.ProtocolMismatchError)) {
			return err
		}
		if r.since.IsZero() {
			r.since = time.Now()
			say("%s is out of reach (%v); trying again for up to %s", r.host, err, patience)
		} else if time.Since(r.since) > patience {
			return fmt.Errorf("%s was out of reach for %s: %w", r.host, patience, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redialEvery):
		}
	}
}

// broken reports whether err is of the connection and not an answer.
func (r *remote) broken(err error) bool {
	if errors.Is(err, client.ErrConnectionLost) || errors.Is(err, client.ErrUploadLost) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		return true
	}
	// Whatever the request said, nothing more comes over a connection that has ended.
	return r.lost.Load()
}

func (r *remote) dial(ctx context.Context) error {
	if r.cl != nil {
		return nil
	}
	cmdutil.FlagOn = r.host
	lost := new(atomic.Bool)
	cl, err := cmdutil.DialClient(ctx, client.EventHandlers{OnDisconnect: func(error) { lost.Store(true) }})
	if err == nil {
		r.cl, r.lost, r.reached = cl, lost, true
	}
	return err
}

// nodes lists the cloud nodes that can run commands, the best first.
func nodes() ([]protocol.PlacementHost, error) {
	cmdutil.FlagOn = ""
	var out []protocol.PlacementHost
	err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		st, err := cl.PlacementStatus(ctx)
		out = protocol.SandboxHosts(st)
		return err
	})
	return out, err
}

func key(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:32]
}

func run(o runOptions) error {
	// Ctrl+C means the command. A program that gives up on this one, such as an agent at the time limit of its tool, sends SIGTERM, and the command goes on.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	began := time.Now()
	o.request.ID = "sb-" + uuid.NewString()[:13]
	src, err := git.SandboxSnapshot(ctx, o.dir, o.request.ID)
	if err != nil {
		return fmt.Errorf("a sandbox takes the files from a Git checkout: %w", err)
	}
	defer func() { _ = src.Forget(context.WithoutCancel(ctx)) }()
	name, _ := os.Hostname()
	url := gitremote.WithoutLogin(src.Remote)
	repo := name + ":" + src.Top
	if r, ok := gitremote.Parse(url); ok && !r.Local() {
		repo = strings.ToLower(r.Host) + "/" + r.Path
	} else {
		url = ""
	}
	req := &o.request
	req.Repo, req.Tree, req.Commit, req.Head, req.Dir = key(repo), key(name+":"+src.Top), src.Commit, src.Head, filepath.ToSlash(src.Dir)
	req.Source = name + ":" + src.Top

	hosts := []string{o.on}
	affinity := filepath.Join(src.GitDir, affinityFile)
	if o.on == "" {
		found, err := nodes()
		if err != nil {
			return err
		}
		last, _ := os.ReadFile(affinity)
		hosts = order(found, strings.TrimSpace(string(last)), func(host string) bool { return runsNothing(ctx, host) })
		if len(hosts) == 0 {
			return errors.New("no cloud node can run the command now; kaji cloud create makes one, and --on names another host")
		}
	}
	var refused []error
	for _, host := range hosts {
		r := &remote{host: host}
		err := r.begin(ctx, src, url, *req)
		if err != nil {
			r.close()
			if ctx.Err() != nil {
				return fmt.Errorf("interrupted before the command was accepted")
			}
			if protocol.IsUnsupportedRPCError(err) {
				err = errors.New("its daemon predates sandboxes")
			}
			refused = append(refused, fmt.Errorf("%s: %w", host, err))
			continue
		}
		defer r.close()
		_ = os.WriteFile(affinity, []byte(host), 0o600)
		say("%s runs on %s, accepted after %s", host+"/"+req.ID, host, time.Since(began).Round(100*time.Millisecond))
		if o.detach {
			fmt.Println(host + "/" + req.ID)
			return nil
		}
		return follow(r, req.ID, 0)
	}
	return fmt.Errorf("no host took the command: %w", errors.Join(refused...))
}

// order names the hosts to ask, the best first. The one of the last run goes before the others while it runs nothing for anyone, because it has the results of that build. idle asks a host about that when its load says that it is in use: that load is some seconds old, and a command that just ended still counts in it.
func order(hosts []protocol.PlacementHost, last string, idle func(host string) bool) []string {
	out := make([]string, 0, len(hosts))
	for _, h := range hosts {
		if h.ID == last && (h.Load.SandboxJobs == 0 || idle(h.ID)) {
			out = slices.Insert(out, 0, h.ID)
		} else {
			out = append(out, h.ID)
		}
	}
	return out
}

// runsNothing asks the host itself whether all its commands have ended.
func runsNothing(ctx context.Context, host string) bool {
	r := &remote{host: host}
	defer r.close()
	ctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
	defer cancel()
	if r.dial(ctx) != nil {
		return false
	}
	jobs, err := r.cl.ListSandbox(ctx)
	return err == nil && !slices.ContainsFunc(jobs, func(j protocol.SandboxJob) bool { return !j.Ended() })
}

// begin brings the files to the host and starts the command there. Every step can be repeated, so a connection that ends in between costs only the step.
func (r *remote) begin(ctx context.Context, src git.SandboxSource, url string, req protocol.SandboxStartRequest) error {
	var have []string
	err := r.call(ctx, func(ctx context.Context, cl *client.Client) error {
		ctx, cancel := context.WithTimeout(ctx, stepTimeout)
		defer cancel()
		res, err := cl.PrepareSandbox(ctx, protocol.SandboxPrepareRequest{Repo: req.Repo, RemoteURL: url})
		have = res.Have
		return err
	})
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "kaji-sandbox-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "bundle")
	if err := src.Bundle(ctx, file, have); err != nil {
		return fmt.Errorf("pack the files: %w", err)
	}
	part, err := describe(file)
	if err != nil {
		return err
	}
	if part.Size > protocol.MaxSandboxBundleBytes {
		return fmt.Errorf("the host lacks %s of this repository, more than the %s that are sent; clone the project there first", protocol.FormatBytes(uint64(part.Size)), protocol.FormatBytes(uint64(protocol.MaxSandboxBundleBytes)))
	}
	if part.Size > 10<<20 {
		say("sending %s to %s", protocol.FormatBytes(uint64(part.Size)), r.host)
	}
	// The host is asked to start in the same step: a start whose answer was lost took the upload away, and finds the command under its ID.
	return r.call(ctx, func(ctx context.Context, cl *client.Client) error {
		ctx, cancel := context.WithTimeout(ctx, stepTimeout)
		defer cancel()
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := cl.UploadMovePart(ctx, req.ID, part, f, nil); err != nil {
			return err
		}
		for {
			res, err := cl.StartSandbox(ctx, req)
			if err != nil || !res.Held {
				return err
			}
			select {
			case <-ctx.Done():
				return errors.New("the host takes no new work, as it is about to restart or to be destroyed")
			case <-time.After(redialEvery):
			}
		}
	})
}

func describe(file string) (protocol.SessionMovePart, error) {
	f, err := os.Open(file)
	if err != nil {
		return protocol.SessionMovePart{}, err
	}
	defer f.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, f)
	return protocol.SessionMovePart{Name: protocol.SandboxPartBundle, Size: n, SHA256: hex.EncodeToString(sum.Sum(nil))}, err
}

// follow prints the output of a command from offset on until it ends, and ends with its exit code.
func follow(r *remote, id string, offset int64) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	got := make(chan os.Signal, 1)
	go func() {
		select {
		case s := <-signals:
			got <- s
			cancel()
		case <-ctx.Done():
		}
	}()
	ref := r.host + "/" + id
	state := ""
	for {
		var res protocol.SandboxReadResponse
		err := r.call(ctx, func(ctx context.Context, cl *client.Client) error {
			ctx, cancel := context.WithTimeout(ctx, protocol.MaxSandboxReadWait+cmdutil.RequestTimeout)
			defer cancel()
			var err error
			res, err = cl.ReadSandbox(ctx, protocol.SandboxReadRequest{ID: id, Offset: offset, WaitMs: int(protocol.MaxSandboxReadWait / time.Millisecond)})
			return err
		})
		select {
		case s := <-got:
			return interrupted(r, ref, id, offset, s)
		default:
		}
		if err != nil {
			return fmt.Errorf("%w\nThe command may still run. Read on with: kaji sandbox attach %s --from %d", err, ref, offset)
		}
		if res.Job.State != state && !res.Job.Ended() {
			state = res.Job.State
			if state == protocol.SandboxQueued {
				say("waiting for a free place on %s", r.host)
			}
		}
		if _, err := os.Stdout.Write(res.Data); err != nil {
			return err
		}
		offset += int64(len(res.Data))
		if !res.End {
			continue
		}
		say("%s after %s", stateWords(res.Job), took(res.Job))
		if res.Job.State == protocol.SandboxDone && res.Job.ExitCode != nil && *res.Job.ExitCode == 0 {
			return nil
		}
		code := 1
		if res.Job.ExitCode != nil {
			code = *res.Job.ExitCode
		}
		return &cmdutil.ExitError{Code: code}
	}
}

// interrupted ends a run at a signal: Ctrl+C takes the command along, anything else leaves it.
func interrupted(r *remote, ref, id string, offset int64, s os.Signal) error {
	if s != os.Interrupt {
		say("the command goes on. Read on with: kaji sandbox attach %s --from %d", ref, offset)
		return &cmdutil.ExitError{Code: 128 + int(syscall.SIGTERM)}
	}
	ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
	defer cancel()
	err := r.call(ctx, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StopSandbox(ctx, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("the command could not be stopped and may still run; try kaji sandbox stop %s: %w", ref, err)
	}
	say("stopped")
	return &cmdutil.ExitError{Code: 128 + int(syscall.SIGINT)}
}
