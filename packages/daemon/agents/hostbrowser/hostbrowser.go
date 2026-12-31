//go:build !js

// Package hostbrowser is the browser of a host that no app with a browser is connected to. It runs a Chrome or Chromium that is installed there, without a window, for the browser_* tools. Nothing runs until a session opens a page, and it stops when no session has used it for a while. It is reached over a pipe that only the daemon holds, so no port opens. Every session has pages, cookies and storage of its own, and what Chrome writes to the disk goes when it stops.
package hostbrowser

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/browserauto"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	defaultIdle = 15 * time.Minute
	// maxPages is how many tabs have a live page; the others keep their address and load it again when they are used.
	maxPages = 8
	// maxTabs is how many tabs a session keeps; its one unused for longest goes first. A tab that rests costs next to nothing.
	maxTabs = 50
)

// Commands are the browser commands it can run. Nobody sits at it, so a tab cannot be handed to the user.
var Commands = slices.DeleteFunc(slices.Clone(protocol.BrowserAutomationCommandNames), func(name string) bool {
	return name == protocol.BrowserCmdHandOver || name == protocol.BrowserCmdWaitForUser
})

// Browser is the one browser of a host.
type Browser struct {
	// dir has a folder for each run with everything that Chrome writes in it. It exists only while the browser runs.
	dir  string
	find func() (string, error)
	idle time.Duration
	// PublicOnly says which sessions reach nothing but the internet: neither this computer nor its local network. It is asked for each connection. Nil is none.
	PublicOnly func(session string) bool
	// ownPort reports whether the daemon listens on a port of this computer. No session reaches it there, since the daemon trusts connections from its own computer.
	ownPort func(port uint16) bool

	// starting is held while the browser starts or stops.
	starting sync.Mutex

	mu       sync.Mutex
	run      *run
	tabs     []*tab
	sessions map[string]*session
	busy     int
	timer    *time.Timer
	closed   bool
	refs     browserauto.RefStore
	// frames are the frames within pages, with the page they belong to.
	frames map[cdp.FrameID]target.ID
}

// session is what the browser keeps of a session until that ends. Browser.mu guards it.
type session struct {
	// busy counts its commands that run, and used is when the last one ended.
	busy int
	used time.Time
	// cookies are the ones it had when its pages were last put to rest. They stay in memory.
	cookies []*network.CookieParam
}

// New returns the browser that keeps what it writes in dir, a folder of its own.
func New(dir string) *Browser {
	return &Browser{dir: dir, sessions: map[string]*session{}, find: Find, idle: defaultIdle, ownPort: listensOn}
}

// Installed is the browser that would run, or why there is none.
func (b *Browser) Installed() (string, error) { return b.find() }

// Running reports whether the browser runs now.
func (b *Browser) Running() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.run.alive()
}

// Tidy removes what a browser left behind whose daemon was killed.
func (b *Browser) Tidy() error {
	b.starting.Lock()
	defer b.starting.Unlock()
	b.mu.Lock()
	runs := b.run != nil
	b.mu.Unlock()
	if runs {
		return nil
	}
	return removeAll(b.dir)
}

// Stop ends the browser. Its tabs keep their addresses and load them again when their sessions use them.
func (b *Browser) Stop() { b.end(func() bool { return true }) }

// Forget ends the browser together with the tabs and cookies of all sessions.
func (b *Browser) Forget() {
	b.mu.Lock()
	b.tabs = nil
	clear(b.sessions)
	b.mu.Unlock()
	b.Stop()
}

// Close is Forget for good.
func (b *Browser) Close() {
	b.mu.Lock()
	b.closed = true
	if b.timer != nil {
		b.timer.Stop()
	}
	b.mu.Unlock()
	b.Forget()
}

// EndSession closes the pages of a session and forgets its cookies and downloads. The browser stops when no other session has a tab.
func (b *Browser) EndSession(name string) {
	b.mu.Lock()
	r := b.run
	known := b.sessions[name] != nil
	b.mu.Unlock()
	if !known {
		return
	}
	drop := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.sessions, name)
		for _, t := range slices.Clone(b.tabs) {
			if t.session == name {
				b.dropLocked(t)
			}
		}
	}
	if r == nil {
		drop()
		return
	}
	r.endScope(name, func() bool { drop(); return true })
	b.end(func() bool { return b.busy == 0 && len(b.tabs) == 0 })
}

func (b *Browser) end(when func() bool) {
	b.starting.Lock()
	defer b.starting.Unlock()
	b.endLocked(when)
}

