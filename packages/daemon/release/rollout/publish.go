//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
)

// Publication is the build that a Promoter offers to everybody else, or is about to, and those that come after it. It is kept in publish.json, apart from the state of the rollouts, because it goes on beside them.
type Publication struct {
	Build Build `json:"build"`
	// Error is why the last try failed. It is tried again until it works.
	Error string `json:"error,omitempty"`
	// Released is when the build became an official release.
	Released *time.Time `json:"released,omitempty"`
	// Since is the commit that was released before.
	Since string `json:"since,omitempty"`
	// Gone says that Build can never be released, because its files are not there any more.
	Gone bool `json:"gone,omitempty"`
	// Waiting are the builds that worked on the nodes and are published next, in this order.
	Waiting []Build `json:"waiting,omitempty"`
}

// finished reports whether nothing is left to do for Build.
func (p *Publication) finished() bool { return p.Released != nil || p.Gone }

// unreleased returns the builds whose files are still to be uploaded. p may be nil.
func (p *Publication) unreleased() []Build {
	if p == nil {
		return nil
	}
	var builds []Build
	if !p.finished() {
		builds = append(builds, p.Build)
	}
	return append(builds, p.Waiting...)
}

func publicationPath(dir string) string { return filepath.Join(dir, "publish.json") }

// LoadPublication reads the publication in dir. It is nil before the first one.
func LoadPublication(dir string) (*Publication, error) {
	data, err := os.ReadFile(publicationPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Publication
	if err := jsonv2.Unmarshal(data, &p, rolloutJSONUnmarshalOpts); err != nil {
		return nil, fmt.Errorf("%s: %w", publicationPath(dir), err)
	}
	return &p, nil
}

// publisher uploads builds that work on the nodes and makes them official releases, one after the other and each of them: a version that hosts run must be one that everybody can get. The upload is a copy for everybody else, so no rollout ever waits for it, however slow the target is.
type publisher struct {
	dir      string
	target   Target
	promoter Promoter
	retry    time.Duration
	log      func(format string, args ...any)
	// offered wakes run up.
	offered chan struct{}
	// published reports a release.
	published func(ctx context.Context, p Publication)

	// mu guards cur, which offer changes beside run.
	mu  sync.Mutex
	cur *Publication
}

// newPublisher returns the publisher for the target of r, or nil when the target is no Promoter.
func (r *Runner) newPublisher() (*publisher, error) {
	promoter, ok := r.Target.(Promoter)
	if !ok {
		return nil, nil
	}
	cur, err := LoadPublication(r.Dir)
	if err != nil {
		return nil, err
	}
	return &publisher{dir: r.Dir, target: r.Target, promoter: promoter, retry: r.Retry, log: r.Log, offered: make(chan struct{}, 1), cur: cur, published: r.tellPublished}, nil
}

// offer adds a build to those that are published, without waiting for that. It is on the disk when offer returns, so that a restart does not lose it and Source.prune keeps its files.
func (p *publisher) offer(b Build) {
	p.mu.Lock()
	defer p.mu.Unlock()
	same := func(o Build) bool { return o.Commit == b.Commit && o.Version == b.Version }
	switch {
	case p.cur == nil:
		p.cur = &Publication{Build: b}
	case same(p.cur.Build) || slices.ContainsFunc(p.cur.Waiting, same):
		return
	default:
		p.cur.Waiting = append(p.cur.Waiting, b)
	}
	p.saveLocked()
	select {
	case p.offered <- struct{}{}:
	default:
	}
}

// run publishes what is offered until ctx ends, beginning with what the last watch did not finish.
func (p *publisher) run(ctx context.Context) {
	for {
		p.publishAll(ctx)
		var again <-chan time.Time
		if p.pending() {
			again = time.After(p.retry)
		}
		select {
		case <-ctx.Done():
			return
		case <-p.offered:
		case <-again:
		}
	}
}

// pending reports whether something is still to be published.
func (p *publisher) pending() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.cur.unreleased()) > 0
}

// publishAll publishes what waits until nothing is left or one fails.
func (p *publisher) publishAll(ctx context.Context) {
	for p.next() && p.publish(ctx) {
	}
}

// next makes the build that waits longest the current one, unless the current one was not tried yet, and reports whether there is one to publish. A build that failed goes behind the others, so that it holds nothing back.
func (p *publisher) next() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	cur := p.cur
	switch {
	case cur == nil:
		return false
	case len(cur.Waiting) == 0, !cur.finished() && cur.Error == "":
		return !cur.finished()
	}
	next := &Publication{Build: cur.Waiting[0], Since: cur.Since, Waiting: slices.Clone(cur.Waiting[1:])}
	if cur.Released != nil {
		next.Since = cur.Build.Commit
	} else if !cur.Gone {
		next.Waiting = append(next.Waiting, cur.Build)
	}
	p.cur = next
	p.saveLocked()
	return true
}

// publish tries the current publication once and reports whether nothing is left to do for it.
func (p *publisher) publish(ctx context.Context) bool {
	p.mu.Lock()
	cur := *p.cur
	p.mu.Unlock()
	if cur.finished() || ctx.Err() != nil {
		return false
	}
	version, before := cur.Build.Version, cur.Error
	if before == "" {
		p.log("uploading %s to %s", version, p.target)
	}
	uctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	b, err := p.promoter.Complete(uctx, cur.Build)
	if err == nil {
		p.change(func(cur *Publication) { cur.Build = b })
		err = p.target.Upload(uctx, b)
	}
	if err == nil {
		err = p.promoter.Promote(uctx, b)
	}
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		gone := cur.Build.gone()
		p.change(func(cur *Publication) { cur.Error, cur.Gone = err.Error(), gone })
		if gone {
			p.log("%s is not released, because its files are not there any more: %v", version, err)
		} else if err.Error() != before {
			p.log("%s could not be uploaded to %s and is tried again: %v", version, p.target, err)
		}
		return gone
	}
	now := time.Now()
	cur = p.change(func(cur *Publication) { cur.Error, cur.Released = "", &now })
	p.log("%s is released", version)
	p.published(ctx, cur)
	if err := p.target.Prune(uctx, b); err != nil && ctx.Err() == nil {
		p.log("old uploads could not be removed from %s: %v", p.target, err)
	}
	return true
}

// gone reports whether a file of b is not there any more.
func (b Build) gone() bool {
	for _, bin := range b.Binaries {
		if _, err := os.Stat(bin.Path); errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// change changes and saves the current publication and returns a copy of it.
func (p *publisher) change(fn func(*Publication)) Publication {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(p.cur)
	p.saveLocked()
	return *p.cur
}

func (p *publisher) saveLocked() {
	if err := devrelease.WriteJSON(publicationPath(p.dir), p.cur); err != nil {
		p.log("%v", err)
	}
}
