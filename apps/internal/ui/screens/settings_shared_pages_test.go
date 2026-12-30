//go:build !js

package screens

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/uitest/fakehost"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sharing starts the section on a host that shares list, as somebody who may do everything there.
func sharing(t *testing.T, list protocol.SharedPageList) *fakehost.App {
	t.Helper()
	owner, err := protocol.PresetPermissions(protocol.PresetOwner)
	if err != nil {
		t.Fatal(err)
	}
	return fakehost.Start(t, func(h *fakehost.Host) {
		h.Always(protocol.MsgSharedPageListReq, list)
		h.Always(protocol.MsgSharedPageServerReq, struct{}{})
		h.Always(protocol.MsgSharedPageStopReq, protocol.SharedPageStopResponse{})
	}, func(cx *core.Scope, s *state.AppState) core.Node {
		return core.Show{When: func() bool { return s.ConnStatus.Get() == "connected" }, Then: func(cx *core.Scope) core.Node {
			s.ServerInfo.Update(func(info protocol.ServerInfoPayload) protocol.ServerInfoPayload {
				info.Access = &protocol.SessionAccess{Permissions: owner}
				return info
			})
			return settingsSharedPages(cx, s)
		}}
	})
}

// TestSharedPagesAreListedAndStopped has a page of this computer, one that the server's operator took down, and one of another computer.
func TestSharedPagesAreListedAndStopped(t *testing.T) {
	until := time.Now().AddDate(0, 0, 5)
	r := sharing(t, protocol.SharedPageList{Server: "https://pages.example.com", MaxDays: 90, Pages: []protocol.SharedPage{
		{ID: "one", Address: "https://pages.example.com/p/one", Title: "Sales by month", Views: 12, Passcode: true, ExpiresAt: until},
		{ID: "two", Address: "https://pages.example.com/p/two", Title: "Old chart", Removed: true, ExpiresAt: until},
		{ID: "three", Address: "https://pages.example.com/p/three", ExpiresAt: until},
	}})
	r.WaitFor("id:shared-page-one", 5*time.Second)
	for _, want := range []string{"id:shared-page-one >> text:/12 views.*Passcode/", "id:shared-page-two >> text:Taken down by whoever runs the server", "id:shared-page-three >> text:Shared from another computer"} {
		if !r.Exists(want) {
			t.Errorf("the list lacks %s", want)
		}
	}
	if r.Exists("id:shared-page-copy-two") {
		t.Error("the address of a page that was taken down can be copied")
	}
	r.Press("id:shared-page-copy-one")
	r.WaitUntil(3*time.Second, func() bool { return r.Clipboard == "https://pages.example.com/p/one" })

	r.Press("id:shared-page-stop-one")
	r.WaitFor("id:shared-page-stop-confirm", 3*time.Second)
	if n := len(r.Host.Got(protocol.MsgSharedPageStopReq)); n != 0 {
		t.Fatal("a page is stopped before the question is answered")
	}
	r.Press("id:shared-page-stop-confirm")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSharedPageStopReq)) == 1 })
	var req protocol.SharedPageStopRequest
	if err := json.Unmarshal(r.Host.Got(protocol.MsgSharedPageStopReq)[0], &req); err != nil || req.ID != "one" {
		t.Errorf("stopped %+v, %v", req, err)
	}
}

// TestSharedPagesServerNeedsItsKey sets a server up, and changes nothing about the key while the address stays.
func TestSharedPagesServerNeedsItsKey(t *testing.T) {
	r := sharing(t, protocol.SharedPageList{})
	r.WaitFor("id:shared-pages-add", 5*time.Second)
	if r.Exists("id:shared-pages") {
		t.Error("a computer without a server lists pages")
	}
	r.Press("id:shared-pages-add")
	r.WaitFor("id:shared-pages-address", 3*time.Second)
	r.Type("id:shared-pages-address", "https://pages.example.com")
	r.Settle()
	if r.Enabled("id:shared-pages-save") {
		t.Error("a server can be saved without a key")
	}
	r.Type("id:shared-pages-key", "kjp_secret")
	r.Press("id:shared-pages-save")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSharedPageServerReq)) == 1 })
	var req protocol.SharedPageServerRequest
	if err := json.Unmarshal(r.Host.Got(protocol.MsgSharedPageServerReq)[0], &req); err != nil || req != (protocol.SharedPageServerRequest{Address: "https://pages.example.com", Key: "kjp_secret"}) {
		t.Errorf("sent %+v, %v", req, err)
	}
	r.WaitForGone("id:shared-pages-form", 3*time.Second)

	r = sharing(t, protocol.SharedPageList{Server: "https://pages.example.com"})
	r.WaitFor("id:shared-pages-edit", 5*time.Second)
	r.Press("id:shared-pages-edit")
	r.WaitFor("id:shared-pages-save", 3*time.Second)
	if !r.Enabled("id:shared-pages-save") {
		t.Error("the address the computer has needs its key again")
	}
	r.Clear("id:shared-pages-address")
	r.Type("id:shared-pages-address", "https://other.example.com")
	r.Settle()
	if r.Enabled("id:shared-pages-save") {
		t.Error("another address takes the key of this one")
	}
}

// TestSharedPageQuestionsStayWithTheirComputer has the active computer change while the page asks whether to stop a page or to forget the ones on the old server, and before the answer that leads to the second question.
func TestSharedPageQuestionsStayWithTheirComputer(t *testing.T) {
	r := sharing(t, protocol.SharedPageList{Server: "https://pages.example.com", Pages: []protocol.SharedPage{{ID: "one", Address: "https://pages.example.com/p/one", Title: "Sales by month", ExpiresAt: time.Now().AddDate(0, 0, 5)}}})
	gate := make(chan struct{}, 1)
	r.Host.Answer(protocol.MsgSharedPageServerReq, func(json.RawMessage) (any, string) {
		<-gate
		return fakehost.Code(protocol.SharedPageErrInUse), "pages are shared there"
	})
	r.WaitFor("id:shared-page-one", 5*time.Second)
	leave := func(id string) {
		r.Post(func() { r.State.ActiveHostID.Set(id) })
		r.Settle()
	}

	r.Press("id:shared-page-stop-one")
	r.WaitFor("id:shared-page-stop-confirm", 3*time.Second)
	leave("second")
	closes := func(dialog string) {
		t.Helper()
		// A closing dialog leaves at the end of its transition, which only the clock brings on.
		r.Advance(time.Second)
		if !r.Exists("id:" + dialog) {
			return
		}
		t.Errorf("%s stays open for the next computer", dialog)
		r.Key("escape")
		r.Settle()
	}
	closes("shared-page-stop-confirm")

	r.Press("id:shared-pages-remove")
	gate <- struct{}{}
	r.WaitFor("id:shared-pages-forget-confirm", 5*time.Second)
	leave("third")
	closes("shared-pages-forget-confirm")

	r.Press("id:shared-pages-remove")
	r.WaitUntil(5*time.Second, func() bool { return len(r.Host.Got(protocol.MsgSharedPageServerReq)) == 2 })
	leave("fourth")
	gate <- struct{}{}
	said := "text:" + locales.SharedPagesInUse(r.State.Scope)
	r.WaitUntil(5*time.Second, func() bool { return r.Exists("id:shared-pages-forget-confirm") || r.Exists(said) })
	if r.Exists("id:shared-pages-forget-confirm") {
		t.Error("the answer of the computer before asks about the next one")
	}
}
