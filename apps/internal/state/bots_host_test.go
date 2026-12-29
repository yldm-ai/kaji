package state

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Until the next computer has listed its bots, a new session there goes to its primary bot, and to none of the computer the app left.
func TestBotsStayWithTheirComputer(t *testing.T) {
	s, _, _ := newDoneTest(t, protocol.PermWorkspaceWrite)
	s.Bots.Bots.Set([]protocol.Bot{{ID: "main-here", IsPrimary: true, Provider: "claude"}, {ID: "reviewer-here", Provider: "codex"}})
	s.Bots.Groups.Set([]protocol.BotGroup{{ID: "docs-here"}})
	s.Bots.ChooseRecipient("site", "reviewer-here")

	s.swapHostLists("other")
	s.ActiveHostID.Set("other")
	s.ServerInfo.Set(protocol.ServerInfoPayload{ServerID: "kaji-other", Features: protocol.ServerFeatures{BotSessions: true}})
	req := protocol.CreateWorkspaceRequest{ProjectID: "site", InitialSession: &protocol.SessionConfig{}}
	s.giveToSessionBot(&req)
	if req.BotID != protocol.PrimaryBotTarget {
		t.Errorf("a new session goes to %q", req.BotID)
	}
	if b := core.Untracked(s.Scope, s.Bots.SessionBot); b != nil {
		t.Errorf("it would start as %q on %s", b.ID, b.Provider)
	}
	if len(s.Bots.Bots.GetUntracked())+len(s.Bots.Groups.GetUntracked()) != 0 {
		t.Error("the next computer shows the bots of the one before")
	}
}

// A device that may only read cannot make the primary bot, so it does not ask for one, says nothing about it and keeps the bot chosen for the next session. Once it may write, it makes the primary bot, and only once.
func TestPrimaryBotIsMadeOnceTheDeviceMayWrite(t *testing.T) {
	s, d, q := newPromptTestState(t)
	bots := []protocol.Bot{{ID: "reviewer"}}
	mayWrite, server := false, "kaji-studio"
	// admit is what the computer says about this device when it connects.
	admit := func(perms ...protocol.DaemonPermission) {
		mayWrite = slices.Contains(perms, protocol.PermWorkspaceWrite)
		info := protocol.ServerInfoPayload{ServerID: server, Access: &protocol.SessionAccess{Permissions: perms}}
		info.Features.BotSessions = true
		s.ServerInfo.Set(info)
	}
	// refresh reads the bots, and counts the requests to make one.
	refresh := func() (made int) {
		t.Helper()
		s.Bots.Bots.Set(nil)
		s.Bots.Refresh()
		for {
			select {
			case req := <-d.requests:
				switch {
				case req.Type == protocol.MsgBotCreateReq && !mayWrite:
					made++
					d.answer(req, protocol.SessionSnapshot{}, "access denied")
				case req.Type == protocol.MsgBotCreateReq:
					made++
					primary := protocol.Bot{ID: "main", IsPrimary: true}
					bots = append(bots, primary)
					d.answerWith(req, primary)
				case req.Type == protocol.MsgBotListReq:
					d.answerWith(req, map[string]any{"bots": bots})
				default:
					d.answerWith(req, map[string]any{})
				}
				if req.Type == protocol.MsgBotTemplatesReq {
					q.drainUntil(t, "the bots", func() bool { return len(s.Bots.Bots.GetUntracked()) == len(bots) })
					return made
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the refresh stopped")
			}
		}
	}
	toasts := countToasts(s)
	chosen := func(when string) {
		t.Helper()
		if got := core.Untracked(s.Scope, func() string { return s.Bots.sessionTarget("site") }); got != "reviewer" {
			t.Errorf("%s: the next session goes to %q", when, got)
		}
	}

	admit(protocol.PermWorkspaceRead)
	s.Bots.ChooseRecipient("site", "reviewer")
	for range 2 {
		if made := refresh(); made != 0 {
			t.Errorf("a device that may only read asked %d times for a primary bot", made)
		}
		chosen("after a refresh")
	}
	if toasts() != 0 {
		t.Errorf("%d notices on a device that may only read", toasts())
	}

	d = connectPromptDaemon(t, s, protocol.ServerFeatures{})
	admit(protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite)
	if made := refresh(); made != 1 {
		t.Errorf("with the right to write, it asked %d times for a primary bot", made)
	}
	chosen("after the primary bot was made")

	// One that the user deletes stays deleted.
	bots = bots[:1]
	if made := refresh(); made != 0 {
		t.Errorf("it asked again for the primary bot that was there")
	}
	chosen("at the end")

	// Another daemon at the same address, as after the data folder was changed, has bots of its own.
	bots = nil
	server = "kaji-other-folder"
	d = connectPromptDaemon(t, s, protocol.ServerFeatures{})
	admit(protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite)
	if made := refresh(); made != 1 {
		t.Errorf("another daemon on the same computer was asked %d times for a primary bot", made)
	}
}
