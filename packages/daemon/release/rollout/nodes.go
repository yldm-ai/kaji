//go:build !js && !ios && !android

package rollout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/tidwall/gjson"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	hostPlatform = runtime.GOOS + "/" + runtime.GOARCH
	// resultPrefix marks the result line of `kaji rollout apply`, which a login shell may surround with text of its own.
	resultPrefix = "KAJI-ROLLOUT "
	// nodeTimeout covers bringing the build there over a slow connection and rolling it in.
	nodeTimeout  = 20 * time.Minute
	probeTimeout = time.Minute
	turnedOff    = "the host is turned off in Kaji"
)

// Node is a computer whose daemon follows the rollout.
type Node interface {
	ID() string
	Name() string
	// Roll brings the build to the node and rolls it in. It can be repeated: a node that has the build reports Current, and one where it failed reports Failed again unless retry is set. With watch, a node that runs the build already is watched like one that just got it.
	Roll(ctx context.Context, b Build, retry, watch bool) Result
}

// NodeOptions are the settings all nodes share.
type NodeOptions struct {
	// Home is that of the local daemon, and ServerID its ID.
	Home, ServerID string
	// Hostname is what events call this computer, since a reader elsewhere does not know which one "this" is.
	Hostname      string
	Soak          time.Duration
	ReplacePinned bool
	// Target is where the SSH hosts download the build. When it is nil or a Promoter they receive it over SSH.
	Target Target
}

// Nodes returns the local daemon, which proves a build first, and then a node for each saved host.
func Nodes(hosts []protocol.ConnectedHost, o NodeOptions) []Node {
	var published PublishedLinker
	if _, ok := o.Target.(Promoter); ok {
		if pl, ok := o.Target.(PublishedLinker); ok {
			published = pl
		}
		o.Target = nil
	}
	nodes := make([]Node, 1, len(hosts)+1)
	nodes[0] = localNode{o}
	for _, h := range hosts {
		n := sshNode{host: h, opts: o, published: published}
		switch {
		case h.Disabled:
			n.skip = turnedOff
		case !strings.HasPrefix(strings.TrimSpace(h.URL), "ssh://"):
			n.skip = "the host was not added over SSH, so no build can be sent to it"
		default:
			var err error
			if n.target, err = sshtunnel.ParseURI(h.URL); err != nil {
				n.skip = err.Error()
			}
		}
		nodes = append(nodes, n)
	}
	return nodes
}

// channelLinks has the downloads of a Promoter and hides that it is one, so that a host without the build has to get it from there.
type channelLinks struct{ Target }

// CanaryNode returns h as the node that installs a canary. Unlike the other nodes it never receives the build over SSH when there is a download, because a canary shows that the published files work.
func CanaryNode(h protocol.ConnectedHost, o NodeOptions) Node {
	if o.Target != nil {
		o.Target = channelLinks{o.Target}
	}
	return Nodes([]protocol.ConnectedHost{h}, o)[1]
}

type localNode struct{ opts NodeOptions }

func (localNode) ID() string   { return "local" }
func (localNode) Name() string { return "this computer" }

