//go:build !js

package screens

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAWaitingRolloutNamesItsReasonInTheUsersLanguage(t *testing.T) {
	var scope *core.Scope
	r := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		return core.View{}
	}, nsgotest.Environment(core.Environment{Locale: "ja", Idiom: core.IdiomDesktop}))
	r.Settle()
	words := locales.In("ja")
	for _, c := range []struct {
		name string
		busy *protocol.DaemonBusy
		want string
	}{
		{"work of the daemon", &protocol.DaemonBusy{RunningTurns: 2, RunningSchedules: 1}, words.DaemonBusyTurns(2) + words.DaemonBusySeparator() + words.DaemonBusySchedules(1)},
		{"an older daemon", nil, "busy: 2 running session turns"},
		{"work of a later daemon", &protocol.DaemonBusy{Busy: true}, "busy: 2 running session turns"},
	} {
		got := clusterRolloutText(scope, &protocol.DaemonRollout{To: "0.2.0.0", State: protocol.RolloutWaiting, Error: "busy: 2 running session turns", Busy: c.busy})
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q in it", c.name, got, c.want)
		}
	}
}