// endLocked stops the browser and removes what it wrote. b.starting is held, and when is asked under b.mu.
func (b *Browser) endLocked(when func() bool) {
	b.mu.Lock()
	r := b.run
	if r == nil || !when() {
		b.mu.Unlock()
		return
	}
	b.run = nil
	b.endDownloadsLocked()
	for _, t := range b.tabs {
		t.forgetPage()
	}
	closed := b.closed
	b.mu.Unlock()
	if !closed {
		r.eachScope(func(name string, cookies []*network.CookieParam) { b.keepCookies(name, cookies) })
	}
	r.stop()
	// Only one run is there at a time. If that fails, the next start or Tidy removes it.
	_ = removeAll(b.dir)
}

// keepCookies keeps the cookies of a session whose pages rest.
func (b *Browser) keepCookies(name string, cookies []*network.CookieParam) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.sessions[name]; s != nil {
		s.cookies = cookies
	}
}

// removeAll removes a folder into which a process that is just ending may still write.
func removeAll(dir string) error {
	var err error
	for range 20 {
		if err = os.RemoveAll(dir); err == nil {
			if _, gone := os.Lstat(dir); errors.Is(gone, os.ErrNotExist) {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// begin counts a command of a session that runs, and the returned function its end. After the last one the browser stops when idle passes.
func (b *Browser) begin(name string) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy++
	if b.timer != nil {
		b.timer.Stop()
	}
	s := b.sessions[name]
	if s == nil {
		s = &session{}
		b.sessions[name] = s
	}
	s.busy++
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		s.busy--
		s.used = time.Now()
		b.busy--
		if b.run == nil {
			return
		}
		if b.busy > 0 {
			go b.restSessions(b.run)
			return
		}
		idle := b.idle
		if len(b.sessions) == 0 {
			idle = 0
		}
		b.timer = time.AfterFunc(idle, func() { b.end(func() bool { return b.busy == 0 }) })
	}
}

// restSessions closes the pages of sessions that have not used them for idle, since others can keep the browser busy for days.
func (b *Browser) restSessions(r *run) {
	b.mu.Lock()
	var names []string
	for name, s := range b.sessions {
		if s.busy == 0 && time.Since(s.used) >= b.idle {
			names = append(names, name)
		}
	}
	b.mu.Unlock()
	for _, name := range names {
		r.restScope(name, func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			s := b.sessions[name]
			if s == nil || s.busy > 0 || b.run != r {
				return false
			}
			for _, t := range b.tabs {
				if t.session == name {
					b.closePage(t)
				}
			}
			return true
		}, func(cookies []*network.CookieParam) { b.keepCookies(name, cookies) })
	}
}

// running returns the browser, which it starts when it does not run.
func (b *Browser) running() (*run, error) {
	b.starting.Lock()
	defer b.starting.Unlock()
	b.mu.Lock()
	r, closed := b.run, b.closed
	b.mu.Unlock()
	if closed {
		return nil, errors.New("the daemon is shutting down")
	}
	if r.alive() {
		return r, nil
	}
	// One that crashed is cleaned up like one that is stopped.
	b.endLocked(func() bool { return true })
	path, err := b.find()
	if err != nil {
		return nil, err
	}
	if err := removeAll(b.dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return nil, err
	}
	// Each run has another folder, so that whoever clears up after a daemon that was killed never meets the browser of the next one.
	dir, err := os.MkdirTemp(b.dir, "")
	if err != nil {
		return nil, err
	}
	note := func(ev any) {
		b.noteTarget(ev)
		b.noteDownload(ev)
	}
	if r, err = start(path, dir, b.ownPort, note); err != nil {
		_ = removeAll(b.dir)
		return nil, err
	}
	b.mu.Lock()
	b.run = r
	b.mu.Unlock()
	return r, nil
}

// tabsOf counts the tabs of a session. b.mu is held.
func (b *Browser) tabsOf(session string) int {
	n := 0
	for _, t := range b.tabs {
		if t.session == session {
			n++
		}
	}
	return n
}

// addTab adds a tab and lets go of the one that was unused for longest when the session has too many. Tabs that other sessions left open neither count nor go.
func (b *Browser) addTab(workspace, session string) (*tab, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tabsOf(session) >= maxTabs {
		old := b.leastUsed(func(t *tab) bool { return t.session == session })
		if old == nil {
			return nil, fmt.Errorf("this session has %d tabs that are all in use; close some with browser_close_tab", maxTabs)
		}
		b.dropLocked(old)
		old.mu.Unlock()
	}
	t := &tab{id: uuid.NewString(), workspace: workspace, session: session, url: blank, used: time.Now()}
	b.tabs = append(b.tabs, t)
	return t, nil
}

// leastUsed returns, locked, the tab that fits and no command uses now, whose last use is longest ago.
func (b *Browser) leastUsed(fits func(*tab) bool) *tab {
	byAge := slices.Clone(b.tabs)
	slices.SortStableFunc(byAge, func(x, y *tab) int { return x.used.Compare(y.used) })
	for _, t := range byAge {
		if t.mu.TryLock() {
			if fits(t) {
				return t
			}
			t.mu.Unlock()
		}
	}
	return nil
}

// restPages puts pages beyond maxPages to rest, the ones unused for longest first.
func (b *Browser) restPages() {
	b.mu.Lock()
	defer b.mu.Unlock()
	live := 0
	for _, t := range b.tabs {
		if t.ctx != nil {
			live++
		}
	}
	for ; live > maxPages; live-- {
		t := b.leastUsed(func(t *tab) bool { return t.ctx != nil })
		if t == nil {
			return
		}
		b.closePage(t)
		t.mu.Unlock()
	}
}

// closePage closes the page of a tab, which keeps its address. b.mu is held.
func (b *Browser) closePage(t *tab) {
	if t.cancel != nil {
		go t.cancel()
	}
	t.forgetPage()
	b.refs.Clear(t.id)
}

// dropLocked removes a tab with the files it gave.
func (b *Browser) dropLocked(t *tab) {
	b.closePage(t)
	b.tabs = slices.DeleteFunc(b.tabs, func(o *tab) bool { return o == t })
	for _, f := range t.files {
		if f.state == protocol.BrowserDownloadRunning {
			b.cancelLocked(f.id)
		}
		b.forgetFileLocked(f.id)
	}
}

// noteTarget keeps the address and title of the tabs, and makes a tab of a page that another page opened. It is called from the browser's event loop, so it must not wait for the browser.
func (b *Browser) noteTarget(ev any) {
	var info *target.Info
	switch ev := ev.(type) {
	case *target.EventTargetCreated:
		info = ev.TargetInfo
	case *target.EventTargetInfoChanged:
		info = ev.TargetInfo
	case *target.EventTargetDestroyed:
		b.mu.Lock()
		defer b.mu.Unlock()
		// A page that closed itself, as a sign-in window does. The tabs that Kaji closes have let go of their page before.
		if i := slices.IndexFunc(b.tabs, func(t *tab) bool { return t.target == ev.TargetID }); i >= 0 {
			b.tabs[i].closedItself = true
			b.dropLocked(b.tabs[i])
		}
		return
	default:
		return
	}
	if info.Type != "page" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if i := slices.IndexFunc(b.tabs, func(t *tab) bool { return t.target == info.TargetID }); i >= 0 {
		t := b.tabs[i]
		if t.failed == "" {
			t.url, t.title = cmp.Or(info.URL, t.url), info.Title
		}
		return
	}
	if info.OpenerID == "" || info.Attached {
		return
	}
	if i := slices.IndexFunc(b.tabs, func(t *tab) bool { return t.target == info.OpenerID }); i >= 0 {
		from := b.tabs[i]
		// A page that nobody has used yet does not rest, so all sessions together count for those.
		live := 0
		for _, t := range b.tabs {
			if t.target != "" {
				live++
			}
		}
		if live >= maxTabs || b.tabsOf(from.session) >= maxTabs {
			b.closeTargetLocked(info.TargetID)
			return
		}
		b.tabs = append(b.tabs, &tab{id: uuid.NewString(), workspace: from.workspace, session: from.session, opener: from, url: cmp.Or(info.URL, blank), title: info.Title, target: info.TargetID, used: time.Now()})
	}
}

// refreshTitles asks the browser for the titles of its pages. It tells about a new address at once, and not always about the title that the page gives itself afterwards.
func (b *Browser) refreshTitles() {
	b.mu.Lock()
	r := b.run
	b.mu.Unlock()
	if !r.alive() {
		return
	}
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer cancel()
	res, err := chromedp.CallBrowser(ctx, target.GetTargets, target.GetTargetsParams{})
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, info := range res.TargetInfos {
		if i := slices.IndexFunc(b.tabs, func(t *tab) bool { return t.target == info.TargetID }); i >= 0 && b.tabs[i].failed == "" {
			b.tabs[i].url, b.tabs[i].title = cmp.Or(info.URL, b.tabs[i].url), info.Title
		}
	}
}

// closeTargetLocked closes a page that is no tab.
func (b *Browser) closeTargetLocked(id target.ID) {
	r := b.run
	if r == nil {
		return
	}
	// The event loop that called must go on for the answer.
	go func() {
		ctx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
		defer cancel()
		_, _ = chromedp.CallBrowser(ctx, target.CloseTarget, target.CloseTargetParams{TargetID: id})
	}()
}
