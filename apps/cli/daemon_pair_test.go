//go:build !js

package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonPairDefaultsToOwnerAndSupportsPresetFlag(t *testing.T) {
	d := startCLIDaemonWith(t, server.Options{})
	runPair := func(args ...string) protocol.PairingOffer {
		t.Helper()
		cmdutil.FlagFormat, cmdutil.FlagJSONOut = cmdutil.FormatJSON, true
		t.Cleanup(func() { cmdutil.FlagFormat, cmdutil.FlagJSONOut = cmdutil.FormatTable, false })
		out, err := runCLI(t, append([]string{"--host", d.Addr(), "--json", "daemon", "pair"}, args...)...)
		if err != nil {
			t.Fatalf("daemon pair %v: %v (output: %s)", args, err, out)
		}
		var payload struct {
			Offer protocol.PairingOffer `json:"offer"`
			URL   string                `json:"url"`
		}
		if err := json.Unmarshal([]byte(out), &payload); err != nil {
			t.Fatalf("decode pair output %q: %v", out, err)
		}
		if payload.Offer.AuthToken == "" || payload.URL == "" {
			t.Fatalf("missing token or url in %+v", payload)
		}
		return payload.Offer
	}

	redeem := func(token string) *client.Client {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cl := client.New(client.Options{URL: d.WSURL(), AuthToken: token, ClientType: protocol.ClientMobile}, client.EventHandlers{})
		if err := cl.Connect(ctx); err != nil {
			t.Fatalf("redeem invitation: %v", err)
		}
		t.Cleanup(func() { _ = cl.Close() })
		return cl
	}

	// Default `kaji daemon pair` grants Owner access so the paired phone/desktop can manage remote desktop and simulators.
	ownerOffer := runPair()
	ownerClient := redeem(ownerOffer.AuthToken)
	if got := protocol.PresetFor(ownerClient.ServerInfo().Access.Permissions); got != protocol.PresetOwner {
		t.Fatalf("default daemon pair preset = %q, want %q", got, protocol.PresetOwner)
	}
	if !ownerClient.ServerInfo().Access.Allows(protocol.PermDaemonManage) {
		t.Fatal("default paired owner device lacks daemon.manage")
	}

	// What the link gives stands beside it.
	for _, c := range []struct {
		args []string
		want string
	}{{nil, "gets owner access: full control"}, {[]string{"--preset", "operator"}, "gets operator access"}, {[]string{"--preset", "viewer"}, "gets viewer access"}} {
		cmdutil.FlagFormat, cmdutil.FlagJSONOut = cmdutil.FormatTable, false
		out, err := runCLI(t, append([]string{"--host", d.Addr(), "daemon", "pair"}, c.args...)...)
		if err != nil || !strings.Contains(out, c.want) {
			t.Errorf("daemon pair %v does not say %q: %v\n%s", c.args, c.want, err, out)
		}
	}

	// Explicit `--preset operator` still issues an Operator invitation.
	opOffer := runPair("--preset", "operator")
	opClient := redeem(opOffer.AuthToken)
	if got := protocol.PresetFor(opClient.ServerInfo().Access.Permissions); got != protocol.PresetOperator {
		t.Fatalf("--preset operator gave %q, want %q", got, protocol.PresetOperator)
	}
	if opClient.ServerInfo().Access.Allows(protocol.PermDaemonManage) {
		t.Fatal("operator device must not hold daemon.manage")
	}
}
