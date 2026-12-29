//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestFleetMembersAndConnectedHostsCacheIsolation(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if err := st.MergeFleetMember(protocol.FleetMember{ServerID: "s-1", Name: "alpha", JoinedAt: now.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	m1, err := st.FleetMembers()
	if err != nil || len(m1) != 1 || m1["s-1"].Name != "alpha" {
		t.Fatalf("FleetMembers first read = %+v, %v", m1, err)
	}
	// Mutating returned map must not poison the cache.
	m1["s-1"] = protocol.FleetMember{ServerID: "s-1", Name: "corrupted"}
	m1["injected"] = protocol.FleetMember{ServerID: "injected"}

	m2, err := st.FleetMembers()
	if err != nil || len(m2) != 1 || m2["s-1"].Name != "alpha" {
		t.Fatalf("FleetMembers after mutation = %+v, %v", m2, err)
	}

	// Updating via store must invalidate cache.
	if err := st.MergeFleetMember(protocol.FleetMember{ServerID: "s-2", Name: "beta", JoinedAt: now.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	m3, err := st.FleetMembers()
	if err != nil || len(m3) != 2 || m3["s-2"].Name != "beta" {
		t.Fatalf("FleetMembers after second merge = %+v, %v", m3, err)
	}

	// Connected hosts cache isolation & invalidation.
	seen := now
	if _, err := st.SaveConnectedHost(protocol.ConnectedHost{
		ID:         "h-1",
		Name:       "host-one",
		URL:        "ws://127.0.0.1:9001",
		LastSeenAt: &seen,
	}); err != nil {
		t.Fatal(err)
	}
	hosts1, err := st.ListConnectedHosts()
	if err != nil || len(hosts1) != 1 || hosts1[0].LastSeenAt == nil {
		t.Fatalf("ListConnectedHosts first = %+v, %v", hosts1, err)
	}
	*hosts1[0].LastSeenAt = seen.Add(24 * time.Hour)
	hosts1[0].Name = "mutated"

	hosts2, err := st.ListConnectedHosts()
	if err != nil || len(hosts2) != 1 || hosts2[0].Name != "host-one" || !hosts2[0].LastSeenAt.Equal(seen) {
		t.Fatalf("ListConnectedHosts after mutation = %+v, %v", hosts2, err)
	}

	if _, _, err := st.UpdateConnectedHost("h-1", func(h *protocol.ConnectedHost) bool {
		h.Name = "host-one-updated"
		return true
	}); err != nil {
		t.Fatal(err)
	}
	hosts3, err := st.ListConnectedHosts()
	if err != nil || len(hosts3) != 1 || hosts3[0].Name != "host-one-updated" {
		t.Fatalf("ListConnectedHosts after update = %+v, %v", hosts3, err)
	}

	if err := st.DeleteConnectedHost("h-1"); err != nil {
		t.Fatal(err)
	}
	hosts4, err := st.ListConnectedHosts()
	if err != nil || len(hosts4) != 0 {
		t.Fatalf("ListConnectedHosts after delete = %+v, %v", hosts4, err)
	}
}
