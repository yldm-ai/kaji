//go:build !js && !ios && !android

package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// cloudHost is a cloud node whose keys are in dir.
func cloudHost(t *testing.T, dir, id string) protocol.ConnectedHost {
	t.Helper()
	keys := filepath.Join(dir, id)
	if err := os.MkdirAll(keys, 0o700); err != nil {
		t.Fatal(err)
	}
	target := sshtunnel.Target{Host: "kaji@192.0.2.1", IdentityFile: filepath.Join(keys, "id_ed25519"), KnownHostsFile: filepath.Join(keys, "known_hosts")}
	for path, text := range map[string]string{target.IdentityFile: "key of " + id, target.KnownHostsFile: "host key of " + id} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return protocol.ConnectedHost{ID: "cloud-" + id, Name: "gcp-" + id, URL: target.URI()}
}

func TestCloudNodesComeFromTheControlComputer(t *testing.T) {
	there, here := t.TempDir(), t.TempDir()
	control := protocol.ConnectedHost{ID: "host-1", Name: "studio", ServerID: "s-control", URL: "ssh://me@studio"}
	other := protocol.ConnectedHost{ID: "host-2", Name: "laptop", ServerID: "s-laptop", URL: "ssh://me@laptop"}
	// This daemon paid for the nodes once and still has one that is gone since.
	hosts := []protocol.ConnectedHost{control, cloudHost(t, t.TempDir(), "gone"), other}
	nodes := []protocol.ConnectedHost{cloudHost(t, there, "a"), cloudHost(t, there, "b")}
	var asked int
	var askErr error
	answer := func() []byte {
		// Its other hosts and a node without keys are no cloud nodes to roll to.
		data, err := json.Marshal(ExportCloudNodes(append([]protocol.ConnectedHost{other, {ID: "cloud-new", URL: "ssh://kaji@192.0.2.9?identityFile=/none/k&knownHostsFile=/none/h"}}, nodes...)))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var out []byte
	c := &CloudNodes{Dir: here, Log: t.Logf, ask: func(_ context.Context, target sshtunnel.Target, args ...string) ([]byte, error) {
		asked++
		if target.Host != "me@studio" || !slices.Equal(args, []string{"rollout", "cloud-nodes"}) {
			t.Errorf("asked %s for %v", target.Host, args)
		}
		return out, askErr
	}}
	ids := func(hosts []protocol.ConnectedHost) (ids []string) {
		for _, h := range hosts {
			ids = append(ids, h.ID)
		}
		return ids
	}
	want := func(what, self, controlID string, ids_ ...string) []protocol.ConnectedHost {
		t.Helper()
		got := c.Merge(t.Context(), hosts, self, controlID)
		if !slices.Equal(ids(got), ids_) {
			t.Fatalf("%s: %v, want %v", what, ids(got), ids_)
		}
		return got
	}

	want("the control computer itself", "s-control", "s-control", "host-1", "cloud-gone", "host-2")
	want("a control computer that nobody named", "s-1", "", "host-1", "cloud-gone", "host-2")
	want("one without SSH", "s-1", "s-elsewhere", "host-1", "cloud-gone", "host-2")
	if asked != 0 {
		t.Fatalf("asked %d times", asked)
	}
	askErr = errors.New("unknown command")
	want("an older control computer", "s-1", "s-control", "host-1", "cloud-gone", "host-2")

	out, askErr = answer(), nil
	got := want("its nodes", "s-1", "s-control", "host-1", "host-2", "cloud-a", "cloud-b")
	target, err := sshtunnel.ParseURI(got[2].URL)
	if err != nil || target.Host != "kaji@192.0.2.1" || got[2].Name != "gcp-a" {
		t.Fatalf("%+v, %v", got[2], err)
	}
	for path, text := range map[string]string{target.IdentityFile: "key of a", target.KnownHostsFile: "host key of a"} {
		data, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if rel, relErr := filepath.Rel(here, path); err != nil || statErr != nil || relErr != nil || !filepath.IsLocal(rel) || string(data) != text || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %q, %v, %v", path, data, err, info)
		}
	}

	// While it is off, the last nodes are the ones.
	askErr = errors.New("out of reach")
	want("the control computer is off", "s-1", "s-control", "host-1", "host-2", "cloud-a", "cloud-b")

	// A node that is gone takes its keys along, and the last one leaves none.
	nodes, askErr = nodes[1:], nil
	out = answer()
	want("one node is gone", "s-1", "s-control", "host-1", "host-2", "cloud-b")
	if _, err := os.Stat(target.IdentityFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the key of a node that is gone: %v", err)
	}
	nodes = nil
	out = answer()
	want("no nodes", "s-1", "s-control", "host-1", "host-2")

	for _, bad := range []string{"", "{}", "null", `[{"id":"cloud-../../x"}]`, `[{"id":"host-1"}]`, `[{"id":"cloud-"}]`} {
		out = []byte(bad)
		want(fmt.Sprintf("the answer %q", bad), "s-1", "s-control", "host-1", "host-2")
	}
}
