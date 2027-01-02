package state

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/system/computerui"
	"github.com/yldm-ai/kaji/apps/internal/system/errtrack"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const (
	// pageReady is what the page posts once its root is there, and pageLeaves when the user wants the app's own interface back.
	pageReady  = "kaji-ui:ready"
	pageLeaves = "kaji-ui:leave"
	// PageScript tells the page that it runs in the app (insideApp).
	PageScript = "window.kajiApp={contract:1};"
	// pageStart is how long the page may take to start. The slowest part is compiling it.
	pageStart = 90 * time.Second
	// pageAway is how long the app has to be out of sight for an update to load as it returns: whoever only copied a code elsewhere goes on where they were.
	pageAway = 5 * time.Minute
	// askAgain is how long the app waits to ask the computer once more after the first question without an answer, and askRarely the longest it waits after later ones.
	askAgain, askRarely = 5 * time.Second, 5 * time.Minute

	computerUIToast = "computer-ui"
)

// ComputerUIState has the phone show the user interface that its computer hands out (protocol.PhoneUI) in place of its own, so that it changes without a new version of the app. The app around the page keeps its own connection, for notifications, the widget, links and Siri. In the page itself it only knows that it runs in the app.
type ComputerUIState struct {
	app *AppState
	// chosen has the server ID of each computer whose interface the user turned on, by the ID of its entry. An entry whose address leads to another computer by now is not that choice.
	chosen *core.Persisted[map[string]string]
	// refused has the server ID of each computer whose interface the user went back from, by the ID of its entry. It is not offered again.
	refused *core.Persisted[map[string]string]
	store   *computerui.Store
	server  *computerui.Server

	// offered is what the connected computer has, and got how much of it has arrived, in percent.
	offered *core.Signal[string]
	got     *core.Signal[int]
	source  *core.Signal[string]
	shownOf *core.Signal[string]
	aside   *core.Signal[bool]
	ready   *core.Signal[bool]

	// The rest belongs to the UI goroutine.
	host    string
	from    string // the computer whose interface is wanted, empty for none
	shown   protocol.PhoneUI
	next    protocol.PhoneUI // is on the device and waits for a moment to load
	broken  map[string]bool  // revisions that did not start
	invited string           // the revision that was offered last, which is enough for one run of the app
	loads   int
	again   bool // the page that is loading has failed once already
	left    time.Time
	stop    context.CancelFunc
	pulling string
}

func newComputerUIState(cx *core.Scope, s *AppState) *ComputerUIState {
	c := &ComputerUIState{
		app:     s,
		chosen:  core.NewPersisted(cx, "kaji.computerInterfaces", map[string]string{}, core.PersistOptions{}),
		refused: core.NewPersisted(cx, "kaji.computerInterfacesLeft", map[string]string{}, core.PersistOptions{}),
		offered: core.NewSignal(cx, ""),
		got:     core.NewSignal(cx, 0),
		source:  core.NewSignal(cx, ""),
		shownOf: core.NewSignal(cx, ""),
		aside:   core.NewSignal(cx, false),
		ready:   core.NewSignal(cx, false),
		broken:  map[string]bool{},
		stop:    func() {},
	}
	idiom := cx.Env().Idiom()
	if insideApp() || idiom != core.IdiomPhone && idiom != core.IdiomTablet || !canServePages || cx.CacheDir() == "" {
		return c
	}
	c.store = computerui.NewStore(filepath.Join(cx.CacheDir(), "computer-interface"))
	return c
}

// start follows the computer the app is connected to.
func (c *ComputerUIState) start(cx *core.Scope) {
	if c.store == nil {
		return
	}
	cx.Cleanup(func() {
		c.stop()
		if c.server != nil {
			c.server.Close()
		}
	})
	cx.Effect(func() {
		host, from := c.app.ActiveHostID.Get(), c.wanted()
		server, chosen := c.chosen.Get()[host]
		moved := chosen && c.connectedTo() != "" && c.connectedTo() != server
		cx.Untrack(func() {
			if moved {
				c.choose(host, "")
			}
			c.follow(from, host)
		})
	})
	cx.Effect(func() {
		c.wanted()
		if c.app.ConnStatus.Get() == "connected" && c.app.ServerInfo.Get().Features.PhoneUI {
			cx.Untrack(func() { c.ask(askAgain) })
		}
	})
	cx.Effect(func() {
		background := cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() { c.sight(!background) })
	})
}

