package state

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sharedPageWait is how long a change waits: the daemon asks the pages server and gives up on it sooner.
const sharedPageWait = time.Minute

// SharedPagesState is what the active host shares as public pages. Every method runs on the UI goroutine, and so does every done.
type SharedPagesState struct {
	app *AppState
	// List is zero until the host answered, and on a host without a pages server.
	List *core.Signal[protocol.SharedPageList]
	// asked counts the lists asked for, and shown is the latest that arrived.
	asked, shown uint64
}

func newSharedPagesState(cx *core.Scope, app *AppState) *SharedPagesState {
	return &SharedPagesState{app: app, List: core.NewSignalFunc(cx, protocol.SharedPageList{}, nil)}
}

// Refresh lists the pages again.
func (p *SharedPagesState) Refresh() {
	cl := p.app.Client()
	if cl == nil {
		return
	}
	p.asked++
	asked := p.asked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sharedPageWait)
		defer cancel()
		list, err := cl.SharedPages(ctx)
		p.app.Scope.Post(func() {
			if err == nil && p.app.Client() == cl && asked > p.shown {
				p.shown = asked
				p.List.Set(list)
			}
		})
	}()
}

// CanShare reports whether visuals of the active host can be shared: it has a pages server, and this app may write there (tracked).
func (p *SharedPagesState) CanShare() bool {
	return p.List.Get().Server != "" && p.app.ServerInfo.Get().Access.Allows(protocol.PermWorkspaceWrite)
}

// CanSetServer reports whether this app may set the pages server of the active host (tracked).
func (p *SharedPagesState) CanSetServer() bool {
	return p.app.ServerInfo.Get().Access.Allows(protocol.PermDaemonManage)
}

// Days are the times a page can be shared for on this server (tracked).
func (p *SharedPagesState) Days() []int {
	most := p.List.Get().MaxDays
	var out []int
	for _, days := range protocol.SharedPageDays {
		if most == 0 || days <= most {
			out = append(out, days)
		}
	}
	return out
}

func (p *SharedPagesState) SetServer(req protocol.SharedPageServerRequest, done func(error)) {
	callSharedPages(p, func(ctx context.Context, cl *client.Client) (struct{}, error) {
		return struct{}{}, cl.SetSharedPageServer(ctx, req)
	}, func(_ struct{}, err error) { done(err) })
}

func (p *SharedPagesState) Prepare(sessionID, visualID string, done func(protocol.SharedPagePrepared, error)) {
	callSharedPages(p, func(ctx context.Context, cl *client.Client) (protocol.SharedPagePrepared, error) {
		return cl.PrepareSharedPage(ctx, sessionID, visualID)
	}, done)
}

// Share makes a visual public. Call it only for a press that says so.
func (p *SharedPagesState) Share(req protocol.SharedPageShareRequest, done func(protocol.SharedPage, error)) {
	callSharedPages(p, func(ctx context.Context, cl *client.Client) (protocol.SharedPage, error) {
		return cl.ShareVisual(ctx, req)
	}, done)
}

// Stop deletes a page from the server and says so when its content is only gone later.
func (p *SharedPagesState) Stop(id string, done func()) {
	callSharedPages(p, func(ctx context.Context, cl *client.Client) (protocol.SharedPageStopResponse, error) {
		return cl.StopSharedPage(ctx, id)
	}, func(res protocol.SharedPageStopResponse, err error) {
		switch {
		case err != nil:
			p.app.NotifyError(SharedPageProblem(p.app.Scope, err))
			return
		case res.Later:
			p.app.NotifyInfo(locales.SharedPagesStopLater(p.app.Scope))
		}
		done()
	})
}

// callSharedPages runs do with the active host's client. The host tells every app of a change, so the list follows by itself.
func callSharedPages[T any](p *SharedPagesState, do func(context.Context, *client.Client) (T, error), done func(T, error)) {
	cl := p.app.Client()
	if cl == nil {
		var none T
		done(none, errors.New(locales.DaemonNotConnected(p.app.Scope)))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sharedPageWait)
		defer cancel()
		v, err := do(ctx, cl)
		p.app.Scope.Post(func() { done(v, err) })
	}()
}

// SharedPageProblem says in the user's language why something about shared pages did not work.
func SharedPageProblem(cx *core.Scope, err error) string {
	var problem *protocol.SharedPageError
	if !errors.As(err, &problem) {
		return err.Error()
	}
	switch problem.Code {
	case protocol.SharedPageErrNoServer:
		return locales.SharedPagesNoServer(cx)
	case protocol.SharedPageErrUnreachable:
		return locales.SharedPagesUnreachable(cx)
	case protocol.SharedPageErrUnconfirmed:
		return locales.SharedPagesUnconfirmed(cx)
	case protocol.SharedPageErrNotAServer:
		return locales.SharedPagesNotAServer(cx)
	case protocol.SharedPageErrUnauthorized:
		return locales.SharedPagesUnauthorized(cx)
	case protocol.SharedPageErrNotFound:
		return locales.SharedPagesNotFound(cx)
	case protocol.SharedPageErrTooMany:
		return locales.SharedPagesTooMany(cx)
	case protocol.SharedPageErrNoSpace:
		return locales.SharedPagesNoSpace(cx)
	case protocol.SharedPageErrTooLarge:
		return locales.SharedPagesTooLarge(cx)
	case protocol.SharedPageErrTooOften:
		return locales.SharedPagesTooOften(cx)
	case protocol.SharedPageErrBlocked:
		return locales.SharedPagesBlocked(cx)
	case protocol.SharedPageErrChanged:
		return locales.SharedPagesChanged(cx)
	case protocol.SharedPageErrInUse:
		return locales.SharedPagesInUse(cx)
	}
	return problem.Message
}
