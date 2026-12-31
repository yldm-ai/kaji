//go:build !js

package spaces

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneWorkspacesAreOnTheHostsClock has a session that ended five minutes ago on hosts whose clocks are off, among the recent tasks and in the list under them.
func TestPhoneWorkspacesAreOnTheHostsClock(t *testing.T) {
	for name, ahead := range map[string]time.Duration{"ahead": 10 * time.Minute, "behind": -10 * time.Minute} {
		t.Run(name, func(t *testing.T) {
			ended := time.Now().Add(ahead - 5*time.Minute - 10*time.Second)
			spaces := []protocol.Workspace{{ID: "w", ProjectID: "kaji", Title: "Login", UpdatedAt: ended}, {ID: "v", ProjectID: "billing", Title: "Invoices", UpdatedAt: ended}}
			r := fakehost.Start(t, func(h *fakehost.Host) {
				h.Always(protocol.MsgFetchWorkspacesReq, spaces)
				h.Always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{Mode: protocol.DirectoryModeSnapshot, Projects: []protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}}, Workspaces: spaces})
			}, func(cx *core.Scope, s *state.AppState) core.Node {
				navigation.Mount(s)
				navigation.Of(s.Shell).SelectMobileTab(navigation.MobileTabSpaces)
				return core.View{Style: phone.Fill, Children: []core.Node{PhoneView(cx, s)}}
			}, fakehost.RealTime())
			r.SetClock(ahead)
			// The recent tasks show on a host with more than one project.
			r.Post(func() {
				r.State.Projects.Set([]protocol.Project{{ID: "kaji", Name: "kaji", Path: "/kaji"}, {ID: "billing", Name: "billing", Path: "/billing"}})
			})
			for _, row := range []string{"id:spaces-recent-row-local-w", "id:ws-row-w"} {
				r.WaitFor(row, 5*time.Second)
				if !r.Exists(row + ` >> text:"5m"`) {
					t.Errorf("%s does not say five minutes: %q", row, r.Find(row+` >> text:/[0-9]+m|Now/`).Text)
				}
			}
		})
	}
}
