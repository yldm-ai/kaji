//go:build !js

package cmdutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A pairing link works once, so a second command with the same --host has to come as the device that the first one paired.
func TestAPairingLinkServesMoreThanOneCommand(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	invite := func() string {
		t.Helper()
		inv, err := d.CreateInvitation(protocol.CreateInvitationRequest{Preset: protocol.PresetViewer})
		if err != nil {
			t.Fatal(err)
		}
		return inv.Link
	}
	home := filepath.Join(t.TempDir(), "kaji")
	FlagHome = home
	t.Cleanup(func() { FlagHome = "" })
	enter := func(link string) (*client.Client, error) {
		opts, err := targetFromHost(link, "")
		if err != nil {
			t.Fatal(err)
		}
		cl, err := dialTarget(t.Context(), opts, client.EventHandlers{})
		if err == nil {
			t.Cleanup(func() { _ = cl.Close() })
		}
		return cl, err
	}
	link, other, ids := invite(), invite(), map[string]bool{}
	for i := range 3 {
		cl, err := enter(link)
		if err != nil {
			t.Fatalf("command %d: %v", i+1, err)
		}
		access := cl.ServerInfo().Access
		if protocol.PresetFor(access.Permissions) != protocol.PresetViewer {
			t.Fatalf("command %d may do %v", i+1, access.Permissions)
		}
		ids[access.PrincipalID] = true
	}
	if len(ids) != 1 {
		t.Errorf("one link made the devices %v", ids)
	}
	cl, err := enter(other)
	if err != nil {
		t.Fatal(err)
	}
	if ids[cl.ServerInfo().Access.PrincipalID] {
		t.Error("another link enters as the device of the first")
	}

	path := filepath.Join(home, pairedLinksFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("the credentials are saved with mode %v", info.Mode())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if opts, err := targetFromHost(link, "cli-token"); err != nil || opts.AuthToken != "cli-token" {
		t.Errorf("--token does not count more than the saved credential: %v", err)
	}
	if strings.Contains(string(data), protocol.InvitationTokenPrefix) {
		t.Errorf("the file holds an invitation:\n%s", data)
	}

	// A file that cannot be read costs the convenience and not the command.
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := enter(invite()); err != nil {
		t.Errorf("with a broken file: %v", err)
	}
}
