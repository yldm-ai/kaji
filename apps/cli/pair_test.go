//go:build !js

package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
)

const unreachableWarning = "Warning: no phone can reach this link"

// printedOffer checks the QR code in out and returns the offer of the link below it.
func printedOffer(t *testing.T, out string) protocol.PairingOffer {
	t.Helper()
	rows, link := 0, ""
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\n")
		if strings.ContainsAny(line, "▀▄█") {
			rows++
			if w := utf8.RuneCountInString(line); w > 80 {
				t.Errorf("a line of the QR code is %d columns wide", w)
			}
		}
		if strings.HasPrefix(line, "kaji://pair?") {
			link = line
		}
	}
	if rows < 10 || link == "" {
		t.Fatalf("no QR code (%d rows) or no link in:\n%s", rows, out)
	}
	offer, err := relay.DecodePairingURL(link)
	if err != nil {
		t.Fatal(err)
	}
	return offer
}

func enter(t *testing.T, d *server.Daemon, token string) (*client.Client, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: token, ClientType: protocol.ClientMobile}, client.EventHandlers{})
	t.Cleanup(func() { _ = cl.Close() })
	return cl, cl.Connect(ctx)
}

func TestPairSaysWhenNoPhoneReachesTheLink(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	here := []string{"--host", d.Addr(), "-o", "table"}
	commands := map[string][]string{
		"owner access":    append(slices.Clone(here), "pair"),
		"viewer access":   append(slices.Clone(here), "daemon", "invite", "--preset", "viewer"),
		"operator access": {"--home", home, "-o", "table", "onboard"},
	}
	check := func(warned bool) {
		t.Helper()
		for access, args := range commands {
			out, err := runCLI(t, args...)
			if err != nil {
				t.Fatalf("kaji %v: %v\n%s", args, err, out)
			}
			if offer := printedOffer(t, out); offer.ServerID != d.ServerID() {
				t.Errorf("kaji %v leads to %s", args, offer.ServerID)
			}
			if strings.Contains(out, unreachableWarning) != warned || !strings.Contains(out, access) || !strings.Contains(out, "It works once, until ") {
				t.Errorf("kaji %v, warning expected: %v, access: %s\n%s", args, warned, access, out)
			}
		}
	}
	check(true)

	cl, err := enter(t, d, config.ReadLocalCredential(home))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := cl.GetDaemonConfig(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Addresses = []string{"192.0.2.10:6767"}
	if _, err := cl.SetDaemonConfig(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	check(false)

	for _, command := range [][]string{{"pair"}, {"daemon", "invite"}} {
		out, err := runCLI(t, append([]string{"--host", d.Addr(), "-q"}, command...)...)
		if err != nil || !strings.HasPrefix(out, "kaji://pair?") || strings.Count(out, "\n") != 1 {
			t.Errorf("kaji -q %v = %q, %v", command, out, err)
		}
	}
}

// A computer that listens only for itself has another one of its fleet issue the link, and the phone reaches both through that.
func TestPairLeadsThePhoneIntoTheFleet(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	start := func(entry string) (*server.Daemon, *client.Client, string) {
		home := t.TempDir()
		var d *server.Daemon
		d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Fleet: &server.FleetOptions{
			SelfAddresses: func(protocol.ConnectedHost) []string { return []string{d.WSURL()} },
			ShareAddress:  func(h protocol.ConnectedHost) string { return h.URL },
			SelfEntry:     func() string { return entry },
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		cl, err := enter(t, d, config.ReadLocalCredential(home))
		if err != nil {
			t.Fatal(err)
		}
		return d, cl, home
	}
	const entryAddress = "192.0.2.10:6767"
	entry, entryCl, _ := start(entryAddress)
	worker, workerCl, workerHome := start("")
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cfg, err := entryCl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Addresses = []string{entryAddress}
	if _, err := entryCl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	host, err := entryCl.AddHubHost(ctx, protocol.ConnectedHost{Name: "worker", URL: worker.WSURL()})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the worker knows the entry", func() bool {
		hosts, err := workerCl.ListHubHosts(ctx)
		return err == nil && slices.ContainsFunc(hosts, func(h protocol.ConnectedHost) bool {
			return h.ServerID == entry.ServerID() && h.Status == "online" && h.EntryAddresses != "" && h.EntryKey != ""
		})
	})

	for access, args := range map[string][]string{
		"owner access":    {"--host", worker.Addr(), "-o", "table", "pair"},
		"viewer access":   {"--host", worker.Addr(), "-o", "table", "daemon", "pair", "--preset", "viewer"},
		"operator access": {"--home", workerHome, "-o", "table", "onboard"},
	} {
		out, err := runCLI(t, args...)
		if err != nil {
			t.Fatalf("kaji %v: %v\n%s", args, err, out)
		}
		if offer := printedOffer(t, out); offer.ServerID != entry.ServerID() || offer.Addresses != entryAddress {
			t.Errorf("kaji %v leads to %+v, want the entry", args, offer)
		}
		for _, want := range []string{access, "listens only for itself", "the whole fleet, 2 computers: ", "worker"} {
			if !strings.Contains(out, want) {
				t.Errorf("kaji %v does not say %q:\n%s", args, want, out)
			}
		}
		if strings.Contains(out, unreachableWarning) {
			t.Errorf("kaji %v warns although the phone reaches the entry:\n%s", args, out)
		}
	}

	pair := func(args ...string) (offer protocol.PairingOffer, expires time.Time, reachable bool) {
		t.Helper()
		out, err := runCLI(t, append([]string{"--host", worker.Addr(), "--json", "pair"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		var res struct {
			Offer     protocol.PairingOffer `json:"offer"`
			ExpiresAt time.Time             `json:"expiresAt"`
			Reachable bool                  `json:"reachable"`
		}
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		return res.Offer, res.ExpiresAt, res.Reachable
	}
	offer, expires, reachable := pair("--preset", "operator")
	if left := time.Until(expires); !reachable || left <= 0 || left > 15*time.Minute {
		t.Errorf("reachable %v, expires in %v", reachable, left)
	}
	phone, err := enter(t, entry, offer.AuthToken)
	if err != nil {
		t.Fatal(err)
	}
	if got := protocol.PresetFor(phone.ServerInfo().Access.Permissions); got != protocol.PresetOperator {
		t.Errorf("the phone is %q on the entry", got)
	}
	var sessions []protocol.SessionSnapshot
	if err := phone.RouteCall(ctx, worker.ServerID(), protocol.MsgFetchSessionsReq, nil, &sessions); err != nil {
		t.Errorf("the phone does not reach the worker: %v", err)
	}
	if _, err := enter(t, entry, offer.AuthToken); err == nil {
		t.Error("the link worked twice")
	}

	// An entry that no longer passes devices on to the worker is no way to it.
	off := true
	if _, err := entryCl.UpdateHubHost(ctx, protocol.UpdateConnectedHostRequest{ID: host.ID, Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	if offer, _, reachable := pair(); offer.ServerID != worker.ServerID() || reachable {
		t.Errorf("the link leads to %s, reachable %v", offer.ServerID, reachable)
	}
	if list, err := entryCl.ListInvitations(ctx); err != nil || slices.ContainsFunc(list, func(i protocol.PairingInvitation) bool { return time.Until(i.ExpiresAt) > 15*time.Minute }) {
		t.Errorf("invitations of the entry: %+v, %v", list, err)
	}
}
