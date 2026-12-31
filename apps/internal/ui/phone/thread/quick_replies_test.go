//go:build !js

package thread

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPhoneQuickRepliesSpeakTheLanguage puts the first reply into the draft in each language of the app.
func TestPhoneQuickRepliesSpeakTheLanguage(t *testing.T) {
	for lang, want := range map[string]string{"en": "Continue", "ja": "続けて", "zh-Hans": "继续"} {
		t.Run(lang, func(t *testing.T) {
			s := startPhone(t, core.Environment{Locale: lang}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
			s.Focus("id:session-composer-input")
			s.WaitFor("id:composer-quick-replies >> text:"+want, 3*time.Second)
			s.Press("id:composer-quick-replies >> text:" + want)
			s.Settle()
			if got := s.Find("id:session-composer-input").Text; got != want {
				t.Fatalf("the draft reads %q, want %q", got, want)
			}
		})
	}
}

// TestPhoneQuickRepliesLeadToTheirList opens the list from the end of the row, on a host that keeps one.
func TestPhoneQuickRepliesLeadToTheirList(t *testing.T) {
	const edit = "id:composer-quick-replies-edit"
	s := startPhone(t, core.Environment{Locale: "en"}, core.Size{Width: 390, Height: 844}, loginTurn(), PhoneView)
	s.Focus("id:session-composer-input")
	s.WaitFor("id:composer-quick-replies >> text:Continue", 3*time.Second)
	if s.Exists(edit) {
		t.Fatal("a host that keeps no list offers to edit it")
	}
	info := s.state.ServerInfo.GetUntracked()
	info.Features.QuickReplies = true
	s.state.ServerInfo.Set(info)
	s.WaitFor(edit, 3*time.Second)
	s.ScrollIntoView(edit)
	s.Press(edit)
	s.Settle()
	if nav, section := s.state.ActiveNav.GetUntracked(), s.state.SettingsSection.GetUntracked(); nav != state.NavSettings || section != state.SettingsPrompts {
		t.Fatalf("the pencil opened %v, section %v", nav, section)
	}
}

// TestPhoneQuickReplyAllowsNoDenial has a request on screen, where the box asks why the user says no: it offers no replies, and one chosen just before the request came goes as a message.
func TestPhoneQuickReplyAllowsNoDenial(t *testing.T) {
	s, host := startLive(t, loginTurn(), threadPage)
	session := protocol.SessionSnapshot{ID: "a", WorkspaceID: "w", Provider: "claude", Status: protocol.SessionStatusRunning, Sequence: 100}
	host.answer(protocol.MsgSendSessionMsgReq, session)
	host.answer(protocol.MsgPermissionRespReq, session)
	s.Focus("id:session-composer-input")
	s.WaitFor("id:composer-quick-replies >> text:Continue", 3*time.Second)

	session.Sequence++
	session.PendingPermissions = []protocol.SessionPermissionRequest{{ID: "p", SessionID: "a", ToolName: "Bash", Command: "rm -rf build", CreatedAt: time.Now()}}
	host.answer(protocol.MsgSendSessionMsgReq, session)
	s.state.Sessions.Set([]protocol.SessionSnapshot{session})
	s.Settle()
	s.Advance(2 * time.Second)
	if s.Exists("id:composer-quick-replies") {
		t.Fatal("the box that asks why the user says no offers replies")
	}
	s.state.PutComposerDraft("OK, go ahead")
	s.Settle()
	s.Press("id:composer-send")
	s.WaitUntil(5*time.Second, func() bool {
		return host.count(protocol.MsgSendSessionMsgReq)+host.count(protocol.MsgPermissionRespReq) > 0
	})
	if n := host.count(protocol.MsgPermissionRespReq); n != 0 {
		t.Fatal("the chosen reply denied the request")
	}
}
