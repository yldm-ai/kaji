//go:build !js

package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func freeAddr(t *testing.T, host string) string {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

func setControlListen(t *testing.T, d *Daemon, addr string) {
	t.Helper()
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ControlCenter.Listen = addr }); err != nil {
		t.Fatal(err)
	}
	d.pages.sync()
}

func controlLinkFor(t *testing.T, d *Daemon) protocol.CreateControlLinkResponse {
	t.Helper()
	res, err := d.createControlLink(t.Context(), newSessionPermissions(protocol.AllDaemonPermissions), protocol.OwnerPrincipalID, protocol.CreateControlLinkRequest{Name: "phone"})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func pageGet(t *testing.T, url, token string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// Who may read the pages, on the daemon's own port and on one that a network reaches.
func TestControlPagesAuth(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	web := controlLinkFor(t, d)
	expired := controlLinkFor(t, d)
	past := time.Now().Add(-time.Minute)
	expired.Principal.ExpiresAt = &past
	if err := d.store.SavePrincipal(expired.Principal); err != nil {
		t.Fatal(err)
	}
	device := func(perms ...protocol.DaemonPermission) string {
		t.Helper()
		token, err := randomToken(deviceTokenPrefix)
		if err != nil {
			t.Fatal(err)
		}
		if err := d.store.CreatePrincipal(protocol.AccessPrincipal{ID: "pr-" + token[8:16], Permissions: perms, CreatedAt: time.Now()}, token); err != nil {
			t.Fatal(err)
		}
		return token
	}
	reader, writer := device(protocol.PermDaemonRead), device(protocol.PermWorkspaceRead)
	exposed, own := d.pages.handler(true), d.httpServer.Handler
	const here, lan, tailnet = "127.0.0.1", "192.168.1.20", "100.100.1.2"
	path := protocol.FleetDataPath
	get := func(h http.Handler, from, host, token string, header ...string) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.RemoteAddr, r.Host = from+":5000", host
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		for _, name := range header {
			r.Header.Set(name, "203.0.113.9")
		}
		w := httptest.NewRecorder()
		// Each case starts with a clean count of failures.
		d.pages.failures = authFailureLimiter{}
		h.ServeHTTP(w, r)
		return w.Code
	}
	check := func(what string, got, want int) {
		t.Helper()
		if got != want {
			t.Errorf("%s, %s: %d, want %d", path, what, got, want)
		}
	}
	const ok, no = http.StatusOK, http.StatusUnauthorized
	for _, password := range []string{"", "hunter2"} {
		t.Setenv("KAJI_PASSWORD", password)
		for _, from := range []string{here, lan, tailnet} {
			check("exposed, nothing, from "+from, get(exposed, from, "10.0.0.5:6768", ""), no)
			check("exposed, link, from "+from, get(exposed, from, "desk.example.ts.net:6768", web.Token), ok)
			check("exposed, device, from "+from, get(exposed, from, "10.0.0.5:6768", reader), ok)
			check("exposed, device without daemon.read, from "+from, get(exposed, from, "10.0.0.5:6768", writer), no)
			check("exposed, expired link, from "+from, get(exposed, from, "10.0.0.5:6768", expired.Token), no)
			check("exposed, unknown link, from "+from, get(exposed, from, "10.0.0.5:6768", webTokenPrefix+"x"), no)
			check("exposed, password, from "+from, get(exposed, from, "10.0.0.5:6768", "hunter2"), no)
			check("exposed, local credential, from "+from, get(exposed, from, "10.0.0.5:6768", d.localCredential), no)
			check("own port, link, from "+from, get(own, from, "10.0.0.5:6767", web.Token), ok)
			check("own port, expired link, from "+from, get(own, from, "127.0.0.1:6767", expired.Token), no)
			check("own port, nothing, from "+from+" by address", get(own, from, "10.0.0.5:6767", ""), no)
		}
	}
	path = metricsPath
	check("own port, nothing, with a password", get(own, here, "localhost:6767", ""), no)
	check("own port, a wrong password", get(own, here, "localhost:6767", "hunter3"), no)
	check("own port, the password", get(own, here, "localhost:6767", "hunter2"), ok)
	check("own port, the local credential", get(own, here, "localhost:6767", d.localCredential), ok)
	check("own port, device without daemon.read", get(own, here, "localhost:6767", writer), no)
	check("exposed, nothing", get(exposed, lan, "10.0.0.5:6768", ""), no)
	check("exposed, link", get(exposed, lan, "10.0.0.5:6768", web.Token), ok)
	check("exposed, password", get(exposed, lan, "10.0.0.5:6768", "hunter2"), no)
	t.Setenv("KAJI_PASSWORD", "")
	check("this computer without a password", get(own, here, "localhost:6767", ""), ok)
	check("a proxy without a password", get(own, here, "localhost:6767", "", "X-Forwarded-For"), no)
	check("a paired device without daemon.read, without a password", get(own, here, "localhost:6767", writer), no)
	path = protocol.FleetDataPath
	check("this computer without a password", get(own, here, "localhost:6767", ""), ok)
	check("through a proxy without a password", get(own, here, "localhost:6767", "", "X-Forwarded-For"), no)
	check("through a tunnel without a password", get(own, here, "localhost:6767", "anything", "Cf-Connecting-Ip"), no)
	check("a foreign Host on loopback", get(own, here, "evil.example", ""), http.StatusForbidden)
	check("a foreign Host on a loopback listener", get(d.pages.handler(false), here, "evil.example", ""), http.StatusForbidden)

	if ok, err := d.store.RevokePrincipal(web.Principal.ID); err != nil || !ok {
		t.Fatal(ok, err)
	}
	check("a revoked link", get(exposed, lan, "10.0.0.5:6768", web.Token), no)
	check("a revoked link on this computer", get(own, here, "localhost:6767", web.Token), no)
}

// A link signs in to the pages only, even where a daemon without a password takes everyone for its owner.
func TestControlLinkOpensNoSocket(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	link := controlLinkFor(t, d)
	if len(link.Principal.Permissions) != 1 || link.Principal.Permissions[0] != protocol.PermDaemonRead || link.Principal.Kind != protocol.PrincipalKindWebLink {
		t.Errorf("principal %+v", link.Principal)
	}
	if left := time.Until(*link.Principal.ExpiresAt); left < (protocol.DefaultControlLinkDays-1)*24*time.Hour || left > (protocol.DefaultControlLinkDays+1)*24*time.Hour {
		t.Errorf("expires in %s", left)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: link.Token}, client.EventHandlers{})
	defer cl.Close()
	if err := cl.Connect(ctx); err == nil {
		t.Error("the link opened a socket")
	}
	_, err := d.createControlLink(ctx, newSessionPermissions([]protocol.DaemonPermission{protocol.PermAccessManage}), "pr-x", protocol.CreateControlLinkRequest{})
	if err == nil {
		t.Error("granted daemon.read without holding it")
	}
	for _, days := range []int{-1, protocol.MaxControlLinkDays + 1} {
		if _, err := d.createControlLink(ctx, newSessionPermissions(protocol.AllDaemonPermissions), "owner", protocol.CreateControlLinkRequest{ExpiresInDays: days}); err == nil {
			t.Errorf("a link of %d days was made", days)
		}
	}
	reads, manages := newSessionPermissions([]protocol.DaemonPermission{protocol.PermDaemonRead}), newSessionPermissions([]protocol.DaemonPermission{protocol.PermAccessManage})
	if !reads.allowsInbound(protocol.MsgControlPagesReq) || reads.allowsInbound(protocol.MsgControlLinkCreateReq) || !manages.allowsInbound(protocol.MsgControlLinkCreateReq) {
		t.Error("wrong permissions for control.pages or control.link.create")
	}
}

