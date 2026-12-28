//go:build !js

package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

func TestPairingWithSeveralAddresses(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	d, other := startTestDaemon(t, t.TempDir()), startTestDaemon(t, t.TempDir())
	owner := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	health := func(host string) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+d.Addr()+"/health", nil)
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if health("mac.kaji.test") != http.StatusForbidden {
		t.Fatal("a name nobody entered passes the allowlist")
	}

	cfg, err := owner.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Addresses = []string{"127.0.0.1:6767"}
	if _, err := owner.SetDaemonConfig(ctx, cfg); err == nil {
		t.Fatal("an address of this computer for itself was taken")
	}
	entered := []string{"mac.kaji.test:7000", "https://kaji.kaji.test/mac"}
	cfg.Addresses = entered
	if _, err := owner.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	// A client from before the setting sends the config without it.
	if err := owner.Call(ctx, protocol.MsgDaemonConfigSetReq, map[string]any{"pluginsEnabled": true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.cfgMgr.Config().Addresses; !slices.Equal(got, entered) {
		t.Fatalf("addresses = %q", got)
	}
	// One that knows it can take the last one away.
	cfg.Addresses, cfg.DisabledSkills = nil, []string{"pdf"}
	if saved, err := owner.SetDaemonConfig(ctx, cfg); err != nil || len(saved.Addresses) != 0 || len(saved.DisabledSkills) != 1 {
		t.Fatalf("addresses %q, skills switched off %q, %v", saved.Addresses, saved.DisabledSkills, err)
	}
	if err := owner.Call(ctx, protocol.MsgDaemonConfigSetReq, map[string]any{"pluginsEnabled": true}, nil); err != nil || len(d.cfgMgr.Config().DisabledSkills) != 1 {
		t.Fatalf("a client from before the setting switched a skill on: %v", err)
	}
	cfg.Addresses, cfg.DisabledSkills = entered, nil
	if saved, err := owner.SetDaemonConfig(ctx, cfg); err != nil || len(saved.DisabledSkills) != 0 {
		t.Fatalf("skills switched off %q, %v", saved.DisabledSkills, err)
	}
	if health("mac.kaji.test:7000") != http.StatusOK || health("kaji.kaji.test") != http.StatusOK || health("evil.kaji.test") != http.StatusForbidden {
		t.Fatal("only the names the user entered may pass the allowlist")
	}
	inv, err := owner.CreateInvitation(ctx, protocol.CreateInvitationRequest{Preset: protocol.PresetOperator})
	if err != nil {
		t.Fatal(err)
	}
	offer, err := relay.DecodePairingURL(inv.Link)
	if err != nil || offer.Addresses != strings.Join(entered, " ") || offer.DirectURL != d.WSURL() {
		t.Fatalf("offer %+v, %v", offer, err)
	}
	if owner.ServerInfo().Addresses != "" {
		t.Error("a client on this computer is told how others reach it")
	}

	// Another computer has the address of the first road. It does not get the invitation, which is good for one use only.
	var roads client.Roads
	dial := func(ctx context.Context) (relay.Transport, error) {
		return roads.Dial(ctx, client.SealedRoads(other.Addr()+" "+d.Addr(), offer.DaemonPublicKey))
	}
	phone := dialTestClient(t, ctx, client.Options{URL: "ws://unused.invalid/ws", Dialer: dial, AuthToken: offer.AuthToken}, client.EventHandlers{})
	if info := phone.ServerInfo(); info.ServerID != d.ServerID() || info.IssuedCredential == "" {
		t.Fatalf("connected to %q", info.ServerID)
	}
	if _, err := phone.ListProjects(ctx); err != nil {
		t.Fatal(err)
	}
	if list, err := other.store.ListPrincipals(); err != nil || len(list) != 0 {
		t.Errorf("the other computer has %d devices, %v", len(list), err)
	}
}
