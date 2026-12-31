//go:build !js

package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/browsertools"
	"github.com/yldm-ai/kaji/packages/daemon/agents/hostbrowser"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOwnBrowserIsOffUntilTheHostTurnsItOn(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	for _, c := range []struct{ tools, own, want bool }{{true, false, false}, {false, true, false}, {true, true, true}, {true, false, false}} {
		cfg := d.cfgMgr.Config()
		cfg.BrowserTools, cfg.BrowserOnHost = c.tools, c.own
		d.ownBrowserConfigChanged(cfg)
		if got := len(d.browserTools.ListHosts()) == 1; got != c.want {
			t.Errorf("tools %v, own browser %v: offered %v", c.tools, c.own, got)
		}
	}
	if d.ownBrowser.Running() {
		t.Error("it runs though nobody asked for a page")
	}
	if _, err := os.Stat(ownBrowserDir(d.cfgMgr.HomeDir())); err == nil {
		t.Error("it left a folder though nobody asked for a page")
	}
}

// Each session has pages and sign-ins of its own, a person who is kept to a chat like the owner, and they end with it.
func TestOwnBrowserServesEachSessionApart(t *testing.T) {
	if _, err := hostbrowser.Find(); err != nil {
		t.Skip(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := "nobody"
		if c, err := r.Cookie("who"); err == nil {
			who = c.Value
		} else if r.URL.Path == "/sign-in" {
			http.SetCookie(w, &http.Cookie{Name: "who", Value: "owner", Path: "/", MaxAge: 3600})
		}
		fmt.Fprintf(w, "<title>me</title><main><p>You are %s</p></main>", who)
	}))
	defer site.Close()
	// The site plays the internet: Chrome reaches it by a name that only the user's proxy knows.
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(name, site.URL)
		t.Setenv(strings.ToLower(name), site.URL)
	}
	const address = "http://site.test"
	d := startTestDaemon(t, t.TempDir())
	cfg := d.cfgMgr.Config()
	cfg.BrowserTools, cfg.BrowserOnHost = true, true
	d.ownBrowserConfigChanged(cfg)

	session := func(chat string) string {
		snap, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		if chat != "" {
			if _, err := d.sessions.Update(protocol.UpdateSessionRequest{SessionID: snap.ID, Labels: map[string]string{"kaji.bot_group_chat": chat}}); err != nil {
				t.Fatal(err)
			}
		}
		return snap.ID
	}
	run := func(session string, c protocol.BrowserAutomationCommand) protocol.BrowserAutomationResponse {
		return d.browserTools.Execute(context.Background(), browsertools.ExecuteInput{SessionID: session, WorkspaceID: "ws", Command: c})
	}
	page := func(session, path string) (tab, text string) {
		opened := run(session, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: address + path})
		if !opened.OK {
			t.Fatalf("open: %+v", *opened.Error)
		}
		read := run(session, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: opened.Result.BrowserID})
		if !read.OK {
			t.Fatalf("read: %+v", *read.Error)
		}
		return opened.Result.BrowserID, read.Result.Markdown
	}

	owner := session("")
	signed, _ := page(owner, "/sign-in")
	if _, text := page(owner, "/"); !strings.Contains(text, "You are owner") {
		t.Fatalf("the owner: %q", text)
	}
	others := map[string]string{"another session of the owner": session(""), "a person kept to the chat": session("bc-1:8")}
	for name, id := range others {
		if _, text := page(id, "/"); !strings.Contains(text, "You are nobody") {
			t.Errorf("%s: %q", name, text)
		}
		if read := run(id, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: signed}); read.OK || read.Error.Code != protocol.BrowserErrTabNotFound {
			t.Errorf("%s reads the owner's tab: %+v", name, read)
		}
		tabs := run(id, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs})
		if !tabs.OK || len(tabs.Result.Tabs) != 1 {
			t.Errorf("%s sees %+v", name, tabs.Result)
		}
	}
	for _, id := range []string{"", "unknown"} {
		if resp := run(id, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: site.URL}); resp.OK || resp.Error.Code != protocol.BrowserErrDenied {
			t.Errorf("a caller that is no session (%q): %+v", id, resp)
		}
	}
	for _, address := range []string{"file:///etc/hosts", "chrome://version", "javascript:alert(1)", "view-source:http://example.com"} {
		for _, c := range []protocol.BrowserAutomationCommand{{Command: protocol.BrowserCmdNewTab, URL: address}, {Command: protocol.BrowserCmdNavigate, BrowserID: signed, URL: address}} {
			if resp := run(owner, c); resp.OK {
				t.Errorf("%s opens %s", c.Command, address)
			}
		}
	}
	// Nobody could take the tab over here.
	if resp := run(owner, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdHandOver, BrowserID: signed, Text: "Sign in"}); resp.OK || resp.Error.Code != protocol.BrowserErrUnsupported || !strings.Contains(resp.Error.Message, "browser of the host") {
		t.Errorf("hand over: %+v", resp)
	}

	// The daemon trusts connections from its own computer, so nobody gets to it, and a chat to nothing else there either.
	for name, id := range map[string]string{"the owner": owner, "a person kept to the chat": others["a person kept to the chat"]} {
		opened := run(id, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: site.URL})
		if !opened.OK {
			t.Fatalf("%s: %+v", name, *opened.Error)
		}
		if read := run(id, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: opened.Result.BrowserID}); read.OK || read.Error.Code != protocol.BrowserErrLoadFailed {
			t.Errorf("%s reaches what the daemon's process serves: %+v", name, read)
		}
	}

	if !d.ownBrowser.Running() {
		t.Fatal("it does not run")
	}
	if _, err := d.sessions.Archive(owner, true); err != nil {
		t.Fatal(err)
	}
	if resp := run(owner, protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}); resp.OK {
		t.Error("an archived session still uses the browser")
	}
	for _, id := range others {
		if err := d.sessions.Delete(id); err != nil {
			t.Fatal(err)
		}
	}
	gone := func() bool {
		_, err := os.Stat(ownBrowserDir(d.cfgMgr.HomeDir()))
		return os.IsNotExist(err) && !d.ownBrowser.Running()
	}
	for end := time.Now().Add(20 * time.Second); !gone(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it outlived its sessions")
		}
	}
	page(session(""), "/")
	d.Close()
	if !gone() {
		t.Error("it outlived the daemon")
	}
}