func TestControlPagesThrottleGuesses(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	link, h := controlLinkFor(t, d), d.pages.handler(true)
	get := func(from, token string) int {
		r := httptest.NewRequest(http.MethodGet, protocol.ControlDataPath, nil)
		r.RemoteAddr = from + ":5000"
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for range mcpAuthMaxFailures * 2 {
		if code := get("192.168.1.20", ""); code != http.StatusUnauthorized {
			t.Fatalf("asking without a token: %d", code)
		}
	}
	for range mcpAuthMaxFailures {
		get("192.168.1.20", webTokenPrefix+"guess")
	}
	if code := get("192.168.1.20", link.Token); code != http.StatusTooManyRequests {
		t.Errorf("after too many guesses: %d", code)
	}
	if code := get("192.168.1.21", link.Token); code == http.StatusTooManyRequests {
		t.Error("another address is throttled too")
	}
}

// control_center.listen serves the pages and nothing else, and follows the config.
func TestControlPagesListener(t *testing.T) {
	center, cl, _ := startControlCenter(t, "")
	id := runTurn(t, center, "hello")
	// The board changes until the record of the task says that its turn is over.
	waitFor(t, 20*time.Second, "the session and its task to be known", func() bool {
		st, err := cl.ControlStatus(t.Context())
		r, _, _ := center.store.TaskRecordOfSession(center.ServerID(), id)
		return err == nil && r.Status == protocol.TaskDone && len(st.Hosts) == 1 && len(st.Hosts[0].Sessions) == 1
	})
	_, port, _ := net.SplitHostPort(freeAddr(t, "0.0.0.0"))
	setControlListen(t, center, "0.0.0.0:"+port)
	base := "http://127.0.0.1:" + port
	link, err := cl.CreateControlLink(t.Context(), protocol.CreateControlLinkRequest{Name: "phone"})
	if err != nil {
		t.Fatal(err)
	}
	if link.Pages.Listen != "0.0.0.0:"+port || link.Pages.Error != "" || len(link.Pages.URLs) == 0 {
		t.Errorf("pages %+v", link.Pages)
	}
	for _, u := range link.Pages.URLs {
		if !strings.HasSuffix(u.URL, ":"+port+protocol.ControlPath) {
			t.Errorf("URL %+v", u)
		}
	}
	for path, part := range map[string]string{
		protocol.ControlPath:                `src="status/app.js"`,
		protocol.FleetPath:                  `src="status/app.js"`,
		protocol.FleetPath + "/app.js":      "refresh()",
		protocol.FleetPath + "/control.js":  "createControl(",
		protocol.FleetPath + "/style.css":   "{",
		protocol.FleetPath + "/control.css": "{",
	} {
		if code, body := pageGet(t, base+path, ""); code != http.StatusOK || !strings.Contains(body, part) {
			t.Errorf("%s: %d", path, code)
		}
	}
	for _, path := range []string{protocol.ControlDataPath, protocol.FleetDataPath} {
		if code, _ := pageGet(t, base+path, ""); code != http.StatusUnauthorized {
			t.Errorf("%s without a token: %d", path, code)
		}
	}
	code, body := pageGet(t, base+protocol.ControlDataPath, link.Token)
	var st protocol.ControlStatus
	if err := json.Unmarshal([]byte(body), &st); err != nil || code != http.StatusOK || len(st.Hosts) != 1 || len(st.Hosts[0].Sessions) != 1 {
		t.Errorf("control data: %d %s %v", code, body, err)
	}
	// A program that keeps a copy of the board needs nothing but the link.
	secret := "only for those who may read the task"
	token := "ghp_" + strings.Repeat("a1B2", 9)
	why := "the push with " + token + " was refused"
	due := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	task, err := cl.CreateTask(t.Context(), protocol.TaskCreateRequest{
		Title:    "Fix the login",
		Body:     secret,
		Priority: protocol.TaskPriorityHigh,
		Labels:   []string{"auth", "urgent-fix"},
		Assignee: "alice",
		DueAt:    &due,
		Issues:   []string{"https://example.com/issues/7"},
		Host:     "studio",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.UpdateTask(t.Context(), protocol.TaskUpdateRequest{ID: task.ID, By: "QA", Column: protocol.TaskColumnReview, Blocked: &secret, FailureReason: &why, Evidence: []protocol.TaskEvidence{{Text: secret, URL: "https://example.com/shot.png"}}}); err != nil {
		t.Fatal(err)
	}
	if code, _ := pageGet(t, base+protocol.TaskExportPath, ""); code != http.StatusUnauthorized {
		t.Errorf("the board without a token: %d", code)
	}
	code, body = pageGet(t, base+protocol.TaskExportPath, link.Token)
	var board protocol.TaskExport
	if err := json.Unmarshal([]byte(body), &board); err != nil || code != http.StatusOK || board.Schema != protocol.TaskExportSchema || board.Revision == "" || len(board.Tasks) != 2 || strings.Contains(body, secret) || strings.Contains(body, token) {
		t.Errorf("the board: %d %s %v", code, body, err)
	}
	if i := slices.IndexFunc(board.Tasks, func(x protocol.ExportedTask) bool { return x.ID == task.ID }); i < 0 {
		t.Errorf("the task is missing: %s", body)
	} else if x := board.Tasks[i]; x.State != protocol.TaskStateInReview || x.Attention != protocol.TaskAttentionFailed || !strings.HasPrefix(x.FailureReason, "the push with ") || !strings.HasSuffix(x.FailureReason, " was refused") || x.AttentionReason != x.FailureReason || x.Priority != protocol.TaskPriorityHigh || x.Assignee != "alice" || !slices.Equal(x.Labels, []string{"auth", "urgent-fix"}) || x.DueAt == nil || x.Host != "studio" || len(x.Issues) != 1 || len(x.Evidence) != 1 || x.Evidence[0].URL == "" || x.Evidence[0].By != "QA" {
		t.Errorf("exported %+v", x)
	}
	if full, err := cl.ExportTasks(t.Context()); err != nil || !slices.ContainsFunc(full.Tasks, func(x protocol.ExportedTask) bool {
		return x.ID == task.ID && x.AttentionReason == why && x.FailureReason == why && x.Evidence[0].Text == secret
	}) {
		t.Errorf("the whole export lost something: %+v, %v", full, err)
	}
	if code, again := pageGet(t, base+protocol.TaskExportPath, link.Token); code != http.StatusOK || !strings.Contains(again, board.Revision) {
		t.Errorf("another revision without a change: %d %s", code, again)
	}
	for _, path := range []string{"/ws", "/relay/ws", "/health", "/mcp/sessions", "/hooks/activity", protocol.WebhookPathPrefix + "x", "/index.html"} {
		if code, _ := pageGet(t, base+path, link.Token); code != http.StatusNotFound {
			t.Errorf("%s is served: %d", path, code)
		}
	}

	// The role can be off while the status page stays.
	if _, err := center.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ControlCenter.Enabled = false }); err != nil {
		t.Fatal(err)
	}
	if code, _ := pageGet(t, base+protocol.ControlDataPath, link.Token); code != http.StatusConflict {
		t.Errorf("without the role: %d", code)
	}
	if code, _ := pageGet(t, base+protocol.TaskExportPath, link.Token); code != http.StatusConflict {
		t.Errorf("a part of the board is given out as the whole: %d", code)
	}
	if code, _ := pageGet(t, base+protocol.FleetDataPath, link.Token); code != http.StatusOK {
		t.Errorf("status page without the role: %d", code)
	}

	// A taken port is reported and opened once it is free.
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	setControlListen(t, center, taken.Addr().String())
	if code, _ := pageGet(t, base+protocol.ControlPath, ""); code != 0 {
		t.Errorf("the old address still answers: %d", code)
	}
	if pages, err := cl.ControlPages(t.Context()); err != nil || pages.Error == "" || pages.Reachable() {
		t.Errorf("on a taken port: %+v, %v", pages, err)
	}
	taken.Close()
	center.pages.sync()
	// Loopback asks for no token, as the daemon's own port does.
	if code, _ := pageGet(t, "http://"+taken.Addr().String()+protocol.FleetDataPath, ""); code != http.StatusOK {
		t.Errorf("on loopback: %d", code)
	}
	center.Close()
	center.pages.sync()
	if code, _ := pageGet(t, "http://"+taken.Addr().String()+protocol.FleetPath, ""); code != 0 {
		t.Errorf("a closed daemon still answers: %d", code)
	}
}

func TestControlPageData(t *testing.T) {
	// The computer that runs the test may be short of memory itself, which must not replace the load below.
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("host_pressure_warnings: false\ncontrol_center:\n  enabled: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := startMockDaemon(t, home, "127.0.0.1:0")
	d.control.mu.Lock()
	d.control.local.load = &protocol.HookHost{Level: "severe", Pressure: &protocol.HostPressure{Kind: protocol.PressureMemory, Severity: protocol.PressureSevere, Heaviest: []protocol.ResourceUsage{{}}}, Machine: protocol.MachineStatus{Cores: 8, Disks: []protocol.DiskStatus{{Path: "/home/someone"}}}}
	d.control.mu.Unlock()
	st, err := d.pages.controlStatus(t.Context())
	if err != nil || st.Hosts[0].Load == nil || st.Hosts[0].Load.Level != "severe" || st.Hosts[0].Load.Pressure == nil || st.Hosts[0].Load.Pressure.Kind != protocol.PressureMemory || len(st.Hosts[0].Load.Pressure.Heaviest) != 0 || len(st.Hosts[0].Load.Machine.Disks) != 0 {
		t.Errorf("load %+v, %v", st.Hosts[0].Load, err)
	}
	if d.control.local.load.Machine.Cores != 8 || len(d.control.local.load.Pressure.Heaviest) != 1 {
		t.Error("the state of the control center was changed")
	}
}

func TestPageURLs(t *testing.T) {
	for addr, want := range map[string]protocol.ControlPageURL{
		"127.0.0.1:6768":         {URL: "http://127.0.0.1:6768/control", Network: protocol.PageNetworkLocal},
		"192.168.1.5:6768":       {URL: "http://192.168.1.5:6768/control", Network: protocol.PageNetworkLAN},
		"100.101.102.103:6768":   {URL: "http://100.101.102.103:6768/control", Network: protocol.PageNetworkTailscale},
		"[fd7a:115c:a1e0::1]:80": {URL: "http://[fd7a:115c:a1e0::1]:80/control", Network: protocol.PageNetworkTailscale},
		"203.0.113.7:6768":       {URL: "http://203.0.113.7:6768/control", Network: protocol.PageNetworkPublic},
	} {
		if got := pageURLs(addr); len(got) != 1 || got[0] != want {
			t.Errorf("%s: %+v", addr, got)
		}
	}
	for _, addr := range []string{"0.0.0.0:6768", "[::]:6768"} {
		if !isWildcardAddr(addr) || len(pageURLs(addr)) == 0 {
			t.Errorf("%s: %+v", addr, pageURLs(addr))
		}
	}
	if isWildcardAddr("10.0.0.1:1") || networkOf(netip.MustParseAddr("::ffff:10.0.0.1")) != protocol.PageNetworkLAN {
		t.Error("wrong kind of address")
	}
}

// The board of another program shows what a session asks, and not the command that it wants to run.
func TestTaskExportPageSaysWhatASessionAsks(t *testing.T) {
	d := startMockDaemon(t, t.TempDir(), "127.0.0.1:0")
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.ControlCenter.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 20*time.Second, "the role", d.control.on)
	id := runTurn(t, d, "ask a question, then deploy")
	exported := func(what string, ok func(protocol.ExportedTask) bool) {
		t.Helper()
		var last protocol.TaskExport
		waitFor(t, 20*time.Second, what, func() bool {
			var err error
			if last, err = d.tasks.pageExport(); err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(last.Tasks, func(x protocol.ExportedTask) bool { return x.Session == id && ok(x) })
		})
	}
	question := "Which persistence backend should we target?"
	exported("the question", func(x protocol.ExportedTask) bool {
		return x.Attention == protocol.TaskAttentionNeedsInput && x.AttentionReason == question && x.Question == question
	})
	snap, _ := d.sessions.Get(id)
	if err := d.sessions.ResolveQuestion(protocol.QuestionAnswerRequest{SessionID: id, QuestionID: snap.PendingQuestions[0].ID, Answers: map[string]string{"Storage": "PostgreSQL"}}); err != nil {
		t.Fatal(err)
	}
	exported("the permission", func(x protocol.ExportedTask) bool {
		return x.Attention == protocol.TaskAttentionNeedsInput && x.AttentionReason == "waiting for a permission" && x.Question == ""
	})
	if whole, err := d.tasks.export(); err != nil || !slices.ContainsFunc(whole.Tasks, func(x protocol.ExportedTask) bool {
		return x.Session == id && x.AttentionReason == "Run verification command"
	}) {
		t.Errorf("the whole export does not name the request: %+v, %v", whole, err)
	}
}
