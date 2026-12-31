package state

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// returnTime is how long the port of a sign-in stays open at most.
const returnTime = 10 * time.Minute

// SignInLink is a link to a page that sends the browser back to a program on the connected computer, as sign-ins of command line tools do. On this device the same address leads nowhere until its port is carried there.
type SignInLink struct {
	URL string
	// Site is the page's host, Computer the name of the computer the program waits on.
	Site, Computer string
	// Port is the port on this device, the only one the page returns to, and port the program's on the computer, which has the same number.
	Port, port int
	host, dest string
}

// signInReturn is the port that one opened SignInLink returns to.
type signInReturn struct {
	*browserForward
	tab  string      // the tab with the page, "" for the system's browser
	stop func() bool // ends the timer
}

// returnAddress is the program that the page at rawURL returns to: its redirect_uri, when that is one plain address with a port on the computer the link is from.
func returnAddress(rawURL string) (page *url.URL, dest string, port int, ok bool) {
	page, err := url.Parse(rawURL)
	if err != nil || page.Scheme != "http" && page.Scheme != "https" || page.Hostname() == "" || loopbackName(page.Hostname()) {
		return nil, "", 0, false
	}
	query, err := url.ParseQuery(page.RawQuery)
	if err != nil || len(query["redirect_uri"]) != 1 {
		return nil, "", 0, false
	}
	back, err := url.Parse(query.Get("redirect_uri"))
	if err != nil || back.Scheme != "http" || back.User != nil {
		return nil, "", 0, false
	}
	switch dest = back.Hostname(); dest {
	case "localhost", "127.0.0.1", "::1":
	default:
		return nil, "", 0, false
	}
	port, err = strconv.Atoi(back.Port())
	return page, dest, port, err == nil && port > 0 && port < 1<<16
}

// signInLink reads rawURL as a SignInLink of the connected computer, for a device that may reach the computer's ports.
func (s *AppState) signInLink(rawURL string) (SignInLink, bool) {
	page, dest, port, ok := returnAddress(rawURL)
	host := s.forwardHost()
	if !ok || host == "" || !s.ServerInfo.GetUntracked().Access.Allows(protocol.PermTunnelManage) {
		return SignInLink{}, false
	}
	return SignInLink{URL: rawURL, Site: page.Hostname(), Computer: s.dialed.GetUntracked().Name, Port: port, port: port, host: host, dest: dest}, true
}

// ReturnsToComputer reports whether OpenWebLink asks where to open rawURL, as its page returns to a program on the connected computer.
func (s *AppState) ReturnsToComputer(rawURL string) bool {
	_, ok := s.signInLink(rawURL)
	return ok
}

// OpenSignIn opens the page the user was asked about, in Kaji's browser or in the system's, with the port it returns to carried to the computer.
func (s *AppState) OpenSignIn(inKaji bool) {
	b, link := s.Browser, s.SignInLink.GetUntracked()
	s.SignInLink.Set(nil)
	// The app may have gone to another computer while the question was open.
	if link == nil || s.forwardHost() != link.host {
		return
	}
	ws := s.SelectedWorkspaceID.GetUntracked()
	inKaji = inKaji && ws != ""
	r, err := b.openReturn(*link)
	if err != nil {
		s.NotifyError(locales.SignInPortTaken(s.Scope, strconv.Itoa(link.Port)))
	}
	if !inKaji {
		s.Scope.OpenURL(link.URL, nil)
		return
	}
	if err != nil {
		return
	}
	r.tab = b.OpenTab(ws, link.URL, true, false).ID
	s.BrowserURL.Set(link.URL)
	s.ActiveNav.Set(NavWorkspace)
	s.ShowPane(PaneBrowser)
	s.revealTool()
}

// openReturn carries the link's port to the computer under the same number, the only one the page returns to.
func (b *BrowserState) openReturn(link SignInLink) (*signInReturn, error) {
	var f *browserForward
	// The same sign-in begun again takes the place of the one before and keeps its listener: a closed one can answer for a moment longer, while a program this device starts still holds it, and the port would look taken.
	b.returns = slices.DeleteFunc(b.returns, func(r *signInReturn) bool {
		if r.local != link.Port || r.host != link.host || r.dest != link.dest {
			return false
		}
		r.stop()
		f = r.browserForward
		return true
	})
	if f == nil {
		b.endReturns(func(r *signInReturn) bool { return r.local == link.Port })
		ln, err := listenExact(link.dest, link.Port)
		if err != nil {
			return nil, err
		}
		f = &browserForward{app: b.app, host: link.host, dest: link.dest, port: link.port, local: link.Port, listener: ln}
		f.ctx, f.cancel = context.WithCancel(context.Background())
		go f.serve(ln)
	}
	r := &signInReturn{browserForward: f}
	// Armed in the app's scope, as the question whose button calls this goes at once, and its timers with it.
	b.app.Scope.Run(func() {
		r.stop = b.app.Scope.AfterFunc(returnTime, func() { b.endReturns(func(o *signInReturn) bool { return o == r }) })
	})
	b.returns = append(b.returns, r)
	return r, nil
}

// endReturns closes the ports of the sign-ins that match.
func (b *BrowserState) endReturns(match func(*signInReturn) bool) {
	b.returns = slices.DeleteFunc(b.returns, func(r *signInReturn) bool {
		if !match(r) {
			return false
		}
		r.stop()
		r.close()
		return true
	})
}

// listenExact listens on port of the loopback address that dest names, and fails when anything on this device answers there already.
func listenExact(dest string, port int) (net.Listener, error) {
	number := strconv.Itoa(port)
	if c, err := net.DialTimeout("tcp", net.JoinHostPort(dest, number), 100*time.Millisecond); err == nil {
		_ = c.Close()
		return nil, errors.New("the port is in use")
	}
	if ip, err := netip.ParseAddr(dest); err != nil || ip.Is4() {
		dest = "127.0.0.1"
	}
	return net.Listen("tcp", net.JoinHostPort(dest, number))
}
