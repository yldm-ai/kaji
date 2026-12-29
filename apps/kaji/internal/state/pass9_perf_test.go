//go:build !js

package state

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass9StateParity(t *testing.T) {
	// 1. ShortcutActionByID O(1) lookup parity.
	for _, want := range ShortcutActions {
		got, ok := ShortcutActionByID(want.ID)
		if !ok || got.ID != want.ID || got.Default != want.Default || got.Group != want.Group || got.Scope != want.Scope {
			t.Fatalf("ShortcutActionByID(%q) = (%+v, %v), want %+v", want.ID, got, ok, want)
		}
	}
	if _, ok := ShortcutActionByID("does.not.exist"); ok {
		t.Fatal("ShortcutActionByID returned ok for missing ID")
	}

	// 2. looksLikeIP / lanHost parity vs netip.ParseAddr across IPv4, IPv6, .local, and domain names.
	hosts := []string{
		"ws://192.168.1.20:6767/ws",
		"ws://10.0.0.5:6767/ws",
		"ws://127.0.0.1:6767/ws",
		"ws://8.8.8.8:6767/ws",
		"ws://[fe80::1]:6767/ws",
		"ws://[fd00::42]:6767/ws",
		"ws://[::1]:6767/ws",
		"ws://mac-mini.local:6767/ws",
		"wss://box.example.com:8443/ws",
		"ws://123box.example.com:6767/ws",
		"ws://999.999.999.999:6767/ws",
	}
	for _, raw := range hosts {
		got := lanHost(raw)
		_, h, ok := URLHost(raw)
		want := ""
		if ok && h != "" {
			if len(h) >= 6 && strings.EqualFold(h[len(h)-6:], ".local") {
				want = h
			} else if ip, err := netip.ParseAddr(h); err == nil && (ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
				want = h
			}
		}
		if got != want {
			t.Errorf("lanHost(%q) = %q, want %q", raw, got, want)
		}
	}

	// 3. NestWorkspaces flat fast-path keeps Depth != nil and nested/collapsed/cycle parity.
	flat := []protocol.Workspace{{ID: "w1"}, {ID: "w2"}}
	rows, depth, children := NestWorkspaces(flat, nil)
	if len(rows) != 2 || depth == nil || len(depth) != 0 || len(children) != 0 {
		t.Fatalf("flat NestWorkspaces = (%d, %v, %v)", len(rows), depth, children)
	}
	nested := []protocol.Workspace{
		{ID: "p1"},
		{ID: "c1", ParentWorkspaceID: "p1"},
		{ID: "g1", ParentWorkspaceID: "c1"},
		{ID: "c2", ParentWorkspaceID: "p1"},
		{ID: "cycA", ParentWorkspaceID: "cycB"},
		{ID: "cycB", ParentWorkspaceID: "cycA"},
	}
	rows, depth, children = NestWorkspaces(nested, func(id string) bool { return id == "c1" })
	wantIDs := []string{"p1", "c1", "c2", "cycA", "cycB"}
	gotIDs := make([]string, len(rows))
	for i, w := range rows {
		gotIDs[i] = w.ID
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("nested NestWorkspaces order = %v, want %v", gotIDs, wantIDs)
	}
	if depth["p1"] != 0 || depth["c1"] != 1 || depth["c2"] != 1 || children["p1"] != 2 || children["c1"] != 1 {
		t.Fatalf("nested depth=%v children=%v", depth, children)
	}
	// What a folded parent hides: all levels, but no pinned or archived workspace, no other project's, and no endless round in a cycle.
	hides := func(id string) []string {
		var ids []string
		for _, w := range NestedUnder(append(slices.Clone(nested), protocol.Workspace{ID: "pin", ParentWorkspaceID: "p1", Pinned: true}, protocol.Workspace{ID: "gone", ParentWorkspaceID: "p1", Archived: true}, protocol.Workspace{ID: "far", ParentWorkspaceID: "p1", ProjectID: "other"}), id) {
			ids = append(ids, w.ID)
		}
		slices.Sort(ids)
		return ids
	}
	for id, want := range map[string][]string{"p1": {"c1", "c2", "g1"}, "c1": {"g1"}, "g1": nil, "cycA": {"cycB"}, "nowhere": nil} {
		if got := hides(id); !slices.Equal(got, want) {
			t.Errorf("a folded %s hides %v, want %v", id, got, want)
		}
	}

	// 4. compareConcat & GroupResourceUsage parity.
	for _, pair := range [][4]string{
		{"ab", "c", "a", "bc"},
		{"a", "b", "a", "c"},
		{"", "xyz", "xy", "z"},
		{"alpha", "", "alpha", "1"},
	} {
		got := compareConcat(pair[0], pair[1], pair[2], pair[3])
		want := strings.Compare(pair[0]+pair[1], pair[2]+pair[3])
		if got != want {
			t.Errorf("compareConcat(%q+%q, %q+%q) = %d, want %d", pair[0], pair[1], pair[2], pair[3], got, want)
		}
	}
	projs := []protocol.Project{{ID: "p1", Name: "Alpha"}, {ID: "p2", Name: "Beta"}}
	wss := []protocol.Workspace{{ID: "w1", ProjectID: "p1", Title: "One"}, {ID: "w2", ProjectID: "p2", Title: "Two"}}
	usage := []protocol.ResourceUsage{
		{ID: "u1", WorkspaceID: "w1", Name: "proc-b", MemoryBytes: 100, CPUPercent: 10},
		{ID: "u2", WorkspaceID: "w1", Name: "proc-a", MemoryBytes: 200, CPUPercent: 5},
		{ID: "u3", WorkspaceID: "w2", Name: "proc-c", MemoryBytes: 300, CPUPercent: 50},
		{ID: "u4", WorkspaceID: "orphan", Name: "proc-x", MemoryBytes: 999, CPUPercent: 99},
	}
	for _, sortBy := range []string{ResourceSortMemory, ResourceSortCPU, ResourceSortName} {
		groups := GroupResourceUsage(usage, wss, projs, sortBy)
		if len(groups) != 3 || groups[2].Key != "" {
			t.Fatalf("sort=%s: groups=%+v, expected 3 groups with orphan last", sortBy, groups)
		}
	}

	// 5. tabsToSave archived workspace filtering & userinfo stripping.
	tabs := []BrowserTab{
		{ID: "t1", WorkspaceID: "w1", URL: "https://user:pass@example.com/path"},
		{ID: "t2", WorkspaceID: "w-arch", URL: "https://archived.example.com/"},
		{ID: "t3", WorkspaceID: "w1", URL: "file:///repo/index.html"},
	}
	saved := tabsToSave(tabs, map[string]string{"w1": "t1"}, map[string]string{"t3": "/repo"}, []protocol.Workspace{
		{ID: "w1"},
		{ID: "w-arch", Archived: true},
	})
	if len(saved) != 2 || saved[0].URL != "https://example.com/path" || !saved[0].Shown || saved[1].Folder != "/repo" {
		t.Fatalf("tabsToSave = %+v", saved)
	}

	// 6. BuildControlArchive empty fast-path & sorted ordering.
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	if got := BuildControlArchive(nil, "srv-1", []protocol.Workspace{{ID: "w1"}}, []protocol.SessionSnapshot{{ID: "s1", WorkspaceID: "w1"}}, nil); got != nil {
		t.Fatalf("empty BuildControlArchive = %+v, want nil", got)
	}
	archRows := BuildControlArchive([]protocol.TaskRecord{
		{ID: "r1", ServerID: "srv-1", SessionID: "s-old", WorkspaceID: "w1", Status: protocol.TaskArchived, UpdatedAt: now.Add(-time.Hour)},
		{ID: "r2", ServerID: "srv-1", SessionID: "s-new", WorkspaceID: "w1", Status: protocol.TaskArchived, UpdatedAt: now},
	}, "srv-1", []protocol.Workspace{{ID: "w1", ProjectID: "p1"}}, nil, nil)
	if len(archRows) != 2 || archRows[0].Session.ID != "s-new" || archRows[1].Session.ID != "s-old" {
		t.Fatalf("BuildControlArchive order = %+v", archRows)
	}

	// 7. mergeSessions composite key and deterministic order.
	merged := mergeSessions([]sessionSource{
		{serverID: "srv-a", name: "Alpha", sessions: []protocol.SessionSnapshot{
			{ID: "s1", Title: "One", UpdatedAt: now},
			{ID: "s2", Title: "Two", UpdatedAt: now.Add(time.Minute)},
		}},
		{serverID: "srv-b", name: "Beta", sessions: []protocol.SessionSnapshot{
			{ID: "s1", Title: "SameID", UpdatedAt: now},
		}},
	})
	if len(merged) != 3 || merged[0].ID != "s2" || merged[1].ServerID != "srv-a" || merged[2].ServerID != "srv-b" {
		t.Fatalf("mergeSessions = %+v", merged)
	}

	// 8. PaneTool parity.
	for _, k := range []PaneKind{PaneChat, PaneDesign, PaneDiff, PaneGit, PaneEditor, PaneTerminal, PaneBrowser, PaneScripts, PaneRepository, PaneDeploy, PaneCanvas, PaneKind("custom")} {
		if got, want := PaneTool(k), "pane."+string(k); got != want {
			t.Errorf("PaneTool(%q) = %q, want %q", k, got, want)
		}
	}
}
