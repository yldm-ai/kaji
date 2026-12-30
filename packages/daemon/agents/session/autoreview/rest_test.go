//go:build !js

package autoreview

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// slowReviewer allows everything after a while, and counts how often it is asked.
type slowReviewer struct {
	mu    sync.Mutex
	takes time.Duration
	err   error
	asked int
}

func (s *slowReviewer) set(takes time.Duration, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takes, s.err = takes, err
}

func (s *slowReviewer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asked
}

func (s *slowReviewer) review(ctx context.Context, _ ModelRequest) (ModelVerdict, error) {
	s.mu.Lock()
	s.asked++
	takes, err := s.takes, s.err
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return ModelVerdict{}, ctx.Err()
	case <-time.After(takes):
		return ModelVerdict{Decision: "allow"}, err
	}
}

func TestReviewerThatIsAlwaysLateRests(t *testing.T) {
	root, _ := testWorkspace(t)
	synctest.Test(t, func(t *testing.T) {
		r := &slowReviewer{takes: time.Hour}
		gen := Resting(r.review, func(m ModelRequest) string { return m.Provider + "/" + m.Model })
		review := func(model string) (protocol.AutoReviewDecision, time.Duration) {
			t.Helper()
			req := Request{Permission: protocol.SessionPermissionRequest{ToolName: "Bash", Command: "npm publish"}, Roots: []string{root}, Model: model}
			a, v := Classified(req)
			if v.Outcome != Review {
				t.Fatalf("verdict %+v, want one for the reviewer", v)
			}
			began := time.Now()
			d := Reviewed(t.Context(), gen, req, a, v)
			if d.Review.Decision != protocol.AutoReviewAllow && d.Review.Source != protocol.AutoReviewSourceUnavailable {
				t.Fatalf("without an answer the review says %+v", d.Review)
			}
			return d.Review.Decision, time.Since(began)
		}
		want := func(what string, decision protocol.AutoReviewDecision, took time.Duration, asked int) {
			t.Helper()
			if d, w := review("a"); d != decision || w != took || r.count() != asked {
				t.Fatalf("%s: %s after %s, asked %d times; want %s after %s, asked %d times", what, d, w, r.count(), decision, took, asked)
			}
		}

		// Requests of one moment meet one outage.
		var wg sync.WaitGroup
		for range 5 {
			wg.Go(func() { review("a") })
		}
		wg.Wait()
		want("second time late", protocol.AutoReviewAsk, ReviewTimeout, 6)
		want("third time late", protocol.AutoReviewAsk, ReviewTimeout, 7)
		r.set(time.Second, nil)
		want("at rest", protocol.AutoReviewAsk, 0, 7)
		if d, _ := review("b"); d != protocol.AutoReviewAllow || r.count() != 8 {
			t.Fatalf("another model rests as well: %s", d)
		}

		time.Sleep(reviewRest)
		r.set(time.Hour, nil)
		want("late after the rest", protocol.AutoReviewAsk, ReviewTimeout, 9)
		want("at rest again", protocol.AutoReviewAsk, 0, 9)

		time.Sleep(reviewRest)
		r.set(time.Second, nil)
		want("in time after the rest", protocol.AutoReviewAllow, time.Second, 10)
		r.set(time.Hour, nil)
		want("late once more", protocol.AutoReviewAsk, ReviewTimeout, 11)
		want("late a second time", protocol.AutoReviewAsk, ReviewTimeout, 12)
		r.set(time.Second, nil)
		want("the count began anew", protocol.AutoReviewAllow, time.Second, 13)

		// Neither an error at once nor a turn that ends is a late answer.
		r.set(0, errors.New("quota"))
		for i := range lateReviews + 1 {
			want("an error", protocol.AutoReviewAsk, 0, 14+i)
		}
		r.set(time.Hour, nil)
		for range lateReviews {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(time.Second, cancel)
			_, _ = gen(ctx, ModelRequest{Model: "a"})
		}
		r.set(time.Second, nil)
		if d, _ := review("a"); d != protocol.AutoReviewAllow {
			t.Fatal("turns that ended gave the reviewer a rest")
		}
	})
}
