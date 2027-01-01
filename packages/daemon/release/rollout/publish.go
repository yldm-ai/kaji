//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/cenkalti/backoff/v7"
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/release/devrelease"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Publication is the newest build of a Promoter and how far it is on its way from the canary to the release channel. It is kept in publish.json, apart from the state of the rollouts, because it outlives them.
type Publication struct {
	Build Build `json:"build"`
	// Error is why the last upload or promotion failed. It is tried again until it works.
	Error string `json:"error,omitempty"`
	// Canary is when the build was out as a canary.
	Canary *time.Time `json:"canary,omitempty"`
	// Acceptance is how the canary did, as far as it was tried.
	Acceptance *Acceptance `json:"acceptance,omitempty"`
	// HostTries is how often no cloud host came up for the canary.
	HostTries int `json:"hostTries,omitempty"`
	// Released is when the build became an official release.
	Released *time.Time `json:"released,omitempty"`
	// Since is the commit that was released before.
	Since string `json:"since,omitempty"`
}

// Channel names the release channel that the build is in, or "" while it is in none.
func (p *Publication) Channel() string {
	switch {
	case p == nil || p.Canary == nil && p.Released == nil:
		return ""
	case p.Released != nil:
		return ChannelRelease
	}
	return ChannelCanary
}

// is reports whether p is about b. p may be nil.
func (p *Publication) is(b Build) bool {
	return p != nil && p.Build.Commit == b.Commit && p.Build.Version == b.Version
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

// release brings b through the canary channel into the release channel and reports whether the nodes may get it. A canary that is not accepted ends the rollout. An upload that fails, or a cloud host that does not come up, says nothing about the build and is an error, after which it is tried again.
//
// Nothing passes a Promoter by: also a rollout that goes on after a restart gets here before its nodes do.
func (r *Runner) release(ctx context.Context, b Build) (bool, error) {
	promoter, ok := r.Target.(Promoter)
	if !ok {
		return true, nil
	}
	pub, err := LoadPublication(r.Dir)
	if err != nil {
		return false, err
	}
	if pub.is(b) && pub.Released != nil {
		return true, nil
	}
	ro := r.state.Rollout
	if !pub.is(b) {
		next := &Publication{Build: b}
		if pub != nil {
			if next.Since = pub.Since; pub.Released != nil {
				next.Since = pub.Build.Commit
			}
		}
		pub = next
	}
	save := func() error { return devrelease.WriteJSON(publicationPath(r.Dir), pub) }
	// again keeps the build for another try after wait.
	again := func(what string, err error, wait time.Duration) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.uploadAt = time.Now().Add(wait)
		r.next = r.uploadAt
		pub.Error = err.Error()
		ro.Error = fmt.Sprintf("%s: %v", what, err)
		r.tellWaiting(ro, what+" failed and is tried again")
		return errors.Join(errors.New(ro.Error), save(), r.save())
	}

	if pub.Canary == nil {
		ro.Phase = PhaseUploading
		if err := errors.Join(save(), r.save()); err != nil {
			return false, err
		}
		r.Log("publishing %s as a canary to %s", b.Version, r.Target)
		// What the build lacks for a release is a build like any other, which may wait behind the tests of the clients. That is no time of the upload.
		full, err := promoter.Complete(ctx, pub.Build)
		if err == nil {
			pub.Build = full
			err = r.remote(ctx, "the publication of the canary", func(ctx context.Context) error { return r.Target.Upload(ctx, full) })
		}
		if err != nil {
			return false, again("the publication of the canary", err, r.Retry)
		}
		now := time.Now()
		pub.Canary, pub.Error, ro.Error = &now, "", ""
		// Its number is used up.
		if newerRelease(b.Version, r.state.Newest) {
			r.state.Newest = b.Version
		}
		if err := errors.Join(save(), r.save()); err != nil {
			return false, err
		}
	}

	if !pub.Acceptance.Accepts(b.Version) {
		ro.Phase = PhaseCanary
		r.tellWaiting(ro, "it is a canary, which is tried on a new cloud host before it becomes a release")
		if err := r.save(); err != nil {
			return false, err
		}
		if r.Accept == nil {
			return false, r.fail(ro, protocol.HookRolloutFailed, "the canary was not tried: no cloud host is set up for it", nil)
		}
		r.Log("trying the canary %s on a new cloud host", b.Version)
		seen := 0
		a := r.Accept(ctx, pub.Build, func(a Acceptance) {
			pub.Acceptance = &a
			lines := a.Lines()
			for _, line := range lines[min(seen, len(lines)):] {
				r.Log("canary %s, %s", b.Version, line)
			}
			seen = len(lines)
			if err := save(); err != nil {
				r.Log("%v", err)
			}
		})
		if ctx.Err() != nil {
			// It was cut off, which is no result.
			return false, ctx.Err()
		}
		pub.Acceptance = &a
		if a.hostMissing() {
			if pub.HostTries++; pub.HostTries < hostTries {
				return false, again("the cloud host for the canary", errors.New(a.Checks[0].Detail), hostRetry)
			}
		}
		if err := save(); err != nil {
			return false, err
		}
		if !a.Accepts(b.Version) {
			return false, r.fail(ro, protocol.HookRolloutFailed, "the canary was not accepted: "+a.Failure(), nil)
		}
	}

	if err := r.remote(ctx, "the promotion of the canary to a release", func(ctx context.Context) error { return promoter.Promote(ctx, pub.Build) }); err != nil {
		return false, again("the promotion of the canary to a release", err, r.Retry)
	}
	now := time.Now()
	pub.Released, pub.Error, ro.Error = &now, "", ""
	if err := save(); err != nil {
		return false, err
	}
	r.Log("%s is released", b.Version)
	r.tellPublished(ctx, *pub)
	pctx, cancel := context.WithTimeout(ctx, uploadTimeout)
	defer cancel()
	if err := r.Target.Prune(pctx, pub.Build); err != nil && ctx.Err() == nil {
		r.Log("old uploads could not be removed from %s: %v", r.Target, err)
	}
	return true, nil
}

// remoteTries is how often a call to the place of the releases is made before a newer commit may take the turn of this build.
const remoteTries = 3

// remote calls do, and again after a pause when it fails: a moment without a network must not cost a build that passed its checks. Each call has the whole uploadTimeout, and one that used all of it is not repeated.
func (r *Runner) remote(ctx context.Context, what string, do func(context.Context) error) error {
	_, err := backoff.Retry(ctx, func() (struct{}, error) {
		uctx, cancel := context.WithTimeout(ctx, uploadTimeout)
		defer cancel()
		err := do(uctx)
		if err != nil && uctx.Err() != nil {
			err = backoff.Permanent(err)
		}
		return struct{}{}, err
	}, backoff.WithBackOff(backoff.NewConstantBackOff(r.Retry)), backoff.WithMaxTries(remoteTries), backoff.WithMaxElapsedTime(0),
		backoff.WithNotify(func(err error, wait time.Duration) { r.Log("%s failed and is tried again in %s: %v", what, wait, err) }))
	return backoff.LastError(err)
}

// String says the result in one line.
func (c Check) String() string {
	result := "FAILED"
	switch {
	case c.Passed:
		result = "passed"
	case c.Skipped:
		result = "not checked"
	}
	return c.Name + " " + result + ": " + c.Detail
}
