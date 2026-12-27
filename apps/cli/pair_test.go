//go:build !js

package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func extractPairingLink(t *testing.T, out string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "kaji://pair?offer=") {
			return line
		}
	}
	t.Fatalf("no kaji://pair link found in output:\n%s", out)
	return ""
}

func assertTerminalQR(t *testing.T, out string) {
	t.Helper()
	qrLines := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.ContainsAny(line, "▀▄█") {
			qrLines++
			if w := utf8.RuneCountInString(line); w > 80 {
				t.Errorf("QR line exceeds 80 columns (%d): %q", w, line)
			}
		}
	}
	if qrLines < 10 {
		t.Fatalf("expected terminal QR code (>=10 half-block lines), got %d lines in:\n%s", qrLines, out)
	}
}

func waitPairUntil(t *testing.T, timeout time.Duration, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestPairCommandsPrintTerminalQR(t *testing.T) {
	home := filepath.Join(t.TempDir(), "home")
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// Configure a non-loopback address so the pairing offer is reachable from phones.
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: config.ReadLocalCredential(home), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Addresses = []string{"192.0.2.10:6767"}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"pair"},
		{"daemon", "pair"},
		{"daemon", "invite"},
	} {
		out, err := runCLI(t, append([]string{"--host", d.Addr(), "-o", "table"}, args...)...)
		if err != nil {
			t.Fatalf("kaji %v failed: %v\n%s", args, err, out)
		}
		assertTerminalQR(t, out)
		link := extractPairingLink(t, out)
		offer, err := relay.DecodePairingURL(link)
		if err != nil {
			t.Fatalf("kaji %v produced invalid pairing link: %v", args, err)
		}
		if offer.ServerID != d.ServerID() || !strings.HasPrefix(offer.AuthToken, protocol.InvitationTokenPrefix) || offer.Addresses != "192.0.2.10:6767" {
			t.Fatalf("kaji %v unexpected offer: %+v", args, offer)
		}
		if strings.Contains(out, "Warning: this daemon only listens on loopback") {
			t.Errorf("kaji %v unexpectedly warned about loopback:\n%s", args, out)
		}
	}

	// JSON output for `kaji pair` keeps `offer` and `url` and includes fleet metadata.
	jsonOut, err := runCLI(t, "--host", d.Addr(), "--json", "pair", "--preset", "viewer", "--label", "Phone")
	if err != nil {
		t.Fatalf("kaji pair --json: %v\n%s", err, jsonOut)
	}
	var paired daemoncmd.FleetPairing
	if err := json.Unmarshal([]byte(jsonOut), &paired); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, jsonOut)
	}
	if !paired.Reachable || !paired.FleetEntry || paired.Delegated || paired.EntryID != d.ServerID() {
		t.Fatalf("unexpected fleet pairing metadata: %+v", paired)
	}
	if paired.Invitation.Label != "Phone" || protocol.PresetFor(paired.Invitation.Permissions) != protocol.PresetViewer {
		t.Fatalf("flags not applied to invitation: %+v", paired.Invitation)
	}

	// Quiet mode prints only the link.
	quietOut, err := runCLI(t, "--host", d.Addr(), "-q", "pair")
	if err != nil {
		t.Fatalf("kaji pair -q: %v", err)
	}
	if got := strings.TrimSpace(quietOut); !strings.HasPrefix(got, "kaji://pair?offer=") || strings.Contains(got, "\n") {
		t.Fatalf("unexpected quiet output: %q", quietOut)
	}

	// `kaji daemon invite --json` keeps the CreateInvitationResponse JSON shape (`link`, `offer`, `invitation`).
	invOut, err := runCLI(t, "--host", d.Addr(), "--json", "daemon", "invite", "--preset", "viewer")
	if err != nil {
		t.Fatalf("kaji daemon invite --json: %v\n%s", err, invOut)
	}
	var invRes protocol.CreateInvitationResponse
	if err := json.Unmarshal([]byte(invOut), &invRes); err != nil || !strings.HasPrefix(invRes.Link, "kaji://pair?offer=") {
		t.Fatalf("unexpected invite JSON: %+v (%v)\n%s", invRes, err, invOut)
	}
}

func TestPairAndOnboardWarnWhenLoopbackOnlyStandalone(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	home := filepath.Join(t.TempDir(), "home")
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	for _, args := range [][]string{
		{"--host", d.Addr(), "-o", "table", "pair"},
		{"--home", home, "-o", "table", "onboard"},
	} {
		out, err := runCLI(t, args...)
		if err != nil {
			t.Fatalf("kaji %v failed: %v\n%s", args, err, out)
		}
		assertTerminalQR(t, out)
		_ = extractPairingLink(t, out)
		if !strings.Contains(out, "Warning: this daemon only listens on loopback") {
			t.Errorf("kaji %v should warn about loopback-only pairing:\n%s", args, out)
		}
	}

	jsonOut, err := runCLI(t, "--host", d.Addr(), "--json", "pair")
	if err != nil {
		t.Fatalf("kaji pair --json: %v", err)
	}
	var paired daemoncmd.FleetPairing
	if err := json.Unmarshal([]byte(jsonOut), &paired); err != nil {
		t.Fatal(err)
	}
	if paired.Reachable || paired.Delegated {
		t.Fatalf("loopback standalone should report reachable=false, delegated=false: %+v", paired)
	}
}

