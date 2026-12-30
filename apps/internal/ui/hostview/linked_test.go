package hostview

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/state"
)

func TestLinked(t *testing.T) {
	remotes := map[string]state.RemoteHost{
		"stale":   {ID: "stale", ServerID: "srv-stale", Hub: true, Status: state.RemoteStale},
		"dropped": {ID: "dropped", ServerID: "srv-dropped", Hub: true, Status: state.RemoteStale, Lost: time.Now()},
		"away":    {ID: "away", ServerID: "srv-away", Hub: true, Status: state.RemoteOffline},
		"paired":  {ID: "paired", ServerID: "srv-stale", Status: state.RemoteOffline},
		"lonely":  {ID: "lonely", ServerID: "srv-lonely", Status: state.RemoteOffline},
	}
	for _, tc := range []struct {
		name, id, serverID string
		want               bool
	}{
		{"a link that is up, without lists", "stale", "srv-stale", true},
		{"a link that just dropped", "dropped", "srv-dropped", false},
		{"a link that is down", "away", "srv-away", false},
		{"a paired computer that the daemon reaches", "paired", "", true},
		{"a paired computer that nobody reaches", "lonely", "", false},
		{"a saved computer that was never reached, by its serverId", "saved", "srv-stale", true},
		{"a saved computer that nobody knows", "saved", "", false},
	} {
		if got := Linked(remotes, tc.id, tc.serverID); got != tc.want {
			t.Errorf("%s: linked %v, want %v", tc.name, got, tc.want)
		}
	}
}
