package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
	"testing"
)

func TestArenaKeepsSeparateCompetitions(t *testing.T) {
	g := ArenaGroups([]protocol.Workspace{{ID: "scratch"}, {ArenaGroupID: "b"}, {ArenaGroupID: "a"}, {ArenaGroupID: "b"}, {ArenaGroupID: "a", Archived: true}})
	if len(g) != 2 || g[0].GroupID != "b" || len(g[0].Lanes) != 2 || len(g[1].Lanes) != 1 {
		t.Fatal(g)
	}
}

func TestArenaReportsUnknownAndUncommittedCheckouts(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{})
	cx.Untrack(func() {
		unknown := locales.CleanupKeepGitUnknown(cx)
		for _, tc := range []struct {
			status *protocol.CheckoutStatus
			want   string
		}{
			{nil, unknown},
			{&protocol.CheckoutStatus{}, unknown},
			{&protocol.CheckoutStatus{GitMissing: true, IsGitRepo: true}, unknown},
			{&protocol.CheckoutStatus{IsGitRepo: true, Dirty: true, Untracked: 1}, locales.ShellUncommitted(cx)},
			{&protocol.CheckoutStatus{IsGitRepo: true, Dirty: true, Additions: 2}, "+2 -0"},
			{&protocol.CheckoutStatus{IsGitRepo: true}, locales.CleanupGitClean(cx)},
		} {
			if got := arenaDiffSummary(cx, tc.status); got != tc.want {
				t.Errorf("%+v shows %q, want %q", tc.status, got, tc.want)
			}
		}
	})
}
