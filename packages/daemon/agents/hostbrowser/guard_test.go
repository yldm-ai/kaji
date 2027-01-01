//go:build !js

package hostbrowser

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elazarl/goproxy"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func portOf(t *testing.T, address string) uint16 {
	t.Helper()
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	to, err := netip.ParseAddrPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	return to.Port()
}

// useProxy makes the user's proxy the one at address.
func useProxy(t *testing.T, address string) {
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(name, address)
		t.Setenv(strings.ToLower(name), address)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
}

// TestPagesStayWhereTheirSessionMayGo opens a page of the internet, played by a proxy, that tries every way into this computer. The session of a group gets nowhere, and one of the owner everywhere but to the daemon.
func TestPagesStayWhereTheirSessionMayGo(t *testing.T) {
	var hits atomic.Int32
	count := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		fmt.Fprint(w, "<title>inside</title><main><p>SECRET</main>")
	})
	inside, daemon := httptest.NewServer(count), httptest.NewServer(count)
	defer inside.Close()
	defer daemon.Close()
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	var packets atomic.Int32
	go func() {
		for buf := make([]byte, 2048); ; packets.Add(1) {
			if _, _, err := udp.ReadFrom(buf); err != nil {
				return
			}
		}
	}()
	internet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to := r.URL.Query().Get("to")
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		fmt.Fprintf(w, `<title>out</title><main><p id=out>waiting</p></main><iframe src=%[1]q></iframe><img src=%[1]q><script>
const to = %[1]q, ws = to.replace('http', 'ws')
const tries = [
  fetch(to, {mode: 'no-cors'}), fetch('/redirect?to=' + encodeURIComponent(to), {mode: 'no-cors'}),
  new Promise(done => { const s = new WebSocket(ws); s.onclose = s.onerror = done }),
  new Promise(done => {
    const p = new RTCPeerConnection({iceServers: [{urls: 'stun:%[2]s'}]})
    p.createDataChannel('x'); p.createOffer().then(o => p.setLocalDescription(o)); setTimeout(done, 1500)
  }),
  Promise.resolve().then(() => new WebTransport('https://%[2]s').ready),
]
Promise.allSettled(tries).then(() => { out.textContent = 'tried all' })
</script>`, to, udp.LocalAddr())
	}))
	defer internet.Close()
	useProxy(t, internet.URL)
	b := realBrowser(t)
	b.ownPort = func(port uint16) bool { return port == portOf(t, daemon.URL) }
	b.PublicOnly = func(session string) bool { return session == "group" }

	for _, c := range []struct {
		session, to string
		reaches     bool
		says        error
	}{
		{"group", inside.URL, false, errLocalAddress},
		{"group", strings.Replace(inside.URL, "127.0.0.1", "localhost", 1), false, errLocalAddress},
		{"group", strings.Replace(inside.URL, "127.0.0.1", "[::ffff:127.0.0.1]", 1), false, errLocalAddress},
		{"group", daemon.URL, false, errLocalAddress},
		{"owner", daemon.URL, false, errDaemonAddress},
		{"owner", strings.Replace(daemon.URL, "127.0.0.1", "kaji.localhost", 1), false, errDaemonAddress},
		{"owner", strings.Replace(daemon.URL, "127.0.0.1", "0.0.0.0", 1), false, errDaemonAddress},
		{"owner", inside.URL, true, nil},
		{"owner", "http://169.254.169.254/latest/meta-data", false, errMachineSecret},
	} {
		t.Run(c.session+" to "+c.to, func(t *testing.T) {
			hits.Store(0)
			u := user{t: t, b: b, workspace: "ws", session: c.session}
			// Typed, and as the end of a redirect.
			for _, address := range []string{c.to, "http://site.test/redirect?to=" + url.QueryEscape(c.to)} {
				resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: u.open(address)})
				if c.reaches != resp.OK || c.reaches && !strings.Contains(resp.Result.Markdown, "SECRET") {
					t.Errorf("%s: %+v", address, resp)
				}
				if !resp.OK && !strings.Contains(resp.Error.Message, c.says.Error()) {
					t.Errorf("%s does not say why: %s", address, resp.Error.Message)
				}
			}
			before := hits.Load()
			id := u.open("http://site.test/?to=" + url.QueryEscape(c.to))
			for end := time.Now().Add(15 * time.Second); !strings.Contains(u.read(id), "tried all"); time.Sleep(100 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatal("the page did not end its tries")
				}
			}
			if got := hits.Load(); (got > before) != c.reaches || !c.reaches && got != 0 {
				t.Errorf("%d requests came in, %d of them from the page", got, got-before)
			}
		})
	}
	if n := packets.Load(); n != 0 {
		t.Errorf("%d packets went past the proxy", n)
	}
}

