//go:build !js

package sessioncmd

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestWaitedFor(t *testing.T) {
	for want, w := range map[string]protocol.ControlNeedsInput{
		"under 1m":     {AgeSeconds: 59},
		"9m":           {AgeSeconds: 9*60 + 59},
		"10m (stuck)":  {AgeSeconds: 600, Stuck: true},
		"3h0m (stuck)": {AgeSeconds: 3 * 3600, Stuck: true},
	} {
		if got := waitedFor(w); got != want {
			t.Errorf("%d seconds: %q, want %q", w.AgeSeconds, got, want)
		}
	}
}

func TestHostDetailRows(t *testing.T) {
	got := hostDetailRows([]protocol.ControlDigestHost{{Name: "quiet", Details: &protocol.HostDetails{Providers: []protocol.HookProvider{{ID: "claude", Ready: true}}, Update: &protocol.AutoUpdateStatus{State: protocol.AutoUpdateCurrent}}}, {Name: "unknown"}, {Name: "alpha", Details: &protocol.HostDetails{
		ConfigError:  "bad line 3",
		Providers:    []protocol.HookProvider{{ID: "codex", Name: "Codex"}},
		Auth:         []protocol.HookAuth{{Name: "GitHub", Error: "GitHub refuses the token"}},
		Queue:        []protocol.HookPlacement{{Title: "Fix it", Reasons: []string{"beta is full", "gamma is offline"}}},
		Swarms:       []protocol.SwarmSummary{{SwarmID: "sw1", Queued: 2, Running: 1, Done: 3}},
		CloudNodes:   []protocol.CloudNode{{ID: "n1", Spec: protocol.CloudNodeSpec{Provider: "aws"}, Phase: protocol.CloudNodeFailed, Error: "no capacity"}},
		CloudBudgets: []protocol.HookCloud{{Provider: "aws", Budget: &protocol.CloudBudget{DailyUSD: 10, SpentUSD: 4.5}}},
	}}})
	want := [][]string{
		{"alpha", "config.yaml", "bad line 3"},
		{"alpha", "Codex", "cannot be used: not ready"},
		{"alpha", "GitHub", "GitHub refuses the token"},
		{"alpha", "Fix it", "waits for a host: beta is full; gamma is offline"},
		{"alpha", "swarm sw1", "2 queued, 1 running, 3 done"},
		{"alpha", "cloud node n1 at aws", "failed: no capacity"},
		{"alpha", "cloud budget of aws", "4.50 of 10.00 USD used today"},
	}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("rows = %q\nwant %q", got, want)
	}
}

func TestOfflineHostsShareAWarning(t *testing.T) {
	hosts := []protocol.TaskHost{{Name: "here", Online: true}, {Name: "old", Online: true, Error: "its task records cannot be read"}}
	for i := range 7 {
		hosts = append(hosts, protocol.TaskHost{Name: fmt.Sprintf("node-%d", i), Error: "dial: context deadline exceeded"})
	}
	var out strings.Builder
	warnTaskHosts(&out, hosts)
	want := "Records of old may be missing or out of date: its task records cannot be read\n" +
		"Records of offline hosts may be missing or out of date: node-0, node-1, node-2, node-3, node-4, 2 more (kaji host ls says why they are offline)\n"
	if out.String() != want {
		t.Errorf("got %q\nwant %q", out.String(), want)
	}
	out.Reset()
	if warnTaskHosts(&out, hosts[:1]); out.String() != "" {
		t.Errorf("a host in order is warned of: %q", out.String())
	}
}
