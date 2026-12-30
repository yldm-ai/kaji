//go:build !js

package eventhooks

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// feedRetry is how long a Feed waits after a request that failed.
const feedRetry = time.Second

// Feed reads the events of the control computer of a fleet, whichever that is at the moment, and holds them for a Follower.
type Feed struct {
	// Ask sends one request, which the control computer answers when it has an event or protocol.ControlEventsWait is over.
	Ask func(context.Context, protocol.ControlEventsRequest) (protocol.ControlEventsResponse, error)
	// Note, if set, is told of every answer and error.
	Note func(protocol.ControlEventsResponse, error)

	mu    sync.Mutex
	lines []followedLine
	// at is the position after lines.
	at protocol.ControlEventsRequest
}

// Run reads until ctx ends.
func (f *Feed) Run(ctx context.Context) {
	for ctx.Err() == nil {
		f.mu.Lock()
		at := f.at
		f.mu.Unlock()
		res, err := f.Ask(ctx, at)
		if ctx.Err() != nil {
			return
		}
		if f.Note != nil {
			f.Note(res, err)
		}
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(feedRetry):
			}
			continue
		}
		f.take(res)
	}
}

func (f *Feed) take(res protocol.ControlEventsResponse) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range res.Events {
		var head eventHead
		if json.Unmarshal(e.Event, &head) != nil || head.ID == "" {
			continue
		}
		at := protocol.ControlEventsRequest{Stream: res.Stream, After: e.Sequence, Since: e.At}
		f.lines = append(f.lines, followedLine{head: head, body: e.Event, at: &at})
	}
	f.at = protocol.ControlEventsRequest{Stream: res.Stream, After: res.After, Since: res.At}
}

// read returns the events since the last call, and the position after them.
func (f *Feed) read() ([]followedLine, protocol.ControlEventsRequest) {
	f.mu.Lock()
	defer f.mu.Unlock()
	lines := f.lines
	f.lines = nil
	return lines, f.at
}

// OpenFeedFollower is OpenFollower for the events that feed reads, which has to be run after that.
func OpenFeedFollower(feed *Feed, cursor string) (*Follower, error) {
	return newFollower("", cursor, feed)
}