// TestPairAndOnboardConnectPhoneToWholeFleet verifies that running `kaji pair` or `kaji onboard`
// on any computer in a fleet (including a loopback-only worker) produces a terminal QR code whose
// scanned link connects a phone to the entire fleet via the fleet entry architecture.
func TestPairAndOnboardConnectPhoneToWholeFleet(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	// Start three fleet daemons: control (phone-reachable via configured Addresses) and two loopback-only workers.
	type node struct {
		name string
		home string
		d    *server.Daemon
		cl   *client.Client
	}
	startNode := func(name string, controlCenter bool, addresses []string) *node {
		home := filepath.Join(t.TempDir(), name)
		var d *server.Daemon
		fleetOpts := &server.FleetOptions{
			SelfAddresses: func(protocol.ConnectedHost) []string { return []string{d.WSURL()} },
			ShareAddress:  func(h protocol.ConnectedHost) string { return h.URL },
		}
		if len(addresses) > 0 {
			joined := strings.Join(addresses, " ")
			fleetOpts.SelfEntry = func() string { return joined }
		}
		var err error
		d, err = server.Start(server.Options{
			HomeDir:    home,
			ListenAddr: "127.0.0.1:0",
			Fleet:      fleetOpts,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		cl := client.New(client.Options{URL: d.WSURL(), AuthToken: config.ReadLocalCredential(home), ClientType: protocol.ClientCLI}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		if controlCenter || len(addresses) > 0 {
			cfg, err := cl.GetDaemonConfig(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg.ControlCenter.Enabled = controlCenter
			cfg.Addresses = addresses
			if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
				t.Fatal(err)
			}
		}
		return &node{name: name, home: home, d: d, cl: cl}
	}

	control := startNode("control", true, []string{"192.0.2.10:6767"})
	workerA := startNode("worker-a", false, nil)
	workerB := startNode("worker-b", false, nil)

	if _, err := control.cl.ControlPromote(ctx); err != nil {
		t.Fatal(err)
	}
	for _, w := range []*node{workerA, workerB} {
		if _, err := control.cl.AddHubHost(ctx, protocol.ConnectedHost{Name: w.name, URL: w.d.WSURL()}); err != nil {
			t.Fatal(err)
		}
	}
	// Wait for the fleet mesh to converge so workerA sees both control (with EntryAddresses) and workerB online.
	waitPairUntil(t, 30*time.Second, "fleet to mesh across all three computers", func() bool {
		hosts, err := workerA.cl.ListHubHosts(ctx)
		if err != nil || len(hosts) < 2 {
			return false
		}
		var seenControl, seenB bool
		for _, h := range hosts {
			if h.ServerID == control.d.ServerID() && h.Status == "online" && h.EntryAddresses != "" && h.EntryKey != "" {
				seenControl = true
			}
			if h.ServerID == workerB.d.ServerID() && h.Status == "online" {
				seenB = true
			}
		}
		return seenControl && seenB
	})

	// Create a demo session on each worker so the phone can verify whole-fleet visibility.
	startSession := func(n *node, title string) string {
		dir := t.TempDir()
		resp, err := n.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
			Cwd:            dir,
			Title:          title,
			InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default"},
			InitialPrompt:  "hello",
		})
		if err != nil {
			t.Fatalf("%s create session: %v", n.name, err)
		}
		return resp.Session.ID
	}
	sessA := startSession(workerA, "work-on-a")
	sessB := startSession(workerB, "work-on-b")

	// 1. Run `kaji pair` on loopback-only workerA: it must delegate to reachable `control` and emit a terminal QR.
	tableOut, err := runCLI(t, "--host", workerA.d.Addr(), "-o", "table", "pair")
	if err != nil {
		t.Fatalf("kaji pair on workerA: %v\n%s", err, tableOut)
	}
	assertTerminalQR(t, tableOut)
	if !strings.Contains(tableOut, "whole fleet") {
		t.Errorf("expected whole-fleet explanation in table output:\n%s", tableOut)
	}
	link := extractPairingLink(t, tableOut)
	offer, err := relay.DecodePairingURL(link)
	if err != nil {
		t.Fatal(err)
	}
	if offer.ServerID != control.d.ServerID() {
		t.Fatalf("expected delegated offer from control (%s), got %s", control.d.ServerID(), offer.ServerID)
	}
	if offer.Addresses != "192.0.2.10:6767" {
		t.Fatalf("expected control's reachable addresses, got %q", offer.Addresses)
	}

	// Simulate a phone scanning the QR code: connect to the entry daemon (control) with the offer's invitation token.
	phone := client.New(client.Options{
		URL:        control.d.WSURL(),
		ClientType: protocol.ClientDesktop,
		ClientName: "Test Phone",
		AuthToken:  offer.AuthToken,
	}, client.EventHandlers{})
	if err := phone.Connect(ctx); err != nil {
		t.Fatalf("phone failed to redeem QR invitation: %v", err)
	}
	t.Cleanup(func() { _ = phone.Close() })

	cred := phone.ServerInfo().IssuedCredential
	if !strings.HasPrefix(cred, "kji_dev_") {
		t.Fatalf("expected issued device credential, got %q", cred)
	}

	// Phone sees the entire fleet: both workers in ListHubHosts and sessions across the whole fleet via ControlSessions.
	hosts, err := phone.ListHubHosts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var hostIDs []string
	for _, h := range hosts {
		hostIDs = append(hostIDs, h.ServerID)
	}
	if !slices.Contains(hostIDs, workerA.d.ServerID()) || !slices.Contains(hostIDs, workerB.d.ServerID()) {
		t.Fatalf("phone did not see both fleet workers in ListHubHosts: %+v", hosts)
	}
	waitPairUntil(t, 20*time.Second, "phone to list sessions from all fleet workers", func() bool {
		res, err := phone.ControlSessions(ctx, protocol.ControlSessionsRequest{Brief: true})
		if err != nil {
			return false
		}
		var ids []string
		for _, s := range res.Sessions {
			ids = append(ids, s.SessionID)
		}
		return slices.Contains(ids, sessA) && slices.Contains(ids, sessB)
	})

	// Phone can route RPCs directly to workerA and workerB through its fleet entry.
	for _, want := range []struct {
		hostID string
		sessID string
	}{
		{workerA.d.ServerID(), sessA},
		{workerB.d.ServerID(), sessB},
	} {
		var sessions []protocol.SessionSnapshot
		if err := phone.RouteCall(ctx, want.hostID, protocol.MsgFetchSessionsReq, nil, &sessions); err != nil {
			t.Fatalf("phone RouteCall to %s failed: %v", want.hostID, err)
		}
		if !slices.ContainsFunc(sessions, func(s protocol.SessionSnapshot) bool { return s.ID == want.sessID }) {
			t.Fatalf("phone did not find session %s on %s: %+v", want.sessID, want.hostID, sessions)
		}
	}

	// The phone's issued device credential syncs to the rest of the fleet (so failover works without re-pairing).
	waitPairUntil(t, 20*time.Second, "workerA to accept the phone's fleet device credential", func() bool {
		cl := client.New(client.Options{URL: workerA.d.WSURL(), ClientType: protocol.ClientDesktop, AuthToken: cred}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			return false
		}
		_ = cl.Close()
		return true
	})

	// 2. Run `kaji pair --json` on workerA and verify delegated fleet metadata.
	jsonOut, err := runCLI(t, "--host", workerA.d.Addr(), "--json", "pair")
	if err != nil {
		t.Fatalf("kaji pair --json on workerA: %v\n%s", err, jsonOut)
	}
	var paired daemoncmd.FleetPairing
	if err := json.Unmarshal([]byte(jsonOut), &paired); err != nil {
		t.Fatal(err)
	}
	if !paired.Delegated || !paired.Reachable || !paired.FleetEntry || paired.EntryID != control.d.ServerID() {
		t.Fatalf("unexpected delegated pairing JSON: %+v", paired)
	}
	if len(paired.FleetHosts) < 3 {
		t.Fatalf("expected all 3 fleet hosts in JSON, got %v", paired.FleetHosts)
	}

	// 3. Run `kaji onboard` on workerA's home: it must also print a terminal QR delegated to the reachable fleet entry.
	onboardOut, err := runCLI(t, "--home", workerA.home, "-o", "table", "onboard")
	if err != nil {
		t.Fatalf("kaji onboard on workerA: %v\n%s", err, onboardOut)
	}
	assertTerminalQR(t, onboardOut)
	if !strings.Contains(onboardOut, "whole fleet") {
		t.Errorf("expected whole-fleet explanation in onboard output:\n%s", onboardOut)
	}
	onboardOffer, err := relay.DecodePairingURL(extractPairingLink(t, onboardOut))
	if err != nil {
		t.Fatal(err)
	}
	if onboardOffer.ServerID != control.d.ServerID() {
		t.Fatalf("onboard on loopback workerA should delegate to control (%s), got %s", control.d.ServerID(), onboardOffer.ServerID)
	}

	// 4. Run `kaji pair` directly on reachable `control`: no delegation, shows whole fleet and terminal QR.
	ctrlJSON, err := runCLI(t, "--host", control.d.Addr(), "--json", "pair")
	if err != nil {
		t.Fatalf("kaji pair --json on control: %v\n%s", err, ctrlJSON)
	}
	var ctrlPaired daemoncmd.FleetPairing
	if err := json.Unmarshal([]byte(ctrlJSON), &ctrlPaired); err != nil {
		t.Fatal(err)
	}
	if ctrlPaired.Delegated || !ctrlPaired.Reachable || !ctrlPaired.FleetEntry || ctrlPaired.EntryID != control.d.ServerID() {
		t.Fatalf("unexpected control pairing JSON: %+v", ctrlPaired)
	}
	if len(ctrlPaired.FleetHosts) < 3 {
		t.Fatalf("expected all 3 fleet hosts on control, got %v", ctrlPaired.FleetHosts)
	}
}