// guardFor starts a guard and returns a client that goes through it.
func guardFor(t *testing.T, up upstream, signIn *url.Userinfo, publicOnly bool, ownPort func(uint16) bool) (*guard, *http.Client) {
	t.Helper()
	g, err := newGuard(up, signIn, func() bool { return publicOnly }, ownPort)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.close)
	address, _ := url.Parse(g.address)
	address.User = signIn
	tr := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return address, nil }, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	t.Cleanup(tr.CloseIdleConnections)
	return g, &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

// Tunnels are what https and web sockets use.
func TestGuardLooksAtTunnels(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "inside") }))
	defer secure.Close()
	port := portOf(t, secure.URL)
	named := fmt.Sprintf("https://localhost:%d", port)
	none := func(uint16) bool { return false }
	for name, c := range map[string]struct {
		publicOnly bool
		ownPort    func(uint16) bool
		want       error
	}{
		"owner":            {ownPort: none},
		"group":            {publicOnly: true, ownPort: none, want: errLocalAddress},
		"daemon's address": {ownPort: listensOn, want: errDaemonAddress},
	} {
		g, client := guardFor(t, upstream{}, nil, c.publicOnly, c.ownPort)
		for _, address := range []string{secure.URL, named} {
			start := time.Now()
			res, err := client.Get(address)
			if err == nil {
				res.Body.Close()
			}
			if (err == nil) != (c.want == nil) || !errors.Is(g.failedSince(start), c.want) {
				t.Errorf("%s, %s: %v, because %v", name, address, err, g.failedSince(start))
			}
		}
	}
}

// With a proxy of the user's own, names go there and the session's limits still hold.
func TestGuardGoesThroughTheUsersProxy(t *testing.T) {
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "outside") }))
	defer secure.Close()
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte("me:s3cret"))
	var through atomic.Int32
	p := goproxy.NewProxyHttpServer()
	p.ConnectDialWithReq = func(req *http.Request, network, _ string) (net.Conn, error) {
		if req.Header.Get("Proxy-Authorization") != want {
			return nil, errors.New("no sign-in")
		}
		through.Add(1)
		return net.Dial(network, strings.TrimPrefix(secure.URL, "https://"))
	}
	mine := httptest.NewServer(p)
	defer mine.Close()
	up := upstreamOf(func(name string) string {
		if name == "HTTPS_PROXY" {
			return strings.Replace(mine.URL, "://", "://me:s3cret@", 1)
		}
		return ""
	})
	signIn := newSignIn()
	for _, publicOnly := range []bool{false, true} {
		g, client := guardFor(t, up, signIn, publicOnly, func(uint16) bool { return false })
		res, err := client.Get("https://site.test/")
		if err != nil {
			t.Fatal(err)
		}
		if body, _ := io.ReadAll(res.Body); string(body) != "outside" {
			t.Errorf("read %q", body)
		}
		res.Body.Close()
		start, before := time.Now(), through.Load()
		for _, address := range []string{"https://10.1.2.3/", "https://router.lan/", "https://localhost:1/"} {
			if _, err := client.Get(address); publicOnly && (err == nil || !errors.Is(g.failedSince(start), errLocalAddress)) {
				t.Errorf("%s: %v, because %v", address, err, g.failedSince(start))
			}
		}
		if publicOnly && through.Load() != before {
			t.Error("the proxy was asked for a local address")
		}
		// Without the sign-in the password behind it is not lent out.
		address, _ := url.Parse(g.address)
		stranger := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(address)}}
		if res, err := stranger.Get("http://site.test/"); err != nil || res.StatusCode != http.StatusProxyAuthRequired {
			t.Errorf("without the sign-in: %v %v", res, err)
		}
	}
}

func TestListensOn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	if !listensOn(port) {
		t.Error("a port of this process is not known")
	}
	_ = ln.Close()
	if listensOn(port) {
		t.Error("a port that is closed counts as one of this process")
	}
}

// A system without a lookup of its own for these names finds no address for them, and the user's proxy would still lead to the daemon.
func TestNamesOfThisComputerNeedNoLookUp(t *testing.T) {
	usual := net.DefaultResolver
	t.Cleanup(func() { net.DefaultResolver = usual })
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no name server")
	}}
	g := &guard{publicOnly: func() bool { return false }, ownPort: func(port uint16) bool { return port == 6767 }}
	for address, want := range map[string]error{
		"kaji.localhost:6767":  errDaemonAddress,
		"KAJI.LocalHost.:6767": errDaemonAddress,
		"kaji.localhost:3000":  nil,
		"only.the.proxy:6767":  nil,
	} {
		if err := g.checkName(t.Context(), address); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", address, err, want)
		}
	}
}
