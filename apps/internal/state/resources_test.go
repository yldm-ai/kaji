package state

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPressureDismissal(t *testing.T) {
	loc := time.FixedZone("UTC+9", 9*3600)
	now := time.Date(2026, 12, 3, 22, 30, 0, 0, loc)
	episode := &protocol.HostPressure{Kind: protocol.PressureMemory, Since: now.Add(-time.Minute)}

	clear := NewPressureDismissal(episode, PressureHideUntilClear, now)
	if !PressureDismissed(clear, episode, now.Add(48*time.Hour)) {
		t.Fatal("until-clear hides the episode for as long as it lasts")
	}
	next := &protocol.HostPressure{Kind: protocol.PressureMemory, Since: now.Add(time.Hour)}
	if PressureDismissed(clear, next, now.Add(2*time.Hour)) {
		t.Fatal("a new episode shows the notice again")
	}
	other := &protocol.HostPressure{Kind: protocol.PressureDisk, Since: episode.Since}
	if PressureDismissed(clear, other, now) {
		t.Fatal("a different problem shows the notice again")
	}

	hour := NewPressureDismissal(episode, PressureHideHour, now)
	if !PressureDismissed(hour, episode, now.Add(59*time.Minute)) || PressureDismissed(hour, episode, now.Add(time.Hour)) {
		t.Fatal("an hour's dismissal ends after an hour")
	}
	// A timed mute stays active even when the daemon reports a fresh episode or a different resource kind.
	if !PressureDismissed(hour, next, now.Add(30*time.Minute)) || !PressureDismissed(hour, other, now.Add(30*time.Minute)) {
		t.Fatal("a timed mute must not pop back up on a new episode or kind before it expires")
	}

	// Sticky dismiss stays dismissed across new episodes, different resource kinds, and restarts.
	dismiss := NewPressureDismissal(episode, PressureHideDismiss, now)
	if !dismiss.Stay || !PressureDismissed(dismiss, episode, now.Add(72*time.Hour)) || !PressureDismissed(dismiss, next, now.Add(72*time.Hour)) || !PressureDismissed(dismiss, other, now.Add(72*time.Hour)) {
		t.Fatal("dismiss must stay dismissed across subsequent episodes and resource kinds")
	}
	if !HostLoadDismissed(dismiss, nil, now.Add(72*time.Hour)) {
		t.Fatal("sticky dismiss must keep host warnings hidden even without an active HostPressure episode")
	}
	bDismiss, err := json.Marshal(dismiss)
	if err != nil {
		t.Fatal(err)
	}
	var restoredDismiss PressureDismissal
	if err := json.Unmarshal(bDismiss, &restoredDismiss); err != nil || !PressureDismissed(restoredDismiss, next, now.Add(72*time.Hour)) {
		t.Fatalf("restored sticky dismissal %+v no longer stays dismissed: %v", restoredDismiss, err)
	}

	tomorrow := NewPressureDismissal(episode, PressureHideTomorrow, now)
	if want := time.Date(2026, 12, 4, 0, 0, 0, 0, loc); !tomorrow.Until.Equal(want) {
		t.Fatalf("tomorrow = %v, want the next local midnight %v", tomorrow.Until, want)
	}

	// The dismissal is persisted as JSON; the episode start must still match after the round trip.
	b, err := json.Marshal(hour)
	if err != nil {
		t.Fatal(err)
	}
	var restored PressureDismissal
	if err := json.Unmarshal(b, &restored); err != nil || !PressureDismissed(restored, episode, now) {
		t.Fatalf("restored dismissal %+v no longer matches: %v", restored, err)
	}
	if PressureDismissed(PressureDismissal{}, nil, now) {
		t.Fatal("no pressure is never dismissed")
	}
}

func TestPerHostDismissalStaysDismissed(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	})
	t0 := time.Now().Add(-time.Minute)
	app.Post(func() {
		s.ActiveHostID.Set("studio")
		s.Resources.Pressure.Set(&protocol.HostPressure{Kind: protocol.PressureCPU, Since: t0})
	})
	app.Settle()

	if core.Untracked(s.Scope, s.Resources.Notice) == nil {
		t.Fatal("expected active notice before dismissal")
	}
	if core.Untracked(s.Scope, func() bool { return s.Resources.HostDismissed("studio") }) {
		t.Fatal("studio should not be dismissed yet")
	}

	// Dismissing studio hides it and leaves other hosts untouched.
	app.Post(func() { s.Resources.DismissHost("studio", PressureHideDismiss) })
	app.Settle()
	if core.Untracked(s.Scope, s.Resources.Notice) != nil {
		t.Fatal("notice still shown after dismissing studio")
	}
	if !core.Untracked(s.Scope, func() bool { return s.Resources.HostDismissed("studio") }) {
		t.Fatal("studio should be dismissed")
	}
	if core.Untracked(s.Scope, func() bool { return s.Resources.HostDismissed("build") }) {
		t.Fatal("dismissing studio must not dismiss build")
	}

	// A new pressure episode (different Since) or different resource kind must NOT pop studio back up.
	app.Post(func() {
		s.Resources.Pressure.Set(&protocol.HostPressure{Kind: protocol.PressureMemory, Since: t0.Add(2 * time.Minute)})
	})
	app.Settle()
	if core.Untracked(s.Scope, s.Resources.Notice) != nil || !core.Untracked(s.Scope, func() bool { return s.Resources.HostDismissed("studio") }) {
		t.Fatal("dismissed host warning popped back up on a new pressure event")
	}

	// Dismissing a linked host works without any active HostPressure on it.
	app.Post(func() { s.Resources.DismissHost("build", PressureHideDismiss) })
	app.Settle()
	if !core.Untracked(s.Scope, func() bool { return s.Resources.HostDismissed("build") }) {
		t.Fatal("build should stay dismissed")
	}

	// Re-enabling warnings clears saved dismissals.
	app.Post(func() { s.Resources.ClearHostDismissals() })
	app.Settle()
	if core.Untracked(s.Scope, s.Resources.Notice) == nil {
		t.Fatal("expected notice to return after clearing dismissals")
	}
}

