package protocol

import (
	"slices"
	"testing"
)

func TestSandboxHosts(t *testing.T) {
	host := func(id, reason string, jobs int, cpu float64) PlacementHost {
		return PlacementHost{ID: id, Reason: reason, Load: &HostLoad{SandboxJobs: jobs, CPUPercent: &cpu}}
	}
	st := PlacementStatus{Hosts: []PlacementHost{
		host("", "", 0, 0), host("host-oracle", "", 0, 0), host("cloud-busy", "", 2, 5), host("cloud-warm", "", 0, 60), host("cloud-full", PlacementNoSlot, 0, 20), host("cloud-disk", PlacementDisk, 0, 0), host("cloud-gone", PlacementOffline, 0, 0), {ID: "cloud-new"},
	}}
	// As a computer sees them that is not the control computer, and one that is a cloud node itself.
	through, self := host("kaji-through", "", 1, 0), host("", "", 0, 0)
	through.Cloud, self.Cloud = true, true
	st.Hosts = append(st.Hosts, through, self)
	var ids []string
	for _, h := range SandboxHosts(st) {
		ids = append(ids, h.ID)
	}
	if want := []string{"cloud-full", "cloud-warm", "kaji-through", "cloud-busy"}; !slices.Equal(ids, want) {
		t.Errorf("hosts = %v, want %v", ids, want)
	}
}

func TestBrainCapacity(t *testing.T) {
	const gb = 1 << 30
	for _, tc := range []struct {
		name          string
		c             PlacementConfig
		cores         int
		memory        uint64
		sessions      int
		sessionCores  float64
		sessionMemory float64
	}{
		{"builds here", PlacementConfig{}, 10, 64 * gb, 10, 1, 2},
		{"builds elsewhere", PlacementConfig{BuildsElsewhere: true}, 10, 64 * gb, 40, 0.25, 0.75},
		{"memory is the limit", PlacementConfig{BuildsElsewhere: true}, 16, 12 * gb, 16, 0.25, 0.75},
		{"a small machine", PlacementConfig{BuildsElsewhere: true}, 2, 0, 8, 0.25, 0.75},
		{"its own numbers go first", PlacementConfig{BuildsElsewhere: true, MaxSessions: 6, SessionCores: 0.5, SessionMemoryGB: 1}, 10, 64 * gb, 6, 0.5, 1},
	} {
		got := tc.c.Effective(tc.cores, tc.memory)
		if got.MaxSessions != tc.sessions || got.SessionCores != tc.sessionCores || got.SessionMemoryGB != tc.sessionMemory {
			t.Errorf("%s: %d sessions of %v cores and %v GB, want %d of %v and %v", tc.name, got.MaxSessions, got.SessionCores, got.SessionMemoryGB, tc.sessions, tc.sessionCores, tc.sessionMemory)
		}
	}
}

func TestOverflowProvider(t *testing.T) {
	for from, want := range map[string]string{"claude": EveryAPIClaudeProviderID, "codex": EveryAPICodexProviderID, "demo": "demo", EveryAPIClaudeProviderID: EveryAPIClaudeProviderID, "": ""} {
		if got := OverflowProvider(from); got != want {
			t.Errorf("OverflowProvider(%q) = %q, want %q", from, got, want)
		}
	}
}
