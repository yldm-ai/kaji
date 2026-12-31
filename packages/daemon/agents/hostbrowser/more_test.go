//go:build !js

package hostbrowser

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func (u user) on(id, command string, set func(*protocol.BrowserAutomationCommand)) *protocol.BrowserAutomationResult {
	u.t.Helper()
	c := protocol.BrowserAutomationCommand{Command: command, BrowserID: id}
	if set != nil {
		set(&c)
	}
	return u.must(c)
}

func pageOf(t *testing.T, body string) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<!doctype html><title>"+r.URL.Path+"</title><main>"+body+"<p>at "+r.URL.Path+"</p></main>")
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestHistoryAndWaiting(t *testing.T) {
	u := user{t: t, b: realBrowser(t), workspace: "ws"}
	url := pageOf(t, `<p id=n>0</p><script>setTimeout(() => n.textContent = "later " + innerWidth, 400)</script>`)
	id := u.open(url + "/one")
	for command, word := range map[string]string{protocol.BrowserCmdForward: "forward", protocol.BrowserCmdBack: "history"} {
		if resp := u.do(protocol.BrowserAutomationCommand{Command: command, BrowserID: u.open("about:blank")}); resp.OK || resp.Error.Code != protocol.BrowserErrDenied || !strings.Contains(resp.Error.Message, word) {
			t.Errorf("%s without a history: %+v", command, resp)
		}
	}
	u.on(id, protocol.BrowserCmdNavigate, func(c *protocol.BrowserAutomationCommand) { c.URL = url + "/two" })
	u.on(id, protocol.BrowserCmdBack, nil)
	if got := u.read(id); !strings.Contains(got, "at /one") {
		t.Fatalf("back: %q", got)
	}
	u.on(id, protocol.BrowserCmdForward, nil)
	if r := u.on(id, protocol.BrowserCmdWait, func(c *protocol.BrowserAutomationCommand) { c.URL = "/two" }); r.Matched != "url" {
		t.Fatalf("wait for the address: %+v", r)
	}
	u.on(id, protocol.BrowserCmdResize, func(c *protocol.BrowserAutomationCommand) { c.Width, c.Height = 390, 800 })
	u.on(id, protocol.BrowserCmdReload, nil)
	if r := u.on(id, protocol.BrowserCmdWait, func(c *protocol.BrowserAutomationCommand) { c.Text = "later 390" }); r.Matched != "text" {
		t.Fatalf("wait for the text: %+v", r)
	}
	if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: id, Text: "never", TimeoutMs: 300}); resp.OK || resp.Error.Code != protocol.BrowserErrTimeout {
		t.Fatalf("wait for nothing: %+v", resp)
	}
	// A page that rested keeps its size.
	u.b.Stop()
	if r := u.on(id, protocol.BrowserCmdEvaluate, func(c *protocol.BrowserAutomationCommand) { c.Function = "() => innerWidth" }); r.ResultJSON != "390" {
		t.Fatalf("after a stop the page is %s wide", r.ResultJSON)
	}
}