// connectedTo is the server ID of the computer the app is connected to, empty while it is not (tracked).
func (c *ComputerUIState) connectedTo() string {
	if c.app.ConnStatus.Get() != "connected" {
		return ""
	}
	return c.app.ServerInfo.Get().ServerID
}

// possible reports whether the web view can keep what the page of one computer stores from the page of the next, which has the same address (tracked).
func (c *ComputerUIState) possible() bool {
	return c.store != nil && c.app.Scope.Env().HasIsolatedWebDataStore()
}

// wanted is the computer whose interface the user turned on, if it is the one the app is at, and empty otherwise (tracked).
func (c *ComputerUIState) wanted() string {
	host, live := c.app.ActiveHostID.Get(), c.connectedTo()
	server := c.chosen.Get()[host]
	if server == "" || live != "" && live != server || !c.possible() {
		return ""
	}
	return host + "/" + server
}

// choose keeps the choice for an entry, and forgets it when server is empty.
func (c *ComputerUIState) choose(host, server string) { c.keep(c.chosen, host, server) }

func (c *ComputerUIState) keep(in *core.Persisted[map[string]string], host, server string) {
	all := maps.Clone(in.GetUntracked())
	if all[host] == server {
		return
	}
	if server == "" {
		delete(all, host)
	} else {
		if all == nil {
			all = map[string]string{}
		}
		all[host] = server
	}
	if err := in.Set(all); err != nil {
		c.app.NotifyError(err.Error())
	}
}

// Offered reports whether there is a choice: the computer hands out an interface, or this is the page of one (tracked).
func (c *ComputerUIState) Offered() bool {
	return insideApp() || c.possible() && (c.wanted() != "" || c.offered.Get() != "")
}

// On reports whether the user wants the interface of this computer (tracked).
func (c *ComputerUIState) On() bool { return insideApp() || c.wanted() != "" }

// SetOn turns it on or off for the computer the app is at, and for no other. The page asks the app around it, which goes back to its own interface.
func (c *ComputerUIState) SetOn(on bool) {
	if insideApp() {
		if !on {
			postToApp(pageLeaves)
		}
		return
	}
	clear(c.broken)
	host, chosen, refused := c.app.ActiveHostID.GetUntracked(), "", ""
	if on {
		if chosen = core.Untracked(c.app.Scope, c.connectedTo); chosen == "" {
			return
		}
	} else {
		refused = c.chosen.GetUntracked()[host]
	}
	c.keep(c.refused, host, refused)
	c.choose(host, chosen)
}

// invite offers ui, which the computer wants its phones to show. The user says so once for each computer: the page may use the microphone and the camera, and the computer may be a colleague's. Somebody who may only look on there is not asked.
func (c *ComputerUIState) invite(ui protocol.PhoneUI) {
	info := c.app.ServerInfo.GetUntracked()
	if !ui.On || c.invited == ui.Revision || !core.Untracked(c.app.Scope, c.possible) || !info.Access.Allows(protocol.PermWorkspaceManage) || c.refused.GetUntracked()[c.host] == info.ServerID {
		return
	}
	c.invited = ui.Revision
	s := c.app.Scope
	c.app.Toasts.Show(updateToast(locales.ComputerUiNew(s), locales.ComputerUiLoad(s), func() { c.SetOn(true) }))
}

// Progress is how much of the download has arrived in percent, 0 while there is none (tracked).
func (c *ComputerUIState) Progress() int { return c.got.Get() }

// Source is the address of the page, empty while the app shows its own interface (tracked).
func (c *ComputerUIState) Source() string { return c.source.Get() }

// ShownOf names the computer whose page Source is, for all that the web view keeps of it (tracked).
func (c *ComputerUIState) ShownOf() string { return c.shownOf.Get() }

// Visible reports whether the page is what the user sees (tracked). While it starts, the app's own interface stays in use.
func (c *ComputerUIState) Visible() bool {
	return c.source.Get() != "" && c.ready.Get() && !c.aside.Get()
}

// StepAside shows the app's own interface until the app is opened the next time: a notification or a link leads to a place in it.
func (c *ComputerUIState) StepAside() {
	if c.source.GetUntracked() != "" {
		c.aside.Set(true)
	}
}

