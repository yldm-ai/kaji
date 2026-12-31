//go:build !js

package hostbrowser

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/inspector"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browserauto"
)

const (
	blank = "about:blank"
	// loadTimeout is how long a command waits for a page to load; a slower one goes on loading.
	loadTimeout = 10 * time.Second
)

// tab is one tab. mu is held by the command that uses it; the rest is guarded by Browser.mu.
type tab struct {
	mu sync.Mutex

	id, workspace string
	// session is whose tab it is.
	session    string
	url, title string
	// failed says why the last page could not be loaded.
	failed string
	used   time.Time

	// ctx and target are the live page. A page that another one opened has only a target until a command uses it.
	ctx    context.Context
	cancel context.CancelFunc
	target target.ID
	// closedItself says that the page closed itself, which ends the tab.
	closedItself bool
	// opener is the tab whose page opened this one.
	opener *tab
	// width and height are the size that a command gave the page, 0 for the usual one.
	width, height int
	// files are what its pages gave, and held says that they wanted to give more.
	files []*download
	held  bool
}

func (t *tab) forgetPage() { t.ctx, t.cancel, t.target = nil, nil, "" }

var errTabClosed = errors.New("the tab was closed")

// open gives t, which the caller has locked, a live page. load says whether a page that rested loads its address again.
func (b *Browser) open(t *tab, load bool) error {
	r, err := b.running()
	if err != nil {
		return err
	}
	b.mu.Lock()
	ctx, adopt, address := t.ctx, t.target, t.url
	width, height := t.width, t.height
	b.mu.Unlock()
	if ctx != nil && ctx.Err() == nil {
		return nil
	}
	parent, err := r.scope(t.session, func() ([]*network.CookieParam, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		s := b.sessions[t.session]
		if s == nil {
			return nil, false
		}
		return s.cookies, true
	}, func() bool { return b.PublicOnly != nil && b.PublicOnly(t.session) })
	if err != nil {
		return err
	}
	var cancel context.CancelFunc
	if adopt != "" {
		ctx, cancel = chromedp.NewContext(r.ctx, chromedp.WithTargetID(adopt))
		if err = b.prepareWithin(ctx, cancel, r); err != nil {
			cancel()
		} else {
			load = false
		}
	}
	if adopt == "" || err != nil {
		ctx, cancel = chromedp.NewContext(parent)
		if err = b.prepareWithin(ctx, cancel, r); err != nil {
			cancel()
			return err
		}
	}
	b.mu.Lock()
	if !slices.Contains(b.tabs, t) || b.run != r {
		b.mu.Unlock()
		cancel()
		return errTabClosed
	}
	t.ctx, t.cancel, t.target = ctx, cancel, chromedp.FromContext(ctx).Target.TargetID
	b.mu.Unlock()
	b.restPages()
	if width > 0 {
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(int64(width), int64(height))); err != nil {
			return err
		}
	}
	if load && address != blank {
		return b.load(t, address, chromedp.Navigate(address))
	}
	return nil
}

// prepareWithin is prepare with an end for a browser that hangs. ctx lives as long as the page, so it gets no deadline of its own.
func (b *Browser) prepareWithin(ctx context.Context, cancel context.CancelFunc, r *run) error {
	late := time.AfterFunc(startTimeout, func() { go cancel() })
	defer late.Stop()
	return b.prepare(ctx, r)
}

// prepare opens the page of ctx and sets it up before a site runs in it.
func (b *Browser) prepare(ctx context.Context, r *run) error {
	if err := chromedp.Do(ctx); err != nil {
		return err
	}
	call := func(fn func(context.Context)) {
		go func() {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			fn(ctx)
		}()
	}
	top := chromedp.FromContext(ctx).Target.TargetID
	err := chromedp.Listen(ctx, func(ev any) {
		b.noteFrame(ev, top)
		switch ev := ev.(type) {
		case *page.EventJavascriptDialogOpening:
			// Nobody sees the dialogs of a page that no command works on, and the page stands still until they are answered. RuntimeScript answers the others.
			accept := ev.Type == page.DialogTypeAlert || ev.Type == page.DialogTypeBeforeunload
			call(func(ctx context.Context) {
				_, _ = chromedp.Call(ctx, page.HandleJavaScriptDialog, page.HandleJavaScriptDialogParams{Accept: accept})
			})
		case *inspector.EventTargetCrashed:
			call(func(context.Context) { b.crashed(ctx) })
		case *fetch.EventRequestPaused:
			call(func(ctx context.Context) {
				_, _ = chromedp.Call(ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: ev.RequestID})
			})
		case *fetch.EventAuthRequired:
			answer := &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseDefault}
			if ev.AuthChallenge.Source == fetch.AuthChallengeSourceProxy && r.signIn != nil {
				password, _ := r.signIn.Password()
				answer = &fetch.AuthChallengeResponse{Response: fetch.AuthChallengeResponseResponseProvideCredentials, Username: r.signIn.Username(), Password: password}
			}
			call(func(ctx context.Context) {
				_, _ = chromedp.Call(ctx, fetch.ContinueWithAuth, fetch.ContinueWithAuthParams{RequestID: ev.RequestID, AuthChallengeResponse: answer})
			})
		}
	})
	if err != nil {
		return err
	}
	if _, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{Source: browserauto.RuntimeScript}); err != nil {
		return err
	}
	// Chrome takes no password for a proxy on its command line, so its question for one is answered.
	if r.signIn != nil {
		handle := true
		if _, err := chromedp.Call(ctx, fetch.Enable, fetch.EnableParams{HandleAuthRequests: &handle}); err != nil {
			return err
		}
	}
	return nil
}

