package state

import (
	"context"
	"crypto/rand"
	"net"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"tailscale.com/net/socks5"
)

// throughPrefix begins the profile of the pages that a computer fetches for this device, so that they load as they would there: a router of its network, an intranet, a site that only answers its address. The ID of the computer follows. The profile has sign-ins of its own because a web view has one proxy for all pages with the same ones.
const throughPrefix = "through-"

// throughHost is the computer whose network a profile uses.
func throughHost(profile string) (string, bool) { return strings.CutPrefix(profile, throughPrefix) }

// ThroughProfile is the profile that loads pages through the connected computer, "" while that is this device (tracked).
func (b *BrowserState) ThroughProfile() string {
	b.app.ActiveHostID.Get()
	if host := b.app.forwardHost(); host != "" {
		return throughPrefix + host
	}
	return ""
}

// OwnProfile reports whether the user made a profile, and so can rename and delete it.
func OwnProfile(id string) bool {
	_, through := throughHost(id)
	return id != "" && !through
}

func (b *BrowserState) throughName(host string) string {
	for _, h := range b.app.Hosts.Get() {
		if h.ID == host {
			return locales.BrowserProfileThrough(b.app.Scope, h.Name)
		}
	}
	return locales.BrowserProfileThrough(b.app.Scope, host)
}

// proxy listens on this device's loopback address for the web views of a computer's profile, and has the computer make their connections. It stays open while the app runs, as a web view takes its address only once (renewProxy).
func (b *BrowserState) proxy(host string) (*browserForward, error) {
	if f := b.proxies[host]; f != nil {
		return f, nil
	}
	ln, err := b.listen()
	if err != nil {
		return nil, err
	}
	f := &browserForward{app: b.app, host: host, local: ln.Addr().(*net.TCPAddr).Port, listener: ln}
	f.ctx, f.cancel = context.WithCancel(context.Background())
	f.socks = &socks5.Server{Logf: func(string, ...any) {}, Dialer: f.dialProxied}
	// Another program on this device should not reach the computer's network with it. The web view of Windows cannot give a password to a SOCKS proxy.
	if runtime.GOOS != "windows" {
		f.socks.Username, f.socks.Password = "kaji", rand.Text()
	}
	b.proxies[host] = f
	go f.serve(ln)
	return f, nil
}

// renewProxy drops the proxy of a computer whose port another program has taken. The pages that run through it get new web views on a new one, also when that cannot listen: the old ones would go on talking to the other program.
func (b *BrowserState) renewProxy(host string) {
	b.proxies[host].close()
	delete(b.proxies, host)
	var running []BrowserTab
	awake := b.awake.GetUntracked()
	for _, t := range b.Tabs.GetUntracked() {
		if through, ok := throughHost(t.Profile); ok && through == host && !t.Away && awake[t.ID] {
			running = append(running, t)
		}
	}
	if len(running) == 0 {
		return
	}
	if _, err := b.proxy(host); err != nil {
		b.app.NotifyError(locales.BrowserProxyFailed(b.app.Scope, b.app.dialed.GetUntracked().Name, err.Error()))
	}
	for _, t := range running {
		b.refStore.Clear(t.ID)
		b.updateTab(t.ID, func(t *BrowserTab) { t.Renewed, t.CanGoBack, t.CanGoForward = t.Renewed+1, false, false })
		if t.SourceURL != "" {
			b.load(t.ID, t.URL)
		}
	}
}

func (f *browserForward) dialProxied(ctx context.Context, _, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := f.dialTo(ctx, host, n)
	if err != nil && tunnelDenied(err) {
		f.report(err)
	}
	if err != nil {
		// The page itself says that a site does not answer.
		return nil, err
	}
	return proxiedConn{conn}, nil
}

// proxiedConn is a connection the computer made. The proxy tells the web view where it starts and wants an address in numbers, which nothing uses.
type proxiedConn struct{ net.Conn }

func (proxiedConn) LocalAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4zero} }

// WebProxy is what the web view of a tab with a profile connects through. The servers of the computer itself have forwards, which keep their addresses. When the proxy cannot listen, the page does not load, instead of loading without it.
func (b *BrowserState) WebProxy(profile string) core.WebProxy {
	host, through := throughHost(profile)
	if !through {
		return core.WebProxy{}
	}
	f, err := b.proxy(host)
	if err != nil {
		return core.WebProxy{URL: "socks5://"}
	}
	u := url.URL{Scheme: "socks5", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(f.local))}
	if f.socks.Username != "" {
		u.User = url.UserPassword(f.socks.Username, f.socks.Password)
	}
	return core.WebProxy{URL: u.String(), Bypass: []string{"localhost", "*.localhost", "127.0.0.1"}}
}

// forgetComputer closes the tabs that load through a computer the user removed and deletes their sign-ins.
func (b *BrowserState) forgetComputer(host string) {
	profile, used := throughPrefix+host, false
	for _, t := range b.Tabs.GetUntracked() {
		if t.Profile == profile {
			used = true
			b.removeTab(t.ID)
		}
	}
	for _, p := range b.recent.GetUntracked() {
		used = used || p.Profile == profile
	}
	b.forgetPagesOf(profile)
	if f := b.proxies[host]; f != nil {
		used = true
		delete(b.proxies, host)
		f.close()
	}
	if used {
		cx := b.app.Scope
		cx.Post(func() { cx.DeleteWebsiteDataStore(profile, func(error) {}) })
	}
}
