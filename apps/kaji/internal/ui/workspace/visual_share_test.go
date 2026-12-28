//go:build !js

package workspace_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const sharedVisualPage = "<p>Sales</p>"

// shareDialog opens the dialog for a visual of the chat a. shared are the pages the host shares already.
func shareDialog(t *testing.T, found protocol.SharedPagePrepared, answer func(json.RawMessage) (any, string), shared ...protocol.SharedPage) *fakehost.App {
	t.Helper()
	r := fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgFileReadReq, protocol.FileReadResponse{Content: sharedVisualPage})
		h.Always(protocol.MsgSharedPageListReq, protocol.SharedPageList{Server: "https://pages.example.com", MaxDays: 30, Pages: shared})
		h.Always(protocol.MsgSharedPagePrepareReq, found)
		h.Answer(protocol.MsgSharedPageShareReq, answer)
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		cx.Effect(func() {
			if s.ConnStatus.Get() == "connected" {
				cx.Untrack(func() {
					s.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
						info.Access = &protocol.SessionAccess{Permissions: []protocol.DaemonPermission{protocol.PermWorkspaceWrite}}
						return info
					})
				})
			}
		})
		return core.Show{When: s.SharedPages.CanShare, Then: func(cx *core.Scope) core.Node {
			s.Workspaces.Set([]protocol.Workspace{{ID: "w", Cwd: "/work"}})
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "w", Cwd: "/work"}})
			v := workspace.NewVisual(cx, s, protocol.TimelineRow{SessionID: "a", Item: protocol.TimelineItem{Type: protocol.TimelineVisual, VisualID: "v1", Title: "Sales"}})
			return core.Show{When: v.CanShare, Then: func(cx *core.Scope) core.Node {
				return workspace.VisualShareDialog(cx, v.ShareForm(cx), func() {})
			}}
		}}
	})
	r.WaitFor("id:visual-share-press", 10*time.Second)
	return r
}

func sentShare(t *testing.T, r *fakehost.App) protocol.SharedPageShareRequest {
	t.Helper()
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSharedPageShareReq)) > 0 })
	got := r.Host.Got(protocol.MsgSharedPageShareReq)
	var req protocol.SharedPageShareRequest
	if err := json.Unmarshal(got[len(got)-1], &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func publicNow(json.RawMessage) (any, string) {
	return protocol.SharedPage{ID: "new", Address: "https://pages.example.com/p/new"}, ""
}

// TestSharingAVisualSendsWhatThePersonSaw shares with a passcode, which is shown once with the address.
func TestSharingAVisualSendsWhatThePersonSaw(t *testing.T) {
	r := shareDialog(t, protocol.SharedPagePrepared{Title: "Sales", Hash: protocol.VisualHash(sharedVisualPage), WebPictures: true}, publicNow)
	r.WaitUntil(5*time.Second, func() bool { return r.Enabled("id:visual-share-press") })
	if r.Exists("id:visual-share-update") || r.Exists("id:visual-share-warning") || !r.Exists("id:visual-share-pictures") {
		t.Error("the dialog does not say what goes out")
	}
	r.Press("id:visual-share-lock")
	r.WaitFor("id:visual-share-passcode", 3*time.Second)
	r.Clear("id:visual-share-passcode")
	r.Type("id:visual-share-passcode", "short")
	r.WaitFor("id:visual-share-short", 3*time.Second)
	if r.Enabled("id:visual-share-press") {
		t.Error("a passcode of five letters is good enough")
	}
	r.Type("id:visual-share-passcode", "er is worse")
	r.Settle()
	if n := len(r.Host.Got(protocol.MsgSharedPageShareReq)); n != 0 {
		t.Fatal("something was shared before the press")
	}
	r.Press("id:visual-share-press")
	want := protocol.SharedPageShareRequest{SessionID: "a", VisualID: "v1", Hash: protocol.VisualHash(sharedVisualPage), Title: "Sales", Days: protocol.SharedPageDefaultDays, Passcode: "shorter is worse"}
	if got := sentShare(t, r); got != want {
		t.Errorf("sent %+v, want %+v", got, want)
	}
	r.WaitFor("id:visual-share-address-copy", 3*time.Second)
	r.Press("id:visual-share-address-copy")
	r.WaitUntil(3*time.Second, func() bool { return r.Clipboard == "https://pages.example.com/p/new" })
	if got := r.Find("id:visual-share-shown-passcode").Text; got != "shorter is worse" {
		t.Errorf("the passcode is shown as %q", got)
	}
}

// TestSharingASecretNeedsAnotherPress has the page hold a key.
func TestSharingASecretNeedsAnotherPress(t *testing.T) {
	r := shareDialog(t, protocol.SharedPagePrepared{Title: "Sales", Hash: protocol.VisualHash(sharedVisualPage), Secrets: []string{"API_TOKEN"}, Home: true}, publicNow)
	r.WaitFor("text:/API_TOKEN/", 5*time.Second)
	r.WaitFor("text:Make public anyway", 3*time.Second)
	r.Press("id:visual-share-press")
	if got := sentShare(t, r); !got.AllowSensitive {
		t.Error("the person's yes is not sent")
	}
}

// TestSharingAnotherPageThanTheOneShownIsRefused has the visual change on the host after the app read it.
func TestSharingAnotherPageThanTheOneShownIsRefused(t *testing.T) {
	r := shareDialog(t, protocol.SharedPagePrepared{Title: "Sales", Hash: protocol.VisualHash("<p>Salaries</p>")}, publicNow)
	r.WaitFor("id:visual-share-problem", 5*time.Second)
	if r.Enabled("id:visual-share-press") {
		t.Error("a page that the person did not see can be shared")
	}
}

// TestSharingAgainKeepsTheAddress shares a visual that is public already.
func TestSharingAgainKeepsTheAddress(t *testing.T) {
	r := shareDialog(t, protocol.SharedPagePrepared{Title: "Sales", Hash: protocol.VisualHash(sharedVisualPage)}, publicNow,
		protocol.SharedPage{ID: "other", Title: "Elsewhere", SessionID: "b", VisualID: "v9"},
		protocol.SharedPage{ID: "old", Title: "Sales of May", SessionID: "a", VisualID: "v1", ExpiresAt: time.Now().AddDate(0, 0, 3)})
	r.WaitUntil(5*time.Second, func() bool { return r.Enabled("id:visual-share-press") })
	r.Press("id:visual-share-press")
	if got := sentShare(t, r); got.Update != "old" || got.Days != 0 {
		t.Errorf("sent %+v, want the page at its address and with its time", got)
	}
}