func TestRestOfTheInput(t *testing.T) {
	u := user{t: t, b: realBrowser(t), workspace: "ws"}
	url := pageOf(t, `<label>Size <select id=s><option value=s>Small<option value=l>Large</select></label>
<button onmouseover="log('over ' + event.isTrusted)">Hover</button>
<label>File <input type=file onchange="this.files[0].text().then(x => log(this.files[0].name + '=' + x))"></label>
<div role=button aria-label=Knob tabindex=0 style="width:40px;height:40px;background:#ccc" onpointerdown="down = true"></div>
<div role=button aria-label=Card tabindex=0 draggable=true style="width:40px;height:40px;background:#aaa"></div>
<div role=button aria-label=Bin tabindex=0 style="width:90px;height:90px;background:#eee" onpointerup="if (window.down) log('knob')" ondragover="event.preventDefault()" ondrop="log('card')"></div>
<button onclick="log(prompt('Name?', 'x'))">Prompt</button>
<div id=box style="height:50px;overflow:auto"><button>Deep</button><div style="height:900px">long</div></div>
<p id=out></p><script>const log = x => out.textContent += '[' + x + ']'; console.warn('careful'); fetch('/called')</script>`)
	id := u.open(url)
	u.on(id, protocol.BrowserCmdSelect, func(c *protocol.BrowserAutomationCommand) { c.Ref, c.Value = u.ref(id, "Size"), "Large" })
	u.on(id, protocol.BrowserCmdHover, func(c *protocol.BrowserAutomationCommand) { c.Ref = u.ref(id, "Hover") })
	u.on(id, protocol.BrowserCmdUpload, func(c *protocol.BrowserAutomationCommand) {
		c.Ref, c.FilePaths = u.ref(id, "File"), []string{"a.txt"}
		c.Files = []protocol.BrowserUploadFile{{Name: "a.txt", MimeType: "text/plain", DataBase64: base64.StdEncoding.EncodeToString([]byte("hello"))}}
	})
	for _, from := range []string{"Knob", "Card"} {
		u.on(id, protocol.BrowserCmdDrag, func(c *protocol.BrowserAutomationCommand) {
			c.SourceRef = u.ref(id, from)
			c.TargetRef = u.ref(id, "Bin")
		})
	}
	u.on(id, protocol.BrowserCmdDialog, func(c *protocol.BrowserAutomationCommand) { c.Accept, c.Text = true, "Aiko" })
	u.click(id, "Prompt")
	u.on(id, protocol.BrowserCmdWait, func(c *protocol.BrowserAutomationCommand) { c.Text = "[Aiko]" })
	got := u.read(id)
	for _, want := range []string{"over true", "a.txt=hello", "knob", "card", "Aiko"} {
		if !strings.Contains(strings.ReplaceAll(got, `\`, ""), "["+want+"]") {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if r := u.on(id, protocol.BrowserCmdEvaluate, func(c *protocol.BrowserAutomationCommand) { c.Function = "() => ({size: s.value})" }); !strings.Contains(r.ResultJSON, `"l"`) {
		t.Errorf("chosen %s", r.ResultJSON)
	}
	u.on(id, protocol.BrowserCmdScroll, func(c *protocol.BrowserAutomationCommand) { c.Ref, c.DeltaY = u.ref(id, "Deep"), 100 })
	if r := u.on(id, protocol.BrowserCmdEvaluate, func(c *protocol.BrowserAutomationCommand) { c.Function = "() => box.scrollTop" }); r.ResultJSON != "100" {
		t.Errorf("scrolled to %s", r.ResultJSON)
	}
	logs := u.on(id, protocol.BrowserCmdLogs, nil)
	if len(logs.Console) == 0 || !strings.Contains(fmt.Sprint(logs.Console), "careful") || !strings.Contains(fmt.Sprint(logs.Network), "/called") {
		t.Errorf("logs %+v %+v", logs.Console, logs.Network)
	}
}

func TestFilesOfPages(t *testing.T) {
	home := t.TempDir()
	path, err := Find()
	if err != nil {
		t.Skip(err)
	}
	t.Setenv(PathEnv, path)
	t.Setenv("HOME", home)
	b, srv := realBrowser(t), site(t)
	u := user{t: t, b: b, workspace: "ws"}
	files := func(id string) []protocol.BrowserDownloadInfo {
		t.Helper()
		return u.on(id, protocol.BrowserCmdDownloads, nil).Downloads
	}
	take := func(id string, f protocol.BrowserDownloadInfo) []byte {
		t.Helper()
		r := u.on(id, protocol.BrowserCmdTakeDownload, func(c *protocol.BrowserAutomationCommand) { c.DownloadID = f.DownloadID })
		data, _ := base64.StdEncoding.DecodeString(r.DataBase64)
		if r.FileBytes != int64(len(data)) {
			t.Errorf("%d of %d bytes", len(data), r.FileBytes)
		}
		return data
	}
	id := u.open(srv.URL + "/file")
	u.click(id, "Get")
	got := files(id)
	if len(got) != 1 || got[0].Name != "data.bin" || got[0].State != protocol.BrowserDownloadFinished || got[0].Bytes != 1024 || len(take(id, got[0])) != 1024 {
		t.Fatalf("a link: %+v", got)
	}
	// The address of a file is no page that failed, and leaves the one that is there.
	u.on(id, protocol.BrowserCmdNavigate, func(c *protocol.BrowserAutomationCommand) { c.URL = srv.URL + "/data" })
	if got = files(id); len(got) != 2 || !strings.Contains(u.read(id), "Get") {
		t.Fatalf("an address: %+v", got)
	}
	other := u.open(pageOf(t, `<button onclick="window.open('`+srv.URL+`/data')">Window</button><button onclick="f.src='`+srv.URL+`/data'">Frame</button><iframe id=f></iframe>
<button onclick="const a = document.createElement('a'); a.href = window.URL.createObjectURL(new Blob(['x'])); a.download = '../../x'; a.click()">Another</button>`))
	for i, how := range []string{"Window", "Frame"} {
		u.click(other, how)
		eventually(t, "a file from "+how, func() bool { return len(files(other)) == i+1 })
	}
	for range maxFiles - 1 {
		u.click(other, "Another")
	}
	eventually(t, "no more than the limit", func() bool {
		r := u.on(other, protocol.BrowserCmdDownloads, nil)
		return r.Truncated && len(r.Downloads) == maxFiles
	})
	for _, f := range files(other) {
		if strings.ContainsAny(f.Name, "/\\") {
			t.Errorf("the name %q is a path", f.Name)
		}
	}
	guest := user{t: t, b: b, workspace: "ws", session: "two"}
	mine := guest.open("about:blank")
	for tab, code := range map[string]string{id: protocol.BrowserErrTabNotFound, mine: protocol.BrowserErrUnknown} {
		if resp := guest.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdTakeDownload, BrowserID: tab, DownloadID: got[0].DownloadID}); resp.OK || resp.Error.Code != code {
			t.Errorf("another session takes a file: %+v", resp)
		}
	}
	for _, path := range []string{"../profile/Local State", "/etc/hosts", "..", "."} {
		if resp := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdTakeDownload, BrowserID: id, DownloadID: path}); resp.OK {
			t.Errorf("%s is given as a download", path)
		}
	}
	left := func() int {
		entries, err := os.ReadDir(b.run.files)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	if left() == 0 {
		t.Fatal("the files are in another folder, so what follows would prove nothing")
	}
	for _, tab := range []string{id, other} {
		u.on(tab, protocol.BrowserCmdCloseTab, nil)
	}
	eventually(t, "the files go with their tabs", func() bool { return left() == 0 })
	if saved, _ := os.ReadDir(home + "/Downloads"); len(saved) != 0 {
		t.Errorf("left in the user's own folder: %v", saved)
	}
}

// Many sites sign somebody in only until the browser closes, and it closes whenever nobody uses it.
func TestCookiesOfASessionOutliveAStop(t *testing.T) {
	b := realBrowser(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if as := r.URL.Query().Get("as"); as != "" {
			http.SetCookie(w, &http.Cookie{Name: "until-closed", Value: as, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
			http.SetCookie(w, &http.Cookie{Name: "for-an-hour", Value: as, Path: "/", MaxAge: 3600})
		}
		fmt.Fprintf(w, "<title>x</title><main><p>cookies %s</main>", r.Header.Get("Cookie"))
	}))
	defer srv.Close()
	for _, name := range []string{"one", "two"} {
		u := user{t: t, b: b, workspace: "ws", session: name}
		u.read(u.open(srv.URL + "/?as=" + name))
	}
	b.Stop()
	for _, name := range []string{"one", "two"} {
		u := user{t: t, b: b, workspace: "ws", session: name}
		if got := u.read(u.open(srv.URL + "/")); !strings.Contains(got, "until-closed="+name) || !strings.Contains(got, "for-an-hour="+name) {
			t.Errorf("session %s after a stop: %q", name, got)
		}
	}
}

// The commands take web addresses only (protocol.ValidateBrowserCommand). A page or a script must not get to others by itself either: they show the files of the host and the insides of the browser.
func TestPagesReachNoFilesOfTheHost(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := realBrowser(t)
	u := user{t: t, b: b, workspace: "ws", session: "one"}
	for _, address := range []string{"file://" + secret, "view-source:file://" + secret, "chrome://version", "chrome://settings", "devtools://devtools/bundled/inspector.html"} {
		site := pageOf(t, `<a href="`+address+`">Link</a><button onclick="window.open('`+address+`')">Window</button><iframe src="`+address+`"></iframe>`)
		for _, start := range []string{site, "about:blank"} {
			id := u.open(start)
			for _, script := range []string{"location.href = %q", "window.open(%q)", "fetch(%q).then(r => r.text()).then(x => document.body.textContent = x)"} {
				_ = u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: id, Function: "() => { " + fmt.Sprintf(script, address) + "; return 1 }"})
			}
			if start == site {
				u.click(id, "Link")
				id = u.open(site)
				u.click(id, "Window")
			}
		}
	}
	time.Sleep(500 * time.Millisecond)
	for _, tab := range u.must(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdListTabs}).Tabs {
		if !strings.HasPrefix(tab.URL, "http://127.0.0.1") && !strings.HasPrefix(tab.URL, "about:blank") {
			t.Errorf("a tab is at %s", tab.URL)
		}
		if got := u.do(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdRead, BrowserID: tab.BrowserID, Whole: true}); got.OK && strings.Contains(got.Result.Markdown, "SECRET") {
			t.Errorf("the page at %s shows the file", tab.URL)
		}
	}
}

// The app asks its user before a step that pays. Nobody is at this browser, so it does not take the step.
func TestNothingIsPaid(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>shop</title><main><p id=out>open</p><form onsubmit="out.textContent = 'paid'; return false"><label>Note <input id=n></label><button>Pay $20.00</button></form><button onclick="out.textContent = 'other'">Details</button></main>`)
	}))
	defer proxy.Close()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY"} {
		t.Setenv(name, proxy.URL)
		t.Setenv(strings.ToLower(name), proxy.URL)
	}
	u := user{t: t, b: realBrowser(t), workspace: "ws", session: "one"}
	id := u.open("http://shop.test/cart")
	for what, c := range map[string]protocol.BrowserAutomationCommand{
		"a click":    {Command: protocol.BrowserCmdClick, Ref: u.ref(id, "Pay")},
		"Enter":      {Command: protocol.BrowserCmdKeypress, Ref: u.ref(id, "Note"), Key: "Enter"},
		"Space":      {Command: protocol.BrowserCmdKeypress, Ref: u.ref(id, "Pay"), Key: "Space"},
		"a new line": {Command: protocol.BrowserCmdType, Ref: u.ref(id, "Note"), Text: "x\n"},
		"a drag":     {Command: protocol.BrowserCmdDrag, SourceRef: u.ref(id, "Pay"), TargetRef: u.ref(id, "Pay")},
		"a script":   {Command: protocol.BrowserCmdEvaluate, Function: "() => document.querySelector('form button').click()"},
	} {
		c.BrowserID = id
		if resp := u.do(c); resp.OK || resp.Error.Code != protocol.BrowserErrDenied || !strings.Contains(resp.Error.Message, "shop.test") {
			t.Errorf("%s: %+v", what, resp.Error)
		}
	}
	if got := u.read(id); !strings.Contains(got, "open") {
		t.Errorf("the page says %q", got)
	}
	u.click(id, "Details")
	if got := u.read(id); !strings.Contains(got, "other") {
		t.Errorf("a button that does not pay: %q", got)
	}
}