// Mounted tells the app around the page that the page works.
func (c *ComputerUIState) Mounted() { postToApp(pageReady) }

// follow goes over to the entry host, and to the interface of the computer from.
func (c *ComputerUIState) follow(from, host string) {
	if host != c.host {
		c.invited = ""
		c.offered.Set("")
	} else if from == c.from {
		return
	}
	c.host, c.from = host, from
	c.cancel()
	c.hide()
	if from == "" {
		return
	}
	if ui, ok := c.store.Load(from); ok {
		c.show(ui)
	}
}

func (c *ComputerUIState) cancel() {
	c.stop()
	c.stop, c.pulling = func() {}, ""
	c.got.Set(0)
}

func (c *ComputerUIState) hide() {
	c.source.Set("")
	c.shownOf.Set("")
	c.aside.Set(false)
	c.shown, c.next = protocol.PhoneUI{}, protocol.PhoneUI{}
	c.app.Toasts.Dismiss(computerUIToast)
}

// show loads ui. A page that fails to start twice gives way to the app's own interface.
func (c *ComputerUIState) show(ui protocol.PhoneUI) {
	if c.broken[ui.Revision] {
		return
	}
	if c.server == nil {
		server, err := computerui.NewServer(c.store, c.dial)
		if err != nil {
			errtrack.Failure("interface of the computer: no port", err)
			return
		}
		c.server = server
	}
	c.shown, c.next, c.again = ui, protocol.PhoneUI{}, false
	c.app.Toasts.Dismiss(computerUIToast)
	c.load()
}

// load opens the page from its start. The address is a new one each time, since a web view that is given the one it has does nothing.
func (c *ComputerUIState) load() {
	c.ready.Set(false)
	c.loads++
	load := c.loads
	c.shownOf.Set(computerui.Name(c.from))
	c.source.Set(c.server.Show(c.shown) + "&load=" + strconv.Itoa(load))
	time.AfterFunc(pageStart, func() {
		c.app.Scope.Post(func() {
			// A suspended app does not start its page either.
			if load == c.loads && !c.ready.GetUntracked() && c.left.IsZero() && c.source.GetUntracked() != "" {
				c.failed(errors.New("it did not start"))
			}
		})
	})
}

// failed loads the page once more before it gives up.
func (c *ComputerUIState) failed(err error) {
	if c.again {
		c.fail(err)
		return
	}
	c.again = true
	c.load()
}

func (c *ComputerUIState) fail(err error) {
	errtrack.Failure("interface of the computer", err)
	c.broken[c.shown.Revision] = true
	c.hide()
	c.app.NotifyError(locales.ComputerUiBroken(c.app.Scope))
}

// PageMessage takes what the page posts.
func (c *ComputerUIState) PageMessage(message string) {
	switch message {
	case pageReady:
		c.again = false
		c.ready.Set(true)
	case pageLeaves:
		c.SetOn(false)
	}
}

// PageFailed takes an error of the web view. When the process of a page ended, the web view loads the address again that the page was at, which opens nothing without the key, so the page starts anew here.
func (c *ComputerUIState) PageFailed(err error) {
	if c.source.GetUntracked() == "" {
		return
	}
	if !c.ready.GetUntracked() || errors.Is(err, core.ErrWebProcessGone) {
		c.ready.Set(false)
		// The system ends the page and closes the port of an app that is out of sight. sight loads it again.
		if c.left.IsZero() {
			c.failed(err)
		}
	}
}

// sight follows the app out of sight and back.
func (c *ComputerUIState) sight(seen bool) {
	if !seen {
		c.left = time.Now()
		c.aside.Set(false)
		return
	}
	left := c.left
	c.left = time.Time{}
	if left.IsZero() || c.server == nil {
		return
	}
	if err := c.server.Listen(); err != nil {
		c.fail(err)
		return
	}
	switch {
	case c.source.GetUntracked() == "":
	case c.next.Revision != "" && time.Since(left) >= pageAway:
		c.show(c.next)
	case !strings.HasPrefix(c.source.GetUntracked(), c.server.Show(c.shown)+"&") || !c.ready.GetUntracked():
		// Another program took the port, or the page ended or was still starting when the app was left.
		c.again = false
		c.load()
	}
}

