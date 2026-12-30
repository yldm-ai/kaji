package workspace

import (
	"slices"

	"github.com/nsgo-dev/nsgo/ui/commitgraph"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalSchedules(a, b []protocol.Schedule) bool {
	return slices.EqualFunc(a, b, state.EqualSchedule)
}

func equalCommitGraphCommit(a, b commitgraph.Commit) bool {
	return a.Hash == b.Hash &&
		a.Short == b.Short &&
		a.Subject == b.Subject &&
		a.More == b.More &&
		a.Avatar == b.Avatar &&
		a.Author == b.Author &&
		state.EqualTime(a.Date, b.Date) &&
		a.Head == b.Head &&
		slices.Equal(a.Parents, b.Parents) &&
		slices.Equal(a.Refs, b.Refs)
}

func equalCommitGraphCommits(a, b []commitgraph.Commit) bool {
	return slices.EqualFunc(a, b, equalCommitGraphCommit)
}
