//go:build !js && !ios && !android

package state

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// publishPage has the computer hand out an interface whose page says text.
func publishPage(t *testing.T, home, text string) protocol.PhoneUI {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{"index.html": "<head></head>" + text, "nsgo.json": `{"version":"1","wasm":"app.wasm"}`, "app.wasm.gzip": strings.Repeat("app", protocol.PhoneUIChunkBytes/2)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ui, err := phoneui.New(home).Publish(dir)
	if err != nil {
		t.Fatal(err)
	}
	return ui
}

func TestPhoneShowsTheInterfaceOfItsComputer(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	first := publishPage(t, home, "first")
	phone, app := startBrowserPhone(t)
	from := phone.ComputerUI
	pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, "Studio")
	app.WaitUntil(20*time.Second, func() bool { return from.offered.GetUntracked() == first.Revision })
	if src := from.source.GetUntracked(); src != "" {
		t.Fatalf("it shows %s although nobody asked for it", src)
	}

	app.Post(func() { from.SetOn(true) })
	app.WaitUntil(20*time.Second, func() bool { return from.source.GetUntracked() != "" })
	jar, _ := cookiejar.New(nil)
	page := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	reads := func() string {
		t.Helper()
		resp, err := page.Get(from.source.GetUntracked())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return string(data)
	}
	if text := reads(); !strings.HasSuffix(text, "first") {
		t.Errorf("the page is %q", text)
	}

	// The page itself has no credential, and the computer takes it for this phone.
	src := from.source.GetUntracked()
	cl := client.New(client.Options{ClientType: protocol.ClientBrowser, Dialer: func(ctx context.Context) (relay.Transport, error) {
		conn, _, err := websocket.Dial(ctx, src[:strings.Index(src, "/?")]+"/ws", &websocket.DialOptions{HTTPClient: page})
		return relay.RawTransport{Conn: conn}, err
	}}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if got, want := cl.ServerInfo().Access.PrincipalID, phone.ServerInfo.GetUntracked().Access.PrincipalID; got != want || got == "" {
		t.Errorf("the page is %q to the computer, and the phone %q", got, want)
	}
	if core.Untracked(phone.Scope, from.Visible) {
		t.Error("the page covers the app before it is ready")
	}
	app.Post(func() { from.PageMessage(pageReady) })
	app.Settle()
	if !core.Untracked(phone.Scope, from.Visible) {
		t.Error("the page is ready and does not show")
	}

	// Another one arrives by itself and waits for the user.
	second := publishPage(t, home, "second")
	app.WaitUntil(20*time.Second, func() bool { return from.next.Revision == second.Revision })
	if from.source.GetUntracked() != src {
		t.Error("the page was replaced under the user")
	}
	app.Post(func() { from.show(from.next) })
	app.Settle()
	if text := reads(); !strings.HasSuffix(text, "second") {
		t.Errorf("after the update the page is %q", text)
	}

	// One whose process the system ended while the app was away loads again once the app is back, from an address that the web view does not have yet.
	app.Post(func() { from.PageMessage(pageReady) })
	seen := core.Environment{Idiom: core.IdiomPhone, HasWebView: true, HasIsolatedWebDataStore: true}
	away := seen
	away.Lifecycle = core.LifecycleBackground
	app.SetEnvironment(away)
	gone := from.source.GetUntracked()
	app.Post(func() { from.PageFailed(core.ErrWebProcessGone); from.PageFailed(errors.New("connection refused")) })
	app.Settle()
	if from.source.GetUntracked() != gone {
		t.Error("the page loads while its port is closed")
	}
	app.SetEnvironment(seen)
	app.Settle()
	if src := from.source.GetUntracked(); src == "" || src == gone {
		t.Errorf("back in the app the page is at %q, before at %q", src, gone)
	}
	page.Jar, _ = cookiejar.New(nil)
	if text := reads(); !strings.HasSuffix(text, "second") {
		t.Errorf("after the return the page is %q", text)
	}

	// One that fails to start gets a second try, gives way to the app's own after that, and does not come back until there is another.
	gone = from.source.GetUntracked()
	app.Post(func() { from.PageFailed(core.ErrWebProcessGone) })
	app.Settle()
	if src := from.source.GetUntracked(); src == "" || src == gone {
		t.Errorf("after the first failure the page is at %q, before at %q", src, gone)
	}
	app.Post(func() { from.PageFailed(core.ErrWebProcessGone) })
	app.Settle()
	if src := from.source.GetUntracked(); src != "" {
		t.Errorf("a page that does not start stays: %s", src)
	}
	third := publishPage(t, home, "third")
	app.WaitUntil(20*time.Second, func() bool { return from.shown.Revision == third.Revision })

	// The user leaves it from the page.
	app.Post(func() { from.PageMessage(pageReady); from.PageMessage(pageLeaves) })
	app.Settle()
	if from.source.GetUntracked() != "" || core.Untracked(phone.Scope, from.On) {
		t.Error("the page stays after the user left it")
	}
	app.Post(func() { from.SetOn(true) })
	app.WaitUntil(20*time.Second, func() bool { return from.source.GetUntracked() != "" })
	app.Post(func() { from.PageMessage(pageReady) })
	app.Settle()
	if !core.Untracked(phone.Scope, from.Visible) {
		t.Error("the page does not come back")
	}
	app.Post(func() { from.StepAside() })
	app.Settle()
	if core.Untracked(phone.Scope, from.Visible) {
		t.Error("the page covers what a notification opened")
	}
	if err := phoneui.New(home).Withdraw(); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(20*time.Second, func() bool { return from.source.GetUntracked() == "" })
}

// TestTheComputerIsAskedUntilItAnswers has the computer fail to say what it hands out, as one does that just started and has not reached the control computer.
func TestTheComputerIsAskedUntilItAnswers(t *testing.T) {
	home := t.TempDir()
	// Published before the computer starts, it is nothing new to it that it would tell by itself.
	first := publishPage(t, home, "first")
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	record := filepath.Join(home, "phone-ui", "published.json")
	if err := os.Rename(record, record+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(record, 0o700); err != nil {
		t.Fatal(err)
	}
	phone, app := startBrowserPhone(t)
	from := phone.ComputerUI
	pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, "Studio")
	app.WaitUntil(20*time.Second, func() bool { return phone.ConnStatus.GetUntracked() == "connected" })
	if _, err := phone.Client().PhoneUI(t.Context()); err == nil {
		t.Fatal("the computer answers although it cannot read what it hands out")
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(record+".away", record); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(20*time.Second, func() bool { return from.offered.GetUntracked() == first.Revision })
}

// TestEachComputerHasItsOwnChoice turns the interface of one computer on and opens another one, which hands out its own and is not asked for it.
func TestEachComputerHasItsOwnChoice(t *testing.T) {
	phone, app := startBrowserPhone(t)
	from := phone.ComputerUI
	open := func(name string) (HostEntry, protocol.PhoneUI) {
		t.Helper()
		home := t.TempDir()
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		ui := publishPage(t, home, name)
		host := pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, name)
		app.WaitUntil(20*time.Second, func() bool { return from.offered.GetUntracked() == ui.Revision })
		return host, ui
	}
	on := func() bool { return core.Untracked(phone.Scope, from.On) }

	studio, _ := open("Studio")
	app.Post(func() { from.SetOn(true) })
	app.WaitUntil(20*time.Second, func() bool { return from.source.GetUntracked() != "" })
	first := from.shownOf.GetUntracked()

	colleague, theirs := open("Colleague")
	app.Settle()
	if on() || from.source.GetUntracked() != "" || from.pulling != "" {
		t.Fatalf("the second computer shows %q, downloads %q, without being asked for it", from.source.GetUntracked(), from.pulling)
	}
	if _, kept := from.store.Load(colleague.ID + "/" + phone.ServerInfo.GetUntracked().ServerID); kept {
		t.Error("the interface of the second computer was downloaded")
	}
	app.Post(func() { from.SetOn(true) })
	app.WaitUntil(20*time.Second, func() bool { return from.shown.Revision == theirs.Revision })
	if second := from.shownOf.GetUntracked(); second == first || second == "" {
		t.Errorf("the pages of both computers are kept as %q", second)
	}
	app.Post(func() { from.SetOn(false) })
	app.Settle()

	// The choice for the first is still there.
	go phone.ConnectHost(studio)
	app.WaitUntil(20*time.Second, func() bool {
		return from.shownOf.GetUntracked() == first && phone.ConnStatus.GetUntracked() == "connected"
	})
	if !on() {
		t.Error("the choice for the first computer is gone")
	}

	// The entry leads to another computer now.
	app.Post(func() {
		info := phone.ServerInfo.GetUntracked()
		info.ServerID = "another"
		phone.ServerInfo.Set(info)
	})
	app.Settle()
	if _, chosen := from.chosen.GetUntracked()[studio.ID]; chosen || on() || from.source.GetUntracked() != "" {
		t.Error("another computer at the address of the first has its choice")
	}
}

// TestTheComputerOffersItsInterface turns it on and off at the computer, and the phone follows without its settings.
func TestTheComputerOffersItsInterface(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	store := phoneui.New(home)
	tell := func(phones string) {
		t.Helper()
		if err := store.SetPhones(phones); err != nil {
			t.Fatal(err)
		}
	}
	first := publishPage(t, home, "first")
	phone, app := startBrowserPhone(t)
	from := phone.ComputerUI
	pairBrowserPhone(t, phone, app, d, protocol.PresetOperator, "Studio")
	app.WaitUntil(20*time.Second, func() bool { return from.offered.GetUntracked() == first.Revision })
	if from.invited != "" {
		t.Fatal("it is offered although the computer does not ask for that")
	}

	tell(protocol.PhoneUIOn)
	app.WaitUntil(20*time.Second, func() bool { return from.invited == first.Revision })
	if from.source.GetUntracked() != "" || from.pulling != "" {
		t.Error("the interface of a computer came without a word of the user")
	}
	app.Post(func() { from.SetOn(true) })
	app.WaitUntil(20*time.Second, func() bool { return from.shown.Revision == first.Revision })

	// The computer takes it from everybody, and gives it back to those who had it.
	tell(protocol.PhoneUIOff)
	app.WaitUntil(20*time.Second, func() bool { return from.source.GetUntracked() == "" })
	tell(protocol.PhoneUIOn)
	app.WaitUntil(20*time.Second, func() bool { return from.shown.Revision == first.Revision })

	// Whoever went back is not asked again, also not about the next one.
	app.Post(func() { from.SetOn(false) })
	second := publishPage(t, home, "second")
	app.WaitUntil(20*time.Second, func() bool { return from.offered.GetUntracked() == second.Revision })
	app.Settle()
	if from.invited == second.Revision || from.source.GetUntracked() != "" {
		t.Error("it is offered again to somebody who went back")
	}
}

// TestALookerOnIsNotOfferedTheInterface keeps the microphone of a phone that may only look on at a computer from its page.
func TestALookerOnIsNotOfferedTheInterface(t *testing.T) {
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ui := publishPage(t, home, "theirs")
	if err := phoneui.New(home).SetPhones(protocol.PhoneUIOn); err != nil {
		t.Fatal(err)
	}
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetViewer, "Colleague")
	app.WaitUntil(20*time.Second, func() bool { return phone.ComputerUI.offered.GetUntracked() == ui.Revision })
	app.Settle()
	if phone.ComputerUI.invited != "" {
		t.Error("the interface of a computer is offered to a phone that may only look on there")
	}
}

func TestNoComputerInterfaceWhereWebViewsShareTheirStore(t *testing.T) {
	var phone *AppState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phone = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, HasWebView: true}), nsgotest.Storage(map[string]string{}))
	phone.ComputerUI.offered.Set("1")
	if core.Untracked(phone.Scope, phone.ComputerUI.Offered) {
		t.Error("the switch shows although one computer's page could read what another's stored")
	}
}
