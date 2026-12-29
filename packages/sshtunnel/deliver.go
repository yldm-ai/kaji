//go:build !js && !ios && !android

package sshtunnel

import (
	"cmp"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed deliver.sh
var deliverScript string

// Link returns a URL from which a host can download a build.
type Link func(context.Context) (string, error)

// RunDelivered runs the kaji build bin on a host with args and returns its standard output. The build is installed as name in home, a Kaji home on the host or "" for the default one, when it is not there yet: the host downloads it from link, or receives it over SSH when link is nil or the host has nothing to download it with. Either way it has to have the SHA-256 of bin, so link need not be trusted. Neither the installed kaji nor the running daemon is changed.
func RunDelivered(ctx context.Context, t Target, bin LocalBinary, home, name string, link Link, args ...string) (string, error) {
	out, err := runDelivered(ctx, t, bin, home, name, "installed", nil, args)
	if err == nil && strings.HasSuffix(strings.TrimSpace(out), "MISSING") {
		if link != nil {
			address, lerr := link(ctx)
			if lerr != nil {
				return "", lerr
			}
			// curl reads it from a quoted line of its configuration.
			if strings.ContainsFunc(address, func(r rune) bool { return r <= ' ' || r == '"' || r == '\\' }) {
				return "", errors.New("the download address of the build is not a valid URL")
			}
			out, err = runDelivered(ctx, t, bin, home, name, "url", strings.NewReader(address+"\n"), args)
			var be *BootstrapError
			if !errors.As(err, &be) || be.Code != ErrNoDownloader {
				return out, err
			}
		}
		f, ferr := os.Open(bin.Path)
		if ferr != nil {
			return "", cmp.Or(err, ferr)
		}
		defer f.Close()
		build, sctx, stop := paced(ctx, f, bin.Size)
		defer stop()
		out, err = runDelivered(sctx, t, bin, home, name, "stdin", build, args)
	}
	return out, err
}

// paceAfter is how long a build is sent before its pace is judged.
var paceAfter = time.Minute

// paced returns r with a context that ends as soon as the size bytes of r would clearly not be read before the deadline of ctx, so that a host behind a slow connection does not hold up its caller until then. What ssh and the system buffer counts as sent, so the pace is judged again every second and only one that needs more than twice the time left ends the transfer.
func paced(ctx context.Context, r io.Reader, size int64) (io.Reader, context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return r, ctx, func() {}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	counted := &countingReader{r: r}
	go func() {
		start := time.Now()
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			sent, took := counted.n.Load(), time.Since(start)
			if sent >= size {
				return
			}
			if took < paceAfter {
				continue
			}
			rate := float64(sent) / took.Seconds()
			if left := time.Until(deadline); float64(size-sent) > 2*rate*left.Seconds() {
				cancel(fmt.Errorf("the connection is too slow for the build: %.0f KB/s, %d of %d MB sent after %s", rate/1000, sent/1e6, size/1e6, took.Round(time.Second)))
				return
			}
		}
	}()
	return counted, ctx, func() { cancel(nil) }
}

// countingReader counts what is read from r.
type countingReader struct {
	r io.Reader
	n atomic.Int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

// runDelivered runs deliver.sh, followed by input on its standard input.
func runDelivered(ctx context.Context, t Target, bin LocalBinary, home, name, source string, input io.Reader, args []string) (string, error) {
	command, err := installCommand(append([]string{name, strconv.FormatInt(bin.Size, 10), bin.SHA256, source, home}, args...))
	if err != nil {
		return "", err
	}
	argsOf := t.sshArgs
	if source == "stdin" {
		argsOf = t.sendArgs
	}
	sshArgs, err := argsOf(command)
	if err != nil {
		return "", err
	}
	var stdin io.Reader = strings.NewReader(deliverScript)
	if input != nil {
		stdin = io.MultiReader(stdin, input)
	}
	var out strings.Builder
	stderr, err := runSSH(ctx, sshArgs, stdin, &out)
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if err != nil {
		for line := range strings.Lines(out.String()) {
			if ev := ParseBootstrapLine(strings.TrimSpace(line)); ev.Kind == "error" {
				return "", &BootstrapError{Code: ev.Code, Detail: ev.Message}
			}
		}
		return "", sshError(stderr, err)
	}
	return out.String(), nil
}