// crashed lets the next command load the page of ctx again.
func (b *Browser) crashed(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.tabs {
		if t.ctx == ctx {
			b.closePage(t)
		}
	}
}

// load runs an action that loads a page and waits for it. A page that is still loading after loadTimeout is no failure.
func (b *Browser) load(t *tab, address string, action chromedp.Action[chromedp.Void]) error {
	b.refs.Clear(t.id)
	gave := func() int {
		b.mu.Lock()
		defer b.mu.Unlock()
		if t.held {
			return len(t.files) + 1
		}
		return len(t.files)
	}
	before := gave()
	b.mu.Lock()
	t.failed = ""
	parent, r := t.ctx, b.run
	b.mu.Unlock()
	if parent == nil || r == nil {
		return errTabClosed
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(parent, loadTimeout)
	defer cancel()
	err := chromedp.Do(ctx, action)
	if err == nil || errors.Is(err, context.DeadlineExceeded) && parent.Err() == nil {
		return nil
	}
	if parent.Err() != nil {
		return errTabClosed
	}
	why := err.Error()
	if failed := (*chromedp.LoadError)(nil); errors.As(err, &failed) {
		why = failed.ErrorText
	}
	// An address that gives a file leaves the page as it is.
	if why == "net::ERR_ABORTED" {
		for range 10 {
			if gave() > before {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// Chrome knows only that its proxy gave nothing.
	if g := r.guardOf(t.session); g != nil && slices.Contains([]string{"net::ERR_TUNNEL_CONNECTION_FAILED", "net::ERR_EMPTY_RESPONSE", "net::ERR_CONNECTION_RESET", "net::ERR_CONNECTION_CLOSED"}, why) {
		if err := g.failedSince(start); err != nil {
			why = reason(err)
		}
	}
	b.mu.Lock()
	t.failed, t.url, t.title = why, address, ""
	b.mu.Unlock()
	return nil
}

// closedItself reports whether t is gone because its page closed itself, not because somebody closed the tab or the browser. The connection to the page can end a moment before the browser says so.
func (b *Browser) closedItself(t *tab) bool {
	for range 20 {
		b.mu.Lock()
		itself, open := t.closedItself, t.ctx != nil
		b.mu.Unlock()
		if itself || !open {
			return itself
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// eval runs script in the page and returns its JSON result.
func (b *Browser) eval(t *tab, script string, timeout time.Duration) (string, error) {
	b.mu.Lock()
	parent := t.ctx
	b.mu.Unlock()
	if parent == nil || parent.Err() != nil {
		return "", errTabClosed
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	yes := true
	res, err := chromedp.Call(ctx, runtime.Evaluate, runtime.EvaluateParams{Expression: script, ReturnByValue: &yes, AwaitPromise: &yes, UserGesture: &yes})
	switch {
	case parent.Err() != nil:
		return "", errTabClosed
	case errors.Is(err, context.DeadlineExceeded):
		return "", errors.New("the page did not answer within " + timeout.String())
	case err != nil:
		return "", err
	case res.ExceptionDetails != nil:
		text := res.ExceptionDetails.Text
		if e := res.ExceptionDetails.Exception; e != nil && e.Description != "" {
			text = e.Description
		}
		return "", errors.New(strings.TrimSpace(text))
	case res.Result == nil || len(res.Result.Value) == 0:
		return "null", nil
	}
	return string(res.Result.Value), nil
}
