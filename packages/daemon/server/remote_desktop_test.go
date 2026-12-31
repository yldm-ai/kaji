//go:build unix && !ios && !android

package server_test

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/screen/remotedesktop"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

// fakeScreen is a 200x100-point display at scale 1 that records input.
type fakeScreen struct {
	mu    sync.Mutex
	moves [][2]int
	texts []string
}

func (*fakeScreen) Supported() (bool, string) { return true, "" }
func (*fakeScreen) Displays() []protocol.RemoteDisplay {
	return []protocol.RemoteDisplay{{ID: 0, Width: 200, Height: 100, Scale: 1, Primary: true}}
}
func (*fakeScreen) Capture(protocol.RemoteDisplay) (*image.RGBA, error) {
	return image.NewRGBA(image.Rect(0, 0, 200, 100)), nil
}
func (*fakeScreen) Cursor() (int, int) { return 0, 0 }
func (*fakeScreen) Permissions() (string, string) {
	return protocol.RemoteDesktopPermGranted, protocol.RemoteDesktopPermGranted
}
func (*fakeScreen) RequestGrant(string) error { return nil }
func (f *fakeScreen) MoveTo(x, y int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.moves = append(f.moves, [2]int{x, y})
	return nil
}
func (*fakeScreen) Button(string, bool, int) error         { return nil }
func (*fakeScreen) Click(string, int, int) error           { return nil }
func (*fakeScreen) Scroll(int, int) error                  { return nil }
func (*fakeScreen) Key(string, []string, bool, bool) error { return nil }
func (f *fakeScreen) Type(t string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.texts = append(f.texts, t)
	return nil
}

func TestRemoteDesktopOverTheSocket(t *testing.T) {
	screen := &fakeScreen{}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	events := make(chan protocol.RemoteDesktopStatus, 16)
	host := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{OnEvent: func(sm protocol.SessionMessage) {
		if sm.Type == protocol.MsgRemoteDesktopSessionsEvent {
			var st protocol.RemoteDesktopStatus
			if json.Unmarshal(sm.Data, &st) == nil {
				events <- st
			}
		}
	}})
	if err := host.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	phone := client.New(client.Options{URL: d.WSURL(), ClientName: "Test Phone"}, client.EventHandlers{})
	if err := phone.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	if !phone.ServerInfo().Features.RemoteDesktop {
		t.Fatal("feature not advertised")
	}

	setRemoteDesktop(t, host, false)
	st, err := phone.RemoteDesktopStatus(ctx)
	if err != nil || !st.Supported || st.Enabled || len(st.Displays) != 1 {
		t.Fatalf("status %+v %v", st, err)
	}
	if _, err := phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{}); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Fatalf("start while off: %v", err)
	}

	cfg, err := host.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RemoteDesktop = true
	if _, err := host.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	stream, err := phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{MaxWidth: 100})
	if err != nil {
		t.Fatal(err)
	}
	if stream.Info.FrameWidth != 100 || stream.Info.FrameHeight != 50 {
		t.Fatalf("start %+v", stream.Info)
	}
	select {
	case ev := <-events:
		if len(ev.Sessions) != 1 || ev.Sessions[0].ClientName != "Test Phone" {
			t.Fatalf("sessions event %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no sessions event")
	}
	f := <-stream.Frames()
	if !f.Header.Key || f.Header.Seq != 1 || len(f.JPEGs) != 1 {
		t.Fatalf("frame %+v", f.Header)
	}
	if err := stream.Ack(ctx, f.Header.Seq); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		_ = stream.Input(ctx, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputMove, X: float64(i) / 19, Y: 0.5})
	}
	_ = stream.Input(ctx, protocol.RemoteDesktopInput{Kind: protocol.RemoteInputText, Text: "hello"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		screen.mu.Lock()
		n, texts := len(screen.moves), len(screen.texts)
		screen.mu.Unlock()
		if n == 20 && texts == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("applied %d moves, %d texts", n, texts)
		}
		time.Sleep(10 * time.Millisecond)
	}
	screen.mu.Lock()
	for i, m := range screen.moves {
		if want := (199*i + 9) / 19; m[0] != want && m[0] != want+1 && m[0] != want-1 || m[1] != 50 {
			t.Fatalf("move %d = %v out of order or misplaced (%v)", i, m, screen.moves)
		}
		if i > 0 && m[0] < screen.moves[i-1][0] {
			t.Fatalf("moves out of order: %v", screen.moves)
		}
	}
	screen.mu.Unlock()

	// The host ends every session from its notice.
	if err := host.StopAllRemoteDesktop(ctx); err != nil {
		t.Fatal(err)
	}
	for range stream.Frames() {
	}
	if !strings.Contains(stream.Reason(), "ended on this computer") {
		t.Fatalf("end reason %q", stream.Reason())
	}
	if stream, err = phone.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{}); err != nil {
		t.Fatal(err)
	}

	// Turning it off on the host ends the stream with a reason.
	cfg.RemoteDesktop = false
	if _, err := host.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	for range stream.Frames() {
	}
	if !strings.Contains(stream.Reason(), "turned off") {
		t.Fatalf("end reason %q", stream.Reason())
	}
}

