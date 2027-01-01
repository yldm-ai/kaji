//go:build !js

package sandboxcmd

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOrderStaysOnTheHostOfTheLastRun(t *testing.T) {
	host := func(id string, jobs int) protocol.PlacementHost {
		return protocol.PlacementHost{ID: id, Load: &protocol.HostLoad{SandboxJobs: jobs}}
	}
	for _, tc := range []struct {
		name  string
		hosts []protocol.PlacementHost
		last  string
		idle  bool
		asks  int
		want  []string
	}{
		{"no run before", []protocol.PlacementHost{host("a", 0), host("b", 1)}, "", false, 0, []string{"a", "b"}},
		{"its load is free", []protocol.PlacementHost{host("a", 0), host("b", 0)}, "b", false, 0, []string{"b", "a"}},
		{"its last command still counts in the load", []protocol.PlacementHost{host("a", 0), host("b", 1)}, "b", true, 1, []string{"b", "a"}},
		{"somebody else uses it", []protocol.PlacementHost{host("a", 0), host("b", 1)}, "b", false, 1, []string{"a", "b"}},
		{"it is gone", []protocol.PlacementHost{host("a", 1)}, "b", true, 0, []string{"a"}},
	} {
		asks := 0
		got := order(tc.hosts, tc.last, func(id string) bool {
			if asks++; id != tc.last {
				t.Errorf("%s: asked %s", tc.name, id)
			}
			return tc.idle
		})
		if !slices.Equal(got, tc.want) || asks != tc.asks {
			t.Errorf("%s: order = %v after %d questions, want %v after %d", tc.name, got, asks, tc.want, tc.asks)
		}
	}
}