func (n localNode) Roll(ctx context.Context, b Build, retry, watch bool) Result {
	bin, ok := b.Binaries[hostPlatform]
	if !ok {
		return Result{Outcome: Skipped, Detail: "no build for " + hostPlatform}
	}
	path, err := install(n.opts.Home, b.name(hostPlatform), bin)
	if err != nil {
		return Result{Outcome: Waiting, Detail: "install the build: " + err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, nodeTimeout)
	defer cancel()
	return Apply(ctx, ApplyOptions{Home: n.opts.Home, Binary: path, Version: b.Version, SHA256: bin.SHA256, Commit: b.Commit, Soak: n.opts.Soak, ReplacePinned: n.opts.ReplacePinned, Retry: retry, Watch: watch})
}

type sshNode struct {
	host      protocol.ConnectedHost
	target    sshtunnel.Target
	opts      NodeOptions
	published PublishedLinker
	// skip says why the node takes no builds.
	skip string
}

func (n sshNode) ID() string   { return n.host.ID }
func (n sshNode) Name() string { return n.host.Name }

func (n sshNode) Roll(ctx context.Context, b Build, retry, watch bool) Result {
	if n.skip != "" {
		return Result{Outcome: Skipped, Detail: n.skip}
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	probe, err := sshtunnel.ProbeDaemon(pctx, n.target)
	cancel()
	if err != nil {
		return undelivered(err)
	}
	platform := probe.Platform.String()
	bin, ok := b.Binaries[platform]
	switch {
	case !probe.Installed:
		return Result{Outcome: Skipped, Detail: "no kaji was found: not in ~/.kaji/bin, not as a service and not on the PATH"}
	case !probe.DaemonRunning:
		return Result{Outcome: Skipped, Detail: "no daemon is running"}
	case probe.DesktopManaged:
		return Result{Outcome: Skipped, Version: probe.DaemonVersion, Detail: appManaged}
	case !ok:
		return Result{Outcome: Skipped, Version: probe.DaemonVersion, Detail: "no build for " + platform}
	}
	ctx, cancel = context.WithTimeout(ctx, nodeTimeout)
	defer cancel()
	args := []string{"rollout", "apply", "--build-version", b.Version, "--sha256", bin.SHA256, "--commit", b.Commit, "--soak", n.opts.Soak.String()}
	if n.opts.ReplacePinned {
		args = append(args, "--replace-pinned")
	}
	if retry {
		args = append(args, "--retry")
	}
	if watch {
		args = append(args, "--watch")
	}
	var link sshtunnel.Link
	opportunisticLink := false
	if n.opts.Target != nil {
		link = func(ctx context.Context) (string, error) { return n.opts.Target.Link(ctx, b, platform) }
	} else if n.published != nil {
		opportunisticLink = true
		link = func(ctx context.Context) (string, error) {
			url, err := n.published.PublishedLink(ctx, b, platform)
			if err != nil {
				// Never block SSH delivery on a transient GitHub API error.
				return "", nil
			}
			return url, nil
		}
	}
	localBin := sshtunnel.LocalBinary{Path: bin.Path, Platform: probe.Platform, Version: b.Version, SHA256: bin.SHA256, Size: bin.Size}
	out, err := deliver(ctx, n.target, localBin, probe.Home, b.name(platform), link, opportunisticLink, args)
	if err != nil {
		return undelivered(err)
	}
	res, err := ParseResult(out)
	if err != nil {
		return Result{Outcome: Failed, Version: probe.DaemonVersion, Detail: err.Error()}
	}
	if transfer := deliveryProgress(out); transfer != "" {
		if res.Detail != "" {
			res.Detail += "; "
		}
		res.Detail += transfer
	}
	return res
}

// deliver runs the build on the host, which downloads it from link when it has none yet. With orSSH the host receives it over SSH when the download does not bring it.
func deliver(ctx context.Context, t sshtunnel.Target, bin sshtunnel.LocalBinary, home, name string, link sshtunnel.Link, orSSH bool, args []string) (string, error) {
	out, err := sshtunnel.RunDelivered(ctx, t, bin, home, name, link, args...)
	var be *sshtunnel.BootstrapError
	if orSSH && errors.As(err, &be) && (be.Code == sshtunnel.ErrDownloadFailed || be.Code == sshtunnel.ErrTransferIncomplete) {
		// The host may not reach the published release (for example no outbound internet), or only over a slow connection. SSH goes on from what it has and compresses the rest to about a third, so the build arrives before the next one replaces it.
		return sshtunnel.RunDelivered(ctx, t, bin, home, name, nil, args...)
	}
	return out, err
}

// deliveryProgress keeps the path chosen by deliver.sh visible in rollout
// status. It deliberately returns only the final plain status line, never a
// signed URL or downloader diagnostics.
func deliveryProgress(out string) string {
	const prefix = "PROGRESS "
	var status string
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			status = strings.TrimPrefix(line, prefix)
		}
	}
	return status
}

