//go:build !js

package autoreview

import (
	"context"
	"errors"
	"sync"
	"time"
)

// A reviewer that was late lateReviews times in a row is not asked for reviewRest.
const (
	lateReviews = 3
	reviewRest  = 30 * time.Minute
)

var errResting = errors.New("the reviewer did not answer in time before, so it is not asked for a while")

// lateness is what is kept of a reviewer that did not answer in time.
type lateness struct {
	count int
	// seen is when the last late answer was given up.
	seen  time.Time
	until time.Time
}

// Resting gives a generator that never answers in time a rest. Each request would wait out ReviewTimeout before it reaches the user, who is asked anyway. The rest is only about asking the model: a request that comes meanwhile gets an error, as after a late answer, and so goes to the user. After the rest one request asks again, and the first answer in time ends the count. setup tells reviewers apart, so another model is asked at once.
func Resting(gen Generator, setup func(ModelRequest) string) Generator {
	var mu sync.Mutex
	late := map[string]lateness{}
	return func(ctx context.Context, req ModelRequest) (ModelVerdict, error) {
		key, began := setup(req), time.Now()
		mu.Lock()
		l := late[key]
		if began.Before(l.until) {
			mu.Unlock()
			return ModelVerdict{}, errResting
		}
		if l.count >= lateReviews {
			// Requests that come while this one tries again do not wait as well.
			l.until = began.Add(ReviewTimeout)
			late[key] = l
		}
		mu.Unlock()

		out, err := gen(ctx, req)

		mu.Lock()
		defer mu.Unlock()
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
			// Requests that were asked at the same time met the same outage, which counts once.
			if l = late[key]; began.Before(l.seen) {
				break
			}
			l.count, l.seen = l.count+1, time.Now()
			if l.count >= lateReviews {
				l.until = l.seen.Add(reviewRest)
			}
			late[key] = l
		case err == nil:
			delete(late, key)
		}
		return out, err
	}
}
