//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// forgeRetryAfter is how long a status that reuses the forge's answers waits after a lookup that failed. A forge that is slow or out of quota would otherwise be asked again by every status.
const forgeRetryAfter = time.Minute

// foundPR is what the forge last said about the pull request of a branch.
type foundPR struct {
	branch string
	// pr is nil when the branch has none, or when the forge never answered.
	pr *protocol.PullRequestInfo
	// answered is when the forge said so, zero when it never did, and failed when it last did not answer.
	answered, failed time.Time
	// changed is when the answer last differed from the one before.
	changed time.Time
}

func (s *Service) knownPR(cwd, branch string) foundPR {
	if v, ok := s.foundPRs.Load(filepath.Clean(cwd)); ok && v.(foundPR).branch == branch {
		return v.(foundPR)
	}
	return foundPR{branch: branch}
}

// noteFoundPR records what the forge answered about branch, checked out at cwd: its pull request, or nil when it has none.
func (s *Service) noteFoundPR(cwd, branch string, pr *protocol.PullRequestInfo) {
	was, now := s.knownPR(cwd, branch), time.Now()
	next := foundPR{branch: branch, answered: now, changed: was.changed}
	if pr != nil {
		cp := *pr
		next.pr = &cp
	}
	if !was.answered.IsZero() && !samePRState(was.pr, pr) {
		next.changed = now
	}
	s.foundPRs.Store(filepath.Clean(cwd), next)
}

// noteForgeFailed records that the forge did not answer about branch, and keeps what it said before.
func (s *Service) noteForgeFailed(cwd, branch string, err error) {
	known, now := s.knownPR(cwd, branch), time.Now()
	known.failed = now
	s.foundPRs.Store(filepath.Clean(cwd), known)
	if isForgeRateLimit(err) {
		s.forgeLimited.Store(now.Add(forgeRetryAfter).UnixNano())
	}
}

func samePRState(a, b *protocol.PullRequestInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Number == b.Number && a.State == b.State && a.HeadSHA == b.HeadSHA
}

func isForgeRateLimit(err error) bool {
	if err == nil {
		return false
	}
	var rl *RateLimitError
	if errors.As(err, &rl) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "rate limit") ||
		strings.Contains(msg, "rate-limited") ||
		strings.Contains(msg, "rate_limited") ||
		strings.Contains(msg, "secondary rate") ||
		strings.Contains(msg, "http 429") ||
		strings.Contains(msg, "http/2 429") ||
		strings.Contains(msg, "http/2.0 429") ||
		strings.Contains(msg, "http/1.1 429") ||
		strings.Contains(msg, "too many requests")
}

// headMoved is when HEAD of the checkout at cwd last moved, zero when its log does not say.
func (s *Service) headMoved(ctx context.Context, cwd string) time.Time {
	layout, ok := s.repoLayout(ctx, cwd)
	if !ok {
		return time.Time{}
	}
	fi, err := os.Stat(filepath.Join(layout.gitDir, "logs", "HEAD"))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// Activity says how long ago something last happened to the pull request of a checkout: HEAD moved, or the forge gave another answer.
type Activity int

const (
	// ActivityRecent is within half an hour, or not known.
	ActivityRecent Activity = iota
	// ActivityEarlier is within two hours.
	ActivityEarlier
	// ActivityLongAgo is before that.
	ActivityLongAgo
)

// PullRequestActivity tells how often it is worth asking the forge about the pull request of cwd.
func (s *Service) PullRequestActivity(ctx context.Context, cwd string) Activity {
	last := s.headMoved(ctx, cwd)
	if v, ok := s.foundPRs.Load(filepath.Clean(cwd)); ok && v.(foundPR).changed.After(last) {
		last = v.(foundPR).changed
	}
	switch quiet := time.Since(last); {
	case last.IsZero() || quiet < 30*time.Minute:
		return ActivityRecent
	case quiet < 2*time.Hour:
		return ActivityEarlier
	default:
		return ActivityLongAgo
	}
}

// reusable reports whether what is known of a pull request is good enough for a status that nobody asked for. The poller renews the answers in half of these times.
func (s *Service) reusable(ctx context.Context, cwd string, known foundPR) bool {
	now := time.Now()
	if now.UnixNano() < s.forgeLimited.Load() || now.Sub(known.failed) < forgeRetryAfter {
		return true
	}
	if known.answered.IsZero() || s.headMoved(ctx, cwd).After(known.answered) {
		return false
	}
	age := 4 * time.Minute
	switch s.PullRequestActivity(ctx, cwd) {
	case ActivityEarlier:
		age = 10 * time.Minute
	case ActivityLongAgo:
		age = 30 * time.Minute
	}
	return now.Sub(known.answered) < age
}