// twoAppScreen is that display with a notes app on the left half and a mail app, in front, on the right one.
type twoAppScreen struct {
	*fakeScreen
	mu    sync.Mutex
	front remotedesktop.App
}

var (
	notesApp = remotedesktop.App{PID: 1, Name: "Notes", BundleID: "com.apple.Notes"}
	mailApp  = remotedesktop.App{PID: 2, Name: "Mail", BundleID: "com.apple.mail"}
	kajiApp  = remotedesktop.App{PID: 3, Name: "Kaji", BundleID: "dev.yldm.kaji"}
)

func (*twoAppScreen) Apps() []remotedesktop.App { return []remotedesktop.App{mailApp, notesApp} }
func (s *twoAppScreen) FrontApp() (remotedesktop.App, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.front, true
}
func (*twoAppScreen) AppAt(x, _ int) (remotedesktop.App, bool) {
	if x < 100 {
		return notesApp, true
	}
	return mailApp, true
}
func (s *twoAppScreen) Activate(app remotedesktop.App) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.front = app
}
func (*twoAppScreen) Controls(remotedesktop.App, bool, func(*remotedesktop.Control) bool, int, time.Time) ([]remotedesktop.Control, bool, error) {
	return nil, false, nil
}

func TestSessionsAskForEachApp(t *testing.T) {
	screen := &twoAppScreen{fakeScreen: &fakeScreen{}, front: mailApp}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	set := func(change func(*protocol.DaemonConfig)) {
		t.Helper()
		cfg, err := cl.GetDaemonConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		change(&cfg)
		if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	set(func(c *protocol.DaemonConfig) { c.SessionComputerUse, c.ComputerUseAsks = true, true })
	connect := func() (string, *sdkmcp.ClientSession) {
		t.Helper()
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		s, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: "http://" + d.Addr() + "/mcp/sessions", HTTPClient: &http.Client{Transport: asSession(ag.ID)}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return ag.ID, s
	}
	call := func(s *sdkmcp.ClientSession, name string, args map[string]any) chan *sdkmcp.CallToolResult {
		out := make(chan *sdkmcp.CallToolResult, 1)
		go func() {
			res, err := s.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
			if err != nil {
				t.Error(err)
				res = &sdkmcp.CallToolResult{IsError: true}
			}
			out <- res
		}()
		return out
	}
	inKaji := false
	answer := func(session, app string, decision protocol.PermissionDecision) {
		t.Helper()
		for {
			snap, err := cl.GetSession(ctx, session)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.PendingPermissions) == 1 {
				p := snap.PendingPermissions[0]
				if p.App == nil || p.App.Name != app {
					t.Fatalf("asked %+v, want %s", p, app)
				}
				if inKaji {
					screen.Activate(kajiApp)
				}
				if err := cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: session, PermissionID: p.ID, Decision: decision}); err != nil {
					t.Fatal(err)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	typed := func() int {
		screen.fakeScreen.mu.Lock()
		defer screen.fakeScreen.mu.Unlock()
		return len(screen.texts)
	}

	one, tools := connect()
	res := call(tools, "computer_type", map[string]any{"text": "hi"})
	answer(one, "Mail", protocol.PermissionDeny)
	if r := <-res; !r.IsError || !strings.Contains(toolText(r), "did not let this session use Mail") || typed() != 0 {
		t.Fatalf("denied: %q", toolText(r))
	}

	// Answered in Kaji's own window, the app comes back to the front before it gets the text.
	res = call(tools, "computer_type", map[string]any{"text": "hi"})
	inKaji = true
	answer(one, "Mail", protocol.PermissionAllowOnce)
	inKaji = false
	if r := <-res; r.IsError || typed() != 1 {
		t.Fatalf("allowed: %q", toolText(r))
	}

	// A drag from one app to the other needs both, and the one just allowed is not asked for again.
	res = call(tools, "computer_drag", map[string]any{"fromX": 10, "fromY": 10, "toX": 150, "toY": 10})
	answer(one, "Notes", protocol.PermissionAllowAlways)
	if r := <-res; r.IsError {
		t.Fatalf("drag: %q", toolText(r))
	}
	st, err := cl.RemoteDesktopStatus(ctx)
	if err != nil || !st.KnowsApps || len(st.Apps) != 1 || st.Apps[0].ID != "com.apple.Notes" {
		t.Fatalf("status %+v %v", st, err)
	}
	// Saving the settings, which do not name the apps, keeps them.
	set(func(c *protocol.DaemonConfig) { c.BrowserTools = true })

	two, other := connect()
	if r := <-call(other, "computer_click", map[string]any{"x": 10, "y": 10}); r.IsError {
		t.Fatalf("an app allowed for all sessions: %q", toolText(r))
	}
	res = call(other, "computer_click", map[string]any{"x": 150, "y": 10})
	answer(two, "Mail", protocol.PermissionDeny)
	if r := <-res; !r.IsError {
		t.Fatal("another session used what one session was allowed")
	}

	if st, err = cl.ForgetComputerApp(ctx, "com.apple.notes"); err != nil || len(st.Apps) != 0 {
		t.Fatalf("after taking it back: %+v %v", st.Apps, err)
	}
	if _, err := cl.ForgetComputerApp(ctx, "com.apple.notes"); err == nil {
		t.Fatal("took back an app that is not on the list")
	}
	res = call(other, "computer_click", map[string]any{"x": 10, "y": 10})
	answer(two, "Notes", protocol.PermissionDeny)
	<-res
}

func TestForgetComputerAppRevokesSessionGrantCaseInsensitively(t *testing.T) {
	screen := &twoAppScreen{fakeScreen: &fakeScreen{}, front: mailApp}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SessionComputerUse, cfg.ComputerUseAsks = true, true
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	connect := func() (string, *sdkmcp.ClientSession) {
		t.Helper()
		ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		s, err := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &sdkmcp.StreamableClientTransport{Endpoint: "http://" + d.Addr() + "/mcp/sessions", HTTPClient: &http.Client{Transport: asSession(ag.ID)}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return ag.ID, s
	}
	call := func(s *sdkmcp.ClientSession, name string, args map[string]any) chan *sdkmcp.CallToolResult {
		out := make(chan *sdkmcp.CallToolResult, 1)
		go func() {
			res, err := s.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
			if err != nil {
				t.Error(err)
				res = &sdkmcp.CallToolResult{IsError: true}
			}
			out <- res
		}()
		return out
	}
	answer := func(session, app string, decision protocol.PermissionDecision) {
		t.Helper()
		for range 200 {
			snap, err := cl.GetSession(ctx, session)
			if err != nil {
				t.Fatal(err)
			}
			if len(snap.PendingPermissions) == 1 {
				p := snap.PendingPermissions[0]
				if p.App == nil || p.App.Name != app {
					t.Fatalf("asked %+v, want %s", p, app)
				}
				if err := cl.ResolvePermission(ctx, protocol.PermissionResponseRequest{SessionID: session, PermissionID: p.ID, Decision: decision}); err != nil {
					t.Fatal(err)
				}
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("session %s was not asked for %s", session, app)
	}

	// Session one allows Notes for this session; session two allows Notes for every session.
	one, s1 := connect()
	res := call(s1, "computer_click", map[string]any{"x": 10, "y": 10})
	answer(one, "Notes", protocol.PermissionAllowOnce)
	if r := <-res; r.IsError {
		t.Fatalf("session one allow_once failed: %q", toolText(r))
	}

	two, s2 := connect()
	res = call(s2, "computer_click", map[string]any{"x": 10, "y": 10})
	answer(two, "Notes", protocol.PermissionAllowAlways)
	if r := <-res; r.IsError {
		t.Fatalf("session two allow_always failed: %q", toolText(r))
	}

	// Forgetting Notes with different casing must revoke session one's allow_once grant too.
	if st, err := cl.ForgetComputerApp(ctx, "com.apple.notes"); err != nil || len(st.Apps) != 0 {
		t.Fatalf("forget: %+v, %v", st.Apps, err)
	}
	res = call(s1, "computer_click", map[string]any{"x": 10, "y": 10})
	answer(one, "Notes", protocol.PermissionDeny)
	if r := <-res; !r.IsError {
		t.Fatal("session one still used Notes after it was forgotten with lowercase ID")
	}
}

// asSession sends every MCP request as that session's.
type asSession string

func (id asSession) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(mcp.SessionIDHeader, string(id))
	return http.DefaultTransport.RoundTrip(r)
}

// slowScreen takes its first picture once goOn is closed.
type slowScreen struct {
	fakeScreen
	once        sync.Once
	begun, goOn chan struct{}
}

func (s *slowScreen) Capture(d protocol.RemoteDisplay) (*image.RGBA, error) {
	s.once.Do(func() { close(s.begun) })
	<-s.goOn
	return s.fakeScreen.Capture(d)
}

// The permissions of a device may change while one of its requests is still being answered.
func TestRemoteDesktopStartsWithTheCurrentPermissions(t *testing.T) {
	screen := &slowScreen{begun: make(chan struct{}), goOn: make(chan struct{})}
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: screen})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	owner := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := owner.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	setRemoteDesktop(t, owner, true)
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Permissions: protocol.AllDaemonPermissions})
	if err != nil {
		t.Fatal(err)
	}
	device := client.New(client.Options{URL: d.WSURL(), AuthToken: inv.Offer.AuthToken}, client.EventHandlers{})
	if err := device.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		_, _ = device.StartRemoteDesktop(t.Context(), protocol.RemoteDesktopStartRequest{})
	}()
	select {
	case <-screen.begun:
	case <-time.After(20 * time.Second):
		t.Fatal("the screen was not asked for a picture")
	}
	_, err = owner.UpdatePrincipal(t.Context(), protocol.UpdatePrincipalRequest{PrincipalID: device.ServerInfo().Access.PrincipalID, Permissions: []protocol.DaemonPermission{protocol.PermDaemonRead}})
	close(screen.goOn)
	if err != nil {
		t.Fatal(err)
	}
	<-answered
	remoteSessions(t, owner, 0)
}

