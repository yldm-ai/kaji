//go:build !js

package phone

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MobileSessionActivity covers the phone's rows of workspaces at work: each says what its session does, and changes with it.
func MobileSessionActivity(t *testing.T) {
	app, st := startSpaces(t, "Mac Studio", nil)
	fixture.SetActivities(app, st, time.Now, map[string]protocol.ActivityKind{"search": protocol.ActivityTesting, "search-ui": protocol.ActivityWriting, "invoice": protocol.ActivityBuilding, "main": protocol.ActivityWaiting})
	for id, says := range map[string]string{"search": "Running tests", "search-ui": "Writing code", "invoice": "Compiling", "main": "Waiting"} {
		app.WaitFor("id:ws-row-"+id+" >> text:"+says, 3*time.Second)
	}
	app.Screenshot("session-activity/phone")
	fixture.SetActivities(app, st, time.Now, map[string]protocol.ActivityKind{"search": ""})
	app.WaitFor("id:ws-row-search >> text:Working", 3*time.Second)
	// One that nothing comes from any more does not look like one that works.
	fixture.SetActivities(app, st, time.Now, map[string]protocol.ActivityKind{"search": protocol.ActivityQuiet})
	app.WaitFor("id:ws-row-search >> text:Gone quiet", 3*time.Second)
	app.Screenshot("session-activity/phone-quiet")
}
