//go:build !js && !ios && !android

package state

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestBrowserShowsFilesOfTheWorkspace opens a page that lies in a workspace of another computer, and asks for its neighbours as the page and as a stranger.
func TestBrowserShowsFilesOfTheWorkspace(t *testing.T) {
	d, cl := startPairingDaemon(t)
	folder := t.TempDir()
	big := strings.Repeat("x", hostFileBlock+10)
	for name, text := range map[string]string{
		"docs/index.html": "<h1>Orders</h1>", "docs/data.json": `{"a":1}`, "docs/assets/app.js": "run()", "docs/about.html": "About", "docs/big.txt": big, "docs/.env": "KEY=1",
		"shared/style.css": "h1{}", "shared/key.json": "secret",
	} {
		file := filepath.Join(folder, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	made, err := cl.CreateWorkspace(t.Context(), protocol.CreateWorkspaceRequest{Cwd: folder, Title: "Orders"})
	if err != nil {
		t.Fatal(err)
	}
	phone, app := startBrowserPhone(t)
	pairBrowserPhone(t, phone, app, d, protocol.PresetOwner, "Workstation")
	app.Post(func() { phone.SelectWorkspace(made.Workspace.ID) })
	app.WaitUntil(10*time.Second, func() bool { return phone.SelectedWorkspace() != nil })
	app.Post(func() { phone.OpenFileInBrowser("docs/index.html") })
	app.Settle()
	var tab BrowserTab
	for _, open := range phone.Browser.Tabs.GetUntracked() {
		if open.WorkspaceID == made.Workspace.ID {
			tab = open
		}
	}
	page := fileAddress(filepath.Join(made.Workspace.Cwd, "docs", "index.html"))
	if tab.URL != page || !strings.HasPrefix(tab.SourceURL, "http://127.0.0.1:") {
		t.Fatalf("the tab shows %q and loads %q, want %q", tab.URL, tab.SourceURL, page)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	hc := &http.Client{Timeout: 20 * time.Second, Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}}
	get := func(hc *http.Client, address, dest string) (int, string, *http.Response) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Sec-Fetch-Dest", dest)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body), resp
	}
	code, body, resp := get(hc, tab.SourceURL, "document")
	if code != http.StatusOK || body != "<h1>Orders</h1>" || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") || resp.Request.URL.RawQuery != "" {
		t.Fatalf("the page is %d %q at %s, %v", code, body, resp.Request.URL, resp.Header)
	}
	shown := resp.Request.URL
	if got := phone.Browser.PageURL(tab.ID, shown.String()); got != page {
		t.Errorf("the address of the page is %q, want %q", got, page)
	}
	at := func(p string) string { return (&url.URL{Scheme: "http", Host: shown.Host, Path: p}).String() }
	for _, tc := range []struct {
		path, dest string
		code       int
		body       string
	}{
		{"/docs/data.json", "empty", 200, `{"a":1}`},
		{"/docs/big.txt", "empty", 200, big},
		{"/docs/", "document", 200, "<h1>Orders</h1>"},
		{"/shared/style.css", "style", 200, "h1{}"},
		{"/shared/key.json", "empty", 404, ""},
		{"/shared/key.json", "iframe", 404, ""},
		{"/shared/key.json", "", 404, ""},
		// From the top of the server, as a built site names them.
		{"/assets/app.js", "script", 200, "run()"},
		{"/docs/.env", "empty", 404, ""},
		{"/docs/%2e%2e/shared/key.json", "empty", 404, ""},
		{"/docs/none.html", "document", 404, ""},
	} {
		code, body, _ := get(hc, strings.ReplaceAll(at("/")+strings.TrimPrefix(tc.path, "/"), " ", "%20"), tc.dest)
		if code != tc.code || tc.code == 200 && body != tc.body {
			t.Errorf("%s for %q is %d with %d bytes, want %d", tc.path, tc.dest, code, len(body), tc.code)
		}
	}
	if _, _, resp := get(hc, at("/about.html"), "document"); resp.Request.URL.Path != "/docs/about.html" {
		t.Errorf("a page named from the top is at %s", resp.Request.URL)
	}

	// Whoever does not know the address gets nothing, and neither does a name that leads here.
	stranger := &http.Client{Timeout: 20 * time.Second}
	if code, _, _ := get(stranger, at("/docs/index.html"), "document"); code != http.StatusForbidden {
		t.Errorf("a stranger gets %d", code)
	}
	if code, _, _ := get(hc, strings.Replace(tab.SourceURL, "127.0.0.1", "localhost", 1), "document"); code != http.StatusForbidden {
		t.Errorf("another name gets %d", code)
	}

	// A file elsewhere on the computer stays closed.
	outside := openBrowserTab(app, phone, fileAddress(filepath.Join(t.TempDir(), "index.html")))
	if tab := browserTabNow(t, phone, outside); tab.SourceURL != "" {
		t.Errorf("a file outside of every workspace loads from %q", tab.SourceURL)
	}

	kept := tabsToSave(phone.Browser.Tabs.GetUntracked(), nil, phone.Browser.folders, nil)
	if len(kept) != 1 || kept[0].URL != page || kept[0].Folder != made.Workspace.Cwd || kept[0].HostID == "" {
		t.Errorf("after a restart come back %+v", kept)
	}
	app.Post(func() { phone.Browser.CloseTab(tab.ID) })
	waitClosed(t, app, tab.SourceURL)
}

func TestWebFile(t *testing.T) {
	folders := []string{"/srv/shop", "/srv/shop/web", `C:\Work\menu`}
	for address, want := range map[string][2]string{
		"file:///srv/shop/a b/index.html": {"/srv/shop", "a b/index.html"},
		"file:///srv/shop/web/index.html": {"/srv/shop/web", "index.html"},
		"file:///srv/shop/web/../x.html":  {"/srv/shop", "x.html"},
		"file:///srv/shop/web/docs/":      {"/srv/shop/web", "docs/"},
		"file:///srv/shopping/index.html": {},
		"file:///srv/shop/../../etc/x":    {},
		"file://far/srv/shop/index.html":  {},
		"file:///C:/Work/menu/index.html": {`C:\Work\menu`, "index.html"},
	} {
		u, err := url.Parse(strings.ReplaceAll(address, " ", "%20"))
		if err != nil {
			t.Fatal(err)
		}
		root, rel, ok := webFile(u, folders)
		if root != want[0] || rel != want[1] || ok != (want[0] != "") {
			t.Errorf("%s is %q in %q (%v), want %v", address, rel, root, ok, want)
		}
	}
	if got := fileAddress(`C:\Work\menu\a b.html`); got != "file:///C:/Work/menu/a%20b.html" {
		t.Errorf("the address of a Windows file is %q", got)
	}
}
