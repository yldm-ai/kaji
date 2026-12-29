//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startBrowserPhone is a phone that shows its toasts.
func startBrowserPhone(t *testing.T) (*AppState, *nsgotest.App) {
	t.Helper()
	var phone *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return ui.Toasts{Toaster: phone.Toasts}
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), nsgotest.Storage(map[string]string{}), nsgotest.Secrets(map[string]string{}))
	return phone, app
}

// pairBrowserPhone pairs the phone with d, waits for the connection and returns the computer's entry.
func pairBrowserPhone(t *testing.T, phone *AppState, app *nsgotest.App, d *server.Daemon, preset protocol.AccessPreset, name string) HostEntry {
	t.Helper()
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: preset})
	if err != nil {
		t.Fatal(err)
	}
	gen := phone.ConnGen.GetUntracked()
	app.Post(func() {
		if err := phone.AddHostFromPairing(inv.Link, name); err != nil {
			t.Error(err)
		}
	})
	app.WaitUntil(10*time.Second, func() bool {
		return phone.ConnGen.GetUntracked() > gen && phone.ConnStatus.GetUntracked() == "connected"
	})
	host, ok := phone.savedHost(phone.ActiveHostID.GetUntracked())
	if !ok || host.Name != name {
		t.Fatalf("connected to %+v, want %s", host, name)
	}
	return host
}

func openBrowserTab(app *nsgotest.App, phone *AppState, rawURL string) string {
	var id string
	app.Post(func() { id = phone.Browser.OpenTab("ws", rawURL, true, false).ID })
	app.Settle()
	return id
}

func browserTabNow(t *testing.T, phone *AppState, id string) BrowserTab {
	t.Helper()
	tab, ok := phone.Browser.Tab(id)
	if !ok {
		t.Fatal("the tab is gone")
	}
	return tab
}

// fetchPage loads a tab's address as its web view does.
func fetchPage(rawURL string) (string, error) {
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := hc.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// waitClosed waits until nothing listens at a tab's address. A process the daemon of the test starts at that moment holds a closed listener open until it runs its own program.
func waitClosed(t *testing.T, app *nsgotest.App, rawURL string) {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(5*time.Second, func() bool {
		c, err := net.DialTimeout("tcp", u.Host, time.Second)
		if err != nil {
			return true
		}
		_ = c.Close()
		return false
	})
}

func startDevServer(t *testing.T, body string) (page string, hits *atomic.Int32) {
	t.Helper()
	hits = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, body+" "+r.URL.RequestURI())
	}))
	t.Cleanup(srv.Close)
	return strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), hits
}

