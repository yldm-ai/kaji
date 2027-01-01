//go:build !js

package hostbrowser

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/elazarl/goproxy"
	psnet "github.com/shirou/gopsutil/v4/net"
	"golang.org/x/net/http/httpproxy"
	"golang.org/x/net/proxy"

	"github.com/yldm-ai/kaji/packages/daemon/internal/webaddr"
)

// guardBypass keeps Chrome from going past the guard, which it does for its own computer unless told otherwise.
const guardBypass = "<-loopback>"

const dialTimeout = 10 * time.Second

var (
	errDaemonAddress = errors.New("this is an address of Kaji itself, which its browser never opens")
	errMachineSecret = errors.New("addresses such as this one are never opened, as a cloud machine hands out its credentials there")
	errLocalAddress  = errors.New("this address is on the user's computer or its local network, which a session for a group chat does not reach")
)

// reason says why a connection failed, for what the network did in the words that Chrome has for it without a proxy.
func reason(err error) string {
	var name *net.DNSError
	var slow net.Error
	switch {
	case errors.As(err, &name):
		return "net::ERR_NAME_NOT_RESOLVED"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "net::ERR_CONNECTION_REFUSED"
	case errors.As(err, &slow) && slow.Timeout():
		return "net::ERR_CONNECTION_TIMED_OUT"
	}
	for _, own := range []error{errDaemonAddress, errMachineSecret, errLocalAddress} {
		if errors.Is(err, own) {
			return own.Error()
		}
	}
	return err.Error()
}

// upstream is the proxy that the daemon's own requests take.
type upstream struct {
	// through is nil without one.
	through *url.URL
	past    func(*url.URL) (*url.URL, error)
}

// upstreamOf reads the proxy that the daemon and what it starts use, and what goes past it.
func upstreamOf(env func(string) string) upstream {
	first := func(names ...string) string {
		for _, n := range names {
			if v := cmp.Or(env(n), env(strings.ToLower(n))); v != "" {
				return v
			}
		}
		return ""
	}
	raw := first("HTTPS_PROXY", "ALL_PROXY", "HTTP_PROXY")
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.Host == "" {
		return upstream{}
	}
	// It decides only which hosts go direct, so it is asked with a stand-in for the proxy.
	return upstream{through: u, past: (&httpproxy.Config{HTTPProxy: "http://proxy", HTTPSProxy: "http://proxy", NoProxy: first("NO_PROXY")}).ProxyFunc()}
}

// of returns the proxy for address, a host with its port, or nil when it is reached directly.
func (u upstream) of(address string) *url.URL {
	if u.through == nil {
		return nil
	}
	if via, err := u.past(&url.URL{Scheme: "http", Host: address}); via == nil || err != nil {
		return nil
	}
	return u.through
}

// guard is the proxy that all connections of a session's pages take. It looks at the address that a connection is really made to, so a redirect, a script in a page or a name that resolves to another address later gets no further than an address that is typed.
type guard struct {
	server *http.Server
	// address is its own, for Chrome.
	address string
	up      upstream
	// publicOnly says whether the session reaches nothing but the internet, and ownPort whether the daemon listens on a port.
	publicOnly func() bool
	ownPort    func(port uint16) bool

	mu sync.Mutex
	// last is why the last connection failed, and when.
	last   error
	lastAt time.Time
}

// newGuard starts a guard. With a sign-in it asks for that, since the proxy behind it takes the daemon's password from everybody who gets this far.
func newGuard(up upstream, signIn *url.Userinfo, publicOnly func() bool, ownPort func(uint16) bool) (*guard, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g := &guard{address: "http://" + ln.Addr().String(), up: up, publicOnly: publicOnly, ownPort: ownPort}
	p := newProxy()
	p.KeepAcceptEncoding = true
	p.ConnectDialWithReq = func(req *http.Request, _, address string) (net.Conn, error) {
		c, err := g.dial(req.Context(), address)
		g.note(err)
		return c, err
	}
	direct := &http.Transport{
		DisableCompression: true, IdleConnTimeout: time.Minute,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) { return g.connect(ctx, address) },
	}
	// The user's own proxy may run on this computer, so it is reached without a look at its address.
	through := &http.Transport{Proxy: http.ProxyURL(up.through), DisableCompression: true, IdleConnTimeout: time.Minute, DialContext: (&net.Dialer{Timeout: dialTimeout}).DialContext}
	p.OnRequest().DoFunc(func(req *http.Request, ctx *goproxy.ProxyCtx) (*http.Request, *http.Response) {
		ctx.RoundTripper = goproxy.RoundTripperFunc(func(req *http.Request, _ *goproxy.ProxyCtx) (*http.Response, error) {
			address := withPort(req.URL.Host, "80")
			transport, err := direct, error(nil)
			if up.of(address) != nil {
				transport, err = through, g.checkName(req.Context(), address)
			}
			var res *http.Response
			if err == nil {
				res, err = transport.RoundTrip(req)
			}
			if err != nil {
				g.note(err)
				// Chrome would show an answer as a page of the site. A connection that ends is a page that could not be loaded.
				panic(http.ErrAbortHandler)
			}
			return res, nil
		})
		return req, nil
	})
	g.server = &http.Server{Handler: signedIn(p, signIn), ReadHeaderTimeout: 30 * time.Second}
	go func() {
		_ = g.server.Serve(ln)
		direct.CloseIdleConnections()
		through.CloseIdleConnections()
	}()
	return g, nil
}

