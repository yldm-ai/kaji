//go:build !js

package hostbrowser

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// site is a small web site with a sign-in, a form and pages that ask, open windows and give files.
func site(t *testing.T) *httptest.Server {
	mux := http.NewServeMux()
	page := func(path, body string) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, "<!doctype html><title>"+strings.Trim(path, "/")+"</title>"+body)
		})
	}
	mux.HandleFunc("/sign-in", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "who", Value: r.URL.Query().Get("as"), Path: "/", MaxAge: 3600})
		fmt.Fprint(w, "<title>in</title><p>signed in")
	})
	mux.HandleFunc("/me", func(w http.ResponseWriter, r *http.Request) {
		who := "nobody"
		if c, err := r.Cookie("who"); err == nil {
			who = c.Value
		}
		fmt.Fprint(w, "<title>me</title><main><p>You are "+who+"</main>")
	})
	page("/form", `<main><h1>Order</h1><label>Name <input id=n></label> <label>Note <input id=o></label>
<button onclick="out.textContent = n.value + '/' + o.value + '/' + event.isTrusted">Send</button><p id=out></p>
<p id=key></p><script>o.addEventListener('keydown', e => key.textContent += e.key + ' ')</script></main><div style="height:3000px"></div>`)
	page("/ask", `<main><button onclick="out.textContent = confirm('Sure?') ? 'yes' : 'no'">Ask</button><p id=out></p></main>`)
	page("/late", `<main><p>Late</main><script>setTimeout(() => { alert('hello'); document.querySelector('p').textContent = 'answered' }, 100)</script>`)
	page("/open", `<main><button onclick="window.open('/child')">Open</button></main>`)
	page("/open-brief", `<main><button onclick="window.open('/brief', '_blank')">Open</button></main>`)
	page("/brief", `<main><p>brief</p><button onmousedown="window.close()">Done</button></main>`)
	page("/child", `<main><p>child</p><button onclick="window.close()">Done</button></main>`)
	page("/file", `<main><a href="/data">Get</a></main>`)
	mux.HandleFunc("/data", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="data.bin"`)
		_, _ = w.Write(make([]byte, 1024))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type user struct {
	t                  *testing.T
	b                  *Browser
	workspace, session string
}

func realBrowser(t *testing.T) *Browser {
	t.Helper()
	if _, err := Find(); err != nil {
		t.Skip(err)
	}
	b := New(filepath.Join(shortDir(t), "browser"))
	// The sites of the tests run in this process, as the daemon's own pages do.
	b.ownPort = func(uint16) bool { return false }
	t.Cleanup(b.Close)
	return b
}

// shortDir is a folder with a path as short as that of a home, in which Chrome keeps its temporary files too.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "kaji")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func (u user) do(c protocol.BrowserAutomationCommand) protocol.BrowserAutomationResponse {
	return u.b.Do(protocol.BrowserAutomationRequest{RequestID: "r", WorkspaceID: u.workspace, Command: c}, u.session)
}

func (u user) must(c protocol.BrowserAutomationCommand) *protocol.BrowserAutomationResult {
	u.t.Helper()
	resp := u.do(c)
	if !resp.OK {
		u.t.Fatalf("%s: %+v", c.Command, *resp.Error)
	}
	return resp.Result
}

func (u user) open(url string) string {
	u.t.Helper()
	return u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: url}).BrowserID
}

func (u user) read(id string) string {
	u.t.Helper()
	return u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: id}).Markdown
}

// ref finds an element by its role and name in a new snapshot.
func (u user) ref(id, what string) string {
	u.t.Helper()
	snap := u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdSnapshot, BrowserID: id}).Snapshot
	for line := range strings.Lines(snap) {
		if m := regexp.MustCompile(`@e\d+`).FindString(line); m != "" && strings.Contains(line, what) {
			return m
		}
	}
	u.t.Fatalf("no %s in\n%s", what, snap)
	return ""
}

func (u user) click(id, what string) protocol.BrowserAutomationResponse {
	u.t.Helper()
	resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdClick, BrowserID: id, Ref: u.ref(id, what)})
	if !resp.OK {
		u.t.Fatalf("click %s: %+v", what, *resp.Error)
	}
	return resp
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: " + what)
		}
	}
}

func TestPageIsReadAndOperated(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	u := user{t: t, b: b, workspace: "ws"}
	id := u.open(srv.URL + "/form")
	if got := u.read(id); !strings.Contains(got, "# Order") {
		t.Fatalf("read %q", got)
	}
	u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdFill, BrowserID: id, Ref: u.ref(id, "Name"), Value: "Aiko"})
	u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdType, BrowserID: id, Ref: u.ref(id, "Note"), Text: "早い"})
	u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdKeypress, BrowserID: id, Key: "x"})
	u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdKeypress, BrowserID: id, Key: "ArrowLeft"})
	u.click(id, "Send")
	if got := u.read(id); !strings.Contains(got, "Aiko/早いx/true") || !strings.Contains(got, "x ArrowLeft") {
		t.Fatalf("after the form: %q", got)
	}
	if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdKeypress, BrowserID: id, Key: "Nothing"}); resp.OK || !strings.Contains(resp.Error.Message, "no key") {
		t.Fatalf("an unknown key: %+v", resp)
	}
	for _, full := range []bool{false, true} {
		shot := u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdScreenshot, BrowserID: id, FullPage: full})
		raw, _ := base64.StdEncoding.DecodeString(shot.DataBase64)
		pic, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if size := pic.Bounds().Size(); size.X != shot.Width || size.X < 1000 || full != (size.Y > 3000) {
			t.Fatalf("full=%v: picture of %v, said %dx%d", full, size, shot.Width, shot.Height)
		}
	}
	tabs := u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs
	if len(tabs) != 1 || tabs[0].BrowserID != id || tabs[0].Title != "form" || !strings.HasSuffix(tabs[0].URL, "/form") {
		t.Fatalf("tabs %+v", tabs)
	}
	if other := (user{t: t, b: b, workspace: "other"}); len(other.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs) != 0 {
		t.Fatal("another workspace sees the tab")
	}
	dead := httptest.NewServer(nil)
	dead.Close()
	if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNavigate, BrowserID: id, URL: dead.URL}); resp.OK || resp.Error.Code != protocol.BrowserErrLoadFailed || !strings.Contains(resp.Error.Message, "REFUSED") {
		t.Fatalf("a site that is down: %+v", resp)
	}
	u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNavigate, BrowserID: id, URL: srv.URL + "/me"})
	if got := u.read(id); !strings.Contains(got, "You are nobody") {
		t.Fatalf("after it: %q", got)
	}
	u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdCloseTab, BrowserID: id})
	if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: id}); resp.OK || resp.Error.Code != protocol.BrowserErrTabNotFound {
		t.Fatalf("a closed tab: %+v", resp)
	}
}

func TestQuestionsAndWindowsOfPages(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	u := user{t: t, b: b, workspace: "ws"}
	id := u.open(srv.URL + "/ask")
	if resp := u.click(id, "Ask"); len(resp.Dialogs) != 1 || resp.Dialogs[0].Message != "Sure?" {
		t.Fatalf("dialogs %+v", resp.Dialogs)
	}
	if got := u.read(id); !strings.Contains(got, "no") {
		t.Fatalf("after the question: %q", got)
	}
	// Nobody answers a dialog that comes while no command runs, and the page must not stand still.
	id = u.open(srv.URL + "/late")
	eventually(t, "the late dialog is answered", func() bool { return strings.Contains(u.read(id), "answered") })

	id = u.open(srv.URL + "/open")
	u.click(id, "Open")
	var child string
	eventually(t, "the window is a tab", func() bool {
		for _, tab := range u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs {
			if strings.HasSuffix(tab.URL, "/child") {
				child = tab.BrowserID
			}
		}
		return child != ""
	})
	if got := u.read(child); !strings.Contains(got, "child") {
		t.Fatalf("the window: %q", got)
	}
	u.click(child, "Done")
	eventually(t, "the window that closed is gone", func() bool {
		return !slices.ContainsFunc(u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs, func(t protocol.BrowserTabInfo) bool { return t.BrowserID == child })
	})
}

// The window is gone before the button is let go, and the click still did what it was for.
func TestAClickThatClosesItsWindow(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	u := user{t: t, b: b, workspace: "ws"}
	u.click(u.open(srv.URL+"/open-brief"), "Open")
	var brief string
	eventually(t, "the window is a tab", func() bool {
		for _, tab := range u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs {
			if strings.HasSuffix(tab.URL, "/brief") {
				brief = tab.BrowserID
			}
		}
		return brief != ""
	})
	u.click(brief, "Done")
	if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: brief}); resp.OK || resp.Error.Code != protocol.BrowserErrTabNotFound {
		t.Fatalf("the window that closed: %+v", resp)
	}
}

// Sessions that work at the same time, also in one workspace, reach neither the pages nor the sign-ins of each other.
func TestSessionsShareNothing(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	one := user{t: t, b: b, workspace: "ws", session: "one"}
	two := user{t: t, b: b, workspace: "ws", session: "two"}

	signed := one.open(srv.URL + "/sign-in?as=one")
	one.read(signed)
	one.on(signed, protocol.BrowserCmdEvaluate, func(c *protocol.BrowserAutomationCommand) { c.Function = "() => localStorage.setItem('who', 'one')" })
	mine := two.open(srv.URL + "/me")
	if got := two.read(mine); !strings.Contains(got, "You are nobody") {
		t.Fatalf("the other session is signed in: %q", got)
	}
	if r := two.on(mine, protocol.BrowserCmdEvaluate, func(c *protocol.BrowserAutomationCommand) { c.Function = "() => localStorage.getItem('who')" }); r.ResultJSON != "null" {
		t.Fatalf("the other session finds %s in the storage", r.ResultJSON)
	}
	if tabs := two.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs; len(tabs) != 1 || tabs[0].BrowserID != mine {
		t.Fatalf("the other session sees %+v", tabs)
	}
	for _, name := range Commands {
		if name == protocol.BrowserCmdListTabs || name == protocol.BrowserCmdNewTab {
			continue
		}
		if resp := two.do(protocol.BrowserAutomationCommand{Command: name, BrowserID: signed, URL: srv.URL}); resp.OK || resp.Error.Code != protocol.BrowserErrTabNotFound {
			t.Fatalf("the other session can %s: %+v", name, resp)
		}
	}
	two.on(mine, protocol.BrowserCmdNavigate, func(c *protocol.BrowserAutomationCommand) { c.URL = srv.URL + "/sign-in?as=two" })
	for u, want := range map[user]string{one: "You are one", two: "You are two"} {
		if got := u.read(u.open(srv.URL + "/me")); !strings.Contains(got, want) {
			t.Fatalf("a second tab of %s: %q", u.session, got)
		}
	}

	b.EndSession("one")
	if tabs := one.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs; len(tabs) != 0 {
		t.Fatalf("after its end the session has %+v", tabs)
	}
	if got := one.read(one.open(srv.URL + "/me")); !strings.Contains(got, "You are nobody") {
		t.Fatalf("after its end the session is signed in: %q", got)
	}
	if got := two.read(two.open(srv.URL + "/me")); !strings.Contains(got, "You are two") {
		t.Fatalf("the end of a session signed the other one out: %q", got)
	}
}

// using lists the processes that name dir in their command line.
func using(t *testing.T, dir string) string {
	t.Helper()
	out, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, dir) {
			found = append(found, line)
		}
	}
	return strings.Join(found, "")
}

func (b *Browser) gone(t *testing.T) bool {
	_, err := os.Lstat(b.dir)
	return errors.Is(err, os.ErrNotExist) && !b.Running() && using(t, b.dir) == ""
}

func TestBrowserStopsAndLeavesNothing(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	u := user{t: t, b: b, workspace: "ws", session: "one"}
	if !b.gone(t) {
		t.Fatal("it runs before anybody needs it")
	}
	u.read(u.open(srv.URL + "/sign-in?as=one"))
	id := u.open(srv.URL + "/me")
	u.read(id)
	args := strings.Join(b.run.cmd.Args, " ")
	if !strings.Contains(args, "--remote-debugging-pipe") || strings.Contains(args, "--remote-debugging-port") || strings.Contains(args, "sandbox") {
		t.Fatalf("started with %s", args)
	}
	if info, err := os.Stat(b.dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("its folder: %v %v", info, err)
	}
	if using(t, b.dir) == "" {
		t.Fatal("ps does not show the browser, so this test would prove nothing")
	}
	b.Stop()
	eventually(t, "nothing is left after a stop", func() bool { return b.gone(t) })
	// The tab is still there, loads its page again and finds the sign-in of its session.
	if got := u.read(id); !strings.Contains(got, "You are one") {
		t.Fatalf("after a stop: %q", got)
	}
	// A browser that is killed is started again.
	if err := b.run.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the end is noticed", func() bool { return !b.Running() })
	if got := u.read(id); !strings.Contains(got, "You are") {
		t.Fatalf("after a crash: %q", got)
	}
	b.mu.Lock()
	b.idle = 200 * time.Millisecond
	b.mu.Unlock()
	u.read(id)
	eventually(t, "it stops when nobody uses it", func() bool { return b.gone(t) })
	b.mu.Lock()
	b.idle = defaultIdle
	b.mu.Unlock()
	u.read(id)
	b.EndSession("one")
	eventually(t, "it stops with its last session", func() bool { return b.gone(t) })
	u.read(u.open(srv.URL + "/me"))
	b.Close()
	if !b.gone(t) {
		t.Fatal("something is left after the daemon has ended")
	}
	if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab}); resp.OK || b.Running() {
		t.Fatalf("it starts again while the daemon ends: %+v", resp)
	}
}

// A session that ends while its page still loads must not leave the page behind.
func TestSessionEndsWhileItsPageLoads(t *testing.T) {
	b := realBrowser(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(time.Second) }))
	defer srv.Close()
	u := user{t: t, b: b, workspace: "ws", session: "one"}
	u.open(srv.URL)
	b.EndSession("one")
	eventually(t, "it is all gone", func() bool { return b.gone(t) })
}

// Others can keep the browser busy for days, so a session's pages rest by themselves.
func TestUnusedSessionRestsWhileOthersWork(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	one := user{t: t, b: b, workspace: "ws", session: "one"}
	two := user{t: t, b: b, workspace: "ws", session: "two"}
	one.read(one.open(srv.URL + "/sign-in?as=one"))
	id := one.open(srv.URL + "/me")
	one.read(id)
	b.mu.Lock()
	b.sessions["one"].used = time.Now().Add(-defaultIdle)
	b.mu.Unlock()
	two.read(two.open(srv.URL + "/me"))
	// It looks for them while another command runs.
	slow := two.open("about:blank")
	go two.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: slow, Text: "never", TimeoutMs: 5000})
	eventually(t, "the pages of the unused session rest", func() bool {
		two.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs})
		b.mu.Lock()
		r := b.run
		b.mu.Unlock()
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.scopes["one"] == nil && r.scopes["two"] != nil
	})
	if got := one.read(id); !strings.Contains(got, "You are one") {
		t.Fatalf("after its rest: %q", got)
	}
}

func TestPagesRestAndTabsAreFew(t *testing.T) {
	b, srv := realBrowser(t), site(t)
	u := user{t: t, b: b, workspace: "ws"}
	var ids []string
	for range maxPages + 2 {
		id := u.open(srv.URL + "/me")
		u.read(id)
		ids = append(ids, id)
	}
	live := 0
	b.mu.Lock()
	for _, tab := range b.tabs {
		if tab.ctx != nil {
			live++
		}
	}
	b.mu.Unlock()
	if live != maxPages {
		t.Fatalf("%d live pages, want %d", live, maxPages)
	}
	if got := u.read(ids[0]); !strings.Contains(got, "You are nobody") {
		t.Fatalf("a page that rested: %q", got)
	}
}

func TestProxyWithPassword(t *testing.T) {
	var through atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("me:s3cret")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="p"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		through.Add(1)
		fmt.Fprint(w, "<title>p</title><main><p>through "+r.Host+"</main>")
	}))
	defer proxy.Close()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(name, strings.Replace(proxy.URL, "://", "://me:s3cret@", 1))
		t.Setenv(strings.ToLower(name), strings.Replace(proxy.URL, "://", "://me:s3cret@", 1))
	}
	b := realBrowser(t)
	u := user{t: t, b: b, workspace: "ws"}
	if got := u.read(u.open("http://kaji.test/")); !strings.Contains(got, "through kaji.test") || through.Load() == 0 {
		t.Fatalf("read %q", got)
	}
	if args := strings.Join(b.run.cmd.Args, " "); strings.Contains(args, "s3cret") {
		t.Fatal("the password is in the command line, which every user of the host can read")
	}
}

func TestNoBrowserSaysWhatToInstall(t *testing.T) {
	t.Setenv(PathEnv, "/nowhere/chrome")
	if _, err := Find(); err == nil || !strings.Contains(err.Error(), PathEnv) {
		t.Fatal(err)
	}
	b := New(t.TempDir())
	b.find = func() (string, error) { return "", errors.New(notFound("linux", false)) }
	resp := user{t: t, b: b}.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: "http://example.com"})
	if resp.OK || resp.Error.Code != protocol.BrowserErrNoHost || !strings.Contains(resp.Error.Message, "sudo apt install chromium") || len(b.tabs) != 0 {
		t.Fatalf("%+v %d", resp, len(b.tabs))
	}
}

func TestSandboxIsNeverLeftOut(t *testing.T) {
	err := startError(errors.New("chrome failed to start"), "[1:1:FATAL:zygote_host_impl_linux.cc(128)] No usable sandbox! If you are running on Ubuntu 23.10+ …")
	if !strings.Contains(err.Error(), "does not run it without one") {
		t.Fatal(err)
	}
	if err := startError(errors.New("chrome failed to start"), "line\nerror while loading shared libraries: libnss3.so\n"); !strings.Contains(err.Error(), "libnss3.so") {
		t.Fatal(err)
	}
}

func TestProxyOfTheDaemon(t *testing.T) {
	env := map[string]string{"HTTPS_PROXY": "socks5h://me:x@10.0.0.1:1080", "NO_PROXY": "localhost,127.0.0.1, example.com,.intern,10.0.0.0/8"}
	up := upstreamOf(func(k string) string { return env[k] })
	for address, through := range map[string]bool{
		"kaji.dev:443": true, "example.org:80": true, "11.0.0.1:80": true,
		"localhost:3000": false, "127.0.0.1:80": false, "example.com:80": false, "www.example.com:443": false, "nas.intern:80": false, "10.1.2.3:80": false,
	} {
		if got := up.of(address); (got != nil) != through || through && got.Host != "10.0.0.1:1080" {
			t.Errorf("%s goes through %v", address, got)
		}
	}
	if got := upstreamOf(func(string) string { return "" }).of("kaji.dev:443"); got != nil {
		t.Fatal(got)
	}
}

const orphanEnv = "KAJI_TEST_BROWSER_OF"

// TestBrowserEndsWithItsDaemon kills a process that runs a browser, as when the daemon crashes.
func TestBrowserEndsWithItsDaemon(t *testing.T) {
	if dir := os.Getenv(orphanEnv); dir != "" {
		b := New(dir)
		user{t: t, b: b, workspace: "ws", session: "one"}.open("about:blank")
		fmt.Println("open")
		select {}
	}
	if _, err := Find(); err != nil {
		t.Skip(err)
	}
	dir := filepath.Join(shortDir(t), "browser")
	cmd := exec.Command(os.Args[0], "-test.run=^TestBrowserEndsWithItsDaemon$")
	cmd.Env = append(os.Environ(), orphanEnv+"="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	running := using(t, dir) != ""
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if line != "open\n" || !running {
		t.Fatalf("the other process said %q, its browser runs: %v", line, running)
	}
	eventually(t, "the browser and its folder go too", func() bool {
		left, err := os.ReadDir(dir)
		return err == nil && len(left) == 0 && using(t, dir) == ""
	})
}

func TestTidyRemovesWhatAKilledBrowserLeft(t *testing.T) {
	b := New(filepath.Join(t.TempDir(), "browser"))
	if err := os.MkdirAll(filepath.Join(b.dir, "123", "profile", "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.Tidy(); err != nil || !b.gone(t) {
		t.Fatalf("it is still there: %v", err)
	}
}

// Too many tabs of one session must not close those of another one.
func TestSessionPushesOutOnlyItsOwnTabs(t *testing.T) {
	b := New(t.TempDir())
	var first *tab
	for range maxTabs {
		added, err := b.addTab("ws", "one")
		if err != nil {
			t.Fatal(err)
		}
		first = cmp.Or(first, added)
	}
	if _, err := b.addTab("ws", "one"); err != nil || slices.Contains(b.tabs, first) || b.tabsOf("one") != maxTabs {
		t.Fatalf("%v, %d tabs", err, b.tabsOf("one"))
	}
	for _, x := range b.tabs {
		x.mu.Lock()
	}
	if _, err := b.addTab("ws", "one"); err == nil {
		t.Fatal("a tab went while a command used it")
	}
}

// Every run of a schedule can be a session that leaves its tab open.
func TestLeftoverTabsLockNobodyOut(t *testing.T) {
	b := New(t.TempDir())
	for i := range 2 * maxTabs {
		if _, err := b.addTab("ws", fmt.Sprint("run ", i)); err != nil {
			t.Fatalf("session %d: %v", i, err)
		}
	}
	if len(b.tabs) != 2*maxTabs {
		t.Fatalf("%d tabs are left", len(b.tabs))
	}
}
