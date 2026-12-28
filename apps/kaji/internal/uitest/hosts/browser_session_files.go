//go:build !js

package hosts

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/browsertools"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const reportPage = `<!doctype html><html><head><title>Report</title></head><body style="margin:0;font:16px system-ui">
<h1>Harbor report</h1><a href="/orders.csv" download style="display:inline-block;padding:12px">Get the orders</a>
<div style="height:3000px;background:linear-gradient(#dbeafe,#2563eb)"></div><p>The end</p></body></html>`

// BrowserSessionFiles has a session press a download link and save the file and a picture of the whole page into its own folder. The user's downloads folder stays empty, and another session gets nothing.
func BrowserSessionFiles(t *testing.T) {
	const orders = "order,total\n7,120\n"
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/orders.csv" {
			w.Header().Set("Content-Type", "text/csv")
			w.Header().Set("Content-Disposition", `attachment; filename="orders.csv"`)
			_, _ = w.Write([]byte(orders))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(reportPage))
	}))
	defer page.Close()
	d := fixture.StartTestDaemon(t)
	downloads := t.TempDir()
	opts := []nsgotest.Option{nsgotest.Size(1280, 820), fixture.EnglishStorage(nil), nsgotest.UserDirs(map[core.StandardDir]string{core.DownloadsDir: downloads})}
	if fixture.Headless() {
		opts = append(opts, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, HasWebView: true}))
	}
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return fixture.RootOf(cx, st)
	}, opts...)
	if fixture.Headless() {
		app.SnapshotWeb = func(*nsgotest.View, core.WebSnapshot) ([]byte, error) { return plainPNG(t), nil }
	}
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	made, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Harbor report", InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Report"}, InitialPrompt: "Try the report page while the build seems to hang forever"})
	if err != nil {
		t.Fatal(err)
	}
	ws := made.Workspace.ID
	fixture.WaitState(t, app, 10*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	app.Post(func() { st.SelectWorkspace(ws) })
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.WaitState(t, app, 15*time.Second, func() bool {
		a := st.Session(st.SelectedSessionID.GetUntracked())
		return a != nil && a.Status == protocol.SessionStatusRunning
	})
	session := fixture.ReadState(app, st.SelectedSessionID.GetUntracked)

	// beside runs calls that block until the browser answers beside the UI.
	beside := func(call func(browsertools.Execute) protocol.BrowserAutomationResponse) protocol.BrowserAutomationResponse {
		t.Helper()
		ch := make(chan protocol.BrowserAutomationResponse, 1)
		go func() {
			ch <- call(func(in browsertools.ExecuteInput) protocol.BrowserAutomationResponse {
				return d.ExecuteBrowserTool(ctx, in)
			})
		}()
		for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			select {
			case res := <-ch:
				return res
			default:
				app.Settle()
			}
		}
		t.Fatal("the browser did not answer")
		return protocol.BrowserAutomationResponse{}
	}
	in := func(cmd protocol.BrowserAutomationCommand) browsertools.ExecuteInput {
		return browsertools.ExecuteInput{SessionID: session, WorkspaceID: ws, Cwd: dir, Command: cmd, Timeout: 30 * time.Second}
	}
	must := func(res protocol.BrowserAutomationResponse) *protocol.BrowserAutomationResult {
		t.Helper()
		if !res.OK {
			t.Fatalf("a browser tool failed: %+v", res.Error)
		}
		return res.Result
	}
	exec := func(cmd protocol.BrowserAutomationCommand) *protocol.BrowserAutomationResult {
		t.Helper()
		return must(beside(func(run browsertools.Execute) protocol.BrowserAutomationResponse { return run(in(cmd)) }))
	}

	tab := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdNewTab, URL: page.URL}).BrowserID
	webView := "id:browser-webview-" + tab
	app.WaitUntil(5*time.Second, func() bool { return len(app.QueryMounted(webView)) == 1 })
	if got := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdDownloads, BrowserID: tab, TimeoutMs: 200}).Downloads; len(got) != 0 {
		t.Fatalf("before the link was pressed the tab gave %+v", got)
	}
	if fixture.Headless() {
		app.Press("id:browser-mini-open")
		app.WaitFor(webView, 5*time.Second)
		app.StartWebDownload(webView, core.WebDownloadRequest{URL: page.URL + "/orders.csv", SuggestedFilename: "orders.csv"}, []byte(orders))
	} else {
		exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdWait, BrowserID: tab, Text: "Harbor report", TimeoutMs: 15000})
		exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdEvaluate, BrowserID: tab, Function: `() => document.querySelector("a").click()`})
	}
	list := exec(protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdDownloads, BrowserID: tab, TimeoutMs: 20000}).Downloads
	if len(list) != 1 || list[0].Name != "orders.csv" || list[0].State != protocol.BrowserDownloadFinished || list[0].Bytes != int64(len(orders)) {
		t.Fatalf("the tab gave %+v", list)
	}
	take := protocol.BrowserAutomationCommand{BrowserID: tab, DownloadID: list[0].DownloadID}
	saved := must(beside(func(run browsertools.Execute) protocol.BrowserAutomationResponse {
		return browsertools.SaveDownload(run, in(take), "data/orders.csv")
	}))
	if got, err := os.ReadFile(filepath.Join(dir, "data", "orders.csv")); err != nil || string(got) != orders || saved.FilePaths[0] != filepath.Join(dir, "data", "orders.csv") {
		t.Fatalf("the session's file %v holds %q: %v", saved.FilePaths, got, err)
	}
	if got, err := os.ReadDir(downloads); err != nil || len(got) != 0 {
		t.Fatalf("the user's downloads folder holds %v: %v", got, err)
	}
	if res := beside(func(run browsertools.Execute) protocol.BrowserAutomationResponse {
		other := in(take)
		other.SessionID = "another"
		return browsertools.SaveDownload(run, other, "other.csv")
	}); res.OK {
		t.Fatal("another session took the file")
	}
	must(beside(func(run browsertools.Execute) protocol.BrowserAutomationResponse {
		return browsertools.ExportPage(run, in(protocol.BrowserAutomationCommand{BrowserID: tab}), "shots/report.png")
	}))
	data, err := os.ReadFile(filepath.Join(dir, "shots", "report.png"))
	if err != nil {
		t.Fatal(err)
	}
	size, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || !fixture.Headless() && size.Height < 3000 {
		t.Fatalf("the picture of the page is %dx%d: %v", size.Width, size.Height, err)
	}
}