// A server that listens on the computer's loopback address opens in the phone's browser through the phone's connection, under the address it has on the computer.
func TestBrowserReachesTheComputersLoopback(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOwner, "Workstation")
	page, _ := startDevServer(t, "dev server")
	page += "/app?x=1"

	first := openBrowserTab(app, phone, "")
	app.Post(func() { phone.Browser.Navigate(first, page) })
	app.Settle()
	tab := browserTabNow(t, phone, first)
	if tab.URL != page || tab.SourceURL == page || !strings.HasPrefix(tab.SourceURL, "http://127.0.0.1:") {
		t.Fatalf("the tab shows %q and loads %q", tab.URL, tab.SourceURL)
	}
	forward := phone.Browser.forwards[first][0].browserForward
	load := func(when string) {
		t.Helper()
		if body, err := fetchPage(tab.SourceURL); err != nil || body != "dev server /app?x=1" {
			forward.failMu.Lock()
			defer forward.failMu.Unlock()
			t.Fatalf("%s: got %q, %v; the forward says %q", when, body, err, forward.failed)
		}
	}
	load("first load")
	for range 5 {
		load("on the same tunnel")
	}

	// What the web view reports is shown as the computer's address.
	app.Post(func() { phone.Browser.NoteNavigation(first, core.WebNavigation{URL: tab.SourceURL + "#top"}) })
	app.Settle()
	if got := browserTabNow(t, phone, first).URL; got != page+"#top" {
		t.Fatalf("the address shows %q", got)
	}

	if ip := forward.listener.Addr().(*net.TCPAddr).IP; !ip.IsLoopback() {
		t.Fatalf("the forward listens on %v", ip)
	}
	// The computer closes an idle tunnel, and iOS a suspended app's listeners.
	_ = forward.tunnel.Close()
	load("after the tunnel closed")
	app.Post(phone.Browser.relisten)
	app.Settle()
	tab = browserTabNow(t, phone, first)
	forward = phone.Browser.forwards[first][0].browserForward
	load("after listening again")

	// A port that another program took while the app was suspended is replaced.
	_ = forward.listener.Close()
	waitClosed(t, app, tab.SourceURL)
	taken, err := net.Listen("tcp4", forward.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	app.Post(phone.Browser.relisten)
	app.Settle()
	if moved := browserTabNow(t, phone, first); moved.SourceURL == tab.SourceURL || moved.URL != tab.URL {
		t.Fatalf("the tab shows %q and still loads %q", moved.URL, moved.SourceURL)
	}
	app.Post(func() { phone.Browser.Navigate(first, page) })
	app.Settle()
	tab = browserTabNow(t, phone, first)
	forward = phone.Browser.forwards[first][0].browserForward
	load("on another port")

	// Tabs on one port share it until the last of them closes.
	second := openBrowserTab(app, phone, page)
	if got := browserTabNow(t, phone, second).SourceURL; got != tab.SourceURL {
		t.Fatalf("a second tab loads %q, the first %q", got, tab.SourceURL)
	}
	app.Post(func() { phone.Browser.CloseTab(first) })
	app.Settle()
	load("with one tab left")
	app.Post(func() { phone.Browser.CloseTab(second) })
	app.Settle()
	waitClosed(t, app, tab.SourceURL)

	// A tab opened again goes to the computer like before, not to a server of this device.
	app.Post(func() {
		phone.SelectedWorkspaceID.Set("ws")
		phone.Browser.ReopenTab()
	})
	app.Settle()
	again := browserTabNow(t, phone, phone.Browser.Active.GetUntracked()["ws"])
	if body, err := fetchPage(again.SourceURL); again.URL != page || again.SourceURL == page || again.HostID == "" || err != nil || body != "dev server /app?x=1" {
		t.Fatalf("the tab opened again is %+v and gets %q, %v", again, body, err)
	}
	app.Post(func() { phone.Browser.CloseTab(again.ID) })
	app.Settle()

	// Any other address loads as it is.
	if got := browserTabNow(t, phone, openBrowserTab(app, phone, "https://example.com/")); got.SourceURL != "https://example.com/" || len(phone.Browser.forwards) != 0 {
		t.Fatalf("a public page loads %q with %d forwards", got.SourceURL, len(phone.Browser.forwards))
	}
}

