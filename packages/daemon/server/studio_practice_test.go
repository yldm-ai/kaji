//go:build !js

package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPracticeHome(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "keep"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, opts := range []Options{
		{HomeDir: home, ListenAddr: "127.0.0.1:0", StudioPractice: true},
		{HomeDir: t.TempDir(), ListenAddr: "0.0.0.0:0", StudioPractice: true},
		{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", StudioPractice: true, Providers: []providers.Provider{providers.NewMockProvider()}},
	} {
		if d, err := Start(opts); err == nil {
			d.Close()
			t.Fatal("accepted unsafe practice configuration")
		}
		if _, err := os.Stat(filepath.Join(opts.HomeDir, "kaji.db")); !os.IsNotExist(err) {
			t.Fatal("touched data before validation")
		}
	}
}

func TestPracticeOpening(t *testing.T) {
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", StudioPractice: true}
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	if got := d.cfgMgr.Config().DefaultProvider; got != "demo" {
		t.Errorf("a board without an agent would start %q, which this daemon does not have", got)
	}
	// The rehearsal is held in the language of the app that opens the office.
	dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientMobile, ClientName: "Phone", Language: func() string { return "ja" }}, client.EventHandlers{})
	waitFor(t, 60*time.Second, "daily rehearsal", func() bool {
		op, err := d.bots.StudioOperations()
		if err != nil {
			t.Fatal(err)
		}
		if len(op.Knowledge) != len(protocol.StudioCycle) {
			return false
		}
		if len(op.Minutes) != 0 || op.Ledger.Total.Turns != 3*len(protocol.StudioCycle)-1 || op.Limits.DailyTurns != 40 {
			t.Fatalf("unexpected opening totals %+v", op.Ledger.Total)
		}
		return true
	})
	check := func() {
		bots, err := d.bots.ListBots()
		if err != nil || len(bots) != len(protocol.StudioCycle) {
			t.Fatalf("bots: %d %v", len(bots), err)
		}
		for _, b := range bots {
			if b.Provider != "demo" || b.LookAroundEnabled || b.MemoryUpkeep != protocol.BotMemoryUpkeepOff {
				t.Fatal("non-practice bot")
			}
		}
		for _, u := range d.usage.Snapshot(t.Context(), true) {
			if u.Provider != "demo" {
				t.Fatalf("the rehearsal reads the usage of %s", u.Provider)
			}
		}
		staff, err := d.bots.StudioStaff()
		if err != nil || len(staff) != 2*len(protocol.StudioCycle) {
			t.Fatalf("staff: %d %v", len(staff), err)
		}
		list, err := d.bots.ListItems(protocol.BotItemListRequest{IncludeClosed: true})
		if err != nil || len(list) != len(protocol.StudioCycle) {
			t.Fatalf("orders: %d %v", len(list), err)
		}
		for _, it := range list {
			if it.Status != protocol.BotItemClosed || it.Studio.Provider != "demo" || it.Studio.ProjectID != "" || it.WorkspaceID == "" || it.Studio.Language != "ja" {
				t.Fatal("unexpected project scope")
			}
		}
		if _, ok := d.providers().Get("codex"); ok {
			t.Fatal("paid adapter available")
		}
		if _, ok := d.providers().Get("demo"); !ok {
			t.Fatal("missing practice provider")
		}
	}
	check()
	d.providers().Unregister("demo")
	check()
	d.replaceProviders()
	check()
	d.Close()
	d = nil
	normal := opts
	normal.StudioPractice = false
	if wrong, e := Start(normal); e == nil {
		wrong.Close()
		t.Fatal("opened a dedicated home with normal providers")
	}
	d, err = Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	check()
}

// A practice daemon in the local network lets nobody in without an invitation.
func TestPracticeLANNeedsInvitation(t *testing.T) {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		t.Skip("no network")
	}
	ip := conn.LocalAddr().(*net.UDPAddr).IP
	conn.Close()
	if !ip.IsPrivate() {
		t.Skip("no private network address")
	}
	for _, addr := range []string{"0.0.0.0:0", "8.8.8.8:0"} {
		if d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: addr, StudioPractice: true, PracticeLAN: true}); err == nil {
			d.Close()
			t.Fatal("listened on ", addr)
		}
	}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: net.JoinHostPort(ip.String(), "0"), StudioPractice: true, PracticeLAN: true})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list := func(token string) error {
		cl := client.New(client.Options{URL: d.WSURL(), ClientID: "phone", AuthToken: token}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			return err
		}
		defer cl.Close()
		_, err := cl.ListProjects(ctx)
		return err
	}
	for _, token := range []string{"", "guess"} {
		if list(token) == nil {
			t.Fatalf("token %q was let in", token)
		}
	}
	inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Offer.DirectURL != d.WSURL() {
		t.Fatalf("the invitation leads to %s, not %s", inv.Offer.DirectURL, d.WSURL())
	}
	if err := list(inv.Offer.AuthToken); err != nil {
		t.Fatal(err)
	}
	if list(inv.Offer.AuthToken) == nil {
		t.Fatal("an invitation paired twice")
	}
}

// A practice host has only the demo agent, so a card that names no agent starts with it, also in a home that an earlier version made.
func TestPracticeCardStartsWithoutAnAgent(t *testing.T) {
	home := t.TempDir()
	opts := Options{HomeDir: home, ListenAddr: "127.0.0.1:0", StudioPractice: true}
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.cfgMgr.UpdateConfig(func(cfg *protocol.DaemonConfig) { cfg.DefaultProvider, cfg.DefaultModel = "claude", "opus" }); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Start(opts); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := dialTestClient(t, t.Context(), client.Options{URL: d.WSURL(), ClientType: protocol.ClientMobile, ClientName: "Phone"}, client.EventHandlers{})
	project := boardTestRepo(t, t.Context(), cl)
	boards, err := cl.ListBoards(t.Context(), project.ID)
	if err != nil || len(boards) != 1 {
		t.Fatalf("default board: %+v %v", boards, err)
	}
	card, err := cl.UpsertBoardCard(t.Context(), protocol.BoardCard{BoardID: boards[0].ID, Title: "Summarize readme", Prompt: "Summarize the readme"})
	if err != nil {
		t.Fatal(err)
	}
	started, err := cl.StartBoardCard(t.Context(), protocol.BoardCardStartRequest{CardID: card.ID})
	if err != nil {
		t.Fatal(err)
	}
	if s, err := cl.GetSession(t.Context(), started.SessionID); err != nil || s.Provider != "demo" {
		t.Fatalf("the card runs with %q: %v", s.Provider, err)
	}
}
