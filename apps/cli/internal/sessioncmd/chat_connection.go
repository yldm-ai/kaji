//go:build !js

package sessioncmd

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cenkalti/backoff/v5"
	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatLink is a connection to the session's host and what comes in over it.
type chatLink struct {
	conn    chatConn
	watch   *sessionWatch
	session protocol.SessionSnapshot
	rows    []protocol.TimelineRow // those after the sequence the chat asked for
}

type (
	// chatBack says that the chat has a connection again.
	chatBack struct{ link chatLink }
	// chatStillGone says that a try to connect failed.
	chatStillGone struct{ err error }
	// chatRetry is the time for the next try.
	chatRetry struct{}
	// chatEnded says that there is nothing to come back to.
	chatEnded struct{ err error }
)

// listen waits for the next updates of the session.
func (c *chat) listen() tea.Cmd {
	watch := c.watch
	if watch == nil {
		return nil
	}
	return func() tea.Msg {
		<-watch.notify
		evs, err := watch.drain()
		return chatEvents{events: evs, err: err}
	}
}

func newChatRetry() backoff.BackOff {
	b := backoff.NewExponentialBackOff()
	b.InitialInterval, b.Multiplier, b.MaxInterval = 500*time.Millisecond, 2, 15*time.Second
	b.Reset()
	return b
}

// lose notes that the connection is gone and starts to look for the host again. Nothing can be answered until then, so the open question closes; it opens again when the session still asks it.
func (c *chat) lose(err error) tea.Cmd {
	if c.dial == nil {
		c.err = err
		return c.leave()
	}
	c.lost, c.prompt, c.stopAt = true, nil, time.Time{}
	c.retry.Reset()
	return c.reach()
}

// reach tries once to connect again. It asks for the rows from the first one that was still open.
func (c *chat) reach() tea.Cmd {
	after, dial := c.last, c.dial
	for _, r := range c.live {
		after = min(after, r.seq-1)
	}
	return func() tea.Msg {
		link, err := dial(after)
		var end *chatOverError
		switch {
		case errors.As(err, &end):
			return chatEnded{end.cause}
		case err != nil:
			return chatStillGone{err}
		}
		return chatBack{link}
	}
}

// resume goes on over a new connection with what the session did in the meantime.
func (c *chat) resume(link chatLink) {
	c.conn, c.watch, c.session, c.lost, c.notice = link.conn, link.watch, link.session, false, ""
	if !c.started {
		for _, row := range link.rows {
			c.history = mergeChatRow(c.history, row)
		}
		return
	}
	fresh := 0
	for i := range link.rows {
		if link.rows[i].Sequence > c.last && !link.rows[i].Retired {
			fresh++
		}
	}
	last := c.last
	if fresh > chatHistoryRows {
		c.print(c.styles.dim.Render("Earlier: kaji logs " + c.session.ID))
	}
	for i := range link.rows {
		row := &link.rows[i]
		if row.Sequence > last && !row.Retired {
			if fresh--; fresh >= chatHistoryRows {
				c.last = max(c.last, row.Sequence)
				continue
			}
		}
		c.row(row, "")
	}
	if c.session.Status != protocol.SessionStatusRunning {
		c.endLive()
	}
	c.ask()
}

// chatOverError is an answer of the host after which there is no session to come back to.
type chatOverError struct{ cause error }

func (e *chatOverError) Error() string { return e.cause.Error() }

// chatDialer connects to the session's host the way the command did, each time with a connection of its own. The one before is closed.
func chatDialer(ctx context.Context, sessionID string, before *client.Client) (dial func(after int64) (chatLink, error), end func()) {
	var cur atomic.Pointer[client.Client]
	cur.Store(before)
	return func(after int64) (chatLink, error) {
		_ = cur.Load().Close()
		ctx, cancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
		defer cancel()
		watch := newSessionWatch()
		cl, err := cmdutil.DialClient(ctx, watch.handlers())
		if err != nil {
			if errors.As(err, new(*protocol.ProtocolMismatchError)) {
				return chatLink{}, &chatOverError{err}
			}
			return chatLink{}, err
		}
		cur.Store(cl)
		link := chatLink{conn: cl, watch: watch}
		if link.session, err = cl.GetSession(ctx, sessionID); err == nil {
			link.rows, err = fetchTimelineAfter(ctx, cl, sessionID, after)
		}
		switch {
		case err == nil:
			return link, nil
		case ctx.Err() != nil, errors.Is(err, client.ErrConnectionLost):
			return chatLink{}, err
		}
		return chatLink{}, &chatOverError{err}
	}, func() { _ = cur.Load().Close() }
}

// fetchTimelineAfter returns the rows after a sequence, also those that were taken back since.
func fetchTimelineAfter(ctx context.Context, cl *client.Client, sessionID string, after int64) ([]protocol.TimelineRow, error) {
	var rows []protocol.TimelineRow
	for {
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: sessionID, AfterSequence: after, Limit: 1000, IncludeRetired: true})
		if err != nil {
			return nil, err
		}
		rows = append(rows, page.Rows...)
		if !page.HasMore || len(page.Rows) == 0 {
			return rows, nil
		}
		after = page.Rows[len(page.Rows)-1].Sequence
	}
}

// chatMessage is a message the host may or may not have got.
type chatMessage struct{ id, text string }

// messageID is the ID for a text. A message that failed keeps its own when it is sent again unchanged, so that the host takes it once.
func (c *chat) messageID(text string) string {
	before := c.unsure
	c.unsure = chatMessage{}
	if before.id != "" && before.text == text {
		return before.id
	}
	return uuid.NewString()
}