// ask asks the computer what it hands out, and once more after again when there is no answer: a daemon that just started may not have reached the control computer yet, which knows.
func (c *ComputerUIState) ask(again time.Duration) {
	cl, host := c.app.Client(), c.host
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		ui, err := cl.PhoneUI(ctx)
		if err != nil {
			time.Sleep(again)
		}
		c.app.Scope.Post(func() {
			switch {
			case c.app.Client() != cl || c.host != host:
			case err != nil:
				c.ask(min(2*again, askRarely))
			default:
				c.take(ui)
			}
		})
	}()
}

// take is told what the connected computer hands out now, and gets it when the user wants it.
func (c *ComputerUIState) take(ui protocol.PhoneUI) {
	if c.store == nil {
		return
	}
	c.offered.Set(ui.Revision)
	if ui.Revision == "" {
		c.invited = ""
		c.cancel()
		if c.from != "" {
			c.store.Drop(c.from)
		}
		c.hide()
		return
	}
	if c.from == "" {
		c.invite(ui)
		return
	}
	if ui.Revision == c.shown.Revision || ui.Revision == c.next.Revision || ui.Revision == c.pulling || c.broken[ui.Revision] {
		return
	}
	cl, from := c.app.Client(), c.from
	if cl == nil {
		return
	}
	c.cancel()
	ctx, stop := context.WithCancel(context.Background())
	c.stop, c.pulling = stop, ui.Revision
	total, got, told := int64(0), int64(0), 0
	for _, f := range ui.Files {
		total += f.Size
	}
	go func() {
		err := c.store.Keep(ctx, from, ui, func(ctx context.Context, f protocol.PhoneUIFile, w io.Writer) error {
			return cl.ReadPhoneUIFile(ctx, f, countWriter{w, func(n int) {
				got += int64(n)
				if now := int(got * 100 / max(total, 1)); now > told {
					told = now
					c.app.Scope.Post(func() {
						if ctx.Err() != nil {
							return
						}
						c.got.Set(now)
						if c.source.GetUntracked() == "" {
							// Nothing else tells of the first download on the page where it was accepted.
							c.app.Toasts.Show(loadingToast(locales.ComputerUiLoading(c.app.Scope, strconv.Itoa(now))))
						}
					})
				}
			}})
		})
		c.app.Scope.Post(func() {
			if ctx.Err() != nil {
				return
			}
			c.cancel()
			if err != nil {
				c.app.Toasts.Dismiss(computerUIToast)
				errtrack.Failure("interface of the computer: download", err)
				if errors.Is(err, computerui.ErrTooNew) {
					c.app.NotifyError(locales.ComputerUiTooNew(c.app.Scope))
				}
				return
			}
			c.arrived(ui)
		})
	}()
}

// arrived shows ui at once where no page shows yet. Otherwise the user says when, as loading it takes the place they are at.
func (c *ComputerUIState) arrived(ui protocol.PhoneUI) {
	store, shown := c.store, c.shown
	go store.Tidy(shown)
	if c.source.GetUntracked() == "" {
		c.show(ui)
		return
	}
	c.next = ui
	s := c.app.Scope
	c.app.Toasts.Show(updateToast(locales.ComputerUiNew(s), locales.ComputerUiLoad(s), func() {
		if c.next.Revision != "" {
			c.show(c.next)
		}
	}))
}

func loadingToast(title string) ui.ToastContent {
	return ui.ToastContent{ID: computerUIToast, Title: title, Duration: -1}
}

func updateToast(title, action string, press func()) ui.ToastContent {
	return ui.ToastContent{ID: computerUIToast, Title: title, Action: action, OnAction: press, Duration: -1}
}

func (c *ComputerUIState) dial(ctx context.Context) (relay.Transport, string, error) {
	s := c.app
	s.mu.Lock()
	cl, host := s.client, s.clientHost
	s.mu.Unlock()
	if cl == nil {
		return nil, "", errForwardOffline
	}
	to, err := cl.OpenTransport(ctx)
	// A pairing that was just made has a credential by now that the connection did not start with.
	return to, cmp.Or(host.Token, cl.AuthToken()), err
}

type countWriter struct {
	io.Writer
	wrote func(int)
}

func (w countWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.wrote(n)
	return n, err
}