// Leaving a computer closes its ports, so nothing of its pages reaches the next one, and coming back opens them again.
func TestBrowserForwardsStayWithTheirComputer(t *testing.T) {
	studio, _ := startPairingDaemon(t)
	attic, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	home := pairBrowserPhone(t, phone, app, studio, protocol.PresetOwner, "Studio")
	page, hits := startDevServer(t, "studio")
	app.Post(func() { phone.BrowserURL.Set(page) })
	id := openBrowserTab(app, phone, page)
	before := browserTabNow(t, phone, id)
	if _, err := fetchPage(before.SourceURL); err != nil {
		t.Fatal(err)
	}

	pairBrowserPhone(t, phone, app, attic, protocol.PresetOwner, "Attic")
	if tab := browserTabNow(t, phone, id); !tab.Away || tab.SourceURL != "" || tab.URL != page {
		t.Fatalf("the tab of the other computer is %+v", tab)
	}
	waitClosed(t, app, before.SourceURL)
	if got := phone.BrowserURL.GetUntracked(); got != "" {
		t.Fatalf("the next workspace would open %q of the other computer", got)
	}
	stale, err := openBrowserForward(phone, home.ID, "localhost", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer stale.close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := stale.dial(ctx); !errors.Is(err, errForwardOffline) {
		t.Fatalf("a forward to the computer the phone left used the connection to another: %v", err)
	}

	home, _ = phone.savedHost(home.ID)
	was := hits.Load()
	go phone.ConnectHost(home)
	app.WaitUntil(10*time.Second, func() bool {
		tab, _ := phone.Browser.Tab(id)
		return !tab.Away && tab.SourceURL != ""
	})
	if body, err := fetchPage(browserTabNow(t, phone, id).SourceURL); err != nil || body != "studio /" || hits.Load() != was+1 {
		t.Fatalf("back on the computer: got %q, %v", body, err)
	}
}

// A device whose access does not include tunnels is told so and reaches nothing.
func TestBrowserForwardNeedsTunnelAccess(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, "Workstation")
	page, hits := startDevServer(t, "secret")
	id := openBrowserTab(app, phone, page)
	if body, err := fetchPage(browserTabNow(t, phone, id).SourceURL); err == nil {
		t.Fatalf("an operator's phone loaded %q", body)
	}
	app.WaitFor("text:/may not open pages that run on Workstation/", 5*time.Second)
	if hits.Load() != 0 {
		t.Fatal("the server was reached")
	}
}

func TestLoopbackName(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "app.localhost": true, "127.0.0.1": true, "127.0.1.1": true, "::1": true, "0.0.0.0": true, "192.168.1.2": false, "example.com": false, "notlocalhost": false, "": false} {
		if got := loopbackName(host); got != want {
			t.Errorf("loopbackName(%q) = %v", host, got)
		}
	}
}

// fetchThrough loads an address as a web view with a proxy does.
func fetchThrough(t *testing.T, proxy, rawURL string) (string, error) {
	t.Helper()
	u, err := url.Parse(proxy)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}}
	resp, err := hc.Get(rawURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return string(body), err
}

// TestPagesLoadThroughTheComputerOnAnotherPort has another program take the port of the proxy while the app is suspended. The tab gets a new web view on a new proxy, and a notice only when that cannot listen either.
func TestPagesLoadThroughTheComputerOnAnotherPort(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	host := pairBrowserPhone(t, phone, app, d, protocol.PresetOwner, "Workstation")
	b := phone.Browser
	profile := core.Untracked(phone.Scope, b.ThroughProfile)
	page, _ := startDevServer(t, "router")
	id := openBrowserTab(app, phone, "http://router.example/")
	app.Post(func() { b.UseProfile(id, profile) })
	app.Settle()

	proxy := b.WebProxy(profile).URL
	app.Post(b.relisten)
	app.Settle()
	if tab := browserTabNow(t, phone, id); tab.Renewed != 0 || b.WebProxy(profile).URL != proxy {
		t.Fatalf("with its port still free the tab is %+v and the proxy %s, before %s", tab, b.WebProxy(profile).URL, proxy)
	}

	take := func() {
		t.Helper()
		listener := b.proxies[host.ID].listener
		_ = listener.Close()
		waitClosed(t, app, b.WebProxy(profile).URL)
		taken, err := net.Listen("tcp4", listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = taken.Close() })
		app.Post(b.relisten)
		app.Settle()
	}
	const notice = "text:/Pages cannot load through Workstation/"
	take()
	if tab := browserTabNow(t, phone, id); tab.Renewed != 1 || tab.URL != "http://router.example/" || tab.SourceURL != tab.URL || tab.Away {
		t.Fatalf("the tab is %+v", tab)
	}
	moved := b.WebProxy(profile).URL
	if moved == proxy {
		t.Fatal("the pages still go to the port of the other program")
	}
	if body, err := fetchThrough(t, moved, page+"/status"); err != nil || body != "router /status" {
		t.Fatalf("on another port: %q, %v", body, err)
	}
	if app.Exists(notice) {
		t.Fatal("a notice shows although the pages load again")
	}

	listen := b.listen
	b.listen = func() (net.Listener, error) { return nil, errors.New("no port is free") }
	take()
	app.WaitFor(notice, 5*time.Second)
	if tab := browserTabNow(t, phone, id); tab.Renewed != 2 || b.WebProxy(profile).URL != "socks5://" {
		t.Fatalf("without a port the tab is %+v and its proxy %s", tab, b.WebProxy(profile).URL)
	}
	b.listen = listen
	if body, err := fetchThrough(t, b.WebProxy(profile).URL, page+"/status"); err != nil || body != "router /status" {
		t.Fatalf("once a port is free: %q, %v", body, err)
	}
}