// TestOwnerPhoneControlsRemoteDesktopOnRoutedHost verifies that an Owner-paired phone routed through
// an entry host to a cloud/Linux host can enable remote desktop and start a stream, while an Operator-paired
// phone remains blocked from daemon.manage operations.
func TestOwnerPhoneControlsRemoteDesktopOnRoutedHost(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	entry, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()

	cloudScreen := &fakeScreen{}
	cloud, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", RemoteDesktopBackend: cloudScreen})
	if err != nil {
		t.Fatal(err)
	}
	defer cloud.Close()

	entryOwner := client.New(client.Options{URL: entry.WSURL()}, client.EventHandlers{})
	if err := entryOwner.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer entryOwner.Close()

	cloudOwner := client.New(client.Options{URL: cloud.WSURL()}, client.EventHandlers{})
	if err := cloudOwner.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cloudOwner.Close()
	setRemoteDesktop(t, cloudOwner, false)

	cloudLinkInv, err := cloud.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOwner, Label: "entry-link"})
	if err != nil {
		t.Fatal(err)
	}
	added, err := entryOwner.AddHubHost(ctx, protocol.ConnectedHost{Name: "gcp-node", URL: cloud.WSURL(), AuthToken: cloudLinkInv.Offer.AuthToken})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		list, err := entryOwner.ListHubHosts(ctx)
		if err == nil && len(list) == 1 && list[0].Status == "online" && list[0].ServerID == cloud.ServerID() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cloud host did not come online: %+v (%v)", list, err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	dialRouted := func(preset protocol.AccessPreset) *client.Client {
		t.Helper()
		inv, err := entry.CreateInvitation(protocol.CreateInvitationRequest{Preset: preset, Label: string(preset) + "-phone"})
		if err != nil {
			t.Fatal(err)
		}
		phone := client.New(client.Options{URL: entry.WSURL(), AuthToken: inv.Offer.AuthToken, ClientType: protocol.ClientMobile, ClientName: string(preset) + " Phone"}, client.EventHandlers{})
		if err := phone.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = phone.Close() })
		routed := client.New(client.Options{
			ClientType: protocol.ClientMobile,
			ClientName: string(preset) + " Phone",
			Dialer: func(dctx context.Context) (relay.Transport, error) {
				return phone.OpenRoute(dctx, added.ID)
			},
		}, client.EventHandlers{})
		if err := routed.Connect(ctx); err != nil {
			t.Fatalf("routed %s connect: %v", preset, err)
		}
		t.Cleanup(func() { _ = routed.Close() })
		return routed
	}

	// An Operator phone routed to the cloud node cannot enable or start remote desktop.
	opCloud := dialRouted(protocol.PresetOperator)
	cfg, err := opCloud.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatalf("operator get config: %v", err)
	}
	cfg.RemoteDesktop = true
	if _, err := opCloud.SetDaemonConfig(ctx, cfg); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("operator enabled remote desktop: %v", err)
	}
	if _, err := opCloud.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{}); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("operator started remote desktop: %v", err)
	}

	// An Owner phone routed to the cloud node CAN enable remote desktop, start a stream, and send input.
	ownerCloud := dialRouted(protocol.PresetOwner)
	cfg, err = ownerCloud.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatalf("owner get config: %v", err)
	}
	cfg.RemoteDesktop = true
	saved, err := ownerCloud.SetDaemonConfig(ctx, cfg)
	if err != nil || !saved.RemoteDesktop {
		t.Fatalf("owner phone failed to enable remote desktop on routed host: %v (saved=%v)", err, saved.RemoteDesktop)
	}
	stream, err := ownerCloud.StartRemoteDesktop(ctx, protocol.RemoteDesktopStartRequest{MaxWidth: 100})
	if err != nil {
		t.Fatalf("owner phone failed to start remote desktop on routed host: %v", err)
	}
	defer func() { _ = stream.Stop(context.Background()) }()
	select {
	case frame, ok := <-stream.Frames():
		if !ok || frame.Header.Width != 100 {
			t.Fatalf("unexpected frame: ok=%v header=%+v", ok, frame.Header)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for routed remote desktop frame")
	}
}