// What the user hides is the warning of one computer. Another one still warns once it is the current one.
func TestDismissalStaysWithItsComputer(t *testing.T) {
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{SkipFirstRun: true})
		return core.View{}
	})
	since := time.Now().Add(-time.Minute)
	warns := func(host string) (notice, dismissed bool) {
		app.Post(func() {
			s.ActiveHostID.Set(host)
			s.Resources.Pressure.Set(&protocol.HostPressure{Kind: protocol.PressureCPU, Since: since})
		})
		app.Settle()
		return core.Untracked(s.Scope, s.Resources.Notice) != nil, core.Untracked(s.Scope, func() bool { return s.Resources.HostDismissed(host) })
	}
	for _, span := range []string{PressureHideDismiss, PressureHideTomorrow, PressureHideUntilClear} {
		app.Post(s.Resources.ClearHostDismissals)
		if notice, dismissed := warns("studio"); !notice || dismissed {
			t.Fatalf("%s: studio before: notice %v, dismissed %v", span, notice, dismissed)
		}
		app.Post(func() { s.Resources.DismissNotice(span) })
		if notice, dismissed := warns("studio"); notice || !dismissed {
			t.Errorf("%s: studio after: notice %v, dismissed %v", span, notice, dismissed)
		}
		if notice, dismissed := warns("build"); !notice || dismissed {
			t.Errorf("%s: build, which nobody hid: notice %v, dismissed %v", span, notice, dismissed)
		}
		if notice, dismissed := warns("studio"); notice || !dismissed {
			t.Errorf("%s: back on studio: notice %v, dismissed %v", span, notice, dismissed)
		}
	}
}

func TestGroupResourceUsage(t *testing.T) {
	projects := []protocol.Project{{ID: "p1", Name: "acme-shop"}}
	workspaces := []protocol.Workspace{
		{ID: "ws-a", ProjectID: "p1", Title: "checkout"},
		{ID: "ws-b", ProjectID: "p1", Title: "search"},
	}
	usage := []protocol.ResourceUsage{
		{Kind: protocol.ResourceKindTerminal, ID: "t1", Name: "zsh", WorkspaceID: "ws-a", MemoryBytes: 10, CPUPercent: 90},
		{Kind: protocol.ResourceKindSession, ID: "a1", Name: "Fix cart", WorkspaceID: "ws-a", MemoryBytes: 300, CPUPercent: 5},
		{Kind: protocol.ResourceKindScript, ID: "web", Name: "web", WorkspaceID: "ws-b", MemoryBytes: 500, CPUPercent: 1},
		{Kind: protocol.ResourceKindSession, ID: "a2", Name: "Orphan", WorkspaceID: "gone", MemoryBytes: 900},
	}
	groups := GroupResourceUsage(usage, workspaces, projects, ResourceSortMemory)
	if len(groups) != 3 || groups[0].Key != "ws-b" || groups[1].Key != "ws-a" || groups[2].Key != "" {
		t.Fatalf("groups by memory = %+v, want search, checkout, then rows without a workspace", groups)
	}
	if g := groups[1]; g.Project != "acme-shop" || g.Title != "checkout" || g.Memory != 310 || g.Usage[0].ID != "a1" {
		t.Fatalf("checkout group = %+v", g)
	}
	byCPU := GroupResourceUsage(usage, workspaces, projects, ResourceSortCPU)
	if byCPU[0].Key != "ws-a" || byCPU[0].Usage[0].ID != "t1" {
		t.Fatalf("groups by CPU = %+v, want the busy terminal first", byCPU)
	}
	byName := GroupResourceUsage(usage, workspaces, projects, ResourceSortName)
	if byName[0].Title != "checkout" || byName[0].Usage[0].Name != "Fix cart" || byName[2].Key != "" {
		t.Fatalf("groups by name = %+v", byName)
	}
}

func TestFormatBytes(t *testing.T) {
	cases := map[uint64]string{
		512:               "512 B",
		1536:              "1.5 KB",
		300 << 20:         "300 MB",
		5*(1<<30) + 1<<29: "5.5 GB",
		2 << 40:           "2.0 TB",
	}
	for n, want := range cases {
		if got := FormatBytes(n); got != want {
			t.Errorf("FormatBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestCompareConcatAgreesWithTheJoinedNames(t *testing.T) {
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
}

func TestResourceGroupsPutProcessesWithoutAProjectLast(t *testing.T) {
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
}