// TestPagesLoadThroughTheComputer has a tab fetch a page by way of the computer, keeps strangers out of the proxy, and takes the page down when the app goes to another computer.
func TestPagesLoadThroughTheComputer(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	if core.Untracked(phone.Scope, phone.Browser.ThroughProfile) != "" {
		t.Fatal("pages can load through a computer before one is connected")
	}
	host := pairBrowserPhone(t, phone, app, d, protocol.PresetOwner, "Workstation")
	b := phone.Browser
	profile := core.Untracked(phone.Scope, b.ThroughProfile)
	if name := core.Untracked(phone.Scope, func() string { return b.ProfileName(profile) }); name != "Through Workstation" {
		t.Fatalf("the profile is called %q", name)
	}
	page, hits := startDevServer(t, "router")
	id := openBrowserTab(app, phone, "http://router.example/")
	if tab := browserTabNow(t, phone, id); tab.HostID != "" || b.WebProxy(tab.Profile).URL != "" {
		t.Fatalf("a tab of the default profile needs a computer: %+v", tab)
	}
	app.Post(func() { b.UseProfile(id, profile) })
	app.Settle()
	if tab := browserTabNow(t, phone, id); tab.HostID != host.ID || tab.SourceURL != "http://router.example/" {
		t.Fatalf("the tab is %+v", tab)
	}

	fetch := func(proxy string) (string, error) { return fetchThrough(t, proxy, page+"/status") }
	proxy := b.WebProxy(profile)
	if again := b.WebProxy(profile); again.URL != proxy.URL {
		t.Fatalf("the pages of one profile have the proxies %s and %s", proxy.URL, again.URL)
	}
	if body, err := fetch(proxy.URL); err != nil || body != "router /status" {
		t.Fatalf("through the computer: %q, %v", body, err)
	}
	if runtime.GOOS != "windows" {
		stranger, _ := url.Parse(proxy.URL)
		stranger.User = nil
		before := hits.Load()
		if body, err := fetch(stranger.String()); err == nil || hits.Load() != before {
			t.Fatalf("another program got %q", body)
		}
	}

	// The computer's own servers keep the address they have there.
	app.Post(func() { b.Navigate(id, page) })
	app.Settle()
	if tab := browserTabNow(t, phone, id); !strings.HasPrefix(tab.SourceURL, "http://127.0.0.1:") || tab.URL != page {
		t.Fatalf("the tab shows %q and loads %q", tab.URL, tab.SourceURL)
	}

	app.Post(func() { b.Navigate(id, "http://router.example/") })
	app.Settle()
	other, _ := startPairingDaemon(t)
	pairBrowserPhone(t, phone, app, other, protocol.PresetOwner, "Laptop")
	app.Settle()
	if tab := browserTabNow(t, phone, id); !tab.Away || tab.SourceURL != "" {
		t.Fatalf("on another computer the tab is %+v", tab)
	}
	app.Post(func() { phone.RemoveHost(host.ID) })
	app.Settle()
	if _, ok := b.Tab(id); ok {
		t.Fatal("the tab is still there without its computer")
	}
	if _, err := fetch(proxy.URL); err == nil {
		t.Fatal("the proxy still answers without its computer")
	}
}