func (g *guard) close() { _ = g.server.Close() }

func (g *guard) note(err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.last, g.lastAt = err, time.Now()
}

// failedSince returns why the last connection failed, if that was after start.
func (g *guard) failedSince(start time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.lastAt.Before(start) {
		return nil
	}
	return g.last
}

// signedIn lets only requests with the sign-in through to next, or all when there is none.
func signedIn(next http.Handler, signIn *url.Userinfo) http.Handler {
	if signIn == nil {
		return next
	}
	password, _ := signIn.Password()
	want := []byte("Basic " + base64.StdEncoding.EncodeToString([]byte(signIn.Username()+":"+password)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Proxy-Authorization")), want) != 1 {
			w.Header().Set("Proxy-Authenticate", `Basic realm="Kaji"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// newProxy returns a proxy that writes nothing into the log, where the addresses of pages do not belong.
func newProxy() *goproxy.ProxyHttpServer {
	p := goproxy.NewProxyHttpServer()
	p.Logger = log.New(io.Discard, "", 0)
	return p
}

// newSignIn makes up a name and a password for the guards of one run.
func newSignIn() *url.Userinfo { return url.UserPassword("kaji", rand.Text()) }

// withPort returns host with port when it names none.
func withPort(host, port string) string {
	if _, _, err := net.SplitHostPort(host); err == nil {
		return host
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port)
}

// check refuses an address that the session does not reach.
func (g *guard) check(ip netip.Addr, port uint16) error {
	switch {
	case webaddr.LinkLocal(ip):
		return errMachineSecret
	case g.publicOnly() && webaddr.Local(ip, net.InterfaceAddrs):
		return errLocalAddress
	case webaddr.Here(ip, net.InterfaceAddrs) && g.ownPort(port):
		return errDaemonAddress
	}
	return nil
}

// checkName is check for a name that the user's proxy looks up. One that only the proxy knows has no addresses here.
func (g *guard) checkName(ctx context.Context, address string) error {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return err
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if g.publicOnly() && webaddr.LocalName(host, net.InterfaceAddrs) {
		return errLocalAddress
	}
	ips := webaddr.LookUp(ctx, host)
	if localhostName(host) {
		ips = append(ips, netip.AddrFrom4([4]byte{127, 0, 0, 1}))
	}
	for _, ip := range ips {
		if err := g.check(ip, uint16(port)); err != nil {
			return err
		}
	}
	return nil
}

// localhostName reports whether host, in lower case, is a name that browsers and proxies take for their own computer, although not every system can look it up.
func localhostName(host string) bool { return strings.HasSuffix(host, ".localhost") }

// connect connects to address and looks at where that leads after the name was looked up.
func (g *guard) connect(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if localhostName(strings.ToLower(strings.TrimSuffix(host, "."))) {
		address = net.JoinHostPort("localhost", port)
	}
	d := net.Dialer{Timeout: dialTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		to, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		return g.check(to.Addr(), to.Port())
	}}
	return d.DialContext(ctx, "tcp", address)
}

// dial opens a tunnel to address, through the user's proxy where there is one.
func (g *guard) dial(ctx context.Context, address string) (net.Conn, error) {
	via := g.up.of(address)
	if via == nil {
		return g.connect(ctx, address)
	}
	if err := g.checkName(ctx, address); err != nil {
		return nil, err
	}
	plain := &net.Dialer{Timeout: dialTimeout}
	if strings.HasPrefix(via.Scheme, "socks5") {
		d, err := proxy.FromURL(via, plain)
		if err != nil {
			return nil, err
		}
		return d.(proxy.ContextDialer).DialContext(ctx, "tcp", address)
	}
	p := newProxy()
	p.Tr = &http.Transport{DialContext: plain.DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	connect := p.NewConnectDialToProxyWithHandler(via.String(), func(req *http.Request) {
		if u := via.User; u != nil {
			password, _ := u.Password()
			req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+password)))
		}
	})
	if connect == nil {
		return nil, fmt.Errorf("Kaji's browser does not know the kind of proxy %s", via.Scheme)
	}
	return connect("tcp", address)
}

// listensOn reports whether this process, the daemon, listens on a port. When that cannot be found out, it counts as one of them.
func listensOn(port uint16) bool {
	conns, err := psnet.ConnectionsPid("tcp", int32(os.Getpid()))
	return err != nil || slices.ContainsFunc(conns, func(c psnet.ConnectionStat) bool {
		return c.Status == "LISTEN" && c.Laddr.Port == uint32(port)
	})
}