// undelivered is the result for a node that could not be told to roll, or whose answer got lost. The daemon there is healthy or being brought back by its service manager, and the next try finds out which version runs.
func undelivered(err error) Result {
	var be *sshtunnel.BootstrapError
	if errors.As(err, &be) && be.Code == sshtunnel.ErrUnsupportedPlatform {
		return Result{Outcome: Skipped, Detail: err.Error()}
	}
	return Result{Outcome: Waiting, Detail: err.Error()}
}

var rolloutJSONUnmarshalOpts = jsonv2.JoinOptions(
	jsonv1.DefaultOptionsV1(),
	jsonv1.ReportErrorsWithLegacySemantics(false),
)

// resultJSONMarshalOpts lets the detail quote what a program printed, whatever its encoding.
var resultJSONMarshalOpts = jsontext.AllowInvalidUTF8(true)

type resultEncBuf struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
	res Result
}

var resultEncPool = sync.Pool{
	New: func() any {
		p := &resultEncBuf{}
		p.buf.Grow(256)
		p.enc = jsontext.NewEncoder(&p.buf, resultJSONMarshalOpts)
		return p
	},
}

// FormatResult writes the line by which `kaji rollout apply` reports to the computer that runs the rollout.
func FormatResult(r Result) string {
	pb := resultEncPool.Get().(*resultEncBuf)
	pb.buf.Reset()
	pb.buf.WriteString(resultPrefix)
	pb.res = r
	pb.enc.Reset(&pb.buf, resultJSONMarshalOpts)
	_ = jsonv2.MarshalEncode(pb.enc, &pb.res)
	pb.res = Result{}
	b := pb.buf.Bytes()
	if len(b) > len(resultPrefix) && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	out := string(b)
	if pb.buf.Cap() <= 64*1024 {
		resultEncPool.Put(pb)
	}
	return out
}

func unmarshalResultFallback(data string, r Result) (Result, error) {
	if err := jsonv2.Unmarshal([]byte(data), &r, rolloutJSONUnmarshalOpts); err != nil {
		return r, fmt.Errorf("read the result of the node: %w", err)
	}
	return r, nil
}

// ParseResult finds the line of FormatResult in the output of a node.
func ParseResult(out string) (Result, error) {
	var r Result
	if strings.Contains(out, resultPrefix) {
		for len(out) > 0 {
			var line string
			if nl := strings.IndexByte(out, '\n'); nl >= 0 {
				line = out[:nl]
				out = out[nl+1:]
			} else {
				line = out
				out = ""
			}
			if data, ok := strings.CutPrefix(strings.TrimSpace(line), resultPrefix); ok {
				trimmed := strings.TrimSpace(data)
				if len(trimmed) > 0 && trimmed[0] == '{' && gjson.Valid(trimmed) {
					parsed := r
					decoded := true
					if f := gjson.Get(trimmed, "outcome"); f.Exists() && f.Type != gjson.Null {
						if f.Type == gjson.String {
							parsed.Outcome = Outcome(f.Str)
						} else {
							decoded = false
						}
					}
					if decoded {
						if f := gjson.Get(trimmed, "from"); f.Exists() && f.Type != gjson.Null {
							if f.Type == gjson.String {
								parsed.From = f.Str
							} else {
								decoded = false
							}
						}
					}
					if decoded {
						if f := gjson.Get(trimmed, "version"); f.Exists() && f.Type != gjson.Null {
							if f.Type == gjson.String {
								parsed.Version = f.Str
							} else {
								decoded = false
							}
						}
					}
					if decoded {
						if f := gjson.Get(trimmed, "detail"); f.Exists() && f.Type != gjson.Null {
							if f.Type == gjson.String {
								parsed.Detail = f.Str
							} else {
								decoded = false
							}
						}
					}
					if decoded {
						r = parsed
						continue
					}
				}
				var err error
				if r, err = unmarshalResultFallback(data, r); err != nil {
					return r, err
				}
			}
		}
	}
	if r.Outcome == "" {
		return r, errors.New("the node did not report a result")
	}
	return r, nil
}
