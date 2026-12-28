//go:build !js && !ios && !android

package state

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestReturnAddress(t *testing.T) {
	for link, want := range map[string]string{
		"https://auth.example.com/authorize?client_id=x&redirect_uri=http%3A%2F%2Flocalhost%3A1455%2Fauth%2Fcallback&state=y": "localhost 1455",
		"https://auth.example.com/authorize?redirect_uri=http://127.0.0.1:8976/oauth":                                         "127.0.0.1 8976",
		"https://auth.example.com/authorize?redirect_uri=http://[::1]:8976/oauth":                                             "::1 8976",
		// What only looks like a return address, or leads elsewhere.
		"https://auth.example.com/authorize":                                                              "",
		"https://auth.example.com/?note=redirect_uri=http://localhost:1455/":                              "",
		"https://auth.example.com/#redirect_uri=http://localhost:1455/":                                   "",
		"https://auth.example.com/?redirect_uri=https://localhost:1455/":                                  "",
		"https://auth.example.com/?redirect_uri=http://localhost/":                                        "",
		"https://auth.example.com/?redirect_uri=http://localhost:0/":                                      "",
		"https://auth.example.com/?redirect_uri=http://localhost:70000/":                                  "",
		"https://auth.example.com/?redirect_uri=http://localhost.example.com:1455/":                       "",
		"https://auth.example.com/?redirect_uri=http://localhost:1455@example.com:1455/":                  "",
		"https://auth.example.com/?redirect_uri=http://user@localhost:1455/":                              "",
		"https://auth.example.com/?redirect_uri=http://0.0.0.0:1455/":                                     "",
		"https://auth.example.com/?redirect_uri=http://192.168.1.2:1455/":                                 "",
		"https://auth.example.com/?redirect_uri=http://localhost:1455/&redirect_uri=http://localhost:22/": "",
		"ftp://auth.example.com/?redirect_uri=http://localhost:1455/":                                     "",
		"http://localhost:3000/?redirect_uri=http://localhost:1455/":                                      "",
		"https://auth.example.com/?redirect_uri=http://localhost:1455/%zz":                                "",
	} {
		got := ""
		if _, dest, port, ok := returnAddress(link); ok {
			got = fmt.Sprintf("%s %d", dest, port)
		}
		if got != want {
			t.Errorf("%s returns to %q, want %q", link, got, want)
		}
	}
}

// freePort is a port of 127.0.0.1 that nothing listens on.
func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func signInPage(port int) string {
	return "https://auth.example.com/authorize?redirect_uri=" + url.QueryEscape(fmt.Sprintf("http://127.0.0.1:%d/callback", port))
}

// TestSignInReturnsToTheComputer presses a sign-in link on a phone: nothing opens before the user chose a browser, the page's return reaches the program on the computer, and the port closes with the tab, after ten minutes and with the computer.
func TestSignInReturnsToTheComputer(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOwner, "Studio")
	program, hits := startDevServer(t, "signed in")
	u, err := url.Parse(program)
	if err != nil {
		t.Fatal(err)
	}
	listens, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	back := fmt.Sprintf("http://127.0.0.1:%d/callback?code=1", port)
	app.Post(func() { phone.SelectedWorkspaceID.Set("ws") })
	press := func() {
		t.Helper()
		app.Post(func() { phone.OpenWebLink(signInPage(port)) })
		app.Settle()
		if l := phone.SignInLink.GetUntracked(); l == nil || l.Site != "auth.example.com" || l.Computer != "Studio" || l.Port != port {
			t.Fatalf("the user is asked about %+v", l)
		}
	}
	choose := func(inKaji bool) {
		t.Helper()
		app.Post(func() {
			phone.OpenSignIn(inKaji)
			// The phone and the computer are one machine here, where the program cannot have the phone's port.
			if len(phone.Browser.returns) == 1 {
				phone.Browser.returns[0].port = listens
			}
		})
		app.Settle()
		if n := len(phone.Browser.returns); n != 1 {
			t.Fatalf("%d ports are open", n)
		}
	}
	again := func() {
		// openReturn looks for the port as the link names it.
		app.Post(func() { phone.Browser.returns[0].port = port })
		app.Settle()
	}

	press()
	if tabs := phone.Browser.Tabs.GetUntracked(); len(tabs) != 0 || len(phone.Browser.returns) != 0 {
		t.Fatalf("%d tabs and %d ports are open before the answer", len(tabs), len(phone.Browser.returns))
	}
	app.Post(func() { phone.SignInLink.Set(nil) })
	waitClosed(t, app, back)

	press()
	choose(true)
	tabs := phone.Browser.Tabs.GetUntracked()
	if len(tabs) != 1 || tabs[0].SourceURL != signInPage(port) {
		t.Fatalf("the tabs are %+v", tabs)
	}
	if body, err := fetchPage(back); err != nil || body != "signed in /callback?code=1" || hits.Load() != 1 {
		t.Fatalf("the page returned to %q, %v", body, err)
	}
	app.Post(func() { phone.Browser.CloseTab(tabs[0].ID) })
	app.Settle()
	waitClosed(t, app, back)

	press()
	choose(false)
	if _, err := fetchPage(back); err != nil || len(phone.Browser.Tabs.GetUntracked()) != 0 {
		t.Fatalf("the system's browser does not return: %v", err)
	}
	// Begun again, the sign-in takes the port over from itself, also while a program this device starts holds a copy of the listener.
	var held *os.File
	app.Post(func() { held, _ = phone.Browser.returns[0].listener.(*net.TCPListener).File() }) // Windows makes no copy.
	app.Settle()
	again()
	press()
	choose(false)
	if held != nil {
		_ = held.Close()
	}
	if _, err := fetchPage(back); err != nil {
		t.Fatal(err)
	}
	app.FastForward(returnTime - time.Second)
	if len(phone.Browser.returns) != 1 {
		t.Fatal("the port closed early")
	}
	app.FastForward(2 * time.Second)
	waitClosed(t, app, back)

	press()
	choose(false)
	attic, _ := startPairingDaemon(t)
	pairBrowserPhone(t, phone, app, attic, protocol.PresetOwner, "Attic")
	waitClosed(t, app, back)

	taken, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	app.Post(func() { phone.SelectedWorkspaceID.Set("ws"); phone.OpenWebLink(signInPage(port)) })
	app.Settle()
	app.Post(func() { phone.OpenSignIn(true) })
	app.WaitFor(fmt.Sprintf("text:/Port %d of this device is in use/", port), 5*time.Second)
	if n := len(phone.Browser.Tabs.GetUntracked()); n != 0 || len(phone.Browser.returns) != 0 {
		t.Fatalf("%d tabs and %d ports are open", n, len(phone.Browser.returns))
	}
}

// TestSignInNeedsAccessToPorts opens the link like any other for a device that may not reach the computer's ports.
func TestSignInNeedsAccessToPorts(t *testing.T) {
	d, _ := startPairingDaemon(t)
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, "Studio")
	link := signInPage(freePort(t))
	app.Post(func() { phone.OpenWebLink(link) })
	app.Settle()
	if phone.SignInLink.GetUntracked() != nil {
		t.Fatal("a device without access to ports is asked")
	}
	if urls := app.OpenedURLs; len(urls) != 1 || urls[0] != link {
		t.Fatalf("the phone opened %q", urls)
	}
}
